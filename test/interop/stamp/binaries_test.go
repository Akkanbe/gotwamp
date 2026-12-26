//go:build interop

package stamp_test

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
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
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

// startDaemon runs gotwampd from dir with a Light listener at loopback, in
// STAMP mode, until the test ends, and returns its API socket.
func startDaemon(t *testing.T, dir string, loopback netip.Addr) string {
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
    stamp: true
    listeners:
      - listen: %q
`, socket, reflectorPort, netip.AddrPortFrom(loopback, reflectorPort)), 0o600); err != nil {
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
	Sent     int `json:"sent"`
	Received int `json:"received"`
	Lost     int `json:"lost"`
}

// ping runs gotwamp ping --light --stamp with args and returns its summary and
// exit status.
func ping(t *testing.T, dir string, reflector netip.AddrPort, args ...string) (pingSummary, int) {
	t.Helper()
	args = append([]string{
		"ping", "--light", "--stamp", "--output", "jsonl", "-q", "-c", "50", "-i", "10ms", "-L", "1s",
		"-r", strconv.Itoa(int(reflector.Port())), "--sender-port", strconv.Itoa(senderPort),
	}, args...)
	cmd := exec.CommandContext(t.Context(), filepath.Join(dir, "gotwamp"), append(args, reflector.Addr().String())...)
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

// I-12 and I-13 with the released binaries: gotwamp ping, by itself and
// through gotwampd, → both reflectors, and both senders → gotwampd.
func TestBinaries(t *testing.T) {
	eachFamily(t, func(t *testing.T, loopback netip.Addr) {
		dir := buildGotwamp(t)
		socket := startDaemon(t, dir, loopback)
		reflectors := map[string]netip.AddrPort{
			stampSuite.name: startStampSuite(t, loopback),
			teaparty.name:   startTeaparty(t, loopback, false),
		}
		for peerName, addr := range reflectors {
			for by, how := range map[string][]string{"direct": {"--direct"}, "gotwampd": {"--socket", socket}} {
				for _, c := range []struct {
					name string
					args []string
				}{
					{"base", []string{"-s", "0"}},
					{"ssid, extra padding 1428", []string{"--ssid", "4660", "-s", "1428"}},
					{"ptpv2", []string{"-s", "0", "--timestamp-format", "ptpv2"}},
				} {
					t.Run("ping "+by+" to "+peerName+", "+c.name, func(t *testing.T) {
						sum, exit := ping(t, dir, addr, append(append([]string{}, how...), c.args...)...)
						if sum.Sent != 50 || sum.Received != 50 || sum.Lost != 0 || exit != 0 {
							t.Errorf("summary %+v, exit status %d", sum, exit)
						}
					})
				}
			}
		}
		daemon := netip.AddrPortFrom(loopback, reflectorPort)
		t.Run("stamp-suite to gotwampd", func(t *testing.T) {
			sum, log := runStampSuite(t, daemon, 50, "--ssid", "4660")
			checkStampSuite(t, sum, 50)
			if strings.Contains(log, "zeroed SSID") {
				t.Errorf("the SSID did not come back:\n%s", log)
			}
		})
		t.Run("teaparty to gotwampd", func(t *testing.T) {
			r, ok := runTeaparty(t, daemon, []string{"--ssid", "4661"}, nil)
			if !ok || !r.accepted || r.ssid != 4661 || r.received != wire.STAMPBaseSize {
				t.Errorf("teaparty: reply %v %+v", ok, r)
			}
		})
	})
}
