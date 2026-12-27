//go:build interop

package stamp_test

import (
	"fmt"
	"net/netip"
	"testing"

	"github.com/Akkanbe/gotwamp/internal/reflector"
	"github.com/Akkanbe/gotwamp/test/interop/interoptest"
)

// RFC 8545 §5.3, which RFC 8762 §5 applies to STAMP: test sessions between
// the same two points at the same time, which differ in the source port only,
// and all have the same Receiver Port. The reflector keeps them apart: each
// has Sequence Numbers from the start.
func TestSourcePorts(t *testing.T) {
	const count = 30
	ports := []uint16{senderPort, peerSenderPort}
	eachFamily(t, func(t *testing.T, loopback netip.Addr) {
		for profile, stamp := range lightOrSTAMP {
			t.Run("stamp-suite to gotwampd, "+profile, func(t *testing.T) {
				light, _ := startGotwampd(t, loopback, reflector.Config{STAMP: stamp})
				// The group ends when its parallel subtests have.
				t.Run("senders", func(t *testing.T) {
					for _, port := range ports {
						t.Run(fmt.Sprint(port), func(t *testing.T) {
							t.Parallel()
							sum, _ := runStampSuiteFrom(t, port, light.Addrs()[0], count)
							checkStampSuite(t, sum, count)
							if last := sum.Measurements.LastReflectorSequence; last == nil || *last != count-1 {
								t.Errorf("last Sequence Number of the reflector %v, want %d", last, count-1)
							}
						})
					}
				})
				interoptest.CheckReflected(t, light, 2*count)
				flows := light.Flows()
				if len(flows) != 2 || flows[0].Received != count || flows[1].Received != count || flows[0].Source == flows[1].Source {
					t.Errorf("flows %+v, want two from two ports", flows)
				}
			})
			t.Run("gotwamp to stamp-suite, "+profile, func(t *testing.T) {
				addr := startStampSuite(t, loopback, "--stateful-reflector")
				t.Run("senders", func(t *testing.T) {
					for _, port := range ports {
						t.Run(fmt.Sprint(port), func(t *testing.T) {
							t.Parallel()
							cfg := senderConfig(addr, count)
							cfg.Source, cfg.STAMP = netip.AddrPortFrom(loopback, port), stamp
							sum, results, _ := measure(t, cfg)
							if sum.Received != count || sum.Lost != 0 || len(results) != count {
								t.Fatalf("sent %d received %d", sum.Sent, sum.Received)
							}
							for _, res := range results {
								if res.Record.ReflectorSeq != res.Record.SenderSeq {
									t.Fatalf("reply %d to packet %d of a session", res.Record.ReflectorSeq, res.Record.SenderSeq)
								}
							}
						})
					}
				})
			})
		}
	})
}

// RFC 8545 §6: light.acl answers the peers it lists and no other.
func TestAccessList(t *testing.T) {
	const count = 10
	others := []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("2001:db8::/32")}
	eachFamily(t, func(t *testing.T, loopback netip.Addr) {
		for profile, stamp := range lightOrSTAMP {
			t.Run(profile+", listed", func(t *testing.T) {
				acl := append([]netip.Prefix{netip.PrefixFrom(loopback, loopback.BitLen())}, others...)
				light, _ := startGotwampd(t, loopback, reflector.Config{STAMP: stamp, ACL: acl})
				sum, _ := runStampSuite(t, light.Addrs()[0], count)
				checkStampSuite(t, sum, count)
				interoptest.CheckReflected(t, light, count)
			})
			t.Run(profile+", not listed", func(t *testing.T) {
				light, conn := startGotwampd(t, loopback, reflector.Config{STAMP: stamp, ACL: others})
				sum, _ := runStampSuite(t, light.Addrs()[0], count)
				if sum.Sent != count || sum.Received != 0 {
					t.Errorf("stamp-suite received %d of %d", sum.Received, sum.Sent)
				}
				if n := light.Status().Counters; n.Received != count || n.Reflected != 0 || n.Dropped[reflector.DropACL] != count {
					t.Errorf("gotwampd counted %+v, want %d packets dropped by the ACL", n, count)
				}
				if replies, _ := conn.Capture(); len(replies) != 0 {
					t.Errorf("%d replies to a source that is not listed", len(replies))
				}
			})
		}
	})
}
