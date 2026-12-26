//go:build interop

package stamp_test

import (
	"bytes"
	"encoding/binary"
	"net/netip"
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
						// gotwampd implements no TLV, not even Extra Padding:
						// it returns it with the U flag still set.
						if !bytes.Equal(p[1].data[wire.STAMPBaseSize:], p[0].data[wire.STAMPBaseSize:]) || p[1].data[wire.STAMPBaseSize] != wire.TLVUnrecognized {
							t.Fatalf("TLV % x came back as % x", p[0].data[wire.STAMPBaseSize:], p[1].data[wire.STAMPBaseSize:])
						}
					}
					if l.cfg.STAMP && c.tlv != "" {
						seen := sum.Measurements.TLVs.ByType[c.tlv]
						if seen.Observed != count || seen.Flags.Unrecognized != count || seen.Flags.Malformed != 0 {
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

// gotwampd implements none of the TLVs of RFC 8972. It returns those of
// stamp-suite as they are, with the U flag, and with the M flag where the
// Length is wrong; the measurement goes on.
func TestStampSuiteTLVs(t *testing.T) {
	const count = 10
	cases := []struct {
		name      string
		args      []string
		types     []string
		malformed int
	}{
		{"timestamp information, direct measurement", []string{"--timestamp-info", "--direct-measurement"}, []string{"3", "5"}, 0},
		{"class of service", []string{"--cos", "--dscp", "46"}, []string{"4"}, 0},
		{"location, follow-up telemetry", []string{"--location", "--follow-up-telemetry"}, []string{"2", "7"}, 0},
		{"bad length", []string{"--malformed", "bad-length"}, []string{"1"}, count},
	}
	eachFamily(t, func(t *testing.T, loopback netip.Addr) {
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				light, conn := startGotwampd(t, loopback, reflector.Config{STAMP: true})
				sum, _ := runStampSuite(t, light.Addrs()[0], count, c.args...)
				checkReflected(t, light, count)
				checkStampSuite(t, sum, count)
				if n := len(sum.Measurements.TLVs.ByType); n != len(c.types) {
					t.Errorf("the peer read %d types of TLV, want %v", n, c.types)
				}
				for _, typ := range c.types {
					seen := sum.Measurements.TLVs.ByType[typ]
					if seen.Observed != count || seen.Flags.Unrecognized != count || seen.Flags.Malformed != c.malformed {
						t.Errorf("TLV type %s: the peer read %+v", typ, seen)
					}
				}
				conn.save(t, stampSuite)
			})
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
		flags         string // what it prints for a TLV
	}{
		{name: "base", length: 44, ttl: 64},
		{name: "ssid", options: []string{"--ssid", "0x1234"}, ssid: 0x1234, length: 44, ttl: 64},
		{name: "dscp ef, ttl 255", options: []string{"--dscp", "ef", "--ttl", "255"}, length: 44, ttl: 255, tos: 46 << 2},
		{name: "extra padding 64", options: []string{"--ssid", "0x1234"}, tlvs: []string{"tlvs", "padding", "-s", "64"}, ssid: 0x1234, length: 112, ttl: 64, flags: "Unrecognized: true, Integrity: true, Malformed: false, length: 64, type: Padding"},
		{name: "class of service", tlvs: []string{"tlvs", "class-of-service"}, length: 52, ttl: 64, flags: "Unrecognized: true, Integrity: true, Malformed: false, length: 4, type: Class of Service"},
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
