//declscope:namespace full

package reflector_test

import (
	"bytes"
	"fmt"
	"net/netip"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Akkanbe/gotwamp/internal/control/server"
	"github.com/Akkanbe/gotwamp/internal/reflector"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

func FuzzFullReply(f *testing.F) {
	for _, n := range []int{0, 13, 14, 41, 44, 1000, abuseMaxPacket + 1} {
		f.Add(bytes.Repeat([]byte{0xa5}, n), false, false)
		f.Add(bytes.Repeat([]byte{0x5a}, n), true, true)
	}
	f.Fuzz(func(t *testing.T, payload []byte, dscpecn, wrongSource bool) {
		synctest.Test(t, func(t *testing.T) {
			h := newFull(t, reflector.FullConfig{MaxPacketSize: abuseMaxPacket})
			s, c := h.open(server.SessionSpec{DSCPECNMonitoring: dscpecn})
			s.Start(time.Now())
			from := fullSender
			if wrongSource {
				from = netip.MustParseAddrPort("203.0.113.9:50000")
			}
			out := send(c, payload, from)
			if wrongSource {
				if len(out) != 0 {
					t.Fatal("reflected a packet from another source")
				}
				return
			}
			header := wire.ReflectorHeaderSize
			if dscpecn {
				header = wire.ReflectorDSCPECNHeaderSize
			}
			checkReply(t, payload, out, header)
		})
	})
}

// TestFullAmplification: no packet of any length gets more than max(n, header)
// octets back, in every security mode and with every option of a Full session.
// Only with DSCP and ECN Monitoring the octets to be reflected can add up to
// their number, for which RFC 7750 reserves no padding (SPEC §6.6).
func TestFullAmplification(t *testing.T) {
	const longest = 300
	for _, mode := range []wire.SecurityMode{wire.SecurityUnauthenticated, wire.SecurityMixed, wire.SecurityAuthenticated, wire.SecurityEncrypted} {
		for option := range 1 << 3 {
			for _, length := range []uint16{0, 1, 27, 100} {
				symmetrical, dscpecn, ptpv2 := option&1 != 0, option&2 != 0, option&4 != 0
				synctest.Test(t, func(t *testing.T) {
					var spec server.SessionSpec
					packet := func(n int) []byte { return bytes.Repeat([]byte{0xa5}, n) }
					header := wire.ReflectorHeaderSize
					if dscpecn {
						header = wire.ReflectorDSCPECNHeaderSize
					}
					if mode.TestMode() != wire.SecurityUnauthenticated {
						var crypto *wire.TestCrypto
						spec, crypto = authSession(t, mode, 7)
						packet = func(n int) []byte {
							if n < wire.AuthSenderHeaderSize {
								return make([]byte, n)
							}
							return authPacket(crypto, 1, n-wire.AuthSenderHeaderSize)
						}
						header = wire.AuthReflectorHeaderSize
					}
					spec.Security, spec.DSCPECNMonitoring, spec.PTPv2Timestamps = mode, dscpecn, ptpv2
					spec.Layout = wire.PaddingLayout{SymmetricalSize: symmetrical, ReflectLength: length}
					spec.PaddingLength = 170
					h := newFull(t, reflector.FullConfig{MaxPacketSize: longest})
					s, c := h.open(spec)
					s.Start(time.Now())
					what := fmt.Sprintf("%v, symmetrical size %v, DSCP and ECN %v, PTPv2 %v, %d octets to reflect", mode, symmetrical, dscpecn, ptpv2, length)
					answered := 0
					for n := range longest + 2 {
						most := header
						if dscpecn && header == wire.ReflectorDSCPECNHeaderSize {
							most += int(length)
						}
						out := send(c, packet(n), fullSender)
						amplification(t, what, n, most, out)
						answered += len(out)
					}
					if answered < longest-wire.AuthReflectorHeaderSize {
						t.Errorf("%s: only %d replies", what, answered)
					}
				})
			}
		}
	}
}
