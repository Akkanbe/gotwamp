//go:build interop

package stamp_test

import (
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"testing"

	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
	"github.com/Akkanbe/gotwamp/test/interop/interoptest"
)

// startDaemon runs gotwampd from dir with a Light listener at loopback, in
// STAMP mode, until the test ends, and returns its API socket.
func startDaemon(t *testing.T, dir string, loopback netip.Addr) string {
	t.Helper()
	return interoptest.StartDaemon(t, dir, fmt.Sprintf(`reflector:
  enabled: true
  control:
    listen: ["127.0.0.1:%d"]
  light:
    stamp: true
    listeners:
      - listen: %q
`, reflectorPort, netip.AddrPortFrom(loopback, reflectorPort)))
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
	return interoptest.Ping[pingSummary](t, dir, reflector, append([]string{
		"--light", "--stamp", "-c", "50", "--sender-port", strconv.Itoa(senderPort),
	}, args...)...)
}

// I-12 and I-13 with the released binaries: gotwamp ping, by itself and
// through gotwampd, → both reflectors, and both senders → gotwampd.
func TestBinaries(t *testing.T) {
	eachFamily(t, func(t *testing.T, loopback netip.Addr) {
		dir := interoptest.BuildGotwamp(t)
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
