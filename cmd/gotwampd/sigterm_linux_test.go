package main

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/control/server"
	"github.com/Akkanbe/gotwamp/internal/reflector"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// controlTap keeps what each client sends to a TWAMP-Control server.
type controlTap struct {
	net.Listener
	mu    sync.Mutex
	conns []*tappedConn
}

// Accept returns the next connection, tapped.
func (l *controlTap) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	tc := &tappedConn{Conn: c}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.conns = append(l.conns, tc)
	return tc, nil
}

// stops decodes the Stop-Sessions of every connection so far.
func (l *controlTap) stops() ([]wire.StopSessions, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	stops := make([]wire.StopSessions, len(l.conns))
	for i, c := range l.conns {
		if err := c.stop(&stops[i]); err != nil {
			return nil, fmt.Errorf("control connection %d: %w", i, err)
		}
	}
	return stops, nil
}

type tappedConn struct {
	net.Conn
	mu  sync.Mutex
	got bytes.Buffer
}

func (c *tappedConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.got.Write(b[:n])
	return n, err
}

// stop decodes the Stop-Sessions that follows Set-Up-Response, one
// Request-TW-Session and Start-Sessions.
func (c *tappedConn) stop(s *wire.StopSessions) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	const before = wire.SetUpResponseSize + wire.RequestTWSessionSize + wire.StartSessionsSize
	if n := c.got.Len(); n != before+wire.StopSessionsSize {
		return fmt.Errorf("the client sent %d octets, want %d with Stop-Sessions", n, before+wire.StopSessionsSize)
	}
	return s.Decode(c.got.Bytes()[before:])
}

// TestSIGTERMStopsFullSessions checks NFR-05 on the real binary: on SIGTERM
// with a periodic, a continuous and an ad hoc Full run in progress, gotwampd
// ends each with Stop-Sessions and exits within 5 s with status 0.
func TestSIGTERMStopsFullSessions(t *testing.T) {
	bin := buildBinary(t, "gotwampd")
	full, err := reflector.NewFull(reflector.FullConfig{}, reflector.Deps{})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := server.New(server.Config{}, full, nil)
	if err != nil {
		t.Fatal(err)
	}
	inner, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	tap := &controlTap{Listener: inner}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ctx, tap) }()
	t.Cleanup(func() {
		cancel()
		if err := <-served; err != nil {
			t.Errorf("far end: %v", err)
		}
	})
	port := inner.Addr().(*net.TCPAddr).Port

	socket := filepath.Join(t.TempDir(), "d.sock")
	p := startDaemonProcess(t, bin, writeConfig(t, fmt.Sprintf(`
daemon: {api: {socket: %s}, metrics: {listen: ""}}
reflector: {enabled: false}
sender:
  enabled: true
  defaults: {mode: full, control_port: %d, interval: 10ms}
  sessions:
    - {name: periodic, target: 127.0.0.1, schedule: {type: periodic, frequency: 10m, jitter: 0s}, count: 10000}
    - {name: continuous, target: 127.0.0.1, schedule: {type: continuous, window: 60s, jitter: 0s}}
`, socket, port)), socket)
	stream, err := gotwampv1.NewSenderServiceClient(p.connect(t)).RunTest(t.Context(), &gotwampv1.RunTestRequest{Spec: &gotwampv1.TestSpec{
		Target: "127.0.0.1", Count: proto.Uint32(10_000), Interval: durationpb.New(10 * time.Millisecond),
	}})
	if err != nil {
		t.Fatal(err)
	}
	aborted := make(chan bool, 1)
	go func() {
		var seen bool
		for {
			ev, err := stream.Recv()
			if err != nil {
				aborted <- seen
				return
			}
			seen = seen || ev.GetSummary().GetAborted()
		}
	}()
	const runs = 3
	active := func() (n int) {
		for _, s := range srv.Sessions() {
			if s.State == server.SessionActive && s.Stats.Reflected > 0 {
				n++
			}
		}
		return n
	}
	p.waitFor(t, "every run to be reflected", func() bool { return active() == runs })

	t.Logf("exit after SIGTERM with %d Full runs in progress: %v", runs, p.terminate(t))

	// The far end reads what is left in its socket buffers on its own time.
	var stops []wire.StopSessions
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if stops, err = tap.stops(); err == nil && active() == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("far end after the exit: %d sessions active, %v", active(), err)
		}
	}
	if len(stops) != runs {
		t.Errorf("%d control connections, want %d", len(stops), runs)
	}
	for i, s := range stops {
		if s.Accept != wire.AcceptOK || s.Sessions != 1 {
			t.Errorf("control connection %d: Stop-Sessions with accept %v for %d sessions, want OK for 1", i, s.Accept, s.Sessions)
		}
	}
	if !<-aborted {
		t.Error("the ad hoc stream ended without its aborted summary")
	}
}
