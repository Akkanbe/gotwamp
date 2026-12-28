//go:build linux

//declscope:namespace daemon // startup and shutdown tests that need a FIFO or the descriptors of the process

package daemon

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/store"
)

// TestShutdownWithStalledJSONL: with the JSON Lines output a FIFO whose
// reader never reads, gotwampd still stops within 5 s (NFR-05), drops the
// records left and says so. The result store is closed all the same.
func TestShutdownWithStalledJSONL(t *testing.T) {
	slow(t, "the shutdown takes its whole time limit")
	for _, backend := range config.StoreBackends {
		t.Run(backend, func(t *testing.T) {
			t.Parallel()
			shutdownWithStalledJSONL(t, backend)
		})
	}
}

func shutdownWithStalledJSONL(t *testing.T, backend string) {
	path := filepath.Join(t.TempDir(), "results.jsonl")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	// A reader that holds the FIFO open without reading lets the daemon
	// open it for writing, then lets its writes block.
	reader, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	c := testConfig(t)
	c.Export.JSONL.Enabled, c.Export.JSONL.Path = true, path
	c.Store.Backend, c.Store.SQLite.Path = backend, filepath.Join(t.TempDir(), "results.db")
	r := start(t, c, Options{})
	info := &store.SessionInfo{Name: "s", Target: "192.0.2.1", Mode: "light"}
	for range 1000 {
		r.d.jsonl.Publish(store.Event{Kind: store.EventRunSummary, Time: time.Now(), Session: info, RunID: "r", Summary: &sender.Summary{}})
	}

	begin := time.Now()
	r.cancel()
	waited := make(chan error, 1)
	go func() { waited <- r.d.Wait() }()
	select {
	case err := <-waited:
		if err != nil {
			t.Errorf("Wait: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("gotwampd did not stop within 5 s with the JSON Lines output stalled")
	}
	t.Logf("stopped in %v", time.Since(begin))
	if !strings.Contains(r.logs.String(), "JSON Lines output did not take every record in time") {
		t.Errorf("no warning of the dropped records:\n%s", r.logs.String())
	}
	if strings.Contains(r.logs.String(), "result store did not close in time") {
		t.Errorf("the store had no time left to close:\n%s", r.logs.String())
	}
	if _, err := os.Stat(c.Store.SQLite.Path + "-wal"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the database was not closed: %v", err)
	}
}

// silentClient connects to the API socket at path and reads what gotwampd sends
// first, so that gotwampd waits for the client from then on.
func silentClient(t *testing.T, path string) net.Conn {
	t.Helper()
	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetReadDeadline(time.Now().Add(20 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Read(make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	return conn
}

// TestShutdownWithSilentClient: a client that has connected to the API and sent
// nothing does not hold up the shutdown beyond its time limit (NFR-05).
func TestShutdownWithSilentClient(t *testing.T) {
	slow(t, "the shutdown takes its whole time limit")
	t.Parallel()
	c := testConfig(t)
	r := start(t, c, Options{})
	silentClient(t, c.Daemon.API.Socket)
	begin := time.Now()
	r.stop(t)
	if d := time.Since(begin); d > 5*time.Second {
		t.Errorf("shutdown took %v, want under 5s", d)
	}
	if !strings.Contains(r.logs.String(), "API connections did not close in time") {
		t.Errorf("no warning of the connection:\n%s", r.logs.String())
	}
	if _, err := os.Stat(c.Daemon.API.Socket); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("socket left behind: %v", err)
	}
}

// TestSilentClientIsDisconnected: a connection to the API on which the client
// sends nothing ends after connectTimeout.
func TestSilentClientIsDisconnected(t *testing.T) {
	slow(t, "waits for connectTimeout")
	t.Parallel()
	c := testConfig(t)
	r := start(t, c, Options{})
	defer r.stop(t)
	begin := time.Now()
	if _, err := io.Copy(io.Discard, silentClient(t, c.Daemon.API.Socket)); err != nil {
		t.Errorf("the connection is still open after %v: %v", time.Since(begin), err)
	}
}

// TestShutdownDuringReload: a reload that SIGHUP started and that does not
// end, here for a configuration file that cannot be read to its end, does not
// hold up the shutdown (NFR-05).
func TestShutdownDuringReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gotwampd.yaml")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	r := start(t, testConfig(t), Options{ConfigPath: path})
	if err := syscall.Kill(os.Getpid(), syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	// Opening it for writing without waiting works once the reload reads it.
	var writer *os.File
	waitFor(t, "the reload to open the file", func() bool {
		var err error
		writer, err = os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0)
		return err == nil
	})
	defer writer.Close() // the reload ends

	r.cancel()
	stopped := make(chan error, 1)
	go func() { stopped <- r.d.Wait() }()
	select {
	case err := <-stopped:
		if err != nil {
			t.Errorf("Wait: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("gotwampd did not stop within 5 s of a reload that hangs")
	}
}

// listenerBreaker is a log handler that puts the file instead in the place of
// the listener on the Unix domain socket at path when message is logged, so
// that serving it fails at once.
type listenerBreaker struct {
	slog.Handler
	path, message string
	instead       int
	broken        *bool
}

func (listenerBreaker) Enabled(context.Context, slog.Level) bool { return true }

func (b listenerBreaker) WithAttrs(a []slog.Attr) slog.Handler {
	b.Handler = b.Handler.WithAttrs(a)
	return b
}

func (b listenerBreaker) Handle(ctx context.Context, r slog.Record) error {
	if r.Message == b.message {
		fds, err := os.ReadDir("/proc/self/fd")
		if err != nil {
			return err
		}
		for _, f := range fds {
			fd, err := strconv.Atoi(f.Name())
			if err != nil {
				return err
			}
			if a, err := unix.Getsockname(fd); err == nil {
				if u, ok := a.(*unix.SockaddrUnix); ok && u.Name == b.path {
					*b.broken = unix.Dup3(b.instead, fd, unix.O_CLOEXEC) == nil
				}
			}
		}
	}
	return b.Handler.Handle(ctx, r)
}

// TestFailureDuringStart: a part that fails before Start has returned stops
// the daemon as one that fails later does.
func TestFailureDuringStart(t *testing.T) {
	c := testConfig(t)
	c.Store.Backend, c.Store.SQLite.Path = "sqlite", filepath.Join(t.TempDir(), "results.db")
	file, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var broken bool
	log := slog.New(listenerBreaker{
		Handler: slog.DiscardHandler, path: c.Daemon.API.Socket, message: "result store opened", instead: int(file.Fd()), broken: &broken,
	})
	d, err := Start(t.Context(), c, Options{Logger: log})
	if err != nil {
		t.Fatal(err)
	}
	if !broken {
		t.Fatal("the API listener was not broken")
	}
	stopped := make(chan error, 1)
	go func() { stopped <- d.Wait() }()
	select {
	case err := <-stopped:
		if !errors.Is(err, ErrRuntime) {
			t.Errorf("Wait = %v, want ErrRuntime", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("the daemon runs on without its API server")
	}
}
