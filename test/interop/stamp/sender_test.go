//go:build interop

package stamp_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
	"github.com/Akkanbe/gotwamp/test/interop/interoptest"
)

// senderConfig is a STAMP run of count packets from the fixed port to
// reflector.
//
//declscope:shared // the tests of the timestamp formats and the sessions send with it too
func senderConfig(reflector netip.AddrPort, count uint32) sender.Config {
	cfg := interoptest.SenderConfig(reflector, senderPort, count)
	cfg.STAMP, cfg.Padding = true, 0
	return cfg
}

// measure runs gotwamp's Session-Sender with cfg on a tapped socket until its
// Count is reached, and returns the summary and the replies along with the
// tap.
//
//declscope:shared // the tests of the timestamp formats and the sessions measure with it too
func measure(t *testing.T, cfg sender.Config) (sender.Summary, []sender.PacketResult, *interoptest.Tap) {
	t.Helper()
	conn := interoptest.ListenSender(t, cfg, cfg.DSCP<<2)
	defer conn.Close() // the next run needs the port
	sum, results := interoptest.Measure(t, cfg, conn)
	return sum, results, conn
}

// reflectorCase is a peer as a reflector in one of its modes.
type reflectorCase struct {
	name  string
	peer  peer
	start func(t *testing.T, loopback netip.Addr) netip.AddrPort
	// stateful peers count their replies from first; the others copy the
	// Sequence Number of the request.
	stateful bool
	first    uint32
	// ttl is that of the replies.
	ttl int
}

// reflectorCases are the reflectors gotwamp's sender runs against. RFC 8762
// §4.3.1 has the count of a stateful reflector start with 0; teaparty's
// starts with 1.
func reflectorCases() []reflectorCase {
	return []reflectorCase{
		{name: "stamp-suite", peer: stampSuite, ttl: 255, start: func(t *testing.T, loopback netip.Addr) netip.AddrPort {
			return startStampSuite(t, loopback)
		}},
		{name: "stamp-suite stateful", peer: stampSuite, stateful: true, ttl: 255, start: func(t *testing.T, loopback netip.Addr) netip.AddrPort {
			return startStampSuite(t, loopback, "--stateful-reflector")
		}},
		{name: "teaparty stateless", peer: teaparty, ttl: 64, start: func(t *testing.T, loopback netip.Addr) netip.AddrPort {
			return startTeaparty(t, loopback, true)
		}},
		{name: "teaparty", peer: teaparty, stateful: true, first: 1, ttl: 64, start: func(t *testing.T, loopback netip.Addr) netip.AddrPort {
			return startTeaparty(t, loopback, false)
		}},
	}
}

// sequence is the Sequence Number r gives the reply to request seq of a new
// session in which nothing is lost.
func (r reflectorCase) sequence(seq uint32) uint32 {
	if r.stateful {
		return r.first + seq
	}
	return seq
}

// checkMeasured checks a run in which r answered every packet.
func checkMeasured(t *testing.T, r reflectorCase, sum sender.Summary) {
	t.Helper()
	if sum.Received != sum.Sent || sum.Lost+sum.DupForward+sum.DupReverse+sum.Reordered != 0 || sum.Malformed+sum.ForeignSource+sum.Stray+sum.Late != 0 {
		t.Errorf("sent %d received %d lost %d dup %d/%d reordered %d malformed %d foreign %d stray %d late %d",
			sum.Sent, sum.Received, sum.Lost, sum.DupForward, sum.DupReverse, sum.Reordered, sum.Malformed, sum.ForeignSource, sum.Stray, sum.Late)
	}
	if sum.RTT.Median <= 0 || sum.RTT.Median > 20*time.Millisecond || sum.ReflectorDelay.Min < 0 {
		t.Errorf("rtt %+v reflector delay %+v", sum.RTT, sum.ReflectorDelay)
	}
	// gotwamp takes 255 for the TTL a reply was sent with (RFC 5357 §4.2.1):
	// a peer that sends another one shows as hops.
	if sum.ForwardHops.Max != 0 || int(sum.ReverseHops.Min) != 255-r.ttl || int(sum.ReverseHops.Max) != 255-r.ttl {
		t.Errorf("hops forward %+v reverse %+v on loopback with replies of TTL %d", sum.ForwardHops, sum.ReverseHops, r.ttl)
	}
}

// checkReply checks the octets of the reply of r to one request, which was
// sent with ttl, against RFC 8762 §4.3.1 and RFC 8972 §3 and §4.
func checkReply(t *testing.T, r reflectorCase, req, rep interoptest.Datagram, ttl int) {
	t.Helper()
	q, p := req.Data, rep.Data
	if len(p) != len(q) || len(p) < wire.STAMPBaseSize {
		t.Fatalf("reply of %d octets to a request of %d", len(p), len(q))
	}
	for _, f := range []struct {
		name      string
		got, want []byte
	}{
		{"Sequence Number", p[0:4], binary.BigEndian.AppendUint32(nil, r.sequence(req.SenderSeq(0)))},
		// S = 0, NTP, Scale 0, Multiplier 1: the constant of both peers.
		{"Error Estimate", p[12:14], []byte{0x00, 0x01}},
		{"SSID", p[14:16], q[14:16]},
		{"Session-Sender Sequence Number", p[24:28], q[0:4]},
		{"Session-Sender Timestamp", p[28:36], q[4:12]},
		{"Session-Sender Error Estimate", p[36:38], q[12:14]},
		{"MBZ at 38", p[38:40], []byte{0, 0}},
		{"Session-Sender TTL", p[40:41], []byte{byte(ttl)}},
		{"MBZ at 41", p[41:44], []byte{0, 0, 0}},
	} {
		if !bytes.Equal(f.got, f.want) {
			t.Errorf("%s = % x, want % x", f.name, f.got, f.want)
		}
	}
	// Neither peer copies the DSCP: their replies are Best Effort.
	if rep.TTL != r.ttl || rep.TOS != 0 {
		t.Errorf("reply with TTL %d TOS %d, want %d and 0", rep.TTL, rep.TOS, r.ttl)
	}
	if len(q) == wire.STAMPBaseSize {
		return
	}
	// The peers understand the Extra Padding TLV: they clear the U flag
	// gotwamp set, and return the rest as it was.
	if q[wire.STAMPBaseSize] != wire.TLVUnrecognized || p[wire.STAMPBaseSize] != 0 {
		t.Errorf("TLV flags %#02x answered with %#02x", q[wire.STAMPBaseSize], p[wire.STAMPBaseSize])
	}
	if !bytes.Equal(p[wire.STAMPBaseSize+1:], q[wire.STAMPBaseSize+1:]) {
		t.Errorf("the Extra Padding TLV % x came back as % x", q[wire.STAMPBaseSize:], p[wire.STAMPBaseSize:])
	}
}

// I-13: gotwamp --light --stamp → STAMP reflector.
func TestGotwampToReflector(t *testing.T) {
	const count = 50
	cases := []struct {
		name string
		edit func(cfg *sender.Config)
	}{
		{"base", func(*sender.Config) {}},
		{"ssid", func(cfg *sender.Config) { cfg.SSID = 0x1234 }},
		// Random octets tell padding that is returned from zeros.
		{"ssid, extra padding 30", func(cfg *sender.Config) {
			cfg.SSID, cfg.Padding, cfg.PaddingFill = 0xffff, 30, sender.PaddingRandom
		}},
		{"largest, extra padding 1428", func(cfg *sender.Config) { cfg.Padding = 1428 }},
		{"dscp ef, ttl 64", func(cfg *sender.Config) { cfg.DSCP, cfg.TTL = 46, 64 }},
		// The peers read the Z bit, and answer in NTP all the same.
		{"ptpv2", func(cfg *sender.Config) { cfg.PTPv2Timestamps = true }},
	}
	eachFamily(t, func(t *testing.T, loopback netip.Addr) {
		for _, r := range reflectorCases() {
			t.Run(r.name, func(t *testing.T) {
				for _, c := range cases {
					t.Run(c.name, func(t *testing.T) {
						cfg := senderConfig(r.start(t, loopback), count)
						cfg.StatelessReflector = !r.stateful
						c.edit(&cfg)
						sum, results, conn := measure(t, cfg)
						checkMeasured(t, r, sum)
						sent := sender.TimestampNTP
						if cfg.PTPv2Timestamps {
							sent = sender.TimestampPTPv2
						}
						if f := sum.Timestamps; f.Sender != sent || f.Reflector != sender.TimestampNTP {
							t.Errorf("timestamps sent in %v and answered in %v", f.Sender, f.Reflector)
						}
						requests, replies := conn.Capture()
						for _, p := range interoptest.MatchReplies(t, requests, replies, count) {
							if q := p[0].Data; len(q) != wire.STAMPBaseSize+cfg.Padding || wire.STAMPSSID(q) != cfg.SSID {
								t.Fatalf("request of %d octets with SSID %#04x", len(q), wire.STAMPSSID(q))
							}
							checkReply(t, r, p[0], p[1], cfg.TTL)
						}
						for _, res := range results {
							if res.Record.ReflectorSeq != r.sequence(res.Record.SenderSeq) || int(res.Record.SenderTTL) != cfg.TTL {
								t.Fatalf("gotwamp read %+v", res.Record)
							}
						}
						// The captures of a stateless peer differ in the
						// Sequence Number only.
						if r.stateful {
							save(t, conn, r.peer)
						}
						t.Logf("rtt min/median/max %v/%v/%v", sum.RTT.Min, sum.RTT.Median, sum.RTT.Max)
					})
				}
			})
		}
	})
}

// I-13 with the TLVs of RFC 8972: gotwamp asks with each, and the peers answer
// all they know. teaparty has no handler for Direct Measurement, and leaves
// the ports of the Location TLV and its destination address zero. Over IPv6 its
// handler of that TLV panics ("Ipv6 is not yet supported"), and no packet that
// has one is answered.
func TestGotwampTLVs(t *testing.T) {
	const (
		count     = 20
		dscp      = 46
		replyDSCP = 10
	)
	cases := []struct {
		name    string
		types   []wire.TLVType
		padding int
	}{
		{"location", []wire.TLVType{wire.TLVLocation}, 0},
		{"timestamp information", []wire.TLVType{wire.TLVTimestampInformation}, 0},
		{"class of service", []wire.TLVType{wire.TLVClassOfService}, 0},
		{"direct measurement", []wire.TLVType{wire.TLVDirectMeasurement}, 0},
		{"follow-up telemetry", []wire.TLVType{wire.TLVFollowUpTelemetry}, 0},
		{"all, extra padding 12", wire.RequestTLVs, 12},
	}
	eachFamily(t, func(t *testing.T, loopback netip.Addr) {
		for _, r := range reflectorCases() {
			t.Run(r.name, func(t *testing.T) {
				for _, c := range cases {
					t.Run(c.name, func(t *testing.T) {
						cfg := senderConfig(r.start(t, loopback), count)
						cfg.StatelessReflector, cfg.SSID, cfg.DSCP, cfg.Padding = !r.stateful, 0x1234, dscp, c.padding
						cfg.STAMPTLVs = wire.TLVRequest{Types: c.types, ReplyDSCP: replyDSCP}
						sum, results, conn := measure(t, cfg)
						if r.peer == teaparty && loopback.Is6() && slices.Contains(c.types, wire.TLVLocation) {
							if sum.Lost != count || len(results) != 0 {
								t.Errorf("lost %d of %d, want none answered", sum.Lost, count)
							}
							return
						}
						checkMeasured(t, r, sum)
						if len(results) != count {
							t.Fatalf("%d results", len(results))
						}
						s := sum.STAMP
						for i, typ := range c.types {
							want := sender.STAMPTLVCount{Type: typ, Answered: count}
							if r.peer == teaparty && typ == wire.TLVDirectMeasurement {
								want.Answered, want.NotUnderstood = 0, count
							}
							if s.TLVs[i] != want {
								t.Errorf("%+v, want %+v", s.TLVs[i], want)
							}
							if want.Answered > 0 {
								checkPeerTLV(t, r, typ, cfg, results)
							}
						}
						if s.SSIDNotReturned+s.LocationChanges+s.ReplyDSCPRefused+s.ReplyDSCPRemarked != 0 {
							t.Errorf("%+v", s)
						}
						if r.stateful {
							save(t, conn, r.peer)
						}
					})
				}
			})
		}
	})
}

// checkPeerTLV checks what gotwamp read from the TLVs typ of r in a run with
// cfg.
func checkPeerTLV(t *testing.T, r reflectorCase, typ wire.TLVType, cfg sender.Config, results []sender.PacketResult) {
	t.Helper()
	for i, res := range results {
		s := res.STAMP
		switch typ {
		case wire.TLVLocation:
			want := wire.Location{Source: cfg.Source.Addr()}
			if r.peer == stampSuite {
				want.Destination, want.DestinationPort, want.SourcePort = cfg.Target.Addr(), cfg.Target.Port(), cfg.Source.Port()
			}
			if l := s.Location; l.Source != want.Source || l.SourcePort != want.SourcePort || l.Destination != want.Destination || l.DestinationPort != want.DestinationPort {
				t.Errorf("reply %d: location %+v, want %+v", i, *l, want)
			}
		case wire.TLVTimestampInformation:
			if s.Timestamps.MethodIn != wire.TimestampSWLocal || s.Timestamps.MethodOut != wire.TimestampSWLocal {
				t.Errorf("reply %d: timestamp information %+v", i, s.Timestamps)
			}
		case wire.TLVClassOfService:
			// Both peers send the reply with the DSCP asked for.
			if s.ClassOfService.DSCP2 != uint8(cfg.DSCP) || !res.Record.HasDSCPECN || res.TOS != int(cfg.STAMPTLVs.ReplyDSCP)<<2 {
				t.Errorf("reply %d: class of service %+v, reply with TOS %d", i, s.ClassOfService, res.TOS)
			}
		case wire.TLVDirectMeasurement:
			if s.DirectMeasurement.SenderTx != res.Record.SenderSeq+1 {
				t.Errorf("reply %d: counters %+v to packet %d", i, s.DirectMeasurement, res.Record.SenderSeq)
			}
		case wire.TLVFollowUpTelemetry:
			if u := s.FollowUp; r.stateful && i > 0 && (u == nil || u.ReflectorSeq != results[i-1].Record.ReflectorSeq || u.SentAt.Sub(results[i-1].Record.T3).Abs() > time.Second) {
				t.Errorf("reply %d: follow-up %+v after %+v", i, u, results[i-1].Record)
			}
		}
	}
}

// An Extra Padding TLV without a value, gotwamp's padding 4, is answered by
// stamp-suite. teaparty takes a Length of 0 for malformed, and drops the
// packet instead of returning it with the M flag as RFC 8972 §4 asks for.
func TestEmptyExtraPadding(t *testing.T) {
	const count = 10
	eachFamily(t, func(t *testing.T, loopback netip.Addr) {
		for _, r := range reflectorCases() {
			t.Run(r.name, func(t *testing.T) {
				cfg := senderConfig(r.start(t, loopback), count)
				cfg.Padding, cfg.StatelessReflector = 4, !r.stateful
				sum, _, conn := measure(t, cfg)
				requests, replies := conn.Capture()
				if r.peer == teaparty {
					if sum.Lost != count || len(replies) != 0 {
						t.Errorf("lost %d with %d replies captured, want none answered", sum.Lost, len(replies))
					}
					return
				}
				checkMeasured(t, r, sum)
				for _, p := range interoptest.MatchReplies(t, requests, replies, count) {
					checkReply(t, r, p[0], p[1], cfg.TTL)
				}
			})
		}
	})
}

// A sender of TWAMP Light without STAMP meets a STAMP reflector. RFC 8762
// §4.6 has it answer packets shorter than its base packet with the base
// packet; teaparty drops them.
func TestLightToReflector(t *testing.T) {
	const count = 10
	cases := []struct {
		name    string
		padding int
		fill    sender.PaddingFill
		// The octets of a reply, 0 for none.
		stampSuite, teaparty int
	}{
		{"padding 0", 0, sender.PaddingZero, 44, 0},
		{"padding 27", 27, sender.PaddingZero, 44, 0},
		{"padding 30", 30, sender.PaddingZero, 44, 44},
		// teaparty requires the octets a STAMP sender leaves zero to be so,
		// though RFC 8762 §4.2.1 has the receiver ignore them.
		{"padding 30, random", 30, sender.PaddingRandom, 44, 0},
		// 70 octets of zeros after the base: no TLV of a STAMP sender.
		{"padding 100", 100, sender.PaddingZero, 114, 0},
	}
	eachFamily(t, func(t *testing.T, loopback netip.Addr) {
		for _, r := range reflectorCases() {
			t.Run(r.name, func(t *testing.T) {
				addr := r.start(t, loopback)
				for _, c := range cases {
					t.Run(c.name, func(t *testing.T) {
						cfg := senderConfig(addr, count)
						cfg.STAMP, cfg.Padding, cfg.PaddingFill = false, c.padding, c.fill
						cfg.StatelessReflector = !r.stateful
						sum, _, conn := measure(t, cfg)
						want := c.stampSuite
						if r.peer == teaparty {
							want = c.teaparty
						}
						_, replies := conn.Capture()
						if want == 0 {
							if sum.Lost != count || len(replies) != 0 {
								t.Errorf("lost %d with %d replies captured, want none answered", sum.Lost, len(replies))
							}
							return
						}
						checkMeasured(t, r, sum)
						for i, rep := range replies {
							if len(rep.Data) != want {
								t.Fatalf("reply %d has %d octets, want %d", i, len(rep.Data), want)
							}
						}
					})
				}
			})
		}
	})
}

// A stateful reflector tells on which way a packet was lost, once a window
// without loss gave the number it counts from. With a stateless one gotwamp
// must not claim to know, whether it was told so or not.
func TestLossDirections(t *testing.T) {
	const perWindow = 20
	eachFamily(t, func(t *testing.T, loopback netip.Addr) {
		for _, r := range reflectorCases() {
			for _, told := range []bool{false, true} {
				if r.stateful && told {
					continue
				}
				name := r.name
				if told {
					name += ", copy_sender"
				}
				t.Run(name, func(t *testing.T) {
					cfg := senderConfig(r.start(t, loopback), 0)
					cfg.Window = perWindow * cfg.Interval
					cfg.StatelessReflector = told
					conn := interoptest.ListenSender(t, cfg, cfg.DSCP<<2)
					conn.LoseSent = func(d interoptest.Datagram) bool {
						seq := d.SenderSeq(0)
						return seq == perWindow+3 || seq == perWindow+7
					}
					conn.LoseReceived = func(d interoptest.Datagram) bool { return d.SenderSeq(24) == perWindow+11 }

					ctx, cancel := context.WithCancel(t.Context())
					defer cancel()
					// The window that waits for its lost packets ends after
					// the ones that follow it.
					windows := map[int]sender.Summary{}
					s, err := sender.New(cfg, sender.WithConn(conn), sender.WithHooks(sender.Hooks{
						Summary: func(sum sender.Summary) {
							if !sum.Aborted {
								windows[sum.Window] = sum
							}
							if _, ok := windows[1]; ok {
								cancel()
							}
						},
					}))
					if err != nil {
						t.Fatal(err)
					}
					defer s.Close()
					if _, err := s.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
						t.Fatal(err)
					}
					for i, lost := range []uint64{0, 3, 0} {
						if w := windows[i]; w.Sent != perWindow || w.Lost != lost || w.Received != perWindow-lost {
							t.Errorf("window %d: sent %d received %d lost %d, want %d lost", i, w.Sent, w.Received, w.Lost, lost)
						}
					}
					w := windows[1]
					forward, reverse := uint64(0), uint64(0)
					if r.stateful {
						forward, reverse = 2, 1
					}
					if w.LossSplitValid != r.stateful || w.LostForward != forward || w.LostReverse != reverse {
						t.Errorf("split valid %v forward %d reverse %d, want %v %d %d",
							w.LossSplitValid, w.LostForward, w.LostReverse, r.stateful, forward, reverse)
					}
				})
			}
		}
	})
}

// authCase is a peer as a reflector with authKey.
type authCase struct {
	reflectorCase
	// open is the unauthenticated mode, with the key for the HMAC TLV.
	open bool
}

// authCases are the reflectors gotwamp's authenticated sender runs against.
// teaparty finds a session key only when it was given the session before, over
// a REST API that knows IPv4 only. Without one its key is a single zero
// octet, and it neither checks nor fills an HMAC TLV.
func authCases(loopback netip.Addr) []authCase {
	cases := []authCase{
		{reflectorCase{name: "stamp-suite", peer: stampSuite, ttl: 255, start: func(t *testing.T, loopback netip.Addr) netip.AddrPort {
			return startStampSuiteAuthenticated(t, loopback, []byte(authKey))
		}}, false},
		{reflectorCase{name: "stamp-suite stateful", peer: stampSuite, stateful: true, ttl: 255, start: func(t *testing.T, loopback netip.Addr) netip.AddrPort {
			return startStampSuiteAuthenticated(t, loopback, []byte(authKey), "--stateful-reflector")
		}}, false},
		{reflectorCase{name: "stamp-suite unauthenticated", peer: stampSuite, stateful: true, ttl: 255, start: func(t *testing.T, loopback netip.Addr) netip.AddrPort {
			return startStampSuite(t, loopback, "--stateful-reflector", "--hmac-key", hex.EncodeToString([]byte(authKey)), "--verify-tlv-hmac")
		}}, true},
	}
	if loopback.Is4() {
		start := func(t *testing.T, loopback netip.Addr) netip.AddrPort {
			addr := startTeaparty(t, loopback, false)
			provisionTeaparty(t, netip.AddrPortFrom(loopback, senderPort), authSSID, authKey)
			return addr
		}
		cases = append(cases,
			authCase{reflectorCase{name: "teaparty", peer: teaparty, stateful: true, first: 1, ttl: 64, start: start}, false},
			authCase{reflectorCase{name: "teaparty unauthenticated", peer: teaparty, stateful: true, first: 1, ttl: 64, start: start}, true},
		)
	}
	return cases
}

// authConfig is senderConfig with the key, in the mode of r.
func (r authCase) authConfig(addr netip.AddrPort, count uint32) sender.Config {
	cfg := senderConfig(addr, count)
	cfg.STAMPAuthenticated, cfg.STAMPKey, cfg.SSID, cfg.StatelessReflector = !r.open, []byte(authKey), authSSID, !r.stateful
	return cfg
}

// I-13 in the authenticated mode, and with the HMAC TLV in either mode: the
// peers verify what gotwamp sends, and gotwamp what they answer.
func TestGotwampAuthenticated(t *testing.T) {
	const count = 20
	cases := []struct {
		name    string
		padding int
		tlvs    wire.TLVRequest
	}{
		{"base", 0, wire.TLVRequest{}},
		{"extra padding 30", 30, wire.TLVRequest{}},
		{"hmac tlv", 0, wire.TLVRequest{HMAC: true}},
		{"all tlvs", 0, wire.TLVRequest{Types: wire.RequestTLVs, ReplyDSCP: 10, HMAC: true}},
		// stamp-suite puts the Extra Padding TLV in front of the HMAC TLV of
		// its reply, teaparty leaves it behind it.
		{"all tlvs, extra padding 12", 12, wire.TLVRequest{Types: wire.RequestTLVs, ReplyDSCP: 10, HMAC: true}},
	}
	eachFamily(t, func(t *testing.T, loopback netip.Addr) {
		for _, r := range authCases(loopback) {
			t.Run(r.name, func(t *testing.T) {
				for _, c := range cases {
					if r.open && !c.tlvs.HMAC {
						continue // the cases of the other tests
					}
					t.Run(c.name, func(t *testing.T) {
						cfg := r.authConfig(r.start(t, loopback), count)
						cfg.Padding, cfg.STAMPTLVs = c.padding, c.tlvs
						sum, results, conn := measure(t, cfg)
						checkMeasured(t, r.reflectorCase, sum)
						if sum.AuthFailed != 0 || sum.STAMP.Authenticated == r.open || len(results) != count {
							t.Errorf("%d failed their HMAC, authenticated %v, %d results", sum.AuthFailed, sum.STAMP.Authenticated, len(results))
						}
						requests, replies := conn.Capture()
						if !r.open {
							if len(requests) != count || len(replies) != count {
								t.Fatalf("captured %d requests and %d replies", len(requests), len(replies))
							}
							for i := range requests {
								checkAuthenticated(t, requests[i], replies[i], r.sequence(uint32(i)))
							}
						}
						want := slices.Clone(c.tlvs.Types)
						if c.tlvs.HMAC {
							want = append(want, wire.TLVHMAC)
						}
						if c.padding > 0 {
							want = append(want, wire.TLVExtraPadding)
						}
						if len(sum.STAMP.TLVs) != len(want) {
							t.Fatalf("%+v, want %v", sum.STAMP.TLVs, want)
						}
						for i, typ := range want {
							w := sender.STAMPTLVCount{Type: typ, Answered: count}
							if r.peer == teaparty && typ == wire.TLVDirectMeasurement {
								w.Answered, w.NotUnderstood = 0, count
							}
							if sum.STAMP.TLVs[i] != w {
								t.Errorf("%+v, want %+v", sum.STAMP.TLVs[i], w)
							}
							if w.Answered > 0 {
								checkPeerTLV(t, r.reflectorCase, typ, cfg, results)
							}
						}
						// The captures of a stateless peer differ in the
						// Sequence Number only.
						if r.stateful {
							save(t, conn, r.peer)
						}
					})
				}
			})
		}
	})
}

// With another key the peers answer nothing in the authenticated mode, and
// what they say about the TLVs in the other counts as not verified.
func TestGotwampWrongKey(t *testing.T) {
	const count = 10
	eachFamily(t, func(t *testing.T, loopback netip.Addr) {
		for _, r := range authCases(loopback) {
			t.Run(r.name, func(t *testing.T) {
				cfg := r.authConfig(r.start(t, loopback), count)
				cfg.STAMPKey = []byte(otherAuthKey)
				cfg.STAMPTLVs = wire.TLVRequest{Types: []wire.TLVType{wire.TLVTimestampInformation}, HMAC: true}
				sum, _, conn := measure(t, cfg)
				if !r.open {
					if _, replies := conn.Capture(); sum.Lost != count || len(replies) != 0 {
						t.Errorf("lost %d with %d replies captured, want none answered", sum.Lost, len(replies))
					}
					return
				}
				checkMeasured(t, r.reflectorCase, sum)
				for _, tlv := range sum.STAMP.TLVs {
					if tlv.NotVerified != count {
						t.Errorf("%+v, want none verified", tlv)
					}
				}
			})
		}
	})
}

// stamp-suite without a key returns the TLVs beside an HMAC TLV with the I
// flag. teaparty without a session key processes them and leaves the HMAC of
// the request, which is no longer right. gotwamp takes nothing from either.
func TestGotwampHMACWithoutKey(t *testing.T) {
	const count = 10
	eachFamily(t, func(t *testing.T, loopback netip.Addr) {
		for _, r := range reflectorCases() {
			t.Run(r.name, func(t *testing.T) {
				cfg := authCase{r, true}.authConfig(r.start(t, loopback), count)
				cfg.STAMPTLVs = wire.TLVRequest{Types: []wire.TLVType{wire.TLVClassOfService}, HMAC: true}
				sum, _, _ := measure(t, cfg)
				checkMeasured(t, r, sum)
				for _, tlv := range sum.STAMP.TLVs {
					if tlv.NotVerified != count {
						t.Errorf("%+v, want none verified", tlv)
					}
				}
			})
		}
	})
}
