package cli

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"google.golang.org/grpc"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// processEnv makes the test binary gotwamp instead of the tests: what a signal
// or a closed pipe does to a process shows only from outside.
const processEnv = "GOTWAMP_CLI_PROCESS"

func TestMain(m *testing.M) {
	if os.Getenv(processEnv) != "" {
		os.Exit(Run(os.Args[1:], BuildInfo{Version: "v1"}))
	}
	os.Exit(m.Run())
}

// TestRun: the process entry point runs a command with the standard
// streams and reports its exit status.
func TestRun(t *testing.T) {
	if code := Run([]string{"version"}, BuildInfo{Version: "v1"}); code != ExitOK {
		t.Errorf("version: exit %d", code)
	}
	if code := Run([]string{"--socket", t.TempDir() + "/none.sock", "status"}, BuildInfo{}); code != ExitUnavailable {
		t.Errorf("status without a daemon: exit %d, want %d", code, ExitUnavailable)
	}
}

// process returns gotwamp with args, to be run as a process of its own.
func process(t *testing.T, args ...string) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), exe, args...)
	cmd.Env = append(os.Environ(), processEnv+"=1", "GOTWAMP_SERVER=")
	return cmd
}

// pipe returns the two ends of a pipe, which the test closes at its end.
func pipe(t *testing.T) (r, w *os.File) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = r.Close()
		_ = w.Close()
	})
	return r, w
}

// closedPipe returns the writing end of a pipe that nobody reads any more.
func closedPipe(t *testing.T) *os.File {
	t.Helper()
	r, w := pipe(t)
	_ = r.Close()
	return w
}

// fullPipe returns the writing end of a pipe whose reader keeps it open and
// does not read.
func fullPipe(t *testing.T) *os.File {
	t.Helper()
	_, w := pipe(t)
	if err := w.SetWriteDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(make([]byte, 4<<20)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("the pipe is not full: %v", err)
	}
	return w
}

// processDaemon serves fake on a socket of the file system, and returns the
// flags that lead to it.
func processDaemon(t *testing.T, fake *fakeDaemon) []string {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "d.sock")
	lis, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := grpc.NewServer()
	gotwampv1.RegisterDaemonServiceServer(srv, fake)
	gotwampv1.RegisterSenderServiceServer(srv, fake)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	return []string{"--socket", sock}
}

// exitOf returns the exit status of cmd, which has ended with err, or -1 when
// a signal ended it.
func exitOf(cmd *exec.Cmd, err error) int {
	if _, ok := errors.AsType[*exec.ExitError](err); err != nil && !ok {
		return -2 // it did not run
	}
	return cmd.ProcessState.ExitCode()
}

// TestClosedPipe: a reader that has gone away is an output that cannot be
// written, status 1, and not the end of the process by SIGPIPE. Without stderr
// a command keeps the status it has with it.
func TestClosedPipe(t *testing.T) {
	t.Parallel()
	fake := newFakeDaemon()
	fake.events, fake.watch = scriptedRun(), scriptedRun()
	daemon := processDaemon(t, fake)
	for _, args := range [][]string{
		{"version"},
		{"--help"},
		{"config", "schema"},
		{"status"},
		{"session", "list"},
		{"watch"},
		{"ping", "--light", "192.0.2.10"},
		{"ping", "--light", "--json", "192.0.2.10"},
	} {
		var errs bytes.Buffer
		cmd := process(t, append(daemon, args...)...)
		cmd.Stdout, cmd.Stderr = closedPipe(t), &errs
		if code := exitOf(cmd, cmd.Run()); code != ExitFailure || !strings.Contains(errs.String(), "broken pipe") {
			t.Errorf("%v: %v, want exit %d: %s", args, cmd.ProcessState, ExitFailure, errs.String())
		}
	}
	cmd := process(t, "--socket", "/nonexistent/d.sock", "status")
	cmd.Stderr = closedPipe(t)
	if code := exitOf(cmd, cmd.Run()); code != ExitUnavailable {
		t.Errorf("status without stderr: %v, want exit %d", cmd.ProcessState, ExitUnavailable)
	}
}

// TestMCPWithoutStderr: an MCP client may close the log of the server. A call
// that fails is still answered, and so is what follows.
func TestMCPWithoutStderr(t *testing.T) {
	t.Parallel()
	cmd := process(t, "--socket", "/nonexistent/d.sock", "mcp")
	cmd.Stderr = closedPipe(t)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	answers := bufio.NewReader(out)
	for _, tc := range []struct{ request, want string }{
		{`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"x","version":"1"}}}`, `"protocolVersion"`},
		{`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_status","arguments":{}}}`, `"isError":true`},
		{`{"jsonrpc":"2.0","id":3,"method":"ping"}`, `"id":3`},
	} {
		if _, err := io.WriteString(in, tc.request+"\n"); err != nil {
			t.Fatal(err)
		}
		if line, err := answers.ReadString('\n'); err != nil || !strings.Contains(line, tc.want) {
			t.Fatalf("%s: %q, %v", tc.request, line, err)
		}
	}
	_ = in.Close()
	if code := exitOf(cmd, cmd.Wait()); code != ExitOK {
		t.Errorf("at the end of stdin: %v", cmd.ProcessState)
	}
}

// TestSecondSignal: the second signal ends a process that is stuck in a read
// or a write, which no context can end.
func TestSecondSignal(t *testing.T) {
	t.Parallel()
	fake := newFakeDaemon()
	fake.events, fake.block = scriptedRun(), true
	daemon := processDaemon(t, fake)
	for _, tc := range []struct {
		name   string
		args   []string
		signal syscall.Signal
		stdout func(*testing.T) *os.File
	}{
		{"ping", append(daemon, "ping", "--light", "192.0.2.10"), syscall.SIGINT, fullPipe},
		{"config schema", []string{"config", "schema"}, syscall.SIGTERM, fullPipe},
		{"config validate", []string{"config", "validate", "-f", "/dev/stdin"}, syscall.SIGINT, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cmd := process(t, tc.args...)
			cmd.Stdin, _ = pipe(t) // has no data and no end
			if tc.stdout != nil {
				cmd.Stdout = tc.stdout(t)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			ended := make(chan error, 1)
			go func() { ended <- cmd.Wait() }()
			for range 2 {
				select {
				case err := <-ended:
					t.Fatalf("ended before the second signal: %v", err)
				case <-time.After(400 * time.Millisecond):
				}
				if err := cmd.Process.Signal(tc.signal); err != nil {
					t.Fatal(err)
				}
			}
			select {
			case err := <-ended:
				if code := exitOf(cmd, err); code != ExitInterrupted {
					t.Errorf("%v, want exit %d", cmd.ProcessState, ExitInterrupted)
				}
			case <-time.After(10 * time.Second):
				_ = cmd.Process.Kill()
				t.Errorf("still running after two signals: %v", <-ended)
			}
		})
	}
}
