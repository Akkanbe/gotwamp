//go:build interop

package twampy_test

import (
	"fmt"
	"net/netip"
	"strconv"
	"testing"

	"github.com/Akkanbe/gotwamp/test/interop/interoptest"
)

// startDaemon runs gotwampd from dir on f's loopback address until the test
// ends, with a Light listener and the TWAMP-Control server on port 862, and
// returns its API socket.
func startDaemon(t *testing.T, dir string, f family) string {
	t.Helper()
	return interoptest.StartDaemon(t, dir, fmt.Sprintf(`reflector:
  enabled: true
  control:
    listen: [%q]
  light:
    listeners:
      - listen: %q
`, f.at(controlPort), f.at(reflectorPort)))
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
	return interoptest.Ping[pingSummary](t, dir, server, append([]string{"--light", "--sender-port", strconv.Itoa(senderPort)}, args...)...)
}

// I-14 with the released binaries: gotwamp ping, by itself and through
// gotwampd, → twampy responder, and twampy sender and controller → gotwampd.
func TestBinaries(t *testing.T) {
	const count = 50
	eachFamily(t, func(t *testing.T, f family) {
		_ = listenControl(t, f).Close() // skips without port 862
		dir := interoptest.BuildGotwamp(t)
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
