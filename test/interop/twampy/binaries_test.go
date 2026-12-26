//go:build interop

package twampy_test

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

// buildGotwamp builds gotwampd and gotwamp as they are released, statically
// and without the race detector, and returns their directory.
func buildGotwamp(t *testing.T) string {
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

// startDaemon runs gotwampd from dir on f's loopback address until the test
// ends, with a Light listener and the TWAMP-Control server on port 862, and
// returns its API socket.
func startDaemon(t *testing.T, dir string, f family) string {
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
reflector:
  enabled: true
  control:
    listen: [%q]
  light:
    listeners:
      - listen: %q
`, socket, f.at(controlPort), f.at(reflectorPort)), 0o600); err != nil {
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

// pingSummary is the part of the summary of gotwamp ping the tests check.
type pingSummary struct {
	Sent      int       `json:"sent"`
	Received  int       `json:"received"`
	Lost      int       `json:"lost"`
	Discarded discarded `json:"replies_discarded"`
}

// discarded are the counts of replies_discarded, which JSON has as strings.
type discarded struct {
	Malformed     string `json:"malformed"`
	Auth          string `json:"auth"`
	Late          string `json:"late"`
	Stray         string `json:"stray"`
	ForeignSource string `json:"foreign_source"`
}

// ping runs gotwamp ping --light with args and returns its summary and exit
// status.
func ping(t *testing.T, dir string, server netip.AddrPort, args ...string) (pingSummary, int) {
	t.Helper()
	args = append([]string{
		"ping", "--light", "--output", "jsonl", "-q", "-i", "10ms", "-L", "1s",
		"-r", strconv.Itoa(int(server.Port())), "--sender-port", strconv.Itoa(senderPort),
	}, args...)
	cmd := exec.CommandContext(t.Context(), filepath.Join(dir, "gotwamp"), append(args, server.Addr().String())...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	var sum *pingSummary
	for line := range bytes.Lines(out) {
		var event struct {
			Summary *pingSummary `json:"summary"`
		}
		if err := json.Unmarshal(line, &event); err != nil {
			t.Fatalf("gotwamp ping: %v in %s", err, line)
		}
		if event.Summary != nil {
			sum = event.Summary
		}
	}
	if sum == nil {
		t.Fatalf("gotwamp %v printed no summary: %v\n%s%s", args, err, out, stderr.String())
	}
	return *sum, cmd.ProcessState.ExitCode()
}

// I-14 with the released binaries: gotwamp ping, by itself and through
// gotwampd, → twampy responder, and twampy sender and controller → gotwampd.
func TestBinaries(t *testing.T) {
	const count = 50
	eachFamily(t, func(t *testing.T, f family) {
		_ = listenControl(t, f).Close() // skips without port 862
		dir := buildGotwamp(t)
		socket := startDaemon(t, dir, f)
		for _, c := range []struct {
			name     string
			args     []string // of the responder
			received int
		}{
			// The peer's defect: see TestResponderShortReplies.
			{"defaults", nil, 0},
			{"responder padding 3", []string{"--padding", "3"}, count},
		} {
			t.Run("ping "+c.name, func(t *testing.T) {
				addr, _ := startResponder(t, f, c.args...)
				for name, by := range map[string][]string{"direct": {"--direct"}, "gotwampd": {"--socket", socket}} {
					t.Run(name, func(t *testing.T) {
						sum, exit := ping(t, dir, addr, append([]string{"-c", "50"}, by...)...)
						want := pingSummary{Sent: count, Received: c.received, Lost: count - c.received}
						want.Discarded = discarded{Malformed: strconv.Itoa(want.Lost), Auth: "0", Late: "0", Stray: "0", ForeignSource: "0"}
						if sum != want || (exit == 0) != (c.received > 0) {
							t.Errorf("summary %+v, exit status %d, want %+v", sum, exit, want)
						}
					})
				}
			})
		}
		// Every option of twampy at its default but the address: 100 packets
		// in 10 seconds from port 20000 of the wildcard address.
		t.Run("sender to gotwampd", func(t *testing.T) {
			runPeer(t, "sender", f.at(reflectorPort).String()).checkMeasured(t, 100, 0)
		})
		t.Run("controller to gotwampd", func(t *testing.T) {
			if f.loopback.Is6() {
				t.Skip("twampy controller does not work over IPv6: see TestControllerToGotwampd")
			}
			runController(t, f, "-c", "50").checkMeasured(t, count, 0)
		})
	})
}
