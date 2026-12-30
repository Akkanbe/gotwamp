//declscope:namespace server

package server_test

import (
	"bytes"
	"crypto/rand"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Akkanbe/gotwamp/internal/control/client"
	"github.com/Akkanbe/gotwamp/internal/control/keystore"
	"github.com/Akkanbe/gotwamp/internal/control/server"
	"github.com/Akkanbe/gotwamp/internal/twamp/ntptime"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

const allModes = wire.SecurityModes

var testKeys = keystore.Map{"alice": []byte("secretpass"), "bob": []byte("other")}

func authConfig(modes wire.Modes) server.Config {
	return server.Config{Modes: modes, Keys: testKeys}
}

func aliceClient(modes wire.Modes) client.Config {
	return client.Config{Modes: modes, KeyID: "alice", Passphrase: []byte("secretpass")}
}

// tapConn records what a connection writes and can corrupt one write, which is
// one message.
type tapConn struct {
	net.Conn
	mu      sync.Mutex
	written []byte
	corrupt bool // the next write has its last octet changed, in the HMAC: all that the message says stays intact
}

func (c *tapConn) Write(b []byte) (int, error) {
	c.mu.Lock()
	if c.corrupt {
		c.corrupt = false
		b = bytes.Clone(b)
		b[len(b)-1] ^= 1
	}
	c.written = append(c.written, b...)
	c.mu.Unlock()
	return c.Conn.Write(b)
}

func (c *tapConn) bytes() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return bytes.Clone(c.written)
}

// TestAuthModes runs a session in each protected mode: the control messages
// after Set-Up-Response are encrypted, and both ends derive the same keys
// for the test packets, except in mixed mode, whose test packets are
// unauthenticated (RFC 5618).
func TestAuthModes(t *testing.T) {
	for _, mode := range []wire.SecurityMode{wire.SecurityAuthenticated, wire.SecurityEncrypted, wire.SecurityMixed} {
		t.Run(mode.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hs := newHarness(t, authConfig(allModes))
				conn, done := hs.dial(clientAddr)
				tap := &tapConn{Conn: conn}
				c, err := client.Handshake(t.Context(), tap, aliceClient(mode.Mode()))
				if err != nil {
					t.Fatal(err)
				}
				if c.Security() != mode || c.ServerStartTime().IsZero() {
					t.Errorf("security %v, start time %v", c.Security(), c.ServerStartTime())
				}
				sess, err := c.Request(t.Context(), client.Request{SenderPort: 50000, PaddingLength: 64})
				if err != nil {
					t.Fatal(err)
				}
				spec := hs.h.session(0).spec
				if sess.Security != mode.TestMode() || spec.Security != mode.TestMode() || spec.PaddingLength != 64 {
					t.Errorf("test mode client %v server %v, padding %d", sess.Security, spec.Security, spec.PaddingLength)
				}
				if sess.TestKeys != spec.TestKeys || (mode == wire.SecurityMixed) != (spec.TestKeys == wire.TestKeys{}) {
					t.Errorf("test keys client %x server %x", sess.TestKeys, spec.TestKeys)
				}
				if err := c.Start(t.Context()); err != nil {
					t.Fatal(err)
				}
				if err := c.Stop(t.Context(), wire.AcceptOK); err != nil {
					t.Fatal(err)
				}
				// A second run on the same connection: the streams go on.
				if _, err := c.Request(t.Context(), client.Request{SenderPort: 50001}); err != nil {
					t.Fatal(err)
				}
				if got := hs.s.Sessions(); len(got) != 2 || got[0].Security != mode {
					t.Errorf("sessions %+v", got)
				}
				w := tap.bytes()
				var setup wire.SetUpResponse
				_ = setup.Decode(w)
				if setup.Mode != mode.Mode() || wire.KeyIDString(setup.KeyID) != "alice" || setup.Token == [64]byte{} || setup.ClientIV == [16]byte{} {
					t.Errorf("set-up-response %+v", setup)
				}
				if req := w[wire.SetUpResponseSize : wire.SetUpResponseSize+wire.RequestTWSessionSize]; bytes.Equal(req, sess.Request.Append(nil)) {
					t.Error("Request-TW-Session went in the clear")
				}
				_ = c.Close()
				<-done
			})
		})
	}
}

// TestAuthChoice checks the mode the client picks: the strongest it accepts
// among those offered, as twping does.
func TestAuthChoice(t *testing.T) {
	tests := []struct {
		name            string
		offered, wanted wire.Modes
		want            wire.SecurityMode
	}{
		{"all", allModes, allModes, wire.SecurityEncrypted},
		{"authenticated or open", wire.ModeAuthenticated | wire.ModeUnauthenticated, allModes, wire.SecurityAuthenticated},
		{"mixed over open", wire.ModeMixed | wire.ModeUnauthenticated, allModes, wire.SecurityMixed},
		{"open only client", allModes, wire.ModeUnauthenticated, wire.SecurityUnauthenticated},
		{"none in common", wire.ModeMixed | wire.ModeUnauthenticated, wire.ModeEncrypted | wire.ModeAuthenticated, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hs := newHarness(t, authConfig(tt.offered))
				conn, done := hs.dial(clientAddr)
				c, err := client.Handshake(t.Context(), conn, aliceClient(tt.wanted))
				if tt.want == 0 {
					if !errors.Is(err, client.ErrNoCommonMode) {
						t.Errorf("err = %v, want ErrNoCommonMode", err)
					}
					<-done
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				if c.Security() != tt.want {
					t.Errorf("chose %v, want %v", c.Security(), tt.want)
				}
				_ = c.Close()
				<-done
			})
		})
	}
}

// TestAuthRefusals checks that the server answers Server-Start with Accept 1
// to a client that does not know the secret, and opens nothing.
func TestAuthRefusals(t *testing.T) {
	tests := []struct {
		name string
		cfg  client.Config
	}{
		{"wrong passphrase", client.Config{Modes: wire.ModeEncrypted, KeyID: "alice", Passphrase: []byte("guess")}},
		{"other identity's passphrase", client.Config{Modes: wire.ModeAuthenticated, KeyID: "bob", Passphrase: []byte("secretpass")}},
		{"unknown identity", client.Config{Modes: wire.ModeMixed, KeyID: "mallory", Passphrase: []byte("secretpass")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hs := newHarness(t, authConfig(allModes))
				conn, done := hs.dial(clientAddr)
				_, err := client.Handshake(t.Context(), conn, tt.cfg)
				var ce *client.Error
				if !errors.As(err, &ce) || ce.Stage != client.StageSetup || ce.Accept != wire.AcceptFailure {
					t.Errorf("err = %v, want Accept 1 at setup", err)
				}
				<-done
				if st := hs.s.Status(); st.SessionsActive != 0 || st.ConnectionsActive != 0 {
					t.Errorf("status %+v", st)
				}
			})
		})
	}
	t.Run("mode not offered", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			hs := newHarness(t, server.Config{}) // unauthenticated only
			r := raw{t, nil}
			conn, done := hs.dial(clientAddr)
			r.conn = conn
			var g wire.ServerGreeting
			_ = g.Decode(r.recv(wire.ServerGreetingSize))
			if g.Modes != wire.ModeUnauthenticated {
				t.Errorf("offered %v", g.Modes)
			}
			r.send((&wire.SetUpResponse{Mode: wire.ModeEncrypted}).Append(nil))
			var ss wire.ServerStart
			_ = ss.Decode(r.recv(wire.ServerStartSize))
			if ss.Accept != wire.AcceptFailure || ss.StartTime != 0 {
				t.Errorf("server-start %+v", ss)
			}
			r.closedAtOnce(done)
		})
	})
}

// TestAuthClientIVReuse checks that a Client-IV is accepted once: a client
// whose random source repeats gets Accept 1 on its second connection.
func TestAuthClientIVReuse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hs := newHarness(t, authConfig(allModes))
		cfg := aliceClient(wire.ModeEncrypted)
		cfg.Rand = constRand{}
		conn, done := hs.dial(clientAddr)
		c, err := client.Handshake(t.Context(), conn, cfg)
		if err != nil {
			t.Fatal(err)
		}
		conn2, done2 := hs.dial(clientAddr)
		_, err = client.Handshake(t.Context(), conn2, cfg)
		var ce *client.Error
		if !errors.As(err, &ce) || ce.Accept != wire.AcceptFailure {
			t.Errorf("second connection with the same Client-IV: err = %v", err)
		}
		<-done2
		_ = c.Close()
		<-done
	})
}

// TestAuthReplay checks that a recorded Set-Up-Response does not open a new
// connection: the Token holds the Challenge of the recorded one.
func TestAuthReplay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hs := newHarness(t, authConfig(allModes))
		conn, done := hs.dial(clientAddr)
		tap := &tapConn{Conn: conn}
		c, err := client.Handshake(t.Context(), tap, aliceClient(wire.ModeAuthenticated))
		if err != nil {
			t.Fatal(err)
		}
		recorded := tap.bytes()[:wire.SetUpResponseSize]
		_ = c.Close()
		<-done

		conn, done = hs.dial(clientAddr)
		r := raw{t, conn}
		r.recv(wire.ServerGreetingSize)
		r.send(recorded)
		var ss wire.ServerStart
		_ = ss.Decode(r.recv(wire.ServerStartSize))
		if ss.Accept != wire.AcceptFailure {
			t.Errorf("replayed set-up-response: accept %v", ss.Accept)
		}
		r.closedAtOnce(done)
	})
}

// TestAuthIntegrity corrupts the HMAC of each command on the wire: the server
// must drop the connection without acting on the command (RFC 4656 §6.10).
func TestAuthIntegrity(t *testing.T) {
	const isc = wire.ModeIndividualSessionControl
	request := func(t *testing.T, c *client.Client) (*client.Session, error) {
		return c.Request(t.Context(), client.Request{SenderPort: 50000})
	}
	for _, cmd := range []struct {
		name     string
		features wire.Modes
		started  bool // the command goes to a started session, not to an accepted one
		send     func(*testing.T, *client.Client, *client.Session) error
	}{
		{"request", 0, false, func(t *testing.T, c *client.Client, _ *client.Session) error {
			_, err := request(t, c)
			return err
		}},
		{"start", 0, false, func(t *testing.T, c *client.Client, _ *client.Session) error { return c.Start(t.Context()) }},
		{"stop", 0, true, func(t *testing.T, c *client.Client, _ *client.Session) error {
			return c.Stop(t.Context(), wire.AcceptOK)
		}},
		{"start n", isc, false, func(t *testing.T, c *client.Client, s *client.Session) error {
			_, err := c.StartN(t.Context(), []*client.Session{s})
			return err
		}},
		{"stop n", isc, true, func(t *testing.T, c *client.Client, s *client.Session) error {
			_, err := c.StopN(t.Context(), []*client.Session{s})
			return err
		}},
	} {
		for _, mode := range []wire.SecurityMode{wire.SecurityAuthenticated, wire.SecurityEncrypted, wire.SecurityMixed} {
			t.Run(cmd.name+"/"+mode.String(), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					hs := newHarness(t, authConfig(allModes|isc))
					conn, done := hs.dial(clientAddr)
					tap := &tapConn{Conn: conn}
					cfg := aliceClient(mode.Mode())
					cfg.Features = cmd.features
					c, err := client.Handshake(t.Context(), tap, cfg)
					if err != nil {
						t.Fatal(err)
					}
					s, err := request(t, c)
					if err != nil {
						t.Fatal(err)
					}
					switch {
					case cmd.started && cmd.features == isc:
						_, err = c.StartN(t.Context(), []*client.Session{s})
					case cmd.started:
						err = c.Start(t.Context())
					}
					if err != nil {
						t.Fatal(err)
					}
					start := time.Now()
					tap.corrupt = true
					if err := cmd.send(t, c, s); err == nil && cmd.name != "stop" { // which has no answer
						t.Error("command answered despite a corrupted HMAC")
					}
					<-done
					// Not when the client gives up, or SERVWAIT ends.
					if d := time.Since(start); d != 0 {
						t.Errorf("connection dropped after %v, want at once", d)
					}
					if n := len(hs.h.tried); n != 1 {
						t.Errorf("%d sessions opened, want only the first", n)
					}
					if at, _, _ := hs.h.session(0).state(); at.IsZero() == cmd.started {
						t.Errorf("session started at %v, want started %v", at, cmd.started)
					}
				})
			})
		}
	}
}

func TestAuthConfig(t *testing.T) {
	for _, tt := range []struct {
		name string
		cfg  server.Config
		want string
	}{
		{"auth without keys", server.Config{Modes: wire.ModeEncrypted | wire.ModeUnauthenticated}, "need a key store"},
		{"unsupported feature bit", server.Config{Modes: wire.ModeUnauthenticated | wire.ModeIKEv2Derived}, "only the security modes"},
		{"no security mode", server.Config{Modes: wire.ModeReflectOctets}, "no security mode"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := server.New(tt.cfg, &fakeHandler{}, nil)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want %q", err, tt.want)
			}
		})
	}
	if c := (server.Config{}).WithDefaults(); c.Modes != wire.ModeUnauthenticated {
		t.Errorf("default modes %v", c.Modes)
	}
}

// TestAuthNoncesDiffer: with its own random source the server never sends the
// same Challenge, Salt or Server-IV twice, and always the same Start-Time
// (RFC 4656 §3.1, §6.10).
func TestAuthNoncesDiffer(t *testing.T) {
	s, err := server.New(authConfig(allModes), &fakeHandler{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	const connections = 20
	seen, starts := map[[16]byte]bool{}, map[ntptime.Timestamp]bool{}
	for range connections {
		c, sc := net.Pipe()
		done := make(chan struct{})
		go func() {
			defer close(done)
			s.ServeConn(t.Context(), addrConn{sc, net.TCPAddrFromAddrPort(serverAddr), net.TCPAddrFromAddrPort(clientAddr)})
		}()
		r := raw{t, c}
		var g wire.ServerGreeting
		_ = g.Decode(r.recv(wire.ServerGreetingSize))
		r.send((&wire.SetUpResponse{Mode: wire.ModeUnauthenticated}).Append(nil))
		var ss wire.ServerStart
		_ = ss.Decode(r.recv(wire.ServerStartSize))
		seen[g.Challenge], seen[g.Salt], seen[ss.ServerIV] = true, true, true
		starts[ss.StartTime] = true
		_ = c.Close()
		<-done
	}
	if len(seen) != 3*connections || seen[[16]byte{}] {
		t.Errorf("%d different Challenges, Salts and Server-IVs in %d connections", len(seen), connections)
	}
	if len(starts) != 1 {
		t.Errorf("%d different Start-Times", len(starts))
	}
}

// TestAuthChallenge: a Token is accepted only when it decrypts to the whole
// Challenge of the greeting; one octet off at either end is refused.
func TestAuthChallenge(t *testing.T) {
	for name, edit := range map[string]func(*[16]byte){
		"exact":       func(*[16]byte) {},
		"first octet": func(c *[16]byte) { c[0] ^= 1 },
		"last octet":  func(c *[16]byte) { c[15] ^= 0x80 },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hs := newHarness(t, authConfig(allModes))
				conn, done := hs.dial(clientAddr)
				r := raw{t, conn}
				var g wire.ServerGreeting
				_ = g.Decode(r.recv(wire.ServerGreetingSize))
				key, err := wire.DeriveKey([]byte("secretpass"), g.Salt, g.Count)
				if err != nil {
					t.Fatal(err)
				}
				keys, err := wire.NewSessionKeys(rand.Reader)
				if err != nil {
					t.Fatal(err)
				}
				challenge := g.Challenge
				edit(&challenge)
				setup := wire.SetUpResponse{Mode: wire.ModeAuthenticated, Token: wire.EncryptToken(key, challenge, keys)}
				setup.KeyID, _ = wire.KeyID("alice")
				setup.ClientIV[0] = 1
				r.send(setup.Append(nil))
				var ss wire.ServerStart
				_ = ss.Decode(r.recv(wire.ServerStartSize))
				want := wire.AcceptFailure
				if name == "exact" {
					want = wire.AcceptOK
				}
				if ss.Accept != want {
					t.Errorf("accept %v, want %v", ss.Accept, want)
				}
				_ = conn.Close()
				<-done
			})
		})
	}
}
