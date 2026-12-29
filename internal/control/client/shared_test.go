//declscope:namespace client // reuse the scripted control peer

package client_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Akkanbe/gotwamp/internal/control/client"
	"github.com/Akkanbe/gotwamp/internal/twamp/ntptime"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// sharedWith returns a Shared whose server plays server after the handshake.
func sharedWith(t *testing.T, server func(s script)) *client.Shared {
	t.Helper()
	cc, sc := pipe(clientAddr, serverAddr)
	wait := serve(t, sc, func(s script) {
		s.send(&wire.ServerGreeting{Modes: wire.ModeUnauthenticated | wire.ModeIndividualSessionControl, Count: 2048})
		s.recv(wire.SetUpResponseSize)
		s.send(&wire.ServerStart{StartTime: ntptime.New(100, 0)})
		server(s)
	})
	c, err := client.Handshake(t.Context(), cc, client.Config{Features: wire.ModeIndividualSessionControl})
	if err != nil {
		t.Fatal(err)
	}
	sh, err := client.NewShared(c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sh.Close(); _ = sc.Close(); wait() })
	return sh
}

// acceptN answers n requests with the SIDs from 1 on.
func acceptN(s script, n byte) {
	for i := byte(1); i <= n; i++ {
		s.recv(wire.RequestTWSessionSize)
		s.send(&wire.AcceptSession{Port: 1, SID: wire.SID{i}})
	}
}

// requestN requests n sessions, all of port 1.
func requestN(t *testing.T, sh *client.Shared, n int) []*client.Session {
	t.Helper()
	var out []*client.Session
	for range n {
		s, err := sh.Request(t.Context(), client.Request{SenderPort: 1})
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func TestSharedNeedsIndividualSessionControl(t *testing.T) {
	cc, sc := pipe(clientAddr, serverAddr)
	wait := serve(t, sc, func(s script) { s.handshake() })
	c, err := client.Handshake(t.Context(), cc, client.Config{Features: wire.ModeIndividualSessionControl})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.NewShared(c); !errors.Is(err, client.ErrState) {
		t.Errorf("NewShared = %v, want ErrState", err)
	}
	_ = c.Close()
	wait()
}

// TestSharedBatches holds the server's answer to one start while two more
// sessions ask to start and one to stop: the stop goes first, and the starts
// go together. A refusal reaches its own session only.
func TestSharedBatches(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		goOn := make(chan struct{})
		sh := sharedWith(t, func(s script) {
			acceptN(s, 4)
			if m := recvN(s, 1); m.Command != wire.CommandStartNSessions || m.SIDs[0] != (wire.SID{1}) {
				t.Errorf("first command %+v", m)
			}
			<-goOn
			s.send(&wire.SessionControl{Command: wire.CommandStartNAck, SIDs: []wire.SID{{1}}})
			if m := recvN(s, 1); m.Command != wire.CommandStopNSessions || m.SIDs[0] != (wire.SID{4}) {
				t.Errorf("second command %+v", m)
			}
			s.send(&wire.SessionControl{Command: wire.CommandStopNAck, SIDs: []wire.SID{{4}}})
			if m := recvN(s, 2); m.Command != wire.CommandStartNSessions || !slices.Contains(m.SIDs, wire.SID{2}) || !slices.Contains(m.SIDs, wire.SID{3}) {
				t.Errorf("third command %+v", m)
			}
			s.send(&wire.SessionControl{Command: wire.CommandStartNAck, SIDs: []wire.SID{{3}}})
			s.send(&wire.SessionControl{Command: wire.CommandStartNAck, Accept: wire.AcceptTemporaryLimit, SIDs: []wire.SID{{2}}})
		})
		sess := requestN(t, sh, 4)
		errs := make([]chan error, 4)
		call := func(i int, f func(context.Context, *client.Session) error) {
			errs[i] = make(chan error, 1)
			go func() { errs[i] <- f(t.Context(), sess[i]) }()
			synctest.Wait()
		}
		call(0, sh.Start)
		call(1, sh.Start)
		call(2, sh.Start)
		call(3, sh.Stop)
		close(goOn)
		for i, want := range []error{nil, client.ErrRejected, nil, nil} {
			if err := <-errs[i]; !errors.Is(err, want) {
				t.Errorf("session %d: %v, want %v", i+1, err, want)
			}
		}
		if err := sh.Err(); err != nil {
			t.Errorf("Err = %v", err)
		}
		// Session 4 is gone; asking again fails without a message.
		if err := sh.Stop(t.Context(), sess[3]); !errors.Is(err, client.ErrState) {
			t.Errorf("second stop: %v", err)
		}
	})
}

// TestSharedCanceledCaller cancels a caller while the server has its command:
// the exchange goes on, the session that nobody wants is stopped, and the
// connection stays.
func TestSharedCanceledCaller(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		goOn := make(chan struct{})
		stopped := make(chan wire.SessionControl, 1)
		sh := sharedWith(t, func(s script) {
			s.recv(wire.RequestTWSessionSize)
			<-goOn
			s.send(&wire.AcceptSession{Port: 1, SID: wire.SID{9}})
			stopped <- recvN(s, 1)
			s.send(&wire.SessionControl{Command: wire.CommandStopNAck, SIDs: []wire.SID{{9}}})
			acceptN(s, 1)
		})
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if _, err := sh.Request(ctx, client.Request{SenderPort: 1}); !errors.Is(err, client.ErrTimeout) || stageOf(err) != client.StageRequest {
			t.Errorf("request: %v", err)
		}
		// A request that is still queued is taken back.
		ctx2, cancel2 := context.WithCancel(t.Context())
		go func() { synctest.Wait(); cancel2() }()
		if _, err := sh.Request(ctx2, client.Request{SenderPort: 2}); !errors.Is(err, context.Canceled) {
			t.Errorf("queued request: %v", err)
		}
		close(goOn)
		if m := <-stopped; m.Command != wire.CommandStopNSessions || m.SIDs[0] != (wire.SID{9}) {
			t.Errorf("after the request %+v", m)
		}
		requestN(t, sh, 1)
	})
}

// TestSharedTurn has a server that takes 10 s over each answer: a request or a
// start that does not come to its turn within the control timeout of 15 s
// fails (ADR 0027). A stop waits on, and the connection stays for the others.
func TestSharedTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sh := sharedWith(t, func(s script) {
			for i := byte(1); i <= 2; i++ {
				s.recv(wire.RequestTWSessionSize)
				time.Sleep(10 * time.Second)
				s.send(&wire.AcceptSession{Port: 1, SID: wire.SID{i}})
			}
			acceptN(s, 1)
			for _, sid := range []wire.SID{{1}, {2}} { // no start
				if m := recvN(s, 1); m.Command != wire.CommandStopNSessions || m.SIDs[0] != sid {
					t.Errorf("%+v, want the stop of %v", m, sid)
				}
				time.Sleep(10 * time.Second)
				s.send(&wire.SessionControl{Command: wire.CommandStopNAck, SIDs: []wire.SID{sid}})
			}
		})
		request := func(wait time.Duration, want error) (sess *client.Session) {
			began := time.Now()
			sess, err := sh.Request(t.Context(), client.Request{SenderPort: 1})
			if !errors.Is(err, want) || (err != nil && stageOf(err) != client.StageRequest) || time.Since(began) != wait {
				t.Errorf("request after %v: %v, want %v after %v", time.Since(began), err, want, wait)
			}
			return sess
		}
		var first, second *client.Session
		a := later(func() error { first = request(10*time.Second, nil); return nil })
		b := later(func() error { second = request(20*time.Second, nil); return nil })
		c := later(func() error { request(15*time.Second, client.ErrTimeout); return nil })
		<-a
		<-c
		<-b
		third := request(0, nil)

		a = later(func() error { return sh.Stop(t.Context(), first) })
		b = later(func() error { return sh.Stop(t.Context(), second) })
		c = later(func() error { return sh.Start(t.Context(), third) })
		if err := <-c; !errors.Is(err, client.ErrTimeout) || stageOf(err) != client.StageStart {
			t.Errorf("start behind two stops: %v", err)
		}
		if err := errors.Join(<-a, <-b); err != nil {
			t.Errorf("stops: %v", err)
		}
		if err := sh.Err(); err != nil {
			t.Errorf("Err = %v", err)
		}
	})
}

// TestSharedLost ends the connection in every way: each session learns it,
// with the cause, and so does every later call.
func TestSharedLost(t *testing.T) {
	for _, tt := range []struct {
		name  string
		after func(s script)
		do    func(ctx context.Context, sh *client.Shared, sess *client.Session) error
		cause error
	}{
		{"server closes", func(s script) { _ = s.conn.Close() }, nil, client.ErrControlLost},
		{"server writes", func(s script) { _, _ = s.conn.Write([]byte{1}) }, nil, client.ErrControlLost},
		{"no acknowledgement", func(s script) { recvN(s, 1) }, func(ctx context.Context, sh *client.Shared, sess *client.Session) error {
			return sh.Stop(ctx, sess)
		}, client.ErrTimeout},
		{"wrong acknowledgement", func(s script) {
			recvN(s, 1)
			s.send(&wire.SessionControl{Command: wire.CommandStopNAck, SIDs: []wire.SID{{7}}})
		}, func(ctx context.Context, sh *client.Shared, sess *client.Session) error {
			return sh.Stop(ctx, sess)
		}, client.ErrUnexpectedMessage},
		{"closed here", func(script) {}, func(_ context.Context, sh *client.Shared, _ *client.Session) error {
			sh.Close()
			return client.ErrControlLost
		}, client.ErrControlLost},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				goOn := make(chan struct{})
				sh := sharedWith(t, func(s script) {
					acceptN(s, 2)
					recvN(s, 1)
					s.send(&wire.SessionControl{Command: wire.CommandStartNAck, SIDs: []wire.SID{{1}}})
					<-goOn
					tt.after(s)
				})
				sess := requestN(t, sh, 2)
				if err := sh.Start(t.Context(), sess[0]); err != nil {
					t.Fatal(err)
				}
				synctest.Wait()
				if sh.Err() != nil {
					t.Fatalf("lost early: %v", sh.Err())
				}
				close(goOn)
				if tt.do != nil {
					if err := tt.do(t.Context(), sh, sess[1]); !errors.Is(err, tt.cause) {
						t.Errorf("call: %v, want %v", err, tt.cause)
					}
					// The caller that met the loss must not find the
					// connection open afterwards.
					if sh.Err() == nil {
						t.Error("the call failed on a connection that Err still takes for open")
					}
				}
				<-sh.Lost()
				if err := sh.Err(); !errors.Is(err, client.ErrControlLost) || !errors.Is(err, tt.cause) || stageOf(err) != client.StageTest {
					t.Errorf("Err = %v", err)
				}
				if err := sh.Stop(t.Context(), sess[0]); !errors.Is(err, client.ErrControlLost) {
					t.Errorf("stop afterwards: %v", err)
				}
				if _, err := sh.Request(t.Context(), client.Request{SenderPort: 3}); !errors.Is(err, client.ErrControlLost) {
					t.Errorf("request afterwards: %v", err)
				}
			})
		})
	}
}

// TestSharedDeclinedSession refuses what the server offers: the session is
// stopped by its SID, and the connection stays for the others.
func TestSharedDeclinedSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sh := sharedWith(t, func(s script) {
			s.recv(wire.RequestTWSessionSize)
			s.send(&wire.AcceptSession{Port: 777, SID: wire.SID{5}})
			if m := recvN(s, 1); m.Command != wire.CommandStopNSessions || m.SIDs[0] != (wire.SID{5}) {
				t.Errorf("after the alternate port %+v", m)
			}
			s.send(&wire.SessionControl{Command: wire.CommandStopNAck, SIDs: []wire.SID{{5}}})
			acceptN(s, 1)
			// The server knows nothing of the session to stop: it is
			// forgotten all the same.
			recvN(s, 1)
			s.send(&wire.SessionControl{Command: wire.CommandStopNAck, Accept: wire.AcceptFailure, SIDs: []wire.SID{{1}}})
		})
		if _, err := sh.Request(t.Context(), client.Request{SenderPort: 1, RejectAlternatePort: true}); !errors.Is(err, client.ErrAlternatePort) {
			t.Errorf("request: %v", err)
		}
		sess := requestN(t, sh, 1)[0]
		sh.Release(sess)
		synctest.Wait()
		if err := sh.Stop(t.Context(), sess); !errors.Is(err, client.ErrState) {
			t.Errorf("stop after a refused release: %v", err)
		}
		if err := sh.Err(); err != nil {
			t.Errorf("Err = %v", err)
		}
	})
}
