//go:build interop && linux

package emirica_test

import (
	"fmt"
	"testing"

	"github.com/Akkanbe/gotwamp/test/interop/interoptest"
)

// pingSummary is the part of the summary of gotwamp ping the test checks. JSON
// has the 64-bit counts as strings.
type pingSummary struct {
	Sent      int `json:"sent"`
	Received  int `json:"received"`
	Lost      int `json:"lost"`
	Reflected struct {
		Count string `json:"count"`
		Mode  int    `json:"mode"`
	} `json:"dscp_reflected"`
	Mismatch    string `json:"reflected_mismatch"`
	Negotiation struct {
		Offered int `json:"offered_modes"`
	} `json:"negotiation"`
}

// I-15 with the released binaries: gotwamp ping, by itself and through
// gotwampd, → server, and client → gotwampd with its extensions as configured
// by default.
func TestBinaries(t *testing.T) {
	requirePeer(t)
	const count = 50
	dir := interoptest.BuildGotwamp(t)
	every := fmt.Sprint(uint32(allModes))

	t.Run("client to gotwampd", func(t *testing.T) {
		interoptest.StartDaemon(t, dir, fmt.Sprintf(`reflector:
  enabled: true
  control:
    listen: [%q]
  light:
    listeners:
      - listen: "127.0.0.1:%d"
`, controlAddr, lightPort))
		r := runClient(t, "-a", every, "-o", "258", "-d", "46", "-m", fmt.Sprint(count), "-i", "10")
		r.checkAnswered(t, 1, count, clientPacket{tos: 184, senderTOS: 184, replyTOS: 184})
		if r.selected != int(allModes) || len(r.octets) != 1 || r.octets[0] != [3]int{258, 258, 0} {
			t.Errorf("the client reported mode %d, octets %v", r.selected, r.octets)
		}
	})
	t.Run("ping", func(t *testing.T) {
		socket := interoptest.StartDaemon(t, dir, "reflector:\n  enabled: false\n")
		startServer(t, "-a", every)
		for name, by := range map[string][]string{"direct": {"--direct"}, "gotwampd": {"--socket", socket}} {
			t.Run(name, func(t *testing.T) {
				sum, exit := interoptest.Ping[pingSummary](t, dir, controlAddr, append([]string{
					"-c", fmt.Sprint(count), "--dscp", "46", "--dscp-ecn", "--symmetrical",
					"--reflect-octets", "9", "--padding-to-reflect", "4", "-s", "30",
				}, by...)...)
				want := pingSummary{Sent: count, Received: count, Mismatch: fmt.Sprint(count)} // see TestGotwampToServer
				want.Reflected.Count, want.Reflected.Mode, want.Negotiation.Offered = fmt.Sprint(count), 46, int(allModes)
				if sum != want || exit != 0 {
					t.Errorf("summary %+v, exit status %d, want %+v", sum, exit, want)
				}
			})
		}
	})
}

// lightPort is the port of gotwampd's Light listener, which nothing here uses.
// It keeps the default, port 862 of every address, out of the way.
const lightPort = 28961
