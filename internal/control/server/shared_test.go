//declscope:namespace server // reuse the server's harness

package server_test

import (
	"errors"
	"fmt"
	"io"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Akkanbe/gotwamp/internal/control/client"
	"github.com/Akkanbe/gotwamp/internal/control/server"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// shared connects a client.Shared to the server.
func (hs *harness) shared(cfg client.Config) (*client.Shared, <-chan struct{}) {
	hs.t.Helper()
	conn, done := hs.dial(clientAddr)
	cfg.Features = wire.ModeIndividualSessionControl
	c, err := client.Handshake(hs.t.Context(), conn, cfg)
	if err != nil {
		hs.t.Fatal(err)
	}
	sh, err := client.NewShared(c)
	if err != nil {
		hs.t.Fatal(err)
	}
	return sh, done
}

// TestSharedConnection runs two sessions of different callers on one
// connection (RFC 5938 §3.2, §3.4, §4.1): they start and stop on their own.
func TestSharedConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hs := extHarness(t)
		sh, done := hs.shared(client.Config{})
		start := func(port uint16, dscp uint8) *client.Session {
			s, err := sh.Request(t.Context(), client.Request{SenderPort: port, DSCP: dscp})
			if err != nil {
				t.Fatal(err)
			}
			if err := sh.Start(t.Context(), s); err != nil {
				t.Fatal(err)
			}
			return s
		}
		a := start(50001, 0)
		time.Sleep(time.Minute)
		b := start(50002, 46) // while a runs
		if hs.h.session(1).spec.DSCP != 46 {
			t.Errorf("second session has DSCP %d", hs.h.session(1).spec.DSCP)
		}
		if err := sh.Stop(t.Context(), a); err != nil {
			t.Fatal(err)
		}
		if sa, sb := stateOf(t, hs, a.SID), stateOf(t, hs, b.SID); sa != server.SessionDraining || sb != server.SessionActive {
			t.Errorf("after the stop of a: a %v, b %v", sa, sb)
		}
		if _, stop, _ := hs.h.session(0).state(); !stop.Equal(time.Now().Add(a.Request.Timeout.Duration())) {
			t.Errorf("a reflects until %v, want its Timeout from %v", stop, time.Now())
		}
		time.Sleep(3 * time.Second) // a's Timeout is over
		if _, _, closed := hs.h.session(0).state(); closed != 1 {
			t.Errorf("a closed %d times", closed)
		}
		if _, stop, closed := hs.h.session(1).state(); closed != 0 || !stop.IsZero() {
			t.Errorf("b was touched: stop %v, closed %d", stop, closed)
		}
		c := start(50003, 10) // a new run joins while b runs
		if err := sh.Stop(t.Context(), b); err != nil {
			t.Error(err)
		}
		if err := sh.Stop(t.Context(), c); err != nil {
			t.Error(err)
		}
		if n := len(hs.h.sessions); n != 3 {
			t.Errorf("%d sessions opened", n)
		}
		sh.Close()
		<-done
	})
}

// TestSharedConnectionFull asks for one session more than the server allows
// on a connection: that one is refused, and the others go on.
func TestSharedConnectionFull(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hs := newHarness(t, server.Config{Modes: wire.ModeUnauthenticated | server.FeatureModes, MaxSessionsPerConnection: 2})
		sh, done := hs.shared(client.Config{})
		for i := range uint16(2) {
			s, err := sh.Request(t.Context(), client.Request{SenderPort: 50001 + i})
			if err != nil {
				t.Fatal(err)
			}
			if err := sh.Start(t.Context(), s); err != nil {
				t.Fatal(err)
			}
		}
		_, err := sh.Request(t.Context(), client.Request{SenderPort: 50003})
		var ce *client.Error
		if !errors.As(err, &ce) || ce.Accept != wire.AcceptPermanentLimit {
			t.Errorf("third session: %v", err)
		}
		if err := sh.Err(); err != nil {
			t.Errorf("connection: %v", err)
		}
		sh.Close()
		<-done
	})
}

// TestSharedConnectionServWait leaves the connection without a session: the
// server closes it after SERVWAIT, not while a session runs (RFC 5938 §3.6),
// and the client notices.
func TestSharedConnectionServWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hs := newHarness(t, server.Config{Modes: wire.ModeUnauthenticated | server.FeatureModes, ServWait: time.Minute})
		sh, done := hs.shared(client.Config{})
		s, err := sh.Request(t.Context(), client.Request{SenderPort: 50001})
		if err != nil {
			t.Fatal(err)
		}
		if err := sh.Start(t.Context(), s); err != nil {
			t.Fatal(err)
		}
		for range 5 {
			time.Sleep(30 * time.Second)
			hs.h.session(0).touch() // REFWAIT counts from the last packet
		}
		if err := sh.Stop(t.Context(), s); err != nil {
			t.Fatal(err)
		}
		begin := time.Now()
		<-sh.Lost()
		if d := time.Since(begin); d != time.Minute || !errors.Is(sh.Err(), io.EOF) {
			t.Errorf("lost after %v: %v", d, sh.Err())
		}
		<-done
	})
}

// TestSharedConnectionInterleaved runs many callers at once, in the modes
// whose messages form one encrypted stream too: no command disturbs another.
func TestSharedConnectionInterleaved(t *testing.T) {
	for _, mode := range []wire.Modes{wire.ModeUnauthenticated, wire.ModeAuthenticated, wire.ModeEncrypted} {
		t.Run(fmt.Sprint(mode), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cfg := authConfig(mode | server.FeatureModes)
				cfg.MaxSessionsPerConnection = 100
				hs := newHarness(t, cfg)
				sh, done := hs.shared(aliceClient(mode))
				var wg sync.WaitGroup
				for i := range uint16(8) {
					wg.Go(func() {
						for range 10 {
							s, err := sh.Request(t.Context(), client.Request{SenderPort: 50000 + i, Timeout: time.Millisecond})
							if err == nil {
								err = sh.Start(t.Context(), s)
							}
							if err == nil {
								time.Sleep(time.Duration(i%3) * time.Second)
								err = sh.Stop(t.Context(), s)
							}
							if err != nil {
								t.Errorf("caller %d: %v", i, err)
								return
							}
						}
					})
				}
				wg.Wait()
				time.Sleep(time.Second)
				if n := len(hs.s.Sessions()); n != 0 {
					t.Errorf("%d sessions left", n)
				}
				sh.Close()
				<-done
			})
		})
	}
}
