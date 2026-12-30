//declscope:namespace server

package server_test

import (
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Akkanbe/gotwamp/internal/control/client"
	"github.com/Akkanbe/gotwamp/internal/control/server"
	"github.com/Akkanbe/gotwamp/internal/twamp/ntptime"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// Timers of the abuse tests, short so that a fuzz input runs through every
// one of them in little synthetic time.
const (
	abuseServWait = 10 * time.Second
	abuseRefWait  = 30 * time.Second
	abusePartial  = 5 * time.Second
)

func abuseConfig() server.Config {
	return server.Config{
		ServWait:                 abuseServWait,
		RefWait:                  abuseRefWait,
		PartialMessageTimeout:    abusePartial,
		MaxSessionsPerConnection: 4,
		MaxSessions:              8,
		MaxConnections:           4,
		Modes:                    allModes | server.FeatureModes,
		Keys:                     testKeys,
	}
}

// authSeed is a valid exchange in mode, as authExchange makes them.
func authSeed(mode wire.SecurityMode) []byte {
	return authExchange(mode.Mode(), validRequest())
}

// authExchange is an exchange for a harness whose testRand makes the
// Challenge, Salt and Server-IV end in 1, 2 and 3: a Set-Up-Response for alice
// with modes, then req, Start-Sessions and Stop-Sessions sealed on the
// client's stream.
func authExchange(modes wire.Modes, req wire.RequestTWSession) []byte {
	challenge, salt, serverIV := [16]byte{15: 1}, [16]byte{15: 2}, [16]byte{15: 3}
	keys := wire.SessionKeys{AES: [16]byte{1}, HMAC: [32]byte{2}}
	clientIV := [16]byte{9}
	key, _ := wire.DeriveKey([]byte("secretpass"), salt, wire.GreetingCountDefault)
	setup := wire.SetUpResponse{Mode: modes, Token: wire.EncryptToken(key, challenge, keys), ClientIV: clientIV}
	setup.KeyID, _ = wire.KeyID("alice")
	cc := wire.NewControlCrypto(keys, clientIV, serverIV)
	out := setup.Append(nil)
	for _, m := range []interface{ Append([]byte) []byte }{&req, &wire.StartSessions{}, &wire.StopSessions{Sessions: 1}} {
		b := m.Append(nil)
		_ = cc.Seal(b, true)
		out = append(out, b...)
	}
	return out
}

// abuseSeeds are client byte streams that walk the protocol, cut it short or
// break it.
func abuseSeeds() [][]byte {
	setup := (&wire.SetUpResponse{Mode: wire.ModeUnauthenticated}).Append(nil)
	req := validRequest()
	start := (&wire.StartSessions{}).Append(nil)
	stop := (&wire.StopSessions{Sessions: 1}).Append(nil)
	huge := validRequest()
	huge.Timeout = ntptime.New(0xffffffff, 0xffffffff)
	huge.Packets = 0xffffffff
	huge.PaddingLength = 0xffffffff
	cat := func(parts ...[]byte) []byte { return bytes.Join(parts, nil) }
	isc := (&wire.SetUpResponse{Mode: wire.ModeUnauthenticated | wire.ModeIndividualSessionControl}).Append(nil)
	startN := func(sids ...wire.SID) []byte {
		return (&wire.SessionControl{Command: wire.CommandStartNSessions, SIDs: sids}).Append(nil)
	}
	stopN := func(sids ...wire.SID) []byte {
		return (&wire.SessionControl{Command: wire.CommandStopNSessions, SIDs: sids}).Append(nil)
	}
	reflect := validRequest()
	reflect.PaddingLength, reflect.OctetsToReflect, reflect.PaddingToReflect = 40, 0xbeef, 8
	every := (&wire.SetUpResponse{Mode: wire.ModeUnauthenticated | server.FeatureModes}).Append(nil)
	return [][]byte{
		nil,
		setup[:10],                          // partial Set-Up-Response
		(&wire.SetUpResponse{}).Append(nil), // Mode 0
		(&wire.SetUpResponse{Mode: wire.ModeEncrypted}).Append(nil), // not offered
		cat(setup, req.Append(nil)),
		cat(setup, req.Append(nil), start),
		cat(setup, req.Append(nil), start, stop),
		cat(setup, req.Append(nil), start, stop, req.Append(nil), start),
		cat(setup, huge.Append(nil), start),
		cat(setup, req.Append(nil)[:50]), // partial request
		cat(setup, []byte{0xff}, make([]byte, 15)),
		cat(setup, bytes.Repeat(req.Append(nil), 10)),                      // past the session limits
		cat(setup, start, start, stop, (&wire.StopSessions{}).Append(nil)), // nothing to start
		authSeed(wire.SecurityAuthenticated),
		authSeed(wire.SecurityEncrypted),
		authSeed(wire.SecurityMixed),
		authSeed(wire.SecurityEncrypted)[:wire.SetUpResponseSize+40], // cut inside the encrypted request
		// Individual Session Control and RFC 6038.
		cat(isc, req.Append(nil), startN(wire.SID{1}), stopN(wire.SID{1}), req.Append(nil)),
		cat(isc, startN(), stopN(make([]wire.SID, 40)...)),
		cat(isc, start, stop),
		cat((&wire.SetUpResponse{Mode: wire.ModeUnauthenticated | wire.ModeReflectOctets | wire.ModeSymmetricalSize}).Append(nil), reflect.Append(nil), start),
		// DSCP and ECN Monitoring, alone and with every other extension.
		cat((&wire.SetUpResponse{Mode: wire.ModeUnauthenticated | wire.ModeDSCPECNMonitoring}).Append(nil), req.Append(nil), start, stop),
		cat(every, reflect.Append(nil), startN(wire.SID{1}), stopN(wire.SID{1})),
	}
}

// FuzzServerConn feeds arbitrary octets to one control connection and checks
// that the server neither panics nor hangs, ends the connection within its
// timers, and leaks no session, socket or goroutine: synctest.Test fails if
// any goroutine of the bubble is left behind.
func FuzzServerConn(f *testing.F) {
	for _, s := range abuseSeeds() {
		f.Add(s, true)
		f.Add(s, false)
	}
	f.Fuzz(func(t *testing.T, input []byte, hangUp bool) {
		synctest.Test(t, func(t *testing.T) {
			hs := newHarness(t, abuseConfig())
			conn, done := hs.dial(clientAddr)
			go func() { _, _ = io.Copy(io.Discard, conn) }() // read whatever the server says
			go func() {
				_, _ = conn.Write(input)
				if hangUp {
					_ = conn.Close()
				}
			}()
			// Without hanging up, the connection ends at the latest when
			// SERVWAIT, REFWAIT or the partial message timeout fires.
			deadline := time.After(abuseServWait + abuseRefWait + abusePartial + time.Second)
			select {
			case <-done:
			case <-deadline:
				t.Fatalf("connection still served after every timer expired (input %x)", input)
			}
			_ = conn.Close()
			// Draining sessions are released at the latest REFWAIT later.
			time.Sleep(abuseRefWait + time.Second)
			synctest.Wait()
			st := hs.s.Status()
			if st.ConnectionsActive != 0 || st.SessionsActive != 0 {
				t.Fatalf("leak after the connection ended: %+v (input %x)", st, input)
			}
			hs.h.mu.Lock()
			defer hs.h.mu.Unlock()
			for i, s := range hs.h.sessions {
				if _, _, closed := s.state(); closed != 1 {
					t.Fatalf("session %d closed %d times (input %x)", i, closed, input)
				}
			}
		})
	})
}

// TestLimitSlotsComeBack checks that connections and sessions refused at the
// limit are accepted again once earlier ones are gone.
func TestLimitSlotsComeBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hs := newHarness(t, server.Config{MaxConnections: 2, MaxSessions: 3, MaxSessionsPerConnection: 2})
		c1, _, done1 := hs.handshake()
		c2, _, _ := hs.handshake()

		// Connection limit + 1 is refused with Modes 0.
		conn, refused := hs.dial(clientAddr)
		if _, err := client.Handshake(t.Context(), conn, client.Config{}); err == nil {
			t.Fatal("third connection accepted over MaxConnections 2")
		}
		<-refused

		// Sessions: 2 on the first connection, 1 on the second, then the
		// server-wide limit refuses with Accept 5.
		for _, c := range []*client.Client{c1, c1, c2} {
			if _, err := c.Request(t.Context(), client.Request{SenderPort: 50000}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := c2.Request(t.Context(), client.Request{SenderPort: 50000}); err == nil {
			t.Fatal("fourth session accepted over MaxSessions 3")
		} // the client closes the connection on a rejection

		// Ending the first connection releases its accepted sessions and its
		// connection slot.
		_ = c1.Close()
		<-done1
		synctest.Wait()
		c3, _, _ := hs.handshake()
		for range 2 {
			if _, err := c3.Request(t.Context(), client.Request{SenderPort: 50000}); err != nil {
				t.Fatalf("session refused after slots were freed: %v", err)
			}
		}
		if st := hs.s.Status(); st.SessionsActive != 2 || st.ConnectionsActive != 1 {
			t.Errorf("status = %+v", st)
		}
		_ = c3.Close()
	})
}

// TestSlowloris checks that idle and half-sent connections, up to the
// connection limit, do not stop a normal client within the limit, and that
// SERVWAIT (shorter here than the set-up timeout) and the partial message
// timeout reclaim them.
func TestSlowloris(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hs := newHarness(t, abuseConfig()) // MaxConnections 4
		var idle []net.Conn
		var ended []<-chan struct{}
		// Two connections read the greeting and send nothing; one sends half
		// a Set-Up-Response.
		for i := range 3 {
			conn, done := hs.dial(clientAddr)
			raw{t, conn}.recv(wire.ServerGreetingSize)
			if i == 2 {
				raw{t, conn}.send(make([]byte, 20))
			}
			idle = append(idle, conn)
			ended = append(ended, done)
		}
		// A normal client still gets through and runs a session.
		c, _, done := hs.handshake()
		if _, err := c.Request(t.Context(), client.Request{SenderPort: 50000}); err != nil {
			t.Fatalf("normal client blocked by idle connections: %v", err)
		}
		if err := c.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := c.Stop(t.Context(), wire.AcceptOK); err != nil {
			t.Fatal(err)
		}
		_ = c.Close()
		<-done

		// The half-sent one is dropped after the partial message timeout, the
		// idle ones after SERVWAIT.
		<-ended[2]
		for _, e := range ended[:2] {
			<-e
		}
		if st := hs.s.Status(); st.ConnectionsActive != 0 {
			t.Errorf("idle connections left: %+v", st)
		}
		for _, conn := range idle {
			_ = conn.Close()
		}
	})
}

// TestSIDCollision checks that a random source that keeps repeating cannot
// give two sessions the same SID: the server answers Accept 2 instead.
func TestSIDCollision(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hs := newHarness(t, server.Config{Rand: constRand{}})
		r, _ := hs.rawHandshake()
		first := r.request(validRequest())
		if first.Accept != wire.AcceptOK {
			t.Fatalf("first request: %+v", first)
		}
		// Same address, same synthetic time, same "random" octets.
		second := r.request(validRequest())
		if second.Accept != wire.AcceptInternalError || second.SID == first.SID {
			t.Errorf("second request: %+v, want Accept 2 and no duplicate SID", second)
		}
		if n := hs.s.Status().SessionsActive; n != 1 {
			t.Errorf("%d sessions, want 1", n)
		}
	})
}

// constRand returns the same octets for every read.
type constRand struct{}

func (constRand) Read(b []byte) (int, error) {
	for i := range b {
		b[i] = 7
	}
	return len(b), nil
}

// TestAuthSeeds checks that the authenticated fuzz seeds are valid
// exchanges, so that the fuzzer starts from inside the protected streams.
func TestAuthSeeds(t *testing.T) {
	for _, mode := range []wire.SecurityMode{wire.SecurityAuthenticated, wire.SecurityEncrypted, wire.SecurityMixed} {
		t.Run(mode.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hs := newHarness(t, abuseConfig())
				conn, done := hs.dial(clientAddr)
				go func() { _, _ = io.Copy(io.Discard, conn) }()
				if _, err := conn.Write(authSeed(mode)); err != nil {
					t.Fatal(err)
				}
				synctest.Wait()
				if len(hs.h.tried) != 1 {
					t.Fatalf("sessions opened: %v", hs.h.tried)
				}
				if s := hs.h.session(0); s.spec.Security != mode.TestMode() {
					t.Errorf("spec %+v", s.spec)
				}
				if st := hs.s.Sessions(); len(st) != 1 || st[0].State != server.SessionDraining {
					t.Errorf("sessions %+v", st)
				}
				_ = conn.Close()
				<-done
			})
		})
	}
}

// TestSetupTimeout checks that a connection without a complete
// Set-Up-Response gives its slot back after SetupTimeout, whether it stays
// silent or trickles octets, and that the timeout ends with the set-up.
func TestSetupTimeout(t *testing.T) {
	t.Run("silent", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			hs := newHarness(t, server.Config{MaxConnections: 1}) // the default, 30 s
			conn, done := hs.dial(clientAddr)
			raw{t, conn}.recv(wire.ServerGreetingSize)
			start := time.Now()
			<-done
			if d := time.Since(start); d != 30*time.Second {
				t.Errorf("closed after %v, want 30s", d)
			}
			c, _, _ := hs.handshake() // the only slot is free again
			_ = c.Close()
		})
	})
	t.Run("trickled", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			hs := newHarness(t, server.Config{SetupTimeout: 10 * time.Second}) // partial message timeout 60 s
			conn, done := hs.dial(clientAddr)
			raw{t, conn}.recv(wire.ServerGreetingSize)
			start := time.Now()
			go func() {
				for {
					if _, err := conn.Write([]byte{0}); err != nil {
						return
					}
					time.Sleep(700 * time.Millisecond)
				}
			}()
			<-done
			if d := time.Since(start); d != 10*time.Second {
				t.Errorf("closed after %v, want 10s", d)
			}
			time.Sleep(time.Second) // the writer notices
		})
	})
	t.Run("servwait is shorter", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			hs := newHarness(t, server.Config{ServWait: 5 * time.Second}) // setup timeout 30 s
			conn, done := hs.dial(clientAddr)
			raw{t, conn}.recv(wire.ServerGreetingSize)
			start := time.Now()
			if _, err := conn.Write([]byte{0}); err != nil { // one octet does not buy the longer limit
				t.Fatal(err)
			}
			<-done
			if d := time.Since(start); d != 5*time.Second {
				t.Errorf("closed after %v, want 5s", d)
			}
		})
	})
	t.Run("not after set-up", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			hs := newHarness(t, server.Config{SetupTimeout: 10 * time.Second})
			c, _, _ := hs.handshake()
			time.Sleep(time.Minute)
			if _, err := c.Request(t.Context(), client.Request{SenderPort: 50000}); err != nil {
				t.Errorf("request a minute after the set-up: %v", err)
			}
			_ = c.Close()
		})
	})
}

// TestMaxConnectionsPerSource checks that one address cannot take every
// connection slot: it is refused with Modes 0 above its own limit, others
// still connect, and its slots come back.
func TestMaxConnectionsPerSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hs := newHarness(t, server.Config{MaxConnections: 4, MaxConnectionsPerSource: 2})
		modes := func(from string) (wire.Modes, net.Conn, <-chan struct{}) {
			t.Helper()
			conn, done := hs.dial(netip.MustParseAddrPort(from))
			var g wire.ServerGreeting
			_ = g.Decode(raw{t, conn}.recv(wire.ServerGreetingSize))
			return g.Modes, conn, done
		}
		m1, c1, done1 := modes("192.0.2.1:1001")
		// The IPv4-mapped form is the same address.
		m2, c2, done2 := modes("[::ffff:192.0.2.1]:1002")
		if m1 == 0 || m2 == 0 {
			t.Fatalf("modes %v, %v within the limit", m1, m2)
		}
		m3, c3, done3 := modes("192.0.2.1:1003")
		if m3 != 0 {
			t.Errorf("third connection of one address: modes %v, want 0", m3)
		}
		raw{t, c3}.closedAtOnce(done3)
		m4, c4, done4 := modes("192.0.2.2:1001")
		if m4 == 0 {
			t.Error("another address refused")
		}
		if st := hs.s.Status(); st.ConnectionsActive != 3 || st.ConnectionsRejected != 1 {
			t.Errorf("status = %+v", st)
		}
		_ = c1.Close()
		<-done1
		m5, c5, done5 := modes("192.0.2.1:1004")
		if m5 == 0 {
			t.Error("refused after a slot was freed")
		}
		m6, c6, done6 := modes("192.0.2.1:1005")
		if m6 != 0 {
			t.Errorf("over the limit again: modes %v, want 0", m6)
		}
		raw{t, c6}.closedAtOnce(done6)
		_, _, _ = c2.Close(), c4.Close(), c5.Close()
		<-done2
		<-done4
		<-done5
	})
}

// connectFrom completes the handshake of a client at from, whose control
// connection has the address family of from.
func (hs *harness) connectFrom(from string) (raw, <-chan struct{}) {
	hs.t.Helper()
	client, to := netip.MustParseAddrPort(from), serverAddr
	if client.Addr().Unmap().Is6() {
		to = netip.MustParseAddrPort("[2001:db8:ffff::2]:862")
	}
	conn, done := hs.dialTo(client, to)
	return hs.rawHandshakeOn(conn), done
}

// TestMaxSessionsPerSource checks that one address cannot take every session
// slot: above its own limit it gets Accept 5 on each of its connections, which
// stay open, and others still get sessions. A session counts until its release:
// one that is left behind drains until REFWAIT.
func TestMaxSessionsPerSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var log syncBuffer
		hs := newHarness(t, server.Config{})
		s, err := server.New(server.Config{Rand: &testRand{}, MaxSessionsPerConnection: 2, MaxSessionsPerSource: 3, RefWait: 30 * time.Second}, hs.h, slog.New(slog.NewTextHandler(&log, nil)))
		if err != nil {
			t.Fatal(err)
		}
		hs.s = s
		long := validRequest()
		long.Timeout = ntptime.FromDuration(time.Hour)
		check := func(what string, r raw, want wire.Accept) {
			t.Helper()
			if as := r.request(long); as.Accept != want {
				t.Errorf("%s: accept %v, want %v", what, as.Accept, want)
			}
		}
		a, aDone := hs.connectFrom("192.0.2.1:1001")
		b, _ := hs.connectFrom("[::ffff:192.0.2.1]:1002") // the same address
		other, _ := hs.connectFrom("192.0.2.2:1001")
		check("first session", a, wire.AcceptOK)
		check("second session", a, wire.AcceptOK)
		check("third session", b, wire.AcceptOK)
		check("fourth session", b, wire.AcceptTemporaryLimit)
		if want := `accept="temporary resource limitation" err="sessions per source limit: 192.0.2.1 has 3 (max_sessions_per_source)"`; !strings.Contains(log.String(), want) {
			t.Errorf("no %s in the log:\n%s", want, log.String())
		}
		check("another address", other, wire.AcceptOK)

		// The sessions of a drain once it is gone, and count.
		a.send((&wire.StartSessions{}).Append(nil))
		a.recv(wire.StartAckSize)
		_ = a.conn.Close()
		<-aDone
		time.Sleep(30*time.Second - time.Nanosecond)
		synctest.Wait()
		check("while two sessions drain", b, wire.AcceptTemporaryLimit)
		if n := hs.s.Status().SessionsActive; n != 4 {
			t.Errorf("%d sessions, want 4: the drained ones hold their slots", n)
		}
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		check("after REFWAIT", b, wire.AcceptOK)

		// Two of three are used. A new connection takes the last.
		c, cDone := hs.connectFrom("192.0.2.1:1003")
		check("the last slot", c, wire.AcceptOK)
		check("over the limit again", c, wire.AcceptTemporaryLimit)
		_ = c.conn.Close() // releases its session, which never started
		<-cDone
		d, _ := hs.connectFrom("192.0.2.1:1004")
		check("after an unstarted session went", d, wire.AcceptOK)
		check("and no more", d, wire.AcceptTemporaryLimit)
	})
}

// TestIPv6SourcePrefix checks which clients share the limits per source of the
// control server. The addresses are those the connections report; no IPv6
// socket is involved.
func TestIPv6SourcePrefix(t *testing.T) {
	for _, tc := range []struct {
		prefix        int // 0 for the default
		first, second string
		shares        bool
	}{
		{0, "[2001:db8::1]:1", "[2001:db8::2]:1", true},
		{0, "[2001:db8::1]:1", "[2001:db8:0:1::1]:1", false},
		{128, "[2001:db8::1]:1", "[2001:db8::1]:2", true},
		{128, "[2001:db8::1]:1", "[2001:db8::2]:1", false},
		{32, "[2001:db8::1]:1", "[2001:db8:1::1]:1", true},
		{0, "192.0.2.1:1", "192.0.2.2:1", false},
		{0, "[::ffff:192.0.2.1]:1", "[::ffff:192.0.2.2]:1", false},
		{0, "[::ffff:192.0.2.1]:1", "192.0.2.1:2", true},
	} {
		name := fmt.Sprintf("%s and %s by %d", tc.first, tc.second, tc.prefix)
		t.Run("connections/"+name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hs := newHarness(t, server.Config{MaxConnectionsPerSource: 1, IPv6SourcePrefix: tc.prefix})
				first, firstDone := hs.connectFrom(tc.first)
				refused := func() bool {
					conn, _ := hs.dial(netip.MustParseAddrPort(tc.second))
					defer conn.Close()
					var g wire.ServerGreeting
					_ = g.Decode(raw{t, conn}.recv(wire.ServerGreetingSize))
					return g.Modes == 0
				}
				if got := refused(); got != tc.shares {
					t.Errorf("second connection refused %v, want %v", got, tc.shares)
				}
				_ = first.conn.Close()
				<-firstDone
				synctest.Wait()
				if refused() {
					t.Error("refused after the first connection ended")
				}
			})
		})
		t.Run("sessions/"+name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hs := newHarness(t, server.Config{MaxSessionsPerSource: 1, IPv6SourcePrefix: tc.prefix})
				request := func(from string) wire.Accept {
					r, _ := hs.connectFrom(from)
					req := validRequest()
					if netip.MustParseAddrPort(from).Addr().Unmap().Is6() {
						req.IPVN = wire.IPVN6
					}
					return r.request(req).Accept
				}
				want := wire.AcceptOK
				if tc.shares {
					want = wire.AcceptTemporaryLimit
				}
				if a, b := request(tc.first), request(tc.second); a != wire.AcceptOK || b != want {
					t.Errorf("accepts %v and %v, want %v and %v", a, b, wire.AcceptOK, want)
				}
			})
		})
	}
}

// TestReceiverAddressZone: a session on the link-local address of the control
// connection takes its zone, without which the test socket cannot be bound to
// it. Another address stays as requested.
func TestReceiverAddressZone(t *testing.T) {
	for _, tt := range []struct{ requested, want string }{
		{"fe80::2", "fe80::2%eth0"},
		{"fe80::3", "fe80::3"},
		{"2001:db8::2", "2001:db8::2"},
		{"::", "fe80::2%eth0"},
	} {
		synctest.Test(t, func(t *testing.T) {
			hs := newHarness(t, server.Config{})
			conn, done := hs.dialTo(netip.MustParseAddrPort("[fe80::1%eth0]:1"), netip.MustParseAddrPort("[fe80::2%eth0]:862"))
			r := hs.rawHandshakeOn(conn)
			req := validRequest()
			req.IPVN, req.ReceiverAddress = 6, netip.MustParseAddr(tt.requested).As16()
			if as := r.request(req); as.Accept != wire.AcceptOK {
				t.Fatalf("%s: accept %v", tt.requested, as.Accept)
			}
			if got := hs.h.session(0).spec.Local.Addr().String(); got != tt.want {
				t.Errorf("receiver address %s: the session is on %s, want %s", tt.requested, got, tt.want)
			}
			_ = conn.Close()
			<-done
		})
	}
}

// TestRequirePeerSender checks which Sender Addresses are taken. By default
// any is; with RequirePeerSender only zero or the control peer's own, so that
// a client cannot point the reflector at another one, or at a third party.
func TestRequirePeerSender(t *testing.T) {
	v4 := func(s string) (a [16]byte) {
		b := netip.MustParseAddr(s).As4()
		copy(a[:], b[:])
		return a
	}
	v6 := func(s string) [16]byte { return netip.MustParseAddr(s).As16() }
	for _, tt := range []struct {
		name       string
		peer, to   string
		ipvn       uint8
		sender     [16]byte
		peerOnly   bool
		wantAccept wire.Accept
		wantSender string
	}{
		{"default takes another address", "192.0.2.1:1", "198.51.100.2:862", 4, v4("203.0.113.9"), false, wire.AcceptOK, "203.0.113.9:50000"},
		{"another address", "192.0.2.1:1", "198.51.100.2:862", 4, v4("203.0.113.9"), true, wire.AcceptNotSupported, ""},
		{"own address", "192.0.2.1:1", "198.51.100.2:862", 4, v4("192.0.2.1"), true, wire.AcceptOK, "192.0.2.1:50000"},
		{"zero", "192.0.2.1:1", "198.51.100.2:862", 4, [16]byte{}, true, wire.AcceptOK, "192.0.2.1:50000"},
		{"another IPv6 address", "[2001:db8::1]:1", "[2001:db8::2]:862", 6, v6("2001:db8::3"), true, wire.AcceptNotSupported, ""},
		{"own IPv6 address", "[2001:db8::1]:1", "[2001:db8::2]:862", 6, v6("2001:db8::1"), true, wire.AcceptOK, "[2001:db8::1]:50000"},
		// The session takes the zone of the peer, which the source of its
		// test packets has and the field cannot carry.
		{"own link-local address", "[fe80::1%eth0]:1", "[fe80::2%eth0]:862", 6, v6("fe80::1"), true, wire.AcceptOK, "[fe80::1%eth0]:50000"},
		{"default, own link-local address", "[fe80::1%eth0]:1", "[fe80::2%eth0]:862", 6, v6("fe80::1"), false, wire.AcceptOK, "[fe80::1%eth0]:50000"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hs := newHarness(t, server.Config{RequirePeerSender: tt.peerOnly})
				conn, done := hs.dialTo(netip.MustParseAddrPort(tt.peer), netip.MustParseAddrPort(tt.to))
				r := hs.rawHandshakeOn(conn)
				req := validRequest()
				req.IPVN, req.SenderAddress = tt.ipvn, tt.sender
				if as := r.request(req); as.Accept != tt.wantAccept {
					t.Errorf("accept %v, want %v", as.Accept, tt.wantAccept)
				}
				switch {
				case tt.wantAccept != wire.AcceptOK:
					if len(hs.h.tried) != 0 {
						t.Errorf("a refused request opened a session on ports %v", hs.h.tried)
					}
				default:
					if got := hs.h.session(0).spec.Sender.String(); got != tt.wantSender {
						t.Errorf("sender %s, want %s", got, tt.wantSender)
					}
					// The request leaves the Receiver Address zero.
					if got, want := hs.h.session(0).spec.Local.Addr(), netip.MustParseAddrPort(tt.to).Addr(); got != want {
						t.Errorf("receiver address %v, want that of the control connection, %v", got, want)
					}
				}
				// A refusal keeps the connection open.
				if as := r.request(func() wire.RequestTWSession { q := validRequest(); q.IPVN = tt.ipvn; return q }()); as.Accept != wire.AcceptOK {
					t.Errorf("next request: accept %v", as.Accept)
				}
				_ = conn.Close()
				<-done
			})
		})
	}
}
