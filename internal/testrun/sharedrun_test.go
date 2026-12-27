//declscope:namespace controlpool

package testrun

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/control/client"
	"github.com/Akkanbe/gotwamp/internal/control/server"
	"github.com/Akkanbe/gotwamp/internal/reflector"
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// sharedPeer is a gotwamp server on loopback, and a Runner with a pool whose
// open test sockets are counted.
type sharedPeer struct {
	runner Runner
	port   uint16
	srv    *server.Server
	kill   func() // ends the server and waits
	open   atomic.Int64
	opened atomic.Int64
	logs   *syncLog
}

// syncLog counts the log records by message.
type syncLog struct {
	mu   sync.Mutex
	msgs map[string]int
}

func (l *syncLog) Enabled(context.Context, slog.Level) bool { return true }
func (l *syncLog) WithAttrs([]slog.Attr) slog.Handler       { return l }
func (l *syncLog) WithGroup(string) slog.Handler            { return l }
func (l *syncLog) Handle(_ context.Context, r slog.Record) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.msgs[r.Message]++
	return nil
}

func (l *syncLog) count(msg string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.msgs[msg]
}

// countedConn counts itself closed once.
type countedConn struct {
	tstamp.Conn
	once sync.Once
	open *atomic.Int64
}

func (c *countedConn) Close() error {
	c.once.Do(func() { c.open.Add(-1) })
	return c.Conn.Close()
}

func newSharedPeer(t *testing.T, cfg server.Config) *sharedPeer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return newSharedPeerOn(t, cfg, ln)
}

// newSharedPeerOn is newSharedPeer with the listener of the server.
func newSharedPeerOn(t *testing.T, cfg server.Config, ln net.Listener) *sharedPeer {
	t.Helper()
	full, err := reflector.NewFull(reflector.FullConfig{}, reflector.Deps{})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := server.New(cfg, full, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = srv.Serve(ctx, ln)
	}()
	p := &sharedPeer{port: ln.Addr().(*net.TCPAddr).AddrPort().Port(), srv: srv, logs: &syncLog{msgs: map[string]int{}}}
	p.kill = func() { cancel(); <-done }
	p.runner.Controls = NewControlPool(slog.New(p.logs))
	p.runner.Listen = func(network string, local netip.AddrPort, opts tstamp.Options, _ netip.Addr) (tstamp.Conn, error) {
		c, err := tstamp.Listen(network, local, opts)
		if err != nil {
			return nil, err
		}
		p.open.Add(1)
		p.opened.Add(1)
		return &countedConn{Conn: c, open: &p.open}, nil
	}
	t.Cleanup(func() { p.runner.Controls.Close(); p.kill() })
	return p
}

// sharedRun is a run in the background.
type sharedRun struct {
	started chan struct{}
	windows chan sender.Summary
	stop    context.CancelFunc
	done    chan struct{}
	sum     sender.Summary
	err     error
}

// run starts a continuous run of session in group with windows of 50 ms.
func (p *sharedPeer) run(t *testing.T, session, group string, change func(*config.TestParams)) *sharedRun {
	t.Helper()
	c := config.Default()
	s := config.Session{Name: session, ControlGroup: group, TestParams: c.Sender.Defaults}
	s.Mode, s.ControlPort, s.Interval, s.Timeout = "full", int(p.port), 5*time.Millisecond, 100*time.Millisecond
	if change != nil {
		change(&s.TestParams)
	}
	s.Resolve(s.TestParams)
	s.ResolveGroup()
	plan, err := NewPlan("127.0.0.1", "4", "", s.TestParams, c.Daemon, nil)
	if err != nil {
		t.Fatal(err)
	}
	plan.Share(session, group)
	cfg := plan.Test
	cfg.Count, cfg.Window = 0, 50*time.Millisecond
	ctx, cancel := context.WithCancel(t.Context())
	r := &sharedRun{started: make(chan struct{}), windows: make(chan sender.Summary, 1000), stop: cancel, done: make(chan struct{})}
	go func() {
		defer close(r.done)
		r.sum, r.err = p.runner.Run(ctx, &plan, cfg, sender.Hooks{Summary: func(s sender.Summary) { r.windows <- s }},
			Observer{Started: func(Start) { close(r.started) }})
	}()
	return r
}

func (r *sharedRun) waitStarted(t *testing.T) {
	t.Helper()
	select {
	case <-r.started:
	case <-r.done:
		t.Fatalf("run failed: %v", r.err)
	case <-time.After(10 * time.Second):
		t.Fatal("run did not start")
	}
}

// good waits for n windows without a loss from now on.
func (r *sharedRun) good(t *testing.T, n int) {
	t.Helper()
	for len(r.windows) > 0 {
		<-r.windows
	}
	for range n {
		select {
		case s := <-r.windows:
			if s.Invalid || s.Aborted || s.Received == 0 {
				t.Errorf("window %+v", s)
			}
		case <-r.done:
			t.Fatalf("run ended: %v", r.err)
		case <-time.After(10 * time.Second):
			t.Fatal("no window")
		}
	}
}

// connections returns the control peers of the sessions on the server.
func (p *sharedPeer) connections() map[netip.AddrPort]int {
	m := map[netip.AddrPort]int{}
	for _, s := range p.srv.Sessions() {
		m[s.ControlPeer]++
	}
	return m
}

func iscServer() server.Config {
	return server.Config{Modes: wire.ModeUnauthenticated | server.FeatureModes}
}

// TestSharedRunsAreIndependent runs two sessions with two DSCP values on one
// connection: one stops, and the other keeps reporting.
func TestSharedRunsAreIndependent(t *testing.T) {
	p := newSharedPeer(t, iscServer())
	a := p.run(t, "a", "g", nil)
	b := p.run(t, "b", "g", func(tp *config.TestParams) { tp.DSCP = 46 })
	a.waitStarted(t)
	b.waitStarted(t)
	a.good(t, 1)
	b.good(t, 1)
	if m := p.connections(); len(m) != 1 {
		t.Errorf("control connections: %v", m)
	}
	dscp := map[uint8]bool{}
	for _, s := range p.srv.Sessions() {
		dscp[s.DSCP] = true
	}
	if !dscp[0] || !dscp[46] {
		t.Errorf("DSCP values %v", dscp)
	}
	a.stop()
	<-a.done
	if !errors.Is(a.err, context.Canceled) || a.sum.Invalid {
		t.Errorf("a: %v, %+v", a.err, a.sum)
	}
	b.good(t, 3)
	if n := p.open.Load(); n != 1 {
		t.Errorf("%d test sockets open, want that of b", n)
	}
	// a comes back to the same connection.
	a = p.run(t, "a", "g", nil)
	a.waitStarted(t)
	a.good(t, 1)
	b.good(t, 1)
	if n := p.logs.count("shared control connection opened"); n != 1 {
		t.Errorf("%d connections opened", n)
	}
	a.stop()
	b.stop()
	<-a.done
	<-b.done
}

// TestSharedRunsLoseConnection kills the server: every run on the connection
// ends as invalid with the cause, and no test socket stays open.
func TestSharedRunsLoseConnection(t *testing.T) {
	p := newSharedPeer(t, iscServer())
	runs := []*sharedRun{p.run(t, "a", "g", nil), p.run(t, "b", "g", nil), p.run(t, "c", "g", nil)}
	for _, r := range runs {
		r.waitStarted(t)
		r.good(t, 1)
	}
	if n := p.open.Load(); n != 3 {
		t.Errorf("%d test sockets open, want 3", n)
	}
	p.kill()
	for i, r := range runs {
		select {
		case <-r.done:
		case <-time.After(5 * time.Second):
			t.Fatalf("run %d goes on without its control connection", i)
		}
		if !errors.Is(r.err, client.ErrControlLost) || ErrorReason(r.err) != "control_lost" || !r.sum.Invalid {
			t.Errorf("run %d: %v (%s), invalid %v", i, r.err, ErrorReason(r.err), r.sum.Invalid)
		}
	}
	if n := p.open.Load(); n != 0 {
		t.Errorf("%d test sockets still open", n)
	}
	if st := p.runner.Controls.Status("a"); st.Sharing != ControlNotConnected {
		t.Errorf("status %+v", st)
	}
	// The next run fails to connect, on its own account.
	r := p.run(t, "a", "g", nil)
	<-r.done
	if ErrorReason(r.err) != "connect_failed" {
		t.Errorf("next run: %v (%s)", r.err, ErrorReason(r.err))
	}
}

// TestSharedRunsWithoutISC measures over separate connections when the
// server lacks RFC 5938, unless the session requires it.
func TestSharedRunsWithoutISC(t *testing.T) {
	p := newSharedPeer(t, server.Config{Modes: wire.ModeUnauthenticated})
	a, b := p.run(t, "a", "g", nil), p.run(t, "b", "g", nil)
	a.waitStarted(t)
	b.waitStarted(t)
	a.good(t, 1)
	b.good(t, 1)
	if m := p.connections(); len(m) != 2 {
		t.Errorf("control connections: %v", m)
	}
	for _, name := range []string{"a", "b"} {
		if st := p.runner.Controls.Status(name); st.Sharing != ControlSeparate || st.Reason != SeparateNoISC {
			t.Errorf("%s: %+v", name, st)
		}
	}
	a.stop()
	b.stop()
	<-a.done
	<-b.done
	if n := p.open.Load(); n != 0 {
		t.Errorf("%d test sockets open", n)
	}
	r := p.run(t, "r", "g", func(tp *config.TestParams) { tp.RequireExtensions = []string{"individual_session_control"} })
	<-r.done
	if !errors.Is(r.err, client.ErrExtensionNotOffered) {
		t.Errorf("required: %v", r.err)
	}
}

// TestSharedRunsMismatchAndLimit gives a connection of its own to a session
// with other settings, and to one the server refuses on the connection.
func TestSharedRunsMismatchAndLimit(t *testing.T) {
	cfg := iscServer()
	cfg.MaxSessionsPerConnection = 2
	p := newSharedPeer(t, cfg)
	runs := []*sharedRun{p.run(t, "a", "g", nil)}
	runs[0].waitStarted(t)
	for _, name := range []string{"b", "c", "d"} {
		runs = append(runs, p.run(t, name, "g", func(tp *config.TestParams) {
			if name == "d" {
				tp.ControlDSCP = 10
			}
		}))
		runs[len(runs)-1].waitStarted(t)
	}
	for _, r := range runs {
		r.good(t, 1)
	}
	if m := p.connections(); len(m) != 3 {
		t.Errorf("control connections: %v", m)
	}
	for name, want := range map[string]SeparateReason{"a": SeparateNone, "b": SeparateNone, "c": SeparateFull, "d": SeparateMismatch} {
		if st := p.runner.Controls.Status(name); st.Reason != want {
			t.Errorf("%s: %+v, want reason %v", name, st, want)
		}
	}
	for _, r := range runs {
		r.stop()
		<-r.done
	}
	if n := p.open.Load(); n != 0 {
		t.Errorf("%d test sockets open", n)
	}
}

// TestSharedRunFindsConnectionLost: a run that joins a connection lost at
// that moment connects once more.
func TestSharedRunFindsConnectionLost(t *testing.T) {
	p := newSharedPeer(t, iscServer())
	a := p.run(t, "a", "g", nil)
	a.waitStarted(t)
	a.stop()
	<-a.done
	p.runner.Controls.mu.Lock()
	c := p.runner.Controls.groups["g"]
	p.runner.Controls.mu.Unlock()
	listen, lose := p.runner.Listen, sync.OnceFunc(c.control.Close)
	p.runner.Listen = func(network string, local netip.AddrPort, opts tstamp.Options, target netip.Addr) (tstamp.Conn, error) {
		lose() // between joining and Request-TW-Session
		return listen(network, local, opts, target)
	}
	a = p.run(t, "a", "g", nil)
	a.waitStarted(t)
	a.good(t, 1)
	a.stop()
	<-a.done
	if n := p.logs.count("shared control connection opened"); n != 2 || p.open.Load() != 0 {
		t.Errorf("%d connections opened, %d test sockets open", n, p.open.Load())
	}
}

// forgetfulProxy forwards control connections to a server. After forget, a
// connection that was open then closes when the client next sends on it, as
// behind a middlebox that dropped it: the client learns of the loss only from
// the answer to its command.
type forgetfulProxy struct {
	port      uint16
	forgotten atomic.Int64
}

func newForgetfulProxy(t *testing.T, server uint16) *forgetfulProxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	p := &forgetfulProxy{port: ln.Addr().(*net.TCPAddr).AddrPort().Port()}
	go func() {
		for {
			down, err := ln.Accept()
			if err != nil {
				return
			}
			up, err := net.DialTCP("tcp", nil, net.TCPAddrFromAddrPort(netip.AddrPortFrom(netip.AddrFrom4([4]byte{127, 0, 0, 1}), server)))
			if err != nil {
				_ = down.Close()
				continue
			}
			born := p.forgotten.Load()
			go func() {
				_, _ = io.Copy(down, up)
				_ = down.Close()
			}()
			go func() {
				defer down.Close()
				defer up.Close()
				b := make([]byte, 4096)
				for {
					n, err := down.Read(b)
					if err != nil || p.forgotten.Load() != born {
						return
					}
					if _, err := up.Write(b[:n]); err != nil {
						return
					}
				}
			}()
		}
	}()
	return p
}

// forget drops the connections that are open.
func (p *forgetfulProxy) forget() { p.forgotten.Add(1) }

// TestSharedRunMeetsConnectionLost: a run that learns only from the answer to
// its request that the open connection is gone connects once more as well.
func TestSharedRunMeetsConnectionLost(t *testing.T) {
	p := newSharedPeer(t, iscServer())
	proxy := newForgetfulProxy(t, p.port)
	p.port = proxy.port
	a := p.run(t, "a", "g", nil)
	a.waitStarted(t)
	a.good(t, 1) // started, so that its stop is the last command of the run
	a.stop()
	<-a.done
	proxy.forget()
	a = p.run(t, "a", "g", nil)
	a.waitStarted(t)
	a.good(t, 1)
	a.stop()
	<-a.done
	if n := p.logs.count("shared control connection opened"); n != 2 || p.open.Load() != 0 {
		t.Errorf("%d connections opened, %d test sockets open", n, p.open.Load())
	}
}
