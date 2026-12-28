//declscope:namespace client // reuse the scripted control peer

package client_test

import (
	"context"
	"errors"
	"io"
	"net"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Akkanbe/gotwamp/internal/control/client"
	"github.com/Akkanbe/gotwamp/internal/twamp/ntptime"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// jointWith returns a Joint of n callers whose server offers features, which
// the client asks for, and plays server after the handshake.
func jointWith(t *testing.T, n int, features wire.Modes, server func(s script)) *client.Joint {
	t.Helper()
	cc, sc := pipe(clientAddr, serverAddr)
	wait := serve(t, sc, func(s script) {
		s.send(&wire.ServerGreeting{Modes: wire.ModeUnauthenticated | features, Count: 2048})
		s.recv(wire.SetUpResponseSize)
		s.send(&wire.ServerStart{StartTime: ntptime.New(100, 0)})
		server(s)
	})
	c, err := client.Handshake(t.Context(), cc, client.Config{Features: features})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close(); _ = sc.Close(); wait() })
	return client.NewJoint(c, n)
}

// jointRequests requests n sessions at the same time.
func jointRequests(t *testing.T, j *client.Joint, n int) []*client.Session {
	t.Helper()
	out := make([]*client.Session, n)
	var wg sync.WaitGroup
	for i := range out {
		wg.Go(func() {
			var err error
			if out[i], err = j.Request(t.Context(), client.Request{SenderPort: 1}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	return out
}

// later runs f in the background, until it waits for something.
func later(f func() error) <-chan error {
	done := make(chan error, 1)
	go func() { done <- f() }()
	synctest.Wait()
	return done
}

// pending fails the test when a call has returned.
func pending(t *testing.T, calls ...<-chan error) {
	t.Helper()
	for i, c := range calls {
		select {
		case err := <-c:
			t.Fatalf("call %d did not wait: %v", i, err)
		default:
		}
	}
}

// TestJoint runs 2 and 8 sessions, with and without Individual Session
// Control: a request for each, one start once all have come, and one stop for
// all once the last has ended.
func TestJoint(t *testing.T) {
	for _, n := range []int{2, 8} {
		for name, features := range map[string]wire.Modes{"rfc 5357": 0, "individual session control": wire.ModeIndividualSessionControl} {
			t.Run(name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					began := time.Now()
					var startedAt, stoppedAt time.Duration
					j := jointWith(t, n, features, func(s script) {
						acceptN(s, byte(n))
						if features == 0 {
							if b := s.recv(wire.StartSessionsSize); wire.Command(b[0]) != wire.CommandStartSessions {
								t.Errorf("after the requests % x", b)
							}
							startedAt = time.Since(began)
							s.send(&wire.StartAck{})
							var stop wire.StopSessions
							if err := stop.Decode(s.recv(wire.StopSessionsSize)); err != nil || stop.Sessions != uint32(n) || stop.Accept != wire.AcceptOK {
								t.Errorf("stop %+v, %v", stop, err)
							}
							stoppedAt = time.Since(began)
						} else {
							for _, cmd := range []wire.Command{wire.CommandStartNSessions, wire.CommandStopNSessions} {
								m := recvN(s, n)
								if m.Command != cmd || len(m.SIDs) != n {
									t.Errorf("%+v, want %v", m, cmd)
								}
								startedAt, stoppedAt = stoppedAt, time.Since(began)
								s.send(&wire.SessionControl{Command: cmd + 1, SIDs: m.SIDs})
							}
						}
						if _, err := s.conn.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
							t.Errorf("after the stop: %v, want the end of the connection", err)
						}
					})
					sess := jointRequests(t, j, n)
					var starts, stops []<-chan error
					for i, s := range sess {
						pending(t, starts...)
						if i > 0 {
							time.Sleep(time.Second)
						}
						starts = append(starts, later(func() error { return j.Start(t.Context(), s) }))
					}
					for _, c := range starts {
						if err := <-c; err != nil {
							t.Fatal(err)
						}
					}
					if j.Err() != nil || j.Features() != features || j.Security() != wire.SecurityUnauthenticated || j.Greeting().Count != 2048 {
						t.Errorf("running: %v, %v, %v", j.Err(), j.Features(), j.Security())
					}
					for i, s := range sess {
						pending(t, stops...)
						if i > 0 {
							time.Sleep(time.Second)
						}
						stops = append(stops, later(func() error {
							// Its end does not cut the wait for the others short.
							ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
							defer cancel()
							// One that failed does not declare the results of
							// the others invalid.
							accept := wire.AcceptOK
							if i == 1 {
								accept = wire.AcceptFailure
							}
							return j.Stop(ctx, s, accept)
						}))
					}
					for _, c := range stops {
						if err := <-c; err != nil {
							t.Error(err)
						}
					}
					if want := time.Duration(n-1) * time.Second; startedAt != want || stoppedAt != 2*want {
						t.Errorf("started after %v and stopped after %v, want %v and %v", startedAt, stoppedAt, want, 2*want)
					}
					j.Release(sess[0]) // as a run does at its end
					if err := j.Stop(t.Context(), sess[0], wire.AcceptOK); !errors.Is(err, client.ErrState) {
						t.Errorf("second stop: %v", err)
					}
				})
			})
		}
	}
}

// TestJointStopAccept: the server is told of a failure only when every session
// failed. A session that is released, as after a panic, counts as one.
func TestJointStopAccept(t *testing.T) {
	for name, tt := range map[string]struct {
		accepts []wire.Accept // 255: released
		want    wire.Accept
	}{
		"all failed":              {[]wire.Accept{1, 1}, wire.AcceptFailure},
		"the first one passed":    {[]wire.Accept{0, 1}, wire.AcceptOK},
		"the last one passed":     {[]wire.Accept{1, 0}, wire.AcceptOK},
		"the last one released":   {[]wire.Accept{0, 255}, wire.AcceptOK},
		"the first one released":  {[]wire.Accept{255, 1}, wire.AcceptFailure},
		"every one just released": {[]wire.Accept{255, 255}, wire.AcceptFailure},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				got := make(chan wire.StopSessions, 1)
				j := jointWith(t, 2, 0, func(s script) {
					acceptN(s, 2)
					s.recv(wire.StartSessionsSize)
					s.send(&wire.StartAck{})
					var stop wire.StopSessions
					_ = stop.Decode(s.recv(wire.StopSessionsSize))
					got <- stop
				})
				sess := jointRequests(t, j, 2)
				for _, c := range []<-chan error{
					later(func() error { return j.Start(t.Context(), sess[0]) }), later(func() error { return j.Start(t.Context(), sess[1]) }),
				} {
					if err := <-c; err != nil {
						t.Fatal(err)
					}
				}
				var ends []<-chan error
				for i, accept := range tt.accepts {
					ends = append(ends, later(func() error {
						if accept == 255 {
							j.Release(sess[i])
							return nil
						}
						return j.Stop(t.Context(), sess[i], accept)
					}))
				}
				for _, c := range ends {
					if err := <-c; err != nil {
						t.Error(err)
					}
				}
				if stop := <-got; stop.Accept != tt.want || stop.Sessions != 2 {
					t.Errorf("stop %+v, want accept %d for 2 sessions", stop, tt.want)
				}
			})
		})
	}
}

// TestJointNotSetUp: when one session cannot be set up, nothing is started,
// and only its caller has the cause.
func TestJointNotSetUp(t *testing.T) {
	refuse := func(s script) {
		acceptN(s, 1)
		s.recv(wire.RequestTWSessionSize)
		s.send(&wire.AcceptSession{Accept: wire.AcceptPermanentLimit})
	}
	for name, tt := range map[string]struct {
		features wire.Modes
		server   func(s script)
		// second is what the second caller does while the first one waits for
		// the start.
		second func(ctx context.Context, cancel func(), j *client.Joint) error
		cause  error
		first  error
	}{
		"refused": {0, refuse, func(ctx context.Context, _ func(), j *client.Joint) error {
			_, err := j.Request(ctx, client.Request{SenderPort: 2})
			return err
		}, client.ErrRejected, client.ErrAbandoned},
		"refused with individual session control": {wire.ModeIndividualSessionControl, refuse, func(ctx context.Context, _ func(), j *client.Joint) error {
			_, err := j.Request(ctx, client.Request{SenderPort: 2})
			return err
		}, client.ErrRejected, client.ErrAbandoned},
		"closed": {0, func(s script) {
			acceptN(s, 1)
			s.recv(wire.RequestTWSessionSize)
			_ = s.conn.Close()
		}, func(ctx context.Context, _ func(), j *client.Joint) error {
			_, err := j.Request(ctx, client.Request{SenderPort: 2})
			return err
		}, io.EOF, client.ErrAbandoned},
		"released": {0, func(s script) { acceptN(s, 2) }, func(ctx context.Context, _ func(), j *client.Joint) error {
			sess, err := j.Request(ctx, client.Request{SenderPort: 2})
			j.Release(sess)
			return err
		}, nil, client.ErrAbandoned},
		"canceled": {0, func(s script) { acceptN(s, 1) }, func(_ context.Context, cancel func(), j *client.Joint) error {
			cancel()
			synctest.Wait()
			_, err := j.Request(context.Background(), client.Request{SenderPort: 2})
			return err
		}, client.ErrAbandoned, context.Canceled},
		"canceled while it asks": {0, func(s script) {
			acceptN(s, 1)
			s.recv(wire.RequestTWSessionSize)
		}, func(ctx context.Context, cancel func(), j *client.Joint) error {
			err := later(func() error {
				_, err := j.Request(ctx, client.Request{SenderPort: 2})
				return err
			})
			// A third one waits for its turn.
			if _, err := j.Request(canceledSoon(ctx), client.Request{SenderPort: 3}); stageOf(err) != client.StageRequest || !errors.Is(err, context.DeadlineExceeded) {
				return err
			}
			cancel()
			return <-err
		}, context.Canceled, client.ErrAbandoned},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				j := jointWith(t, 3, tt.features, func(s script) {
					tt.server(s)
					if n, _ := s.conn.Read(make([]byte, 1)); n > 0 {
						t.Error("the client sent another command")
					}
				})
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				sess := jointRequests(t, j, 1)[0]
				first := later(func() error { return j.Start(ctx, sess) })
				pending(t, first)
				if err := tt.second(ctx, cancel, j); !errors.Is(err, tt.cause) {
					t.Errorf("second caller: %v, want %v", err, tt.cause)
				}
				if err := <-first; !errors.Is(err, tt.first) || stageOf(err) != client.StageStart {
					t.Errorf("first caller: %v, want %v", err, tt.first)
				}
				j.Release(sess)
				if err := j.Stop(t.Context(), sess, wire.AcceptOK); !errors.Is(err, client.ErrState) {
					t.Errorf("stop: %v", err)
				}
				if _, err := j.Request(t.Context(), client.Request{SenderPort: 4}); !errors.Is(err, client.ErrAbandoned) {
					t.Errorf("request afterwards: %v", err)
				}
			})
		})
	}
}

// halfConn is a pipe that can close one direction, as a TCP connection.
type halfConn struct {
	net.Conn
	half func()
}

func (c halfConn) CloseWrite() error { c.half(); return nil }

// TestJointHangUp: after a refusal HangUp waits until the server has closed its
// end too, but no longer than a second, and not after a cancellation.
func TestJointHangUp(t *testing.T) {
	for _, tt := range []struct {
		server, cancel, hangUp time.Duration // when the server closes, the context ends and HangUp returns
	}{
		{300 * time.Millisecond, time.Hour, 300 * time.Millisecond},
		{time.Minute, time.Hour, time.Second},
		{time.Minute, 200 * time.Millisecond, 200 * time.Millisecond},
	} {
		synctest.Test(t, func(t *testing.T) {
			cc, sc := pipe(clientAddr, serverAddr)
			ended := make(chan struct{})
			wait := serve(t, sc, func(s script) {
				s.handshake()
				s.recv(wire.RequestTWSessionSize)
				s.send(&wire.AcceptSession{Accept: wire.AcceptPermanentLimit})
				<-ended
				time.Sleep(tt.server)
				_ = s.conn.Close()
			})
			c, err := client.Handshake(t.Context(), halfConn{cc, func() { close(ended) }}, client.Config{})
			if err != nil {
				t.Fatal(err)
			}
			j := client.NewJoint(c, 2)
			if _, err := j.Request(t.Context(), client.Request{SenderPort: 1}); !errors.Is(err, client.ErrRejected) {
				t.Errorf("request: %v", err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), tt.cancel)
			defer cancel()
			began := time.Now()
			_ = j.HangUp(ctx)
			if d := time.Since(began); d != tt.hangUp {
				t.Errorf("server closes after %v, context ends after %v: HangUp took %v, want %v", tt.server, tt.cancel, d, tt.hangUp)
			}
			wait()
		})
	}
}

// canceledSoon returns a context that ends in a millisecond.
func canceledSoon(ctx context.Context) context.Context {
	ctx, cancel := context.WithTimeout(ctx, time.Millisecond)
	context.AfterFunc(ctx, cancel)
	return ctx
}

// TestJointStartRefused: every caller has the refusal of the common start, and
// none has to stop anything.
func TestJointStartRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		j := jointWith(t, 2, 0, func(s script) {
			acceptN(s, 2)
			s.recv(wire.StartSessionsSize)
			s.send(&wire.StartAck{Accept: wire.AcceptTemporaryLimit})
		})
		sess := jointRequests(t, j, 2)
		first := later(func() error { return j.Start(t.Context(), sess[0]) })
		for i, err := range []error{j.Start(t.Context(), sess[1]), <-first} {
			var ce *client.Error
			if !errors.As(err, &ce) || ce.Stage != client.StageStart || ce.Accept != wire.AcceptTemporaryLimit {
				t.Errorf("start %d: %v", i, err)
			}
		}
		for _, s := range sess {
			if err := j.Stop(t.Context(), s, wire.AcceptOK); !errors.Is(err, client.ErrState) {
				t.Errorf("stop: %v", err)
			}
		}
	})
}

// TestJointStartNRefused: with Individual Session Control the server can
// refuse one session and start the others. No caller runs then, and the
// sessions that the server started are stopped.
func TestJointStartNRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		j := jointWith(t, 2, wire.ModeIndividualSessionControl, func(s script) {
			acceptN(s, 2)
			m := recvN(s, 2)
			if m.Command != wire.CommandStartNSessions || len(m.SIDs) != 2 {
				t.Errorf("%+v, want the start of 2 sessions", m)
			}
			s.send(&wire.SessionControl{Command: wire.CommandStartNAck, SIDs: []wire.SID{{1}}})
			s.send(&wire.SessionControl{Command: wire.CommandStartNAck, Accept: wire.AcceptTemporaryLimit, SIDs: []wire.SID{{2}}})
			if m := recvN(s, 1); m.Command != wire.CommandStopNSessions || !slices.Equal(m.SIDs, []wire.SID{{1}}) {
				t.Errorf("%+v, want the stop of the session that was started", m)
			}
			s.send(&wire.SessionControl{Command: wire.CommandStopNAck, SIDs: []wire.SID{{1}}})
		})
		sess := jointRequests(t, j, 2)
		first := later(func() error { return j.Start(t.Context(), sess[0]) })
		for i, err := range []error{j.Start(t.Context(), sess[1]), <-first} {
			var ce *client.Error
			if !errors.As(err, &ce) || ce.Stage != client.StageStart || ce.Accept != wire.AcceptTemporaryLimit {
				t.Errorf("start %d: %v", i, err)
			}
		}
		for _, s := range sess {
			if err := j.Stop(t.Context(), s, wire.AcceptOK); !errors.Is(err, client.ErrState) {
				t.Errorf("stop: %v", err)
			}
		}
	})
}

// TestJointCanceledStart: once the last caller has come, the exchange decides
// for all, also for one that is canceled meanwhile.
func TestJointCanceledStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		goOn := make(chan struct{})
		j := jointWith(t, 2, 0, func(s script) {
			acceptN(s, 2)
			s.recv(wire.StartSessionsSize)
			<-goOn
			s.send(&wire.StartAck{})
			s.recv(wire.StopSessionsSize)
		})
		sess := jointRequests(t, j, 2)
		ctx, cancel := context.WithCancel(t.Context())
		first := later(func() error { return j.Start(ctx, sess[0]) })
		second := later(func() error { return j.Start(t.Context(), sess[1]) })
		cancel()
		synctest.Wait()
		pending(t, first, second)
		close(goOn)
		if err1, err2 := <-first, <-second; err1 != nil || err2 != nil {
			t.Errorf("starts: %v, %v", err1, err2)
		}
		j.Release(sess[0])
		if err := j.Stop(t.Context(), sess[1], wire.AcceptOK); err != nil {
			t.Error(err)
		}
	})
}

// TestJointLost: when the server closes the connection, the sessions that run
// learn it, and so does one that waits for them after its end.
func TestJointLost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		goOn := make(chan struct{})
		j := jointWith(t, 3, 0, func(s script) {
			acceptN(s, 3)
			s.recv(wire.StartSessionsSize)
			s.send(&wire.StartAck{})
			<-goOn
			_ = s.conn.Close()
		})
		sess := jointRequests(t, j, 3)
		var starts []<-chan error
		for _, s := range sess {
			starts = append(starts, later(func() error { return j.Start(t.Context(), s) }))
		}
		if i := slices.IndexFunc(starts, func(c <-chan error) bool { return <-c != nil }); i >= 0 {
			t.Fatalf("start %d failed", i)
		}
		ended := later(func() error { return j.Stop(t.Context(), sess[0], wire.AcceptOK) })
		pending(t, ended)
		close(goOn)
		<-j.Lost()
		if err := <-ended; !errors.Is(err, client.ErrControlLost) || !errors.Is(j.Err(), client.ErrControlLost) {
			t.Errorf("stop: %v; Err = %v", err, j.Err())
		}
		j.Release(sess[1])
		if err := j.Stop(t.Context(), sess[2], wire.AcceptOK); !errors.Is(err, client.ErrControlLost) {
			t.Errorf("last stop: %v", err)
		}
	})
}
