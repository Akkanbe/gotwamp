//declscope:namespace server

package server_test

import (
	"errors"
	"io"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Akkanbe/gotwamp/internal/control/client"
	"github.com/Akkanbe/gotwamp/internal/control/server"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// extHarness offers the unauthenticated mode with every extension.
func extHarness(t *testing.T) *harness {
	return newHarness(t, server.Config{Modes: wire.ModeUnauthenticated | server.FeatureModes})
}

// stateOf returns the server's state of session sid.
func stateOf(t *testing.T, hs *harness, sid wire.SID) server.SessionState {
	t.Helper()
	for _, s := range hs.s.Sessions() {
		if s.SID == sid {
			return s.State
		}
	}
	return 0
}

// TestIndividualSessionControl runs sessions that start and stop one by one
// on one connection (RFC 5938), requesting a new one while others run.
func TestIndividualSessionControl(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hs := extHarness(t)
		conn, done := hs.dial(clientAddr)
		c, err := client.Handshake(t.Context(), conn, client.Config{Features: wire.ModeIndividualSessionControl})
		if err != nil {
			t.Fatal(err)
		}
		if c.Features() != wire.ModeIndividualSessionControl {
			t.Fatalf("features %v", c.Features())
		}
		req := func(port uint16) *client.Session {
			t.Helper()
			s, err := c.Request(t.Context(), client.Request{SenderPort: port})
			if err != nil {
				t.Fatal(err)
			}
			return s
		}
		began := time.Now()
		s1, s2 := req(50001), req(50002)
		if ok, err := c.StartN(t.Context(), []*client.Session{s1}); err != nil || len(ok) != 1 {
			t.Fatalf("StartN = %v, %v", ok, err)
		}
		if stateOf(t, hs, s1.SID) != server.SessionActive || stateOf(t, hs, s2.SID) != server.SessionAccepted || c.State() != client.StateActive {
			t.Errorf("after starting s1: %+v, client %v", hs.s.Sessions(), c.State())
		}
		// A new session while s1 runs, then both others start together.
		s3 := req(50003)
		if ok, err := c.StartN(t.Context(), []*client.Session{s2, s3}); err != nil || len(ok) != 2 {
			t.Fatalf("StartN = %v, %v", ok, err)
		}
		if ok, err := c.StopN(t.Context(), []*client.Session{s1}); err != nil || len(ok) != 1 {
			t.Fatalf("StopN = %v, %v", ok, err)
		}
		if stateOf(t, hs, s1.SID) != server.SessionDraining || stateOf(t, hs, s2.SID) != server.SessionActive || c.State() != client.StateActive {
			t.Errorf("after stopping s1: %+v", hs.s.Sessions())
		}
		// Starting a stopped session is refused; the connection stays.
		if ok, err := c.StartN(t.Context(), []*client.Session{s1}); err == nil || len(ok) != 0 {
			t.Errorf("restarting s1: %v, %v", ok, err)
		}
		var ce *client.Error
		if _, err := c.StartN(t.Context(), []*client.Session{s1}); !errors.As(err, &ce) || ce.Stage != client.StageStart {
			t.Errorf("restarting s1 again: %v", err)
		}
		if ok, err := c.StopN(t.Context(), []*client.Session{s2, s3}); err != nil || len(ok) != 2 {
			t.Fatalf("StopN = %v, %v", ok, err)
		}
		if c.State() != client.StateIdle {
			t.Errorf("client state %v after every session stopped", c.State())
		}
		// The RFC 5357 commands are not for this connection.
		if err := c.Start(t.Context()); !errors.Is(err, client.ErrState) {
			t.Errorf("Start under individual session control: %v", err)
		}
		if d := time.Since(began); d != 0 {
			t.Errorf("the server took %v to answer", d)
		}
		_ = c.Close()
		<-done
	})
}

// TestIndividualSessionControlStopAccepted stops a session that never
// started: the server forgets it.
func TestIndividualSessionControlStopAccepted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hs := extHarness(t)
		conn, done := hs.dial(clientAddr)
		c, err := client.Handshake(t.Context(), conn, client.Config{Features: server.FeatureModes})
		if err != nil {
			t.Fatal(err)
		}
		s, err := c.Request(t.Context(), client.Request{SenderPort: 50000, PaddingLength: 27})
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := c.StopN(t.Context(), []*client.Session{s}); err != nil || len(ok) != 1 {
			t.Fatalf("StopN = %v, %v", ok, err)
		}
		if n := hs.s.Status().SessionsActive; n != 0 {
			t.Errorf("%d sessions left", n)
		}
		if _, err := c.StartN(t.Context(), []*client.Session{s}); !errors.Is(err, client.ErrState) {
			t.Errorf("starting a stopped session: %v", err)
		}
		_ = c.Close()
		<-done
	})
}

// TestIndividualSessionControlStopAfterRefWait: a client is not told that
// REFWAIT ended a session. Its first Stop-N-Sessions for it is acknowledged,
// and the results of the run stay valid; a second one is refused.
func TestIndividualSessionControlStopAfterRefWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hs := newHarness(t, server.Config{Modes: wire.ModeUnauthenticated | server.FeatureModes, RefWait: 30 * time.Second, MaxSessionsPerConnection: 2})
		conn, done := hs.dial(clientAddr)
		r := raw{t, conn}
		r.recv(wire.ServerGreetingSize)
		r.send((&wire.SetUpResponse{Mode: wire.ModeUnauthenticated | wire.ModeIndividualSessionControl}).Append(nil))
		r.recv(wire.ServerStartSize)
		// command sends cmd for sids and returns the Accept of each.
		command := func(cmd wire.Command, sids ...wire.SID) map[wire.SID]wire.Accept {
			r.send((&wire.SessionControl{Command: cmd, SIDs: sids}).Append(nil))
			accept := map[wire.SID]wire.Accept{}
			for n := 0; n < len(sids); {
				head := r.recv(wire.ControlHeaderSize)
				count := int(wire.SessionControlCount(head))
				var ack wire.SessionControl
				if err := ack.Decode(append(head, r.recv(wire.SessionControlSize(count)-len(head))...)); err != nil || ack.Command != cmd+1 {
					t.Fatalf("ack %+v, %v", ack, err)
				}
				for _, sid := range ack.SIDs {
					accept[sid] = ack.Accept
				}
				n += count
			}
			return accept
		}
		// lose starts a session that gets no packet until REFWAIT.
		lose := func() wire.SID {
			sid := r.request(validRequest()).SID
			if command(wire.CommandStartNSessions, sid)[sid] != wire.AcceptOK {
				t.Fatal("not started")
			}
			for range 4 {
				hs.h.session(0).touch()
				time.Sleep(10 * time.Second)
			}
			return sid
		}
		busy := r.request(validRequest()).SID
		command(wire.CommandStartNSessions, busy)
		first := lose()
		if n := hs.s.Status().SessionsActive; n != 1 {
			t.Fatalf("%d sessions after REFWAIT, want 1", n)
		}
		unknown := wire.SID{9}
		if a := command(wire.CommandStopNSessions, first, unknown); a[first] != wire.AcceptOK || a[unknown] != wire.AcceptFailure {
			t.Errorf("stop of a session that REFWAIT ended: accept %d, of an unknown one %d; want 0 and 1", a[first], a[unknown])
		}
		if a := command(wire.CommandStopNSessions, first); a[first] != wire.AcceptFailure {
			t.Errorf("second stop: accept %d, want 1", a[first])
		}
		// The connection remembers as many as it can have sessions.
		var lost []wire.SID
		for range 3 {
			lost = append(lost, lose())
		}
		for i, want := range []wire.Accept{wire.AcceptFailure, wire.AcceptOK, wire.AcceptOK} {
			if a := command(wire.CommandStopNSessions, lost[i]); a[lost[i]] != want {
				t.Errorf("stop of lost session %d: accept %d, want %d", i, a[lost[i]], want)
			}
		}
		if s := stateOf(t, hs, busy); s != server.SessionActive {
			t.Errorf("the session that receives is %v", s)
		}
		_ = conn.Close()
		<-done
	})
}

// TestIndividualSessionControlLost checks that the client notices the
// server going away while sessions run under individual session control.
func TestIndividualSessionControlLost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hs := extHarness(t)
		conn, done := hs.dial(clientAddr)
		c, err := client.Handshake(t.Context(), conn, client.Config{Features: wire.ModeIndividualSessionControl})
		if err != nil {
			t.Fatal(err)
		}
		s, _ := c.Request(t.Context(), client.Request{SenderPort: 50000})
		if _, err := c.StartN(t.Context(), []*client.Session{s}); err != nil {
			t.Fatal(err)
		}
		lost := c.Lost()
		_ = conn.Close() // stands for the network failing
		<-lost
		if !errors.Is(c.Err(), client.ErrControlLost) {
			t.Errorf("Err = %v", c.Err())
		}
		if _, err := c.StopN(t.Context(), []*client.Session{s}); !errors.Is(err, client.ErrControlLost) {
			t.Errorf("StopN after the loss: %v", err)
		}
		<-done
	})
}

// TestIndividualSessionControlRaw sends what the client package never does.
func TestIndividualSessionControlRaw(t *testing.T) {
	isc := (&wire.SetUpResponse{Mode: wire.ModeUnauthenticated | wire.ModeIndividualSessionControl}).Append(nil)
	start := func(t *testing.T, hs *harness) (raw, <-chan struct{}) {
		conn, done := hs.dial(clientAddr)
		r := raw{t, conn}
		r.recv(wire.ServerGreetingSize)
		r.send(isc)
		r.recv(wire.ServerStartSize)
		return r, done
	}
	for _, tt := range []struct {
		name     string
		msg      []byte
		answered bool // with Accept-Session, as an unexpected command
	}{
		{"start-sessions", (&wire.StartSessions{}).Append(nil), true},
		{"stop-sessions", (&wire.StopSessions{}).Append(nil), true},
		{"start-n for no session", (&wire.SessionControl{Command: wire.CommandStartNSessions}).Append(nil), false},
		{"stop-n for no session", (&wire.SessionControl{Command: wire.CommandStopNSessions}).Append(nil), false},
		{"stop-n for more sessions than a connection has", (&wire.SessionControl{Command: wire.CommandStopNSessions, SIDs: make([]wire.SID, 17)}).Append(nil), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r, done := start(t, extHarness(t))
				// The server may close before reading the whole message.
				go func() { _, _ = r.conn.Write(tt.msg) }()
				if tt.answered {
					var as wire.AcceptSession
					if err := as.Decode(r.recv(wire.AcceptSessionSize)); err != nil || as.Accept != wire.AcceptNotSupported {
						t.Errorf("answer %+v, %v; want Accept-Session with Accept 3 (RFC 5357 §3.5)", as, err)
					}
				}
				r.closedAtOnce(done) // a protocol violation closes the connection
			})
		})
	}
	t.Run("start-n with fewer sids than its number", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			hs := extHarness(t)
			r, done := start(t, hs)
			msg := (&wire.SessionControl{Command: wire.CommandStartNSessions, SIDs: []wire.SID{r.request(validRequest()).SID}}).Append(nil)
			msg[15] = 2
			r.send(msg)
			if !r.closed() { // once the rest of the message is overdue
				t.Error("the server answered an incomplete command")
			}
			<-done
			if at, _, _ := hs.h.session(0).state(); !at.IsZero() {
				t.Error("the session was started")
			}
		})
	})
	t.Run("unknown sid", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r, done := start(t, extHarness(t))
			r.send((&wire.SessionControl{Command: wire.CommandStartNSessions, SIDs: []wire.SID{{9}}}).Append(nil))
			var ack wire.SessionControl
			if err := ack.Decode(r.recv(wire.SessionControlSize(1))); err != nil || ack.Command != wire.CommandStartNAck || ack.Accept != wire.AcceptFailure || ack.SIDs[0] != (wire.SID{9}) {
				t.Errorf("ack %+v, %v", ack, err)
			}
			_ = r.conn.Close()
			<-done
		})
	})
	t.Run("not negotiated", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r, done := extHarness(t).rawHandshake()
			// The server stops reading after the header.
			go func() {
				_, _ = r.conn.Write((&wire.SessionControl{Command: wire.CommandStartNSessions, SIDs: []wire.SID{{9}}}).Append(nil))
			}()
			var as wire.AcceptSession
			_ = as.Decode(r.recv(wire.AcceptSessionSize))
			if as.Accept != wire.AcceptNotSupported {
				t.Errorf("answer %+v, want Accept-Session 3 (RFC 5357 §3.5)", as)
			}
			r.closedAtOnce(done)
		})
	})
}

// TestReflectOctetsAndSymmetricalSize negotiates the RFC 6038 modes: the
// server returns the octets to be reflected and hands the layout to the
// reflector; a padding too short for it is refused with Accept 3.
func TestReflectOctetsAndSymmetricalSize(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hs := extHarness(t)
		conn, done := hs.dial(clientAddr)
		c, err := client.Handshake(t.Context(), conn, client.Config{Features: wire.ModeReflectOctets | wire.ModeSymmetricalSize})
		if err != nil {
			t.Fatal(err)
		}
		s, err := c.Request(t.Context(), client.Request{SenderPort: 50000, PaddingLength: 64, OctetsToReflect: 0xbeef, PaddingToReflect: 8})
		if err != nil {
			t.Fatal(err)
		}
		want := wire.PaddingLayout{SymmetricalSize: true, ReflectLength: 8}
		if spec := hs.h.session(0).spec; spec.Layout != want || s.Layout != want || s.ServerOctets != 0 {
			t.Errorf("layout server %+v client %+v", spec.Layout, s.Layout)
		}
		// The client refuses a padding the layout cannot hold before sending.
		if _, err := c.Request(t.Context(), client.Request{SenderPort: 50001, PaddingLength: 8, PaddingToReflect: 8}); err == nil || c.State() != client.StateIdle {
			t.Errorf("padding 8 reflecting 8: %v", err)
		}
		if _, err := c.Request(t.Context(), client.Request{SenderPort: 50001}); err == nil || c.State() != client.StateIdle {
			t.Errorf("no padding: %v", err)
		}
		_ = c.Close()
		<-done
	})
	// The test packets of these modes need 64 octets besides those to be
	// reflected (RFC 6038 §4.2, EID 6409).
	for _, mode := range []wire.Modes{wire.ModeAuthenticated, wire.ModeEncrypted} {
		cfg := authConfig(mode | wire.ModeReflectOctets)
		t.Run("client, "+mode.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hs := newHarness(t, cfg)
				conn, done := hs.dial(clientAddr)
				as := aliceClient(mode)
				as.Features = wire.ModeReflectOctets
				c, err := client.Handshake(t.Context(), conn, as)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := c.Request(t.Context(), client.Request{SenderPort: 50000, PaddingLength: 64 + 7, PaddingToReflect: 8}); err == nil || c.State() != client.StateIdle {
					t.Errorf("padding 71 reflecting 8: %v", err)
				}
				if _, err := c.Request(t.Context(), client.Request{SenderPort: 50000, PaddingLength: 64 + 8, PaddingToReflect: 8}); err != nil {
					t.Errorf("padding 72 reflecting 8: %v", err)
				}
				_ = c.Close()
				<-done
			})
		})
		t.Run("server, "+mode.String(), func(t *testing.T) {
			for padding, opened := range map[uint32]int{64 + 7: 0, 64 + 8: 1} {
				synctest.Test(t, func(t *testing.T) {
					hs := newHarness(t, cfg)
					conn, done := hs.dial(clientAddr)
					go func() { _, _ = io.Copy(io.Discard, conn) }()
					req := validRequest()
					req.PaddingLength, req.PaddingToReflect = padding, 8
					if _, err := conn.Write(authExchange(mode|wire.ModeReflectOctets, req)); err != nil {
						t.Fatal(err)
					}
					synctest.Wait()
					if n := len(hs.h.tried); n != opened {
						t.Errorf("padding %d reflecting 8: %d sessions opened, want %d", padding, n, opened)
					}
					_ = conn.Close()
					<-done
				})
			}
		})
	}
	t.Run("server checks", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			hs := extHarness(t)
			conn, done := hs.dial(clientAddr)
			r := raw{t, conn}
			r.recv(wire.ServerGreetingSize)
			r.send((&wire.SetUpResponse{Mode: wire.ModeUnauthenticated | wire.ModeReflectOctets}).Append(nil))
			r.recv(wire.ServerStartSize)
			req := validRequest()
			req.PaddingLength, req.OctetsToReflect, req.PaddingToReflect = 34, 0x1234, 8 // below 27 + 8
			as := r.request(req)
			if as.Accept != wire.AcceptNotSupported || as.ReflectedOctets != 0x1234 {
				t.Errorf("accept-session %+v, want Accept 3 with the octets", as)
			}
			req.PaddingLength = 35
			if as := r.request(req); as.Accept != wire.AcceptOK || as.ReflectedOctets != 0x1234 {
				t.Errorf("accept-session %+v", as)
			}
			_ = conn.Close()
			<-done
		})
	})
	// DSCP and ECN Monitoring does not raise the RFC 6038 bound, except with
	// Symmetrical Size, where the bound is 2 octets past those to be reflected.
	for _, tt := range []struct {
		name  string
		modes wire.Modes
		l     uint16 // Length of padding to reflect
		least uint32
	}{
		{"with dscp ecn", wire.ModeReflectOctets | wire.ModeDSCPECNMonitoring, 8, 27 + 8},
		{"with dscp ecn and symmetrical size", wire.ModeReflectOctets | wire.ModeDSCPECNMonitoring | wire.ModeSymmetricalSize, 8, 2 + 8},
		// The bound holds with nothing to reflect too (RFC 6038 §4.2, §4.3).
		{"nothing to reflect", wire.ModeReflectOctets, 0, 27},
		{"nothing to reflect, symmetrical size", wire.ModeReflectOctets | wire.ModeSymmetricalSize, 0, 1},
		// Without the mode there is none.
		{"no reflect octets", wire.ModeSymmetricalSize, 0, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hs := extHarness(t)
				conn, done := hs.dial(clientAddr)
				r := raw{t, conn}
				r.recv(wire.ServerGreetingSize)
				r.send((&wire.SetUpResponse{Mode: wire.ModeUnauthenticated | tt.modes}).Append(nil))
				r.recv(wire.ServerStartSize)
				req := validRequest()
				req.PaddingToReflect = tt.l
				if tt.least > 0 {
					req.PaddingLength = tt.least - 1
					if as := r.request(req); as.Accept != wire.AcceptNotSupported {
						t.Errorf("padding %d: accept-session %+v, want Accept 3", req.PaddingLength, as)
					}
				}
				req.PaddingLength = tt.least
				if as := r.request(req); as.Accept != wire.AcceptOK {
					t.Errorf("padding %d: accept-session %+v, want Accept 0", req.PaddingLength, as)
				}
				_ = conn.Close()
				<-done
			})
		})
	}
	t.Run("not offered", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			hs := newHarness(t, server.Config{})
			conn, done := hs.dial(clientAddr)
			c, err := client.Handshake(t.Context(), conn, client.Config{Features: wire.ModeReflectOctets})
			if err != nil || c.Features() != 0 {
				t.Fatalf("features %v, %v", c.Features(), err)
			}
			if _, err := c.Request(t.Context(), client.Request{SenderPort: 50000, PaddingLength: 64, PaddingToReflect: 8}); err == nil {
				t.Error("reflect octets used without the mode")
			}
			_ = c.Close()
			<-done
		})
	})
}

// TestDSCPECNMonitoring negotiates RFC 7750 (Modes bit 8): the session is
// opened with the mode on both sides, in its layout, where the server offers
// it and the client asks for it, and only there.
func TestDSCPECNMonitoring(t *testing.T) {
	const mode = wire.ModeDSCPECNMonitoring
	for _, tt := range []struct {
		name           string
		offered, asked wire.Modes
		want           wire.Modes
	}{
		{"offered and asked for", mode, mode, mode},
		{"with symmetrical size", server.FeatureModes, mode | wire.ModeSymmetricalSize, mode | wire.ModeSymmetricalSize},
		{"asked for, not offered", wire.ModeSymmetricalSize, mode, 0},
		{"offered, not asked for", mode, 0, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hs := newHarness(t, server.Config{Modes: wire.ModeUnauthenticated | tt.offered})
				conn, done := hs.dial(clientAddr)
				c, err := client.Handshake(t.Context(), conn, client.Config{Features: tt.asked})
				if err != nil || c.Features() != tt.want {
					t.Fatalf("features %v, %v; want %v", c.Features(), err, tt.want)
				}
				s, err := c.Request(t.Context(), client.Request{SenderPort: 50000, PaddingLength: 64})
				if err != nil {
					t.Fatal(err)
				}
				want := wire.PaddingLayout{SymmetricalSize: tt.want.Has(wire.ModeSymmetricalSize), DSCPECN: tt.want.Has(mode)}
				if spec := hs.h.session(0).spec; spec.DSCPECNMonitoring != want.DSCPECN || spec.Layout != want || s.Layout != want {
					t.Errorf("server %v %+v, client %+v; want %+v", spec.DSCPECNMonitoring, spec.Layout, s.Layout, want)
				}
				_ = c.Close()
				<-done
			})
		})
	}
	t.Run("chosen without the offer", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			hs := newHarness(t, server.Config{Modes: wire.ModeUnauthenticated | wire.ModeSymmetricalSize})
			conn, done := hs.dial(clientAddr)
			r := raw{t, conn}
			r.recv(wire.ServerGreetingSize)
			r.send((&wire.SetUpResponse{Mode: wire.ModeUnauthenticated | wire.ModeSymmetricalSize | mode}).Append(nil))
			var ss wire.ServerStart
			if err := ss.Decode(r.recv(wire.ServerStartSize)); err != nil || ss.Accept != wire.AcceptOK {
				t.Errorf("server-start %+v, %v; want Accept 0", ss, err)
			}
			r.request(validRequest())
			want := wire.PaddingLayout{SymmetricalSize: true}
			if spec := hs.h.session(0).spec; spec.DSCPECNMonitoring || spec.Layout != want {
				t.Errorf("session %v %+v, want the mode ignored", spec.DSCPECNMonitoring, spec.Layout)
			}
			_ = conn.Close()
			<-done
		})
	})
}

// TestPTPv2Timestamp negotiates RFC 8186 (Modes bit 9): the greeting has the
// bit where the server offers it, the Set-Up-Response where the client asks
// for it too, and the session gets PTPv2 replies in that case only.
func TestPTPv2Timestamp(t *testing.T) {
	const mode = wire.ModePTPv2Timestamp
	for _, tt := range []struct {
		name                 string
		offered, asked, want wire.Modes
	}{
		{"offered and asked for", server.FeatureModes, mode, mode},
		{"asked for, not offered", server.FeatureModes &^ mode, mode, 0},
		{"offered, not asked for", server.FeatureModes, 0, 0}, // Erratum 8662
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hs := newHarness(t, server.Config{Modes: wire.ModeUnauthenticated | tt.offered})
				conn, done := hs.dial(clientAddr)
				c, err := client.Handshake(t.Context(), conn, client.Config{Features: tt.asked})
				if err != nil {
					t.Fatal(err)
				}
				if g := c.Greeting().Modes; g != wire.ModeUnauthenticated|tt.offered || g.Has(1<<9) != tt.offered.Has(mode) || c.Features() != tt.want {
					t.Errorf("greeting %v, features %v; want %v", g, c.Features(), tt.want)
				}
				if _, err := c.Request(t.Context(), client.Request{SenderPort: 50000, PaddingLength: 27}); err != nil {
					t.Fatal(err)
				}
				if spec := hs.h.session(0).spec; spec.PTPv2Timestamps != tt.want.Has(mode) {
					t.Errorf("session with PTPv2 replies: %v", spec.PTPv2Timestamps)
				}
				_ = c.Close()
				<-done
			})
		})
	}
	t.Run("chosen without the offer", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			hs := newHarness(t, server.Config{Modes: wire.ModeUnauthenticated})
			conn, done := hs.dial(clientAddr)
			r := raw{t, conn}
			r.recv(wire.ServerGreetingSize)
			r.send((&wire.SetUpResponse{Mode: wire.ModeUnauthenticated | mode}).Append(nil))
			r.recv(wire.ServerStartSize)
			if as := r.request(validRequest()); as.Accept != wire.AcceptOK || hs.h.session(0).spec.PTPv2Timestamps {
				t.Errorf("accept-session %+v, want a session with NTP replies", as)
			}
			_ = conn.Close()
			<-done
		})
	})
}
