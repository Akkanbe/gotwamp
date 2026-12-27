//go:build interop

package twamplight_test

import (
	"bytes"
	"errors"
	"fmt"
	"net/netip"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/Akkanbe/gotwamp/test/interop/interoptest"
)

// startDaemon runs gotwampd from dir with a Light listener on f's loopback
// address until the test ends, and returns its API socket.
func startDaemon(t *testing.T, dir string, f family) string {
	t.Helper()
	return interoptest.StartDaemon(t, dir, fmt.Sprintf(`reflector:
  enabled: true
  control:
    listen: ["127.0.0.1:%d"]
  light:
    listeners:
      - listen: %q
`, reflectorPort, netip.AddrPortFrom(f.loopback, reflectorPort)))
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
	return interoptest.Ping[pingSummary](t, dir, server, append([]string{"--sender-port", strconv.Itoa(senderPort)}, args...)...)
}

// I-16 with the released binaries: gotwamp ping, by itself and through
// gotwampd, → twamp-light-server, and twamp-light-client → gotwampd. Each case
// runs with the peer profile (SPEC §11.4) and gives what it gives without it,
// but for the one that the profile refuses.
func TestBinaries(t *testing.T) {
	eachFamily(t, func(t *testing.T, f family) {
		dir := interoptest.BuildGotwamp(t)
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
