//go:build interop

package twamplight_test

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

// startDaemon runs gotwampd from dir with a Light listener on f's loopback
// address until the test ends, and returns its API socket.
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
    listen: ["127.0.0.1:%d"]
  light:
    listeners:
      - listen: %q
`, socket, reflectorPort, netip.AddrPortFrom(f.loopback, reflectorPort)), 0o600); err != nil {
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
	Sent          int `json:"sent"`
	Received      int `json:"received"`
	Lost          int `json:"lost"`
	DSCPReflected *struct {
		Count    string `json:"count"`
		Mode     int    `json:"mode"`
		Remarked string `json:"remarked"`
	} `json:"dscp_reflected"`
}

// ping runs gotwamp ping with args, which say --light or name a profile for
// it, and returns its summary and exit status.
func ping(t *testing.T, dir string, server netip.AddrPort, args ...string) (pingSummary, int) {
	t.Helper()
	args = append([]string{
		"ping", "--output", "jsonl", "-q", "-i", "10ms", "-L", "1s",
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

// I-16 with the released binaries: gotwamp ping, by itself and through
// gotwampd, → twamp-light-server, and twamp-light-client → gotwampd. Each case
// runs with the peer profile (SPEC §11.4) and gives what it gives without it,
// but for the one that the profile refuses.
func TestBinaries(t *testing.T) {
	eachFamily(t, func(t *testing.T, f family) {
		dir := buildGotwamp(t)
		socket := startDaemon(t, dir, f)
		server := startServer(t, f)
		for name, by := range map[string][]string{"direct": {"--direct"}, "gotwampd": {"--socket", socket}} {
			for _, c := range []struct {
				name     string
				args     []string
				received int
				dscp     bool // the summary reports that every packet arrived with EF
			}{
				{"padding 27", []string{"--light", "-s", "27"}, 50, false},
				{"padding 1400", []string{"--light", "-s", "1400"}, 50, false},
				{"dscp-ecn -D ef", []string{"--light", "-s", "30", "--dscp-ecn", "-D", "ef"}, 50, true},
				{"profile", []string{"--profile", "twamp-light"}, 50, false},
				{"profile, padding 1400", []string{"--profile", "twamp-light", "-s", "1400"}, 50, false},
				{"profile, dscp-ecn -D ef", []string{"--profile", "twamp-light", "-s", "30", "--dscp-ecn", "-D", "ef"}, 50, true},
				// The peer's defect: see TestServerCutsShortReplies.
				{"padding 0", []string{"--light", "-s", "0"}, 0, false},
			} {
				t.Run("ping "+name+" "+c.name, func(t *testing.T) {
					sum, exit := ping(t, dir, server, append(append([]string{"-c", "50"}, by...), c.args...)...)
					wantExit := 0
					if c.received == 0 {
						wantExit = 1
					}
					if sum.Sent != 50 || sum.Received != c.received || sum.Lost != 50-c.received || exit != wantExit {
						t.Errorf("summary %+v, exit status %d", sum, exit)
					}
					d := sum.DSCPReflected
					if (d != nil) != c.dscp || c.dscp && (d.Count != "50" || d.Mode != 46 || d.Remarked != "0") {
						t.Errorf("dscp_reflected %+v", d)
					}
				})
			}
		}
		t.Run("profile, padding 0", func(t *testing.T) {
			out, err := exec.CommandContext(t.Context(), filepath.Join(dir, "gotwamp"), "ping", "--direct", "--profile", "twamp-light",
				"-r", strconv.Itoa(int(server.Port())), "-c", "1", "-s", "0", server.Addr().String()).CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 2 || !bytes.Contains(out, []byte("padding: 0 conflicts with profile twamp-light")) {
				t.Errorf("%v\n%s", err, out)
			}
		})
		t.Run("client to gotwampd", func(t *testing.T) {
			rows := runClient(t, netip.AddrPortFrom(f.loopback, reflectorPort), "-n", "50", "-l", "1414", "-T", "184")
			if len(rows) != 50 {
				t.Fatalf("the client printed %d replies of 50", len(rows))
			}
			checkColumn(t, rows, "Rcv#", func(i int) int { return i })
			checkColumn(t, rows, "PLEN", func(int) int { return 1414 })
			checkColumn(t, rows, "SW_TOS", func(int) int { return 184 })
		})
	})
}
