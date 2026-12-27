//go:build interop

package interoptest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
)

// BuildGotwamp builds gotwampd and gotwamp as they are released, statically
// and without the race detector, and returns their directory.
func BuildGotwamp(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	cmd := exec.CommandContext(t.Context(), "go", "build", "-o", dir+string(filepath.Separator),
		"github.com/Akkanbe/gotwamp/cmd/gotwampd", "github.com/Akkanbe/gotwamp/cmd/gotwamp")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return dir
}

// StartDaemon runs gotwampd from dir until the test ends, and returns its API
// socket. The sender is enabled and there are no metrics; reflector is the
// section of that name in the configuration, in YAML.
func StartDaemon(t *testing.T, dir, reflector string) string {
	t.Helper()
	// Not under the test's name, which may make the path too long for a
	// socket.
	work, err := os.MkdirTemp("", "gotwamp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(work) })
	socket, config := filepath.Join(work, "api.sock"), filepath.Join(work, "gotwampd.yaml")
	if err := os.WriteFile(config, fmt.Appendf(nil, `version: 1
daemon:
  api:
    socket: %q
    socket_mode: "0600"
  metrics:
    listen: ""
sender:
  enabled: true
%s`, socket, reflector), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(filepath.Join(dir, "gotwampd"), "--config", config)
	var log bytes.Buffer
	cmd.Stdout, cmd.Stderr = &log, &log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		if err := cmd.Wait(); err != nil {
			t.Errorf("gotwampd: %v\n%s", err, log.String())
		}
	})
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		c, err := net.Dial("unix", socket)
		if err == nil {
			_ = c.Close()
			return socket
		}
		if time.Now().After(deadline) {
			t.Fatalf("gotwampd did not open its API socket: %v", err)
		}
	}
}

// Ping runs gotwamp ping from dir against target with a packet every 10 ms
// and args, which say what else is to be measured. It returns the summary, or
// the result of a comparison, decoded into the fields S has, and the exit status.
func Ping[S any](t *testing.T, dir string, target netip.AddrPort, args ...string) (S, int) {
	t.Helper()
	args = append([]string{
		"ping", "--output", "jsonl", "-q", "-i", "10ms", "-L", "1s", "-r", strconv.Itoa(int(target.Port())),
	}, args...)
	cmd := exec.CommandContext(t.Context(), filepath.Join(dir, "gotwamp"), append(args, target.Addr().String())...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	var sum *S
	for line := range bytes.Lines(out) {
		var event struct {
			Summary    *S `json:"summary"`
			Comparison *S `json:"comparison"`
		}
		if err := json.Unmarshal(line, &event); err != nil {
			t.Fatalf("gotwamp ping: %v in %s", err, line)
		}
		if event.Summary != nil {
			sum = event.Summary
		}
		if event.Comparison != nil {
			sum = event.Comparison
		}
	}
	if sum == nil {
		t.Fatalf("gotwamp %v printed no summary: %v\n%s%s", args, err, out, stderr.String())
	}
	return *sum, cmd.ProcessState.ExitCode()
}
