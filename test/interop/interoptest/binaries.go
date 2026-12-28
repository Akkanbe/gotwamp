//go:build interop || compat

package interoptest

import (
	"bytes"
	"cmp"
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
	if err := RunDaemon(t, dir, config, socket); err != nil {
		t.Fatal(err)
	}
	return socket
}

// RunDaemon runs gotwampd from dir with the configuration file config until
// the test ends. It returns when the daemon answers on socket, which is the API
// socket of that file, or with what the daemon said when it ended before that.
func RunDaemon(t *testing.T, dir, config, socket string) error {
	t.Helper()
	cmd := exec.Command(filepath.Join(dir, "gotwampd"), "--config", config)
	var log bytes.Buffer
	cmd.Stdout, cmd.Stderr = &log, &log
	if err := cmd.Start(); err != nil {
		return err
	}
	var ended error
	exited := make(chan struct{})
	go func() {
		ended = cmd.Wait()
		close(exited)
	}()
	stop := func() error {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-exited:
		case <-time.After(30 * time.Second):
			_ = cmd.Process.Kill()
			<-exited
		}
		if ended != nil {
			return fmt.Errorf("gotwampd: %w\n%s", ended, log.String())
		}
		return nil
	}
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		c, err := net.Dial("unix", socket)
		if err == nil {
			_ = c.Close()
			break
		}
		select {
		case <-exited:
			return fmt.Errorf("gotwampd ended at once: %w\n%s", cmp.Or(ended, err), log.String())
		default:
		}
		if time.Now().After(deadline) {
			return errors.Join(fmt.Errorf("gotwampd did not open its API socket: %w", err), stop())
		}
	}
	t.Cleanup(func() {
		if err := stop(); err != nil {
			t.Error(err)
		}
	})
	return nil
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
