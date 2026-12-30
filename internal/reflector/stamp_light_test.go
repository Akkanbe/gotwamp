//declscope:namespace light

package reflector_test

import (
	"bytes"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Akkanbe/gotwamp/internal/reflector"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
	"github.com/Akkanbe/gotwamp/internal/twamp/errest"
	"github.com/Akkanbe/gotwamp/internal/twamp/ntptime"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// stampPacket is a STAMP Session-Sender packet with ssid and tlvs after the
// 44-octet base.
func stampPacket(seq uint32, ssid uint16, tlvs []byte) []byte {
	b := make([]byte, wire.STAMPBaseSize+len(tlvs))
	p := wire.STAMPSenderPacket{Seq: seq, Timestamp: 0x1122334455667788, ErrorEstimate: 0x8001, SSID: ssid}
	_ = p.PutHeader(b)
	copy(b[wire.STAMPBaseSize:], tlvs)
	return b
}

// TestLightSTAMP reflects STAMP packets in the STAMP format (RFC 8762
// §4.3.1): the SSID comes back, offsets 41–43 are MBZ, an unknown TLV comes
// back with the U flag, and the reply is as long as the request.
func TestLightSTAMP(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := start(t, reflector.Config{STAMP: true}, reflector.Deps{})
		tlvs := []byte{0x80, 1, 0, 4, 9, 9, 9, 9, 0x00, 0x63, 0, 1, 7} // the second without U, as a careless sender
		in := stampPacket(5, 0xabcd, tlvs)
		p, tx := h.reflect(0, in, senderA, tstamp.RxMeta{TTL: 250, TOS: 0})
		if len(tx.b) != len(in) || wire.STAMPSSID(tx.b) != 0xabcd || !bytes.Equal(tx.b[41:44], []byte{0, 0, 0}) {
			t.Errorf("reply %x", tx.b)
		}
		if p.SenderSeq != 5 || p.SenderTTL != 250 || p.SenderTimestamp != 0x1122334455667788 || p.Seq != 0 {
			t.Errorf("reply fields %+v", p)
		}
		want := bytes.Clone(tlvs)
		want[0], want[8] = 0, wire.TLVUnrecognized
		if !bytes.Equal(tx.b[wire.STAMPBaseSize:], want) {
			t.Errorf("tlvs %x, want %x", tx.b[wire.STAMPBaseSize:], want)
		}
		// A TWAMP packet shorter than the base gets the base packet.
		_, tx = h.reflect(0, senderPacket(6, 14), senderA, tstamp.RxMeta{TTL: 64, TOS: 0})
		if len(tx.b) != wire.STAMPBaseSize || wire.STAMPSSID(tx.b) != 0 {
			t.Errorf("reply to 14 octets: %x", tx.b)
		}
		// Padding of a TWAMP Light sender comes back untouched.
		in = stampPacket(8, 0, bytes.Repeat([]byte{0x5a}, 20))
		_, tx = h.reflect(0, in, senderA, tstamp.RxMeta{TTL: 64, TOS: 0})
		if !bytes.Equal(tx.b[wire.STAMPBaseSize:], in[wire.STAMPBaseSize:]) {
			t.Errorf("padding changed: %x", tx.b[wire.STAMPBaseSize:])
		}
		// A malformed TLV is marked and ends the walk.
		in = stampPacket(7, 1, []byte{0x80, 1, 0, 9, 1, 2})
		_, tx = h.reflect(0, in, senderA, tstamp.RxMeta{TTL: 64, TOS: 0})
		if tx.b[wire.STAMPBaseSize] != wire.TLVUnrecognized|wire.TLVMalformed {
			t.Errorf("malformed tlv flags %#x", tx.b[wire.STAMPBaseSize])
		}
	})
}

// TestLightSTAMPStateless copies the Sender Sequence Number, the STAMP
// stateless mode (RFC 8762 §4.3).
func TestLightSTAMPStateless(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := start(t, reflector.Config{STAMP: true, Sequence: reflector.SequenceCopySender}, reflector.Deps{})
		p, _ := h.reflect(0, stampPacket(77, 3, nil), senderA, tstamp.RxMeta{TTL: 64, TOS: 0})
		if p.Seq != 77 {
			t.Errorf("reflector sequence %d, want the sender's 77", p.Seq)
		}
	})
}

// TestLightSTAMPTimestamps: the Receive Timestamp is when the packet arrived,
// the Timestamp when the reply is sent, and one Error Estimate covers both (RFC
// 8762 §4.3.1): the larger error of the two methods.
func TestLightSTAMPTimestamps(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := start(t, reflector.Config{STAMP: true, UserspaceError: 20 * time.Microsecond, KernelError: 700 * time.Microsecond}, reflector.Deps{
			Clock: func() (bool, time.Duration) { return true, time.Millisecond },
		})
		t2 := time.Now().Add(-3 * time.Millisecond)
		p, tx := h.reflect(0, stampPacket(1, 7, nil), senderA, tstamp.RxMeta{At: t2, TTL: -1})
		if p.ReceiveTimestamp != ntptime.FromTime(t2) || p.Timestamp != ntptime.FromTime(tx.at) {
			t.Errorf("T2 %v, T3 %v; want %v, %v", p.ReceiveTimestamp.Time(t2), p.Timestamp.Time(t2), t2, tx.at)
		}
		if want := errest.Compute(1700*time.Microsecond, true); p.ErrorEstimate != want {
			t.Errorf("Error Estimate %v, want %v", p.ErrorEstimate, want)
		}
		if p.SenderTTL != 255 {
			t.Errorf("Sender TTL %d where the socket tells none, want 255", p.SenderTTL)
		}
	})
}

// TestLightSTAMPPorts: STAMP packets are received on UDP port 862 by default,
// and on any port configured (RFC 8762 §4.1).
func TestLightSTAMPPorts(t *testing.T) {
	addrs := func(list ...string) (out []netip.AddrPort) {
		for _, a := range list {
			out = append(out, netip.MustParseAddrPort(a))
		}
		return out
	}
	for _, c := range []struct{ configured, want []netip.AddrPort }{
		{[]netip.AddrPort{}, addrs("[::]:862", "0.0.0.0:862")},
		{addrs("192.0.2.10:1024", "[2001:db8::10]:65535"), addrs("192.0.2.10:1024", "[2001:db8::10]:65535")},
	} {
		synctest.Test(t, func(t *testing.T) {
			h := start(t, reflector.Config{STAMP: true, Listeners: c.configured}, reflector.Deps{})
			var got []netip.AddrPort
			for i, conn := range h.conns {
				got = append(got, conn.local)
				h.reflect(i, stampPacket(1, 7, nil), senderA, tstamp.RxMeta{TTL: 64})
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("listeners %v receive on %v, want %v", c.configured, got, c.want)
			}
		})
	}
}

// everyTLV asks for every TLV gotwamp sends, with DSCP 46 for the reply.
func everyTLV() []byte {
	r := wire.TLVRequest{Types: wire.RequestTLVs, ReplyDSCP: 46}
	b := make([]byte, r.Size())
	_ = r.Put(b)
	return b
}

// readTLVs returns the TLVs a reply answered, by type.
func readTLVs(sent []byte, tx txPacket) map[wire.TLVType]wire.TLV {
	out := map[wire.TLVType]wire.TLV{}
	wire.ReadTLVs(sent, tx.b[wire.STAMPBaseSize:], nil, 0, func(typ wire.TLVType, _ wire.TLVStatus, v wire.TLV) {
		if v != nil {
			out[typ] = v
		}
	})
	return out
}

// TestLightSTAMPTLVs answers every TLV with what the reflector knows about
// the packet, the session and its last reply (SPEC §6.7).
func TestLightSTAMPTLVs(t *testing.T) {
	for _, z := range []struct {
		name  string
		ptpv2 bool
	}{{"ntp", false}, {"ptpv2", true}} {
		t.Run(z.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := start(t, reflector.Config{STAMP: true}, reflector.Deps{
					Clock:     func() (bool, time.Duration) { return false, time.Millisecond },
					TAIOffset: func() (time.Duration, bool) { return 37 * time.Second, true },
				})
				sent := everyTLV()
				var t3 time.Time
				for i := range uint32(3) {
					in := stampPacket(100+i, 9, sent)
					if z.ptpv2 {
						in[12] |= 0x40 // the Z bit of the Error Estimate
					}
					p, tx := h.reflect(0, in, senderA, tstamp.RxMeta{TTL: 64, TOS: 10<<2 | 1, Kernel: true, Hardware: i == 1})
					if tx.tos != 46<<2 {
						t.Errorf("reply TOS %d, want DSCP 46", tx.tos)
					}
					got := readTLVs(sent, tx)
					if len(got) != 5 {
						t.Fatalf("answered %d TLVs: %x", len(got), tx.b)
					}
					if l := got[wire.TLVLocation].Location(); l.SourcePort != senderA.Port() || l.DestinationPort != listenerA.Port() ||
						l.Source != senderA.Addr() || l.Destination != listenerA.Addr() || l.SourceMAC != nil {
						t.Errorf("location %+v", l)
					}
					method := wire.TimestampSWLocal
					if i == 1 {
						method = wire.TimestampHWAssist
					}
					if ti := got[wire.TLVTimestampInformation].TimestampInfo(); ti != (wire.TimestampInfo{SyncIn: wire.SyncFreeRunning, MethodIn: method, SyncOut: wire.SyncFreeRunning, MethodOut: wire.TimestampSWLocal}) {
						t.Errorf("timestamp information %+v", ti)
					}
					if c := got[wire.TLVClassOfService].ClassOfService(); c != (wire.ClassOfService{DSCP1: 46, DSCP2: 10, ECN: 1}) {
						t.Errorf("class of service %+v", c)
					}
					if d := got[wire.TLVDirectMeasurement].DirectMeasurement(); d != (wire.DirectMeasurement{ReflectorRx: i + 1, ReflectorTx: i + 1}) {
						t.Errorf("direct measurement %+v", d)
					}
					want := wire.FollowUp{}
					if i > 0 {
						f := wire.TimeFormat{PTPv2: z.ptpv2, TAIOffset: 37 * time.Second}
						want = wire.FollowUp{Seq: p.Seq - 1, Timestamp: f.Encode(t3), Method: wire.TimestampSWLocal}
					}
					if f := got[wire.TLVFollowUpTelemetry].FollowUp(); f != want {
						t.Errorf("follow-up %+v, want %+v", f, want)
					}
					t3 = tx.at
					time.Sleep(time.Second)
				}
			})
		})
	}
}

// TestLightSTAMPTLVPolicies: what the configuration and the state of the
// reflector change in the answers.
func TestLightSTAMPTLVPolicies(t *testing.T) {
	type answers = map[wire.TLVType]wire.TLV
	for _, c := range []struct {
		name  string
		cfg   reflector.Config
		tos   int
		check func(t *testing.T, got answers, tx txPacket)
	}{
		{"location kept back", reflector.Config{STAMPHideLocation: true}, 0, func(t *testing.T, got answers, _ txPacket) {
			if l := got[wire.TLVLocation].Location(); !reflect.DeepEqual(l, wire.Location{}) {
				t.Errorf("location %+v", l)
			}
		}},
		{"fixed dscp", reflector.Config{DSCPPolicy: reflector.DSCPFixed, DSCPFixed: 10}, 46 << 2, func(t *testing.T, got answers, tx txPacket) {
			if cos := got[wire.TLVClassOfService].ClassOfService(); cos.RP != 1 || cos.DSCP2 != 46 || tx.tos != -1 {
				t.Errorf("class of service %+v, reply TOS %d", cos, tx.tos)
			}
		}},
		{"fixed dscp, the one asked for", reflector.Config{DSCPPolicy: reflector.DSCPFixed, DSCPFixed: 46}, 0, func(t *testing.T, got answers, tx txPacket) {
			if cos := got[wire.TLVClassOfService].ClassOfService(); cos.RP != 0 || tx.tos != -1 {
				t.Errorf("class of service %+v, reply TOS %d", cos, tx.tos)
			}
		}},
		{"tos not known", reflector.Config{}, -1, func(t *testing.T, got answers, tx txPacket) {
			if got[wire.TLVClassOfService] != nil || len(got) != 4 || tx.tos != 0 {
				t.Errorf("answered %d, reply TOS %d", len(got), tx.tos)
			}
		}},
		{"stateless", reflector.Config{Sequence: reflector.SequenceCopySender}, 0, func(t *testing.T, got answers, _ txPacket) {
			if f := got[wire.TLVFollowUpTelemetry].FollowUp(); f != (wire.FollowUp{}) {
				t.Errorf("follow-up %+v", f)
			}
			if d := got[wire.TLVDirectMeasurement].DirectMeasurement(); d.ReflectorRx != 2 || d.ReflectorTx != 2 {
				t.Errorf("direct measurement %+v", d)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			synced := func() (bool, time.Duration) { return true, time.Millisecond }
			for _, clock := range []func() (bool, time.Duration){nil, synced} {
				synctest.Test(t, func(t *testing.T) {
					c.cfg.STAMP = true
					h := start(t, c.cfg, reflector.Deps{Clock: clock})
					sent := everyTLV()
					h.reflect(0, stampPacket(5, 0, sent), senderA, tstamp.RxMeta{TTL: 64, TOS: c.tos})
					_, tx := h.reflect(0, stampPacket(6, 0, sent), senderA, tstamp.RxMeta{TTL: 64, TOS: c.tos})
					got := readTLVs(sent, tx)
					c.check(t, got, tx)
					// What a clock is synchronized to is not known, nor whether it
					// is without one.
					if ti := got[wire.TLVTimestampInformation].TimestampInfo(); ti.SyncIn != wire.SyncUnknown || ti.SyncOut != wire.SyncUnknown {
						t.Errorf("timestamp information %+v", ti)
					}
				})
			}
		})
	}
}

// TestLightSTAMPCountsBothWays: a reply that could not be sent sets the two
// counters of the reflector apart, those of the packets received and of the
// replies sent, each with the present one.
func TestLightSTAMPCountsBothWays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := start(t, reflector.Config{STAMP: true}, reflector.Deps{})
		sent := everyTLV()
		h.conns[0].writeErrs = []error{syscall.ENETUNREACH}
		if out := h.send(0, stampPacket(0, 0, sent), senderA, tstamp.RxMeta{TTL: 64}); len(out) != 0 {
			t.Fatalf("a reply was sent: %x", out[0].b)
		}
		p, tx := h.reflect(0, stampPacket(1, 0, sent), senderA, tstamp.RxMeta{TTL: 64})
		if p.Seq != 0 {
			t.Errorf("the first reply sent has number %d", p.Seq)
		}
		if d := readTLVs(sent, tx)[wire.TLVDirectMeasurement].DirectMeasurement(); d != (wire.DirectMeasurement{ReflectorRx: 2, ReflectorTx: 1}) {
			t.Errorf("direct measurement %+v, want 2 received and 1 sent", d)
		}
	})
}

// TestLightSTAMPNoFlowState: with the flow table full there are no counters
// to report, so Direct Measurement is not processed.
func TestLightSTAMPNoFlowState(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := start(t, reflector.Config{STAMP: true, MaxFlows: 1}, reflector.Deps{})
		h.reflect(0, stampPacket(1, 1, nil), senderA, tstamp.RxMeta{TTL: 64})
		sent := everyTLV()
		for range 2 {
			p, tx := h.reflect(0, stampPacket(9, 2, sent), senderA, tstamp.RxMeta{TTL: 64})
			got := readTLVs(sent, tx)
			if len(got) != 4 || got[wire.TLVDirectMeasurement] != nil || got[wire.TLVFollowUpTelemetry].FollowUp() != (wire.FollowUp{}) || p.Seq != 9 {
				t.Errorf("answered %d TLVs, sequence %d", len(got), p.Seq)
			}
		}
	})
}

// TestLightSTAMPSessionsPerSource: a sender cannot fill the flow table with
// SSIDs from one port.
func TestLightSTAMPSessionsPerSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := start(t, reflector.Config{STAMP: true, MaxFlowsPerSource: 3}, reflector.Deps{})
		for ssid := range uint16(100) {
			h.reflect(0, stampPacket(9, ssid, nil), senderA, tstamp.RxMeta{TTL: 64})
		}
		if st := h.light.Status(); st.FlowsActive != 3 || st.FlowsOverflow != 97 {
			t.Errorf("%d flows and %d overflows, want 3 and 97", st.FlowsActive, st.FlowsOverflow)
		}
	})
}

// TestLightSTAMPSessions: two senders behind one address and port are told
// apart by their SSIDs (RFC 8972 §3), and two with one SSID by their
// addresses, each with a sequence and counters of its own.
func TestLightSTAMPSessions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := start(t, reflector.Config{STAMP: true}, reflector.Deps{})
		for i := range uint32(3) {
			for _, ssid := range []uint16{7, 8, 0} {
				p, tx := h.reflect(0, stampPacket(i, ssid, nil), senderA, tstamp.RxMeta{TTL: 64})
				if p.Seq != i || wire.STAMPSSID(tx.b) != ssid {
					t.Errorf("ssid %d: sequence %d ssid %d, want %d", ssid, p.Seq, wire.STAMPSSID(tx.b), i)
				}
			}
		}
		h.reflect(0, stampPacket(3, 8, nil), senderA, tstamp.RxMeta{TTL: 64})
		// The SSID alone is no session: another address with the same one has
		// its own.
		if p, _ := h.reflect(0, stampPacket(0, 7, nil), senderB, tstamp.RxMeta{TTL: 64}); p.Seq != 0 {
			t.Errorf("ssid 7 of another sender: sequence %d, want 0", p.Seq)
		}
		type session struct {
			source netip.AddrPort
			ssid   uint16
		}
		got := map[session]uint64{}
		for _, f := range h.light.Flows() {
			if f.Received != f.Reflected {
				t.Errorf("flow %+v", f)
			}
			got[session{f.Source, f.SSID}] = f.Received
		}
		if !reflect.DeepEqual(got, map[session]uint64{{senderA, 0}: 3, {senderA, 7}: 3, {senderA, 8}: 4, {senderB, 7}: 1}) {
			t.Errorf("packets by session %v", got)
		}
	})
}

// TestLightSTAMPKeepsTWAMPFlows: a TWAMP Light sender whose padding differs
// in every packet has octets that look like an SSID in STAMP mode. It stays
// one flow, and its padding comes back unchanged.
func TestLightSTAMPKeepsTWAMPFlows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := start(t, reflector.Config{STAMP: true}, reflector.Deps{})
		for i := range uint32(200) {
			in := senderPacket(i, 14+int(i%100))
			for j := 14; j < len(in); j++ {
				in[j] = byte(i*31+uint32(j)*7) &^ 0x80 // never the flags of a TLV
			}
			p, tx := h.reflect(0, in, senderA, tstamp.RxMeta{TTL: 64})
			if p.Seq != i {
				t.Fatalf("packet %d of %d octets has sequence %d", i, len(in), p.Seq)
			}
			if len(in) > wire.STAMPBaseSize && !bytes.Equal(tx.b[wire.STAMPBaseSize:], in[wire.STAMPBaseSize:]) {
				t.Fatalf("padding changed: %x", tx.b)
			}
		}
		if f := h.light.Flows(); len(f) != 1 || f[0].SSID != 0 {
			t.Errorf("flows %+v", f)
		}
	})
	// Without STAMP mode the octets are never an SSID.
	synctest.Test(t, func(t *testing.T) {
		h := start(t, reflector.Config{}, reflector.Deps{})
		for i := range uint32(3) {
			if p, _ := h.reflect(0, stampPacket(i, uint16(i+1), nil), senderA, tstamp.RxMeta{TTL: 64}); p.Seq != i {
				t.Errorf("sequence %d, want %d", p.Seq, i)
			}
		}
		if f := h.light.Flows(); len(f) != 1 || f[0].SSID != 0 {
			t.Errorf("flows %+v", f)
		}
	})
}

func TestLightSTAMPConfig(t *testing.T) {
	err := reflector.Config{STAMP: true, DSCPECNMonitoring: true}.WithDefaults().Validate()
	if err == nil || !strings.Contains(err.Error(), "stamp and dscp_ecn_monitoring") {
		t.Errorf("err = %v", err)
	}
}
