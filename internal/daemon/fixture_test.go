package daemon

import (
	"bytes"
	"context"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/Akkanbe/gotwamp/internal/config"
)

// syncBuffer is a log sink safe for concurrent writes.
//
//declscope:shared // the fixture of every daemon test file
type syncBuffer struct {
	//declscope:private
	mu sync.Mutex
	//declscope:private
	b bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

// String returns what was logged.
func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// testConfig is a configuration with both roles, a socket in a temporary
// directory and a Light reflector on a kernel-chosen loopback port.
//
//declscope:shared // the fixture of every daemon test file
func testConfig(t *testing.T) *config.Config {
	t.Helper()
	c := config.Default()
	c.Sender.Enabled = true
	c.Daemon.API.Socket = filepath.Join(t.TempDir(), "gotwampd.sock")
	c.Daemon.Clock.Sync = "synced"
	c.Daemon.Clock.MaxError = 100 * time.Microsecond
	c.Daemon.Metrics.Listen = ""
	c.Reflector.Light.Listeners = []config.LightListener{{Listen: "127.0.0.1:0"}}
	c.Reflector.Control.Listen = []string{"127.0.0.1:0"}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	return c
}

// running is a started daemon and a client connected to it.
//
//declscope:shared // the fixture of every daemon test file
type running struct {
	d    *Daemon
	conn *grpc.ClientConn
	logs *syncBuffer
	// level is the daemon's log level.
	level *slog.LevelVar
	// cancel stops the daemon without waiting for it.
	cancel context.CancelFunc
}

// stop stops the daemon and waits for it.
//
//declscope:shared // the fixture of every daemon test file
func (r *running) stop(t *testing.T) {
	t.Helper()
	r.cancel()
	if err := r.d.Wait(); err != nil {
		t.Errorf("Wait: %v", err)
	}
}

// start starts a daemon with c and connects a client.
//
//declscope:shared // the fixture of every daemon test file
func start(t *testing.T, c *config.Config, opts Options) *running {
	t.Helper()
	logs := &syncBuffer{}
	opts.Logger, opts.LogLevel, _ = NewLogger(logs, "text", "debug")
	if opts.Version == "" {
		opts.Version, opts.Commit = "v0.0.0-test", "abc1234"
	}
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	t.Cleanup(func() { signal.Stop(hup) })
	opts.Reload = hup
	ctx, cancel := context.WithCancel(t.Context())
	d, err := Start(ctx, c, opts)
	if err != nil {
		cancel()
		t.Fatalf("Start: %v", err)
	}
	conn, err := grpc.NewClient("unix://"+c.Daemon.API.Socket, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	r := &running{d: d, cancel: cancel, conn: conn, logs: logs, level: opts.LogLevel}
	t.Cleanup(func() {
		_ = conn.Close()
		cancel()
	})
	return r
}

// waitFor polls cond until it holds or 10 s pass.
//
//declscope:shared // the fixture of every daemon test file
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// slow skips the test in the short mode. why says what makes it slow.
//
//declscope:shared // the slow tests of every file begin with it
func slow(t *testing.T, why string) {
	t.Helper()
	if testing.Short() {
		t.Skipf("%s; to run it, leave out -short: go test -run '^%s$' ./internal/daemon", why, t.Name())
	}
}

// fixedPorts counts the calls of fixedPort.
var fixedPorts atomic.Uint32

// fixedPort returns a port that is free for UDP and TCP, for a listener whose
// port has to be known before it starts or after it has stopped. The port is
// below those that the kernel chooses and those that the senders use, which
// another process could take in the meantime. The process id spreads the test
// processes over them, so that two at a time seldom have the same.
//
//declscope:shared // the tests that name a port in a configuration
func fixedPort(t *testing.T) uint16 {
	t.Helper()
	first := 20_000 + os.Getpid()%95*100
	for range 100 {
		port := first + int(fixedPorts.Add(1)%100)
		addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
		udp, err := net.ListenPacket("udp4", addr)
		if err != nil {
			continue
		}
		tcp, err := net.Listen("tcp4", addr)
		_ = udp.Close()
		if err != nil {
			continue
		}
		_ = tcp.Close()
		return uint16(port)
	}
	t.Fatalf("no free port from %d on", first)
	return 0
}

// writeFile writes a configuration file in a temporary directory.
//
//declscope:shared // the fixture of every daemon test file
func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}
