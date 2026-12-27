//go:build interop

package stamp_test

import (
	"bytes"
	"encoding/binary"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/reflector"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
	"github.com/Akkanbe/gotwamp/internal/twamp/errest"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// startGotwampd runs gotwampd's Light reflector with cfg on a tapped socket at
// loopback until the test ends.
func startGotwampd(t *testing.T, loopback netip.Addr, cfg reflector.Config) (*reflector.Light, *tap) {
	t.Helper()
	cfg.Listeners = []netip.AddrPort{netip.AddrPortFrom(loopback, reflectorPort)}
	var conn *tap
	l, err := reflector.ListenLight(cfg, reflector.Deps{
		Listen: func(network string, local netip.AddrPort, opts tstamp.Options) (tstamp.Conn, error) {
			var err error
			conn, err = listenTap(network, local, opts)
			return conn, err
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- l.Serve(t.Context()) }()
	t.Cleanup(func() {
		_ = l.Close()
		if err := <-done; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})
	return l, conn
}

// checkReflected checks that l received count packets and answered each of
// them. It counts a reply after sending it, so the peer may have it first.
func checkReflected(t *testing.T, l *reflector.Light, count uint64) {
	t.Helper()
	n := l.Status().Counters
	for deadline := time.Now().Add(2 * time.Second); n.Reflected < count && time.Now().Before(deadline); n = l.Status().Counters {
		time.Sleep(10 * time.Millisecond)
	}
	if n.Received != count || n.Reflected != count {
		t.Errorf("gotwampd counted %+v, want %d packets answered", n, count)
	}
}

// lightCase is a setting of gotwampd's Light reflector. The STAMP senders are
// answered with light.stamp and without it, by the TWAMP Light reflector.
type lightCase struct {
	name string
	cfg  reflector.Config
}

// lightCases are the settings both peers run against.
func lightCases() []lightCase {
	return []lightCase{
		{"light.stamp", reflector.Config{STAMP: true}},
		{"light.stamp, copy_sender", reflector.Config{STAMP: true, Sequence: reflector.SequenceCopySender}},
		{"twamp light", reflector.Config{}},
	}
}

// sequence is the Sequence Number of gotwampd's reply number i of a flow, to
// the request numbered seq.
func (c lightCase) sequence(i int, seq uint32) uint32 {
	if c.cfg.Sequence == reflector.SequenceCopySender {
		return seq
	}
	return uint32(i)
}

// captured reports whether the exchanges with c are worth a file: a capture of
// copy_sender differs from the others in the Sequence Number only.
func (c lightCase) captured() bool {
	return c.cfg.Sequence != reflector.SequenceCopySender
}

// checkAnswer checks the octets of gotwampd's reply number i to a request
// that arrived with ttl.
func checkAnswer(t *testing.T, c lightCase, i int, req, rep datagram, ttl int) {
	t.Helper()
	q, p := req.data, rep.data
	if len(q) < wire.STAMPBaseSize || len(p) != len(q) {
		t.Fatalf("reply of %d octets to a request of %d", len(p), len(q))
	}
	ssid := []byte{0, 0} // MBZ to TWAMP Light
	if c.cfg.STAMP {
		ssid = q[14:16]
	}
	for _, f := range []struct {
		name      string
		got, want []byte
	}{
		{"Sequence Number", p[0:4], binary.BigEndian.AppendUint32(nil, c.sequence(i, req.senderSeq(0)))},
		{"SSID", p[14:16], ssid},
		{"Session-Sender Sequence Number", p[24:28], q[0:4]},
		{"Session-Sender Timestamp", p[28:36], q[4:12]},
		{"Session-Sender Error Estimate", p[36:38], q[12:14]},
		{"MBZ at 38", p[38:40], []byte{0, 0}},
		{"Session-Sender TTL", p[40:41], []byte{byte(ttl)}},
	} {
		if !bytes.Equal(f.got, f.want) {
			t.Errorf("%s = % x, want % x", f.name, f.got, f.want)
		}
	}
	if req.ttl != ttl {
		t.Errorf("request with TTL %d, want %d", req.ttl, ttl)
	}
	// STAMP has MBZ at 41, TWAMP Light the start of the request's padding: its
	// octets 14 to 16 with the SSID in them.
	mbz := []byte{0, 0, 0}
	if !c.cfg.STAMP {
		mbz = q[14:17]
	}
	if !bytes.Equal(p[41:44], mbz) {
		t.Errorf("octets 41 to 43 = % x, want % x", p[41:44], mbz)
	}
}

// answerFormat is the timestamp format of a reply as stamp-suite names it, by
// the Z bit.
func answerFormat(rep datagram) (string, errest.Estimate) {
	e := errest.Estimate(binary.BigEndian.Uint16(rep.data[12:]))
	if e.PTP() {
		return "PTP", e
	}
	return "NTP", e
}

// I-12: stamp-suite → gotwampd Light reflector.
func TestStampSuiteToGotwampd(t *testing.T) {
	const count = 50
	cases := []struct {
		name   string
		args   []string
		ssid   uint16
		tlv    string // the type of the TLV sent
		length int    // of the packets
		format string
	}{
		{name: "base", length: 44, format: "NTP"},
		{name: "ssid", args: []string{"--ssid", "4660"}, ssid: 4660, length: 44, format: "NTP"},
		// CMP-24: light.timestamp_format match_sender answers in kind.
		{name: "ptpv2", args: []string{"--clock-source", "PTP"}, length: 44, format: "PTP"},
		{name: "extra padding 64", args: []string{"--ssid", "4660", "--extra-padding", "64"}, ssid: 4660, tlv: "1", length: 112, format: "NTP"},
		{name: "largest", args: []string{"--extra-padding", "1424"}, tlv: "1", length: 1472, format: "NTP"},
	}
	eachFamily(t, func(t *testing.T, loopback netip.Addr) {
		for _, l := range lightCases() {
			for _, c := range cases {
				t.Run(l.name+", "+c.name, func(t *testing.T) {
					light, conn := startGotwampd(t, loopback, l.cfg)
					sum, log := runStampSuite(t, light.Addrs()[0], count, c.args...)
					checkReflected(t, light, count)
					checkStampSuite(t, sum, count)
					if last := sum.Measurements.LastReflectorSequence; last == nil || *last != count-1 {
						t.Errorf("last Sequence Number of the reflector %v, want %d", last, count-1)
					}
					// It prints the TTL of the replies.
					if n := strings.Count(log, " ttl=255 "); n != count {
						t.Errorf("%d replies with ttl=255, want %d:\n%s", n, count, log)
					}
					// gotwampd in TWAMP mode returns zero for the SSID, which
					// the peer notices and accepts (--on-zero-ssid continue).
					if got, want := strings.Contains(log, "returned a zeroed SSID"), c.ssid != 0 && !l.cfg.STAMP; got != want {
						t.Errorf("the peer complains about the SSID: %v, want %v\n%s", got, want, log)
					}

					replies, requests := conn.capture()
					for seq, p := range matchReplies(t, requests, replies, count) {
						if len(p[0].data) != c.length || wire.STAMPSSID(p[0].data) != c.ssid {
							t.Fatalf("request of %d octets with SSID %d", len(p[0].data), wire.STAMPSSID(p[0].data))
						}
						checkAnswer(t, l, int(seq), p[0], p[1], 255)
						if c.tlv == "" || !l.cfg.STAMP {
							continue
						}
						// gotwampd understands Extra Padding: it clears the U
						// flag and returns the rest.
						if !bytes.Equal(p[1].data[wire.STAMPBaseSize+1:], p[0].data[wire.STAMPBaseSize+1:]) || p[1].data[wire.STAMPBaseSize] != 0 {
							t.Fatalf("TLV % x came back as % x", p[0].data[wire.STAMPBaseSize:], p[1].data[wire.STAMPBaseSize:])
						}
					}
					if l.cfg.STAMP && c.tlv != "" {
						seen := sum.Measurements.TLVs.ByType[c.tlv]
						if seen.Observed != count || seen.Flags.Unrecognized != 0 || seen.Flags.Malformed != 0 {
							t.Errorf("the peer read %+v", sum.Measurements.TLVs)
						}
					}

					// What the peer read as our Error Estimate is what we sent.
					format, e := answerFormat(replies[len(replies)-1])
					read := sum.OWD.Clock.LastReflector
					if format != c.format || read.Format != c.format || read.Scale != int(e.Scale()) || read.Multiplier != int(e.Multiplier()) || read.Synchronized != e.Synchronized() {
						t.Errorf("the peer read the Error Estimate %+v, sent %v in %s", read, e, format)
					}
					if l.captured() {
						conn.save(t, stampSuite)
					}
					t.Logf("stamp-suite: rtt min/median/max %.3f/%.3f/%.3f ms", sum.MinRTT, sum.MedianRTT, sum.MaxRTT)
				})
			}
		}
	})
}

// repliedTLVs returns the TLVs after the base packet of a reply.
func repliedTLVs(rep datagram) []wire.TLV {
	var tlvs []wire.TLV
	for t, rest := wire.NextTLV(rep.data[wire.STAMPBaseSize:]); t != nil; t, rest = wire.NextTLV(rest) {
		tlvs = append(tlvs, t)
	}
	return tlvs
}

// checkTLV checks one TLV of gotwampd's reply number i, from its reflector at
// addr, to a request that arrived with the TOS octet tos. prev is the reply
// before, if any.
func checkTLV(t *testing.T, typ wire.TLVType, tlv wire.TLV, i int, addr netip.AddrPort, tos int, prev *datagram) {
	t.Helper()
	if tlv.Type() != typ || tlv.Flags() != 0 {
		t.Fatalf("reply %d: TLV %v with flags %#02x, want %v processed", i, tlv.Type(), tlv.Flags(), typ)
	}
	switch typ {
	case wire.TLVLocation:
		l := tlv.Location()
		if l.Destination != addr.Addr() || l.DestinationPort != addr.Port() || l.Source != addr.Addr() || l.SourcePort != peerSenderPort || l.SourceMAC != nil {
			t.Errorf("reply %d: location %+v", i, l)
		}
	case wire.TLVTimestampInformation:
		if info := tlv.TimestampInfo(); info.MethodIn != wire.TimestampSWLocal || info.MethodOut != wire.TimestampSWLocal || info.SyncIn != info.SyncOut {
			t.Errorf("reply %d: timestamp information %+v", i, info)
		}
	case wire.TLVClassOfService:
		if c := tlv.ClassOfService(); int(c.DSCP2)<<2|int(c.ECN) != tos || c.RP != 0 {
			t.Errorf("reply %d: class of service %+v, want TOS %d", i, c, tos)
		}
	case wire.TLVDirectMeasurement:
		if d := tlv.DirectMeasurement(); d.ReflectorRx != uint32(i+1) || d.ReflectorTx != uint32(i+1) {
			t.Errorf("reply %d: counters %+v", i, d)
		}
	case wire.TLVFollowUpTelemetry:
		u := tlv.FollowUp()
		if prev == nil {
			if u != (wire.FollowUp{}) {
				t.Errorf("follow-up %+v in the first reply", u)
			}
			return
		}
		// What it reports is the Timestamp of the reply before.
		if u.Seq != binary.BigEndian.Uint32(prev.data) || uint64(u.Timestamp) != binary.BigEndian.Uint64(prev.data[4:]) || u.Method != wire.TimestampSWLocal {
			t.Errorf("reply %d: follow-up %+v after % x", i, u, prev.data[:12])
		}
	}
}

// gotwampd processes the TLVs of stamp-suite, and marks one whose Length is
// wrong; the measurement goes on.
func TestStampSuiteTLVs(t *testing.T) {
	const count = 10
	cases := []struct {
		name      string
		args      []string
		types     []wire.TLVType
		malformed bool
	}{
		{"timestamp information, direct measurement", []string{"--timestamp-info", "--direct-measurement"}, []wire.TLVType{wire.TLVTimestampInformation, wire.TLVDirectMeasurement}, false},
		{"class of service", []string{"--cos", "--dscp", "46"}, []wire.TLVType{wire.TLVClassOfService}, false},
		{"location, follow-up telemetry", []string{"--location", "--follow-up-telemetry"}, []wire.TLVType{wire.TLVLocation, wire.TLVFollowUpTelemetry}, false},
		{"bad length", []string{"--malformed", "bad-length"}, []wire.TLVType{wire.TLVExtraPadding}, true},
	}
	eachFamily(t, func(t *testing.T, loopback netip.Addr) {
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				light, conn := startGotwampd(t, loopback, reflector.Config{STAMP: true})
				sum, log := runStampSuite(t, light.Addrs()[0], count, c.args...)
				checkReflected(t, light, count)
				checkStampSuite(t, sum, count)
				if n := len(sum.Measurements.TLVs.ByType); n != len(c.types) {
					t.Errorf("the peer read %d types of TLV, want %v", n, c.types)
				}
				flagged := 0
				if c.malformed {
					flagged = count
				}
				for _, typ := range c.types {
					seen := sum.Measurements.TLVs.ByType[strconv.Itoa(int(typ))]
					if seen.Observed != count || seen.Flags.Unrecognized != flagged || seen.Flags.Malformed != flagged {
						t.Errorf("TLV %v: the peer read %+v\n%s", typ, seen, log)
					}
				}
				replies, requests := conn.capture()
				for i, rep := range replies {
					tlvs := repliedTLVs(rep)
					if len(tlvs) != len(c.types) {
						t.Fatalf("reply %d has %d TLVs, want %v", i, len(tlvs), c.types)
					}
					if c.malformed {
						if f := tlvs[0].Flags(); f != wire.TLVUnrecognized|wire.TLVMalformed {
							t.Errorf("reply %d: flags %#02x", i, f)
						}
						continue
					}
					var prev *datagram
					if i > 0 {
						prev = &replies[i-1]
					}
					for j, typ := range c.types {
						checkTLV(t, typ, tlvs[j], i, light.Addrs()[0], requests[i].tos, prev)
					}
				}
				conn.save(t, stampSuite)
			})
		}
	})
}

// RFC 8972 §3: the SSID tells the sessions of one address and port apart. Two
// runs of stamp-suite from the same port are two sessions of gotwampd, each
// with Sequence Numbers and counters from the start.
func TestSessionsBySSID(t *testing.T) {
	const count = 10
	eachFamily(t, func(t *testing.T, loopback netip.Addr) {
		light, _ := startGotwampd(t, loopback, reflector.Config{STAMP: true})
		for _, ssid := range []string{"1", "2"} {
			sum, _ := runStampSuite(t, light.Addrs()[0], count, "--ssid", ssid, "--direct-measurement")
			checkStampSuite(t, sum, count)
			if last := sum.Measurements.LastReflectorSequence; last == nil || *last != count-1 {
				t.Errorf("SSID %s: last Sequence Number of the reflector %v, want %d", ssid, last, count-1)
			}
		}
		checkReflected(t, light, 2*count)
		flows := light.Flows()
		if len(flows) != 2 || flows[0].SSID+flows[1].SSID != 3 || flows[0].Received != count || flows[1].Received != count || flows[0].Source != flows[1].Source {
			t.Errorf("flows %+v, want two from the same address and port", flows)
		}
	})
}

// gotwamp has no authenticated mode of STAMP. It cannot tell such a packet
// from an unauthenticated one with TLVs, and answers in the unauthenticated
// format, which both peers refuse: the sender measures nothing.
func TestAuthenticatedSenders(t *testing.T) {
	const count = 10
	eachFamily(t, func(t *testing.T, loopback netip.Addr) {
		for _, l := range lightCases() {
			t.Run(l.name, func(t *testing.T) {
				light, _ := startGotwampd(t, loopback, l.cfg)
				sum, log := runStampSuite(t, light.Addrs()[0], count, "--auth-mode", "A", "--hmac-key", "000102030405060708090a0b0c0d0e0f")
				checkReflected(t, light, count)
				if sum.Sent != count || sum.Received != 0 || !strings.Contains(log, "HMAC verification failed") {
					t.Errorf("stamp-suite received %d of %d:\n%s", sum.Received, sum.Sent, log)
				}
				r, ok := runTeaparty(t, light.Addrs()[0], []string{"--authenticated", "0123456789abcdef"}, nil)
				if !ok || r.accepted || r.received != 112 {
					t.Errorf("teaparty: %+v, want a reply of 112 octets it refuses", r)
				}
			})
		}
	})
}

// I-12: teaparty → gotwampd Light reflector. teaparty's sender sends one
// packet and prints what it read from the reply. It computes no RTT.
func TestTeapartyToGotwampd(t *testing.T) {
	const count = 3
	cases := []struct {
		name          string
		options, tlvs []string
		ssid          uint16
		length        int
		ttl, tos      int
		flags         string         // what it prints for a TLV
		types         []wire.TLVType // of the TLVs gotwampd processes
	}{
		{name: "base", length: 44, ttl: 64},
		{name: "ssid", options: []string{"--ssid", "0x1234"}, ssid: 0x1234, length: 44, ttl: 64},
		{name: "dscp ef, ttl 255", options: []string{"--dscp", "ef", "--ttl", "255"}, length: 44, ttl: 255, tos: 46 << 2},
		{name: "extra padding 64", options: []string{"--ssid", "0x1234"}, tlvs: []string{"tlvs", "padding", "-s", "64"}, ssid: 0x1234, length: 112, ttl: 64, flags: "Unrecognized: false, Integrity: true, Malformed: false, length: 64, type: Padding"},
		{name: "class of service", tlvs: []string{"tlvs", "class-of-service"}, length: 52, ttl: 64, flags: "Unrecognized: false, Integrity: true, Malformed: false, length: 4, type: Class of Service", types: []wire.TLVType{wire.TLVClassOfService}},
		{name: "timestamp information", tlvs: []string{"tlvs", "time"}, length: 52, ttl: 64, flags: "Unrecognized: false, Integrity: true, Malformed: false, length: 4, type: Timestamp", types: []wire.TLVType{wire.TLVTimestampInformation}},
		{name: "location", tlvs: []string{"tlvs", "location"}, length: 84, ttl: 64, flags: "Unrecognized: false, Integrity: true, Malformed: false, length: 36, type: Location"},
		{name: "follow-up telemetry", tlvs: []string{"tlvs", "followup"}, length: 64, ttl: 64, flags: "Unrecognized: false, Integrity: true, Malformed: false, length: 16, type: Followup", types: []wire.TLVType{wire.TLVFollowUpTelemetry}},
		// Those that gotwampd does not understand.
		{name: "access report", tlvs: []string{"tlvs", "access-report"}, length: 52, ttl: 64, flags: "Unrecognized: true, Integrity: true, Malformed: false, length: 4, type: Access Report"},
		{name: "hmac", tlvs: []string{"tlvs", "hmac"}, length: 64, ttl: 64, flags: "Unrecognized: true, Integrity: true, Malformed: false, length: 16, type: HMAC"},
		{name: "unassigned type", tlvs: []string{"tlvs", "unrecognized"}, length: 80, ttl: 64, flags: "Unrecognized: true, Integrity: true, Malformed: false, length: 32, type: Unrecognized"},
	}
	eachFamily(t, func(t *testing.T, loopback netip.Addr) {
		for _, l := range lightCases() {
			for _, c := range cases {
				t.Run(l.name+", "+c.name, func(t *testing.T) {
					light, conn := startGotwampd(t, loopback, l.cfg)
					// Without light.stamp the start of the request goes to
					// octets 41 to 43 of the reply. teaparty wants zeros
					// there, and with an SSID they are not.
					refused := !l.cfg.STAMP && c.ssid != 0
					for i := range count {
						r, ok := runTeaparty(t, light.Addrs()[0], c.options, c.tlvs)
						if !ok || r.sent != c.length || r.received != c.length || r.accepted == refused {
							t.Fatalf("teaparty: reply %v %+v, want accepted %v", ok, r, !refused)
						}
						if refused {
							continue
						}
						if r.sequence != l.sequence(i, teapartySequence) || r.ssid != c.ssid || r.senderTTL != c.ttl {
							t.Errorf("teaparty read Sequence Number %d, SSID %#x, Sender TTL %d", r.sequence, r.ssid, r.senderTTL)
						}
						if l.cfg.STAMP && !strings.Contains(r.tlvs, c.flags) {
							t.Errorf("teaparty read the TLVs %s, want %s", r.tlvs, c.flags)
						}
					}
					checkReflected(t, light, count)
					// One packet at a time: the replies are in the order of
					// the requests, which all have the same number.
					replies, requests := conn.capture()
					if len(requests) != count || len(replies) != count {
						t.Fatalf("captured %d requests and %d replies", len(requests), len(replies))
					}
					for i := range count {
						q := requests[i]
						if q.senderSeq(0) != teapartySequence || wire.STAMPSSID(q.data) != c.ssid || q.tos != c.tos {
							t.Errorf("request %d: Sequence Number %d, SSID %#x, TOS %d", i, q.senderSeq(0), wire.STAMPSSID(q.data), q.tos)
						}
						checkAnswer(t, l, i, q, replies[i], c.ttl)
						if !l.cfg.STAMP || !l.captured() {
							continue
						}
						for j, typ := range c.types {
							var prev *datagram
							if i > 0 {
								prev = &replies[i-1]
							}
							checkTLV(t, typ, repliedTLVs(replies[i])[j], i, light.Addrs()[0], q.tos, prev)
						}
					}
					if l.captured() {
						conn.save(t, teaparty)
					}
				})
			}
		}
	})
}

// RFC 8972 §4 has the reflector set the U flag on a TLV it has not
// understood. gotwampd takes octets after the base packet for TLVs only when
// the first one has the flags every sender must set (SPEC §6.7), so a TLV
// that breaks this rule, which teaparty can send, comes back without the
// flag, as if gotwampd had understood it.
func TestTLVWithoutUFlag(t *testing.T) {
	eachFamily(t, func(t *testing.T, loopback netip.Addr) {
		light, conn := startGotwampd(t, loopback, reflector.Config{STAMP: true})
		r, ok := runTeaparty(t, light.Addrs()[0], []string{"--malformed", "bad-flags"}, nil)
		if !ok || !r.accepted || !strings.Contains(r.tlvs, "Unrecognized: false, Integrity: true, Malformed: false") {
			t.Errorf("teaparty: reply %v %+v", ok, r)
		}
		checkReflected(t, light, 1)
		replies, requests := conn.capture()
		if q, p := requests[0].data, replies[0].data; len(q) <= wire.STAMPBaseSize || q[wire.STAMPBaseSize] != 0 || !bytes.Equal(p[wire.STAMPBaseSize:], q[wire.STAMPBaseSize:]) {
			t.Errorf("TLV % x came back as % x", q[wire.STAMPBaseSize:], p[wire.STAMPBaseSize:])
		}
		conn.save(t, teaparty)
	})
}
