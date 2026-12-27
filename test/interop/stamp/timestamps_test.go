//go:build interop

package stamp_test

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/reflector"
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/twamp/errest"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
	"github.com/Akkanbe/gotwamp/test/interop/interoptest"
)

// lightOrSTAMP are the two profiles that share the unauthenticated packets of
// these tests: with STAMP and without it.
//
//declscope:shared // the tests of the sessions run over both too
var lightOrSTAMP = map[string]bool{"stamp": true, "twamp light": false}

// timestampsPTP reports whether the timestamps of p, which has its Error
// Estimate at octet 12, are PTPv2, by the Z bit (RFC 8186 §2.3).
func timestampsPTP(p interoptest.Datagram) bool {
	return errest.Estimate(binary.BigEndian.Uint16(p.Data[12:])).PTP()
}

// RFC 8186 §2.3.1: light.timestamp_format fixes the format of gotwampd's
// replies, here to the one the sender does not use. stamp-suite reads each
// reply by its Z bit: from a timestamp in the other format it would compute
// one-way delays of decades, one of them negative.
func TestReflectorTimestampFormat(t *testing.T) {
	const count = 20
	cases := []struct {
		name, sent, answered string
		format               reflector.TimestampFormat
	}{
		{"ntp to a ptpv2 sender", "PTP", "NTP", reflector.TimestampNTP},
		{"ptpv2 to an ntp sender", "NTP", "PTP", reflector.TimestampPTPv2},
	}
	eachFamily(t, func(t *testing.T, loopback netip.Addr) {
		for profile, stamp := range lightOrSTAMP {
			for _, c := range cases {
				t.Run(profile+", "+c.name, func(t *testing.T) {
					light, conn := startGotwampd(t, loopback, reflector.Config{STAMP: stamp, TimestampFormat: c.format})
					sum, _ := runStampSuite(t, light.Addrs()[0], count, "--clock-source", c.sent)
					interoptest.CheckReflected(t, light, count)
					checkStampSuite(t, sum, count)
					if sum.OWD.ForwardMin > 20 || sum.OWD.ReverseMin > 20 {
						t.Errorf("stamp-suite: one-way delays %+v", sum.OWD)
					}
					if read := sum.OWD.Clock.LastReflector.Format; read != c.answered {
						t.Errorf("the peer read %s timestamps, want %s", read, c.answered)
					}
					replies, requests := conn.Capture()
					for _, p := range interoptest.MatchReplies(t, requests, replies, count) {
						if timestampsPTP(p[0]) != (c.sent == "PTP") || timestampsPTP(p[1]) != (c.answered == "PTP") {
							t.Fatalf("Error Estimate % x answered with % x", p[0].Data[12:14], p[1].Data[12:14])
						}
					}
				})
			}
		}
	})
}

// RFC 8186 §2 and §2.3: a reflector that writes PTPv2 timestamps, whatever it
// was sent. gotwamp reads each timestamp by the Z bit beside it: T1 of the
// reply in the format it sent, T2 and T3 in that of the peer. stamp-suite
// drops a packet whose Z bit says PTPv2 and whose timestamp has more
// nanoseconds than a second.
func TestGotwampToPTPv2Reflector(t *testing.T) {
	const count = 50
	eachFamily(t, func(t *testing.T, loopback netip.Addr) {
		for profile, stamp := range lightOrSTAMP {
			for _, sent := range []sender.TimestampFormat{sender.TimestampNTP, sender.TimestampPTPv2} {
				t.Run(fmt.Sprintf("%s, sent in %v", profile, sent), func(t *testing.T) {
					cfg := senderConfig(startStampSuite(t, loopback, "--clock-source", "PTP", "--validate-base-fields"), count)
					cfg.STAMP, cfg.StatelessReflector, cfg.PTPv2Timestamps = stamp, true, sent == sender.TimestampPTPv2
					if !stamp {
						cfg.Padding = wire.STAMPBaseSize - wire.SenderHeaderSize
					}
					sum, results, conn := measure(t, cfg)
					if sum.Received != count || sum.Lost+sum.Malformed != 0 || len(results) != count {
						t.Fatalf("sent %d received %d malformed %d, %d results", sum.Sent, sum.Received, sum.Malformed, len(results))
					}
					if f := sum.Timestamps; f.Sender != sent || f.Reflector != sender.TimestampPTPv2 {
						t.Errorf("timestamps sent in %v and answered in %v", f.Sender, f.Reflector)
					}
					requests, replies := conn.Capture()
					for _, p := range interoptest.MatchReplies(t, requests, replies, count) {
						if timestampsPTP(p[0]) != (sent == sender.TimestampPTPv2) || !timestampsPTP(p[1]) {
							t.Fatalf("Error Estimate % x answered with % x", p[0].Data[12:14], p[1].Data[12:14])
						}
					}
					// Both ends have the same clock. The peer writes seconds
					// of UTC, from which gotwamp takes the TAI offset of the
					// host when it is known.
					for _, res := range results {
						r, tai := res.Record, sum.Timestamps.TAIOffset
						forward, reverse := r.T2.Add(tai).Sub(r.T1), r.T4.Sub(r.T3.Add(tai))
						for name, d := range map[string]time.Duration{"forward": forward, "reflector": r.T3.Sub(r.T2), "reverse": reverse} {
							// PTPv2 truncates to 1 ns, and NTP to less.
							if d < -time.Microsecond || d > 20*time.Millisecond {
								t.Fatalf("%s delay %v in %+v", name, d, r)
							}
						}
						if r.SenderClock.UnsupportedFormat || r.ReflectorClock.UnsupportedFormat {
							t.Fatalf("gotwamp read %+v", r)
						}
					}
					if sum.RTT.Median <= 0 || sum.RTT.Median > 20*time.Millisecond || sum.ReflectorDelay.Min < 0 {
						t.Errorf("rtt %+v reflector delay %+v", sum.RTT, sum.ReflectorDelay)
					}
				})
			}
		}
	})
}

// RFC 8186 §2.3 and RFC 8762 §4.2.1: the Z bit of gotwamp's Error Estimate and
// the fields beside it, as teaparty reads them. It logs what it returns to the
// sender.
func TestSenderTimestampFormatRead(t *testing.T) {
	const count = 10
	eachFamily(t, func(t *testing.T, loopback netip.Addr) {
		for profile, stamp := range lightOrSTAMP {
			for ptpv2, want := range map[bool]string{false: "Ntp", true: "Ptp"} {
				t.Run(profile+", "+want, func(t *testing.T) {
					addr, log := startTeapartyLogging(t, loopback)
					probed := len(log.String())
					cfg := senderConfig(addr, count)
					cfg.STAMP, cfg.PTPv2Timestamps = stamp, ptpv2
					if !stamp {
						cfg.Padding = wire.STAMPBaseSize - wire.SenderHeaderSize
					}
					sum, _, conn := measure(t, cfg)
					if sum.Received != count || sum.Timestamps.Reflector != sender.TimestampNTP {
						t.Fatalf("sent %d received %d, answered in %v", sum.Sent, sum.Received, sum.Timestamps.Reflector)
					}
					read := teapartySentEstimates(log.String()[probed:])
					sent, _ := conn.Capture()
					if len(read) != count || len(sent) != count {
						t.Fatalf("teaparty read %d Error Estimates of %d packets, want %d:\n%s", len(read), len(sent), count, log)
					}
					for i, p := range sent {
						e := errest.Estimate(binary.BigEndian.Uint16(p.Data[12:]))
						if w := fmt.Sprintf("%d %d %t %s", e.Scale(), e.Multiplier(), e.Synchronized(), want); read[i] != w {
							t.Errorf("packet %d: teaparty read the Error Estimate as %q, want %q", i, read[i], w)
						}
					}
				})
			}
		}
	})
}
