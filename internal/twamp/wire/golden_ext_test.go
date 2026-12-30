//declscope:namespace golden

package wire_test

import (
	"bytes"
	"errors"
	"net/netip"
	"reflect"
	"testing"

	"github.com/Akkanbe/gotwamp/internal/twamp/errest"
	"github.com/Akkanbe/gotwamp/internal/twamp/ntptime"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// The SIDs of the RFC 5938 golden files.
var (
	goldenSID1 = wire.SID{0xc0, 0, 2, 1, 0xee, 0x6c, 0x15, 0x80, 0x80, 15: 1}
	goldenSID2 = wire.SID{0xc0, 0, 2, 1, 0xee, 0x6c, 0x15, 0x80, 0x80, 15: 2}
	goldenSID4 = wire.SID{0xc0, 0, 2, 1, 0xee, 0x6c, 0x15, 0x80, 0x80, 15: 4}
)

func TestGoldenSessionControl(t *testing.T) {
	for _, c := range []struct {
		file string
		msg  wire.SessionControl
	}{
		{"start-n-sessions.hex", wire.SessionControl{Command: wire.CommandStartNSessions, SIDs: []wire.SID{goldenSID1, goldenSID2}}},
		{"start-n-ack.hex", wire.SessionControl{Command: wire.CommandStartNAck, SIDs: []wire.SID{goldenSID1, goldenSID2, goldenSID4}}},
		{"stop-n-sessions.hex", wire.SessionControl{Command: wire.CommandStopNSessions, SIDs: []wire.SID{goldenSID4, goldenSID1}}},
		{"stop-n-ack.hex", wire.SessionControl{Command: wire.CommandStopNAck, Accept: wire.AcceptTemporaryLimit, SIDs: []wire.SID{goldenSID2}}},
	} {
		t.Run(c.file, func(t *testing.T) {
			b := readGolden(t, c.file)
			if got := c.msg.Append(nil); !bytes.Equal(got, b) {
				t.Errorf("Append\n got  %x\n want %x", got, b)
			}
			if n := wire.SessionControlSize(int(wire.SessionControlCount(b))); n != len(b) {
				t.Errorf("size from the header %d, want %d", n, len(b))
			}
			var m wire.SessionControl
			if err := m.Decode(b); err != nil || !reflect.DeepEqual(m, c.msg) {
				t.Errorf("Decode = %+v, %v", m, err)
			}
			// Accept is MBZ in the client's messages and ignored there.
			mbz, first := bytes.Clone(b), 1
			if c.msg.Command == wire.CommandStartNAck || c.msg.Command == wire.CommandStopNAck {
				first = 2
			}
			for i := first; i < 12; i++ {
				mbz[i] = 0xff
			}
			if !c.msg.Command.IsSessionControl() || m.Decode(mbz) != nil || !reflect.DeepEqual(m, c.msg) {
				t.Errorf("MBZ octets changed the decoding: %+v", m)
			}
		})
	}
	var m wire.SessionControl
	b := readGolden(t, "start-n-sessions.hex")
	if err := m.Decode(b[:len(b)-1]); !errors.Is(err, wire.ErrShortBuffer) {
		t.Errorf("truncated: %v", err)
	}
	if err := m.Decode(b[:15]); !errors.Is(err, wire.ErrShortBuffer) {
		t.Errorf("short header: %v", err)
	}
	bad := bytes.Clone(b)
	bad[0] = byte(wire.CommandStartSessions)
	if err := m.Decode(bad); !errors.Is(err, wire.ErrUnexpectedCommand) {
		t.Errorf("command 2: %v", err)
	}
	huge := bytes.Clone(b)
	huge[12] = 0xff // 4 billion SIDs: the length check must not overflow
	if err := m.Decode(huge); !errors.Is(err, wire.ErrShortBuffer) {
		t.Errorf("huge count: %v", err)
	}
}

// goldenReplyFields are the reflector fields of the reply golden files.
func goldenReplyFields() wire.ReflectorPacket {
	return wire.ReflectorPacket{
		Seq:              3,
		ErrorEstimate:    errest.New(false, false, 0, 1),
		ReceiveTimestamp: ntptime.New(0xee6c1580, 0x80008000),
		SenderTTL:        255,
	}
}

var goldenT3 = ntptime.New(0xee6c1580, 0x80010000)

func TestGoldenSymmetricalSize(t *testing.T) {
	sender := readGolden(t, "sender-packet-symmetrical.hex")
	buf := make([]byte, 2048)
	n := copy(buf, sender)
	for i := wire.SenderHeaderSize; i < 41; i++ {
		buf[i] = 0xff // the MBZ octets, which the reflector ignores
	}
	p := goldenReplyFields()
	p.SymmetricalSize = true
	m, err := p.Reflect(buf, n)
	if err != nil {
		t.Fatal(err)
	}
	_ = wire.PutTimestamp(buf[:m], goldenT3)
	if want := readGolden(t, "reflector-packet-symmetrical.hex"); !bytes.Equal(buf[:m], want) || m != len(sender) {
		t.Errorf("reflected\n got  %x\n want %x", buf[:m], want)
	}
	// The layout finds the padding after the 41-octet sender header.
	var layout wire.PaddingLayout
	layout.SymmetricalSize, layout.ReflectLength = true, 4
	refl, extra := layout.Sender(sender[layout.SenderHeaderSize(wire.SecurityUnauthenticated):])
	if !bytes.Equal(refl, []byte{0, 1, 2, 3}) || len(extra) != 4 {
		t.Errorf("sender parts %x %x", refl, extra)
	}
}

// TestGoldenReflectOctets: the reply starts its padding with the octets to be
// reflected and is as long as the request.
func TestGoldenReflectOctets(t *testing.T) {
	sender := readGolden(t, "sender-packet-reflect-octets.hex")
	buf := bytes.Repeat([]byte{0xee}, 2048) // stale octets
	n := copy(buf, sender)
	p := goldenReplyFields()
	p.ReflectLength = 4
	m, err := p.Reflect(buf, n)
	if err != nil {
		t.Fatal(err)
	}
	_ = wire.PutTimestamp(buf[:m], goldenT3)
	want := readGolden(t, "reflector-packet-reflect-octets.hex")
	if !bytes.Equal(buf[:m], want) || m != n {
		t.Errorf("reflected\n got  %x\n want %x", buf[:m], want)
	}
	var r wire.ReflectorPacket
	if err := r.Decode(want); err != nil || r.SenderSeq != 7 || !bytes.Equal(r.Padding, sender[14:18]) {
		t.Errorf("Decode = %+v, %v", r, err)
	}
}

// TestGoldenReflectOctetsDSCPECN: with DSCP and ECN Monitoring the least
// padding of RFC 6038, 27 octets past those to be reflected, makes a reply
// three octets longer than the request, which holds them all.
func TestGoldenReflectOctetsDSCPECN(t *testing.T) {
	sender := readGolden(t, "sender-packet-reflect-octets.hex")
	buf := bytes.Repeat([]byte{0xee}, 2048) // stale octets
	n := copy(buf, sender)
	layout := wire.PaddingLayout{DSCPECN: true, ReflectLength: 4}
	if err := layout.Validate(wire.SecurityUnauthenticated, uint32(n-wire.SenderHeaderSize)); err != nil {
		t.Error(err)
	}
	p := goldenReplyFields()
	p.HasDSCPECN, p.DSCPECN, p.ReflectLength = true, wire.NewDSCPECN(10, 1), layout.ReflectLength
	m, err := p.Reflect(buf, n)
	if err != nil {
		t.Fatal(err)
	}
	_ = wire.PutTimestamp(buf[:m], goldenT3)
	if want := readGolden(t, "reflector-packet-reflect-octets-dscpecn.hex"); !bytes.Equal(buf[:m], want) || m != n+3 {
		t.Errorf("reflected\n got  %x\n want %x", buf[:m], want)
	}
}

// TestGoldenSymmetricalSizeDSCPECN: with DSCP and ECN Monitoring too, the
// sender header has 28 MBZ octets and the reply header 44 octets (RFC 7750
// §2.2.2), so the padding moves by two octets.
func TestGoldenSymmetricalSizeDSCPECN(t *testing.T) {
	sender := readGolden(t, "sender-packet-symmetrical-dscpecn.hex")
	buf := bytes.Repeat([]byte{0xee}, 2048) // stale octets
	n := copy(buf, sender)
	for i := wire.SenderHeaderSize; i < 42; i++ {
		buf[i] = 0xff // the MBZ octets, which the reflector ignores
	}
	p := goldenReplyFields()
	p.SymmetricalSize, p.HasDSCPECN, p.DSCPECN = true, true, wire.NewDSCPECN(10, 1)
	m, err := p.Reflect(buf, n)
	if err != nil {
		t.Fatal(err)
	}
	_ = wire.PutTimestamp(buf[:m], goldenT3)
	if want := readGolden(t, "reflector-packet-symmetrical-dscpecn.hex"); !bytes.Equal(buf[:m], want) || m != len(sender) {
		t.Errorf("reflected\n got  %x\n want %x", buf[:m], want)
	}
	layout := wire.PaddingLayout{SymmetricalSize: true, DSCPECN: true, ReflectLength: 4}
	refl, extra := layout.Sender(sender[layout.SenderHeaderSize(wire.SecurityUnauthenticated):])
	if !bytes.Equal(refl, []byte{0, 1, 2, 3}) || len(extra) != 4 || !bytes.HasPrefix(p.Padding, refl) {
		t.Errorf("sender parts %x %x, reply padding %x", refl, extra, p.Padding)
	}
	// A packet that ends at or before the 42-octet header has no padding.
	for _, n := range []int{41, 42, 43} {
		copy(buf, sender)
		if m, err := p.Reflect(buf, n); err != nil || m != wire.ReflectorDSCPECNHeaderSize || len(p.Padding) != 0 {
			t.Errorf("Reflect of %d octets = %d, %v, padding %x", n, m, err, p.Padding)
		}
	}
}

func TestGoldenSTAMP(t *testing.T) {
	sender := readGolden(t, "stamp-sender.hex")
	b := bytes.Repeat([]byte{0xee}, len(sender))
	s := wire.STAMPSenderPacket{Seq: 7, Timestamp: goldenTime, ErrorEstimate: goldenEE, SSID: 0x1234}
	if err := s.PutHeader(b); err != nil {
		t.Fatal(err)
	}
	copy(b[wire.STAMPBaseSize+4:], []byte{0xde, 0xad, 0xbe, 0xef})
	if err := wire.PutExtraPadding(b[wire.STAMPBaseSize : wire.STAMPBaseSize+8]); err != nil {
		t.Fatal(err)
	}
	copy(b[wire.STAMPBaseSize+8:], []byte{0x80, 0x63, 0, 2, 0xab, 0xcd})
	if !bytes.Equal(b, sender) {
		t.Errorf("sender\n got  %x\n want %x", b, sender)
	}

	buf := make([]byte, 2048)
	n := copy(buf, sender)
	p := goldenReplyFields()
	p.Seq, p.SenderTTL = 0, 64
	p.HasDSCPECN, p.DSCPECN = true, 0xb8 // not part of STAMP: ignored
	m, err := p.ReflectSTAMP(buf, n)
	if err != nil {
		t.Fatal(err)
	}
	var facts wire.TLVFacts
	if got := facts.ReflectTLVs(p.Padding); got != -1 {
		t.Errorf("reply DSCP %d without a Class of Service TLV", got)
	}
	_ = wire.PutTimestamp(buf[:m], goldenT3)
	if want := readGolden(t, "stamp-reflector.hex"); !bytes.Equal(buf[:m], want) {
		t.Errorf("reflected\n got  %x\n want %x", buf[:m], want)
	}
	if p.SSID != 0x1234 || wire.STAMPSSID(buf[:m]) != 0x1234 || p.SenderSeq != 7 {
		t.Errorf("reflect recorded %+v", p)
	}
	// The MBZ octets of the request are ignored, and zero in the reply.
	dirty := bytes.Clone(sender)
	copy(dirty[16:wire.STAMPBaseSize], bytes.Repeat([]byte{0xff}, wire.STAMPBaseSize-16))
	if n, err := p.ReflectSTAMP(dirty, len(dirty)); err != nil || !bytes.Equal(dirty[16:wire.STAMPBaseSize], buf[16:wire.STAMPBaseSize]) {
		t.Errorf("reflected with MBZ octets set: %v\n got  %x\n want %x", err, dirty[16:n], buf[16:m])
	}
	// A TWAMP decoder reads the STAMP reply: the fields are where TWAMP has
	// them. It ignores the MBZ octets.
	for _, i := range []int{38, 39, 41, 42, 43} {
		buf[i] = 0xff
	}
	want := goldenReplyFields()
	want.Seq, want.Timestamp, want.SenderTTL = 0, goldenT3, 64
	want.SenderSeq, want.SenderTimestamp, want.SenderErrorEstimate = 7, goldenTime, goldenEE
	var r wire.ReflectorPacket
	err = r.Decode(buf[:m])
	r.Padding = nil // from offset 41 on, where a STAMP sender does not look
	if err != nil || !reflect.DeepEqual(r, want) {
		t.Errorf("TWAMP decoding of the STAMP reply: %v\n got  %+v\n want %+v", err, r, want)
	}
}

func TestSTAMPShort(t *testing.T) {
	// A 14-octet TWAMP sender packet gets the 44-octet base, zero filled.
	buf := bytes.Repeat([]byte{0xee}, 64)
	n := copy(buf, readGolden(t, "sender-packet.hex")[:wire.SenderHeaderSize])
	var p wire.ReflectorPacket
	m, err := p.ReflectSTAMP(buf, n)
	if err != nil || m != wire.STAMPBaseSize || p.SSID != 0 || !bytes.Equal(buf[38:44], []byte{0, 0, 0, 0, 0, 0}) || buf[40] != 0 {
		t.Errorf("short request: %d, %v, %x", m, err, buf[:m])
	}
	if _, err := p.ReflectSTAMP(make([]byte, 43), 14); err == nil {
		t.Error("ReflectSTAMP into a buffer shorter than the base")
	}
	if _, err := p.ReflectSTAMP(make([]byte, 44), 13); err == nil {
		t.Error("ReflectSTAMP of a 13-octet packet")
	}

	if wire.PutExtraPadding(make([]byte, 3)) == nil || wire.PutExtraPadding(make([]byte, 4+0x10000)) == nil {
		t.Error("PutExtraPadding accepted a size it cannot encode")
	}
	if (&wire.STAMPSenderPacket{}).PutHeader(make([]byte, 43)) == nil || wire.STAMPSSID(make([]byte, 15)) != 0 {
		t.Error("short STAMP buffers")
	}
}

// goldenTLVFacts are what the reflector of stamp-tlvs-reflector.hex knows.
func goldenTLVFacts() wire.TLVFacts {
	return wire.TLVFacts{
		Location: wire.Location{
			DestinationPort: 862, SourcePort: 50000,
			Destination: netip.MustParseAddr("198.51.100.2"), Source: netip.MustParseAddr("192.0.2.1"),
			SourceMAC: []byte{2, 0, 0x5e, 0x10, 0x20, 0x30},
		},
		ReportLocation: true,
		Timestamps:     wire.TimestampInfo{SyncIn: wire.SyncNTP, MethodIn: wire.TimestampHWAssist, SyncOut: wire.SyncFreeRunning, MethodOut: wire.TimestampSWLocal},
		TOS:            10<<2 | 1,
		OnlyDSCP:       -1,
		Counted:        true,
		Received:       0x01020302,
		Transmitted:    0x01020301,
		FollowUp:       wire.FollowUp{Seq: 6, Timestamp: goldenT3, Method: wire.TimestampSWLocal},
	}
}

// TestGoldenSTAMPTLVs: the request, the answer and the reading of the answer
// for every TLV of RFC 8972 but HMAC.
func TestGoldenSTAMPTLVs(t *testing.T) {
	sender, reflector := readGolden(t, "stamp-tlvs-sender.hex"), readGolden(t, "stamp-tlvs-reflector.hex")
	req := wire.TLVRequest{Types: wire.RequestTLVs, ReplyDSCP: 46}
	b := bytes.Repeat([]byte{0xee}, len(sender))
	if err := req.Put(b); err != nil {
		t.Fatal(err)
	}
	for tlv, rest := wire.NextTLV(b[:req.Size()]); tlv != nil; tlv, rest = wire.NextTLV(rest) {
		if tlv.Type() == wire.TLVDirectMeasurement {
			tlv.PutDirectMeasurement(wire.DirectMeasurement{SenderTx: 0x01020304})
		}
	}
	// gotwamp sends no Access Report: the last nine octets but one are the
	// padding, which the test writes.
	copy(b[req.Size():], []byte{0x80, 6, 0, 4, 0x10, 2, 0, 0})
	copy(b[len(b)-5:], []byte{0xde, 0xad, 0xbe, 0xef, 0x55})
	if err := wire.PutExtraPadding(b[req.Size()+8:]); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b, sender) {
		t.Errorf("request\n got  %x\n want %x", b, sender)
	}

	facts := goldenTLVFacts()
	got := bytes.Clone(sender)
	if dscp := facts.ReflectTLVs(got); dscp != 46 {
		t.Errorf("reply DSCP %d, want 46", dscp)
	}
	if !bytes.Equal(got, reflector) {
		t.Errorf("answer\n got  %x\n want %x", got, reflector)
	}

	seen := map[wire.TLVType]wire.TLVStatus{}
	wire.ReadTLVs(sender, reflector, nil, 0, func(typ wire.TLVType, status wire.TLVStatus, v wire.TLV) {
		seen[typ] = status
		switch typ {
		case wire.TLVLocation:
			if l := v.Location(); !reflect.DeepEqual(l, facts.Location) {
				t.Errorf("location %+v", l)
			}
		case wire.TLVTimestampInformation:
			if i := v.TimestampInfo(); i != facts.Timestamps {
				t.Errorf("timestamp information %+v", i)
			}
		case wire.TLVClassOfService:
			if c := v.ClassOfService(); c != (wire.ClassOfService{DSCP1: 46, DSCP2: 10, ECN: 1}) {
				t.Errorf("class of service %+v", c)
			}
		case wire.TLVDirectMeasurement:
			if d := v.DirectMeasurement(); d != (wire.DirectMeasurement{SenderTx: 0x01020304, ReflectorRx: 0x01020302, ReflectorTx: 0x01020301}) {
				t.Errorf("direct measurement %+v", d)
			}
		case wire.TLVFollowUpTelemetry:
			if u := v.FollowUp(); u != facts.FollowUp {
				t.Errorf("follow-up %+v", u)
			}
		}
	})
	want := map[wire.TLVType]wire.TLVStatus{wire.TLVAccessReport: wire.TLVNotUnderstood, wire.TLVExtraPadding: wire.TLVAnswered}
	for _, typ := range req.Types {
		want[typ] = wire.TLVAnswered
	}
	if !reflect.DeepEqual(seen, want) {
		t.Errorf("statuses %v, want %v", seen, want)
	}
	for v, rest := wire.NextTLV(sender); v != nil; v, rest = wire.NextTLV(rest) {
		if v.Type() == wire.TLVAccessReport && v.AccessReport() != (wire.AccessReport{ID: 1, ReturnCode: 2}) {
			t.Errorf("access report %+v", v.AccessReport())
		}
	}
}

// TestGoldenSTAMPTLVsReserved: what one end must leave zero, the other end
// ignores: the fields of a request that the Session-Reflector fills, and the
// MBZ and Reserved octets of both.
func TestGoldenSTAMPTLVsReserved(t *testing.T) {
	sender, reflector := readGolden(t, "stamp-tlvs-sender.hex"), readGolden(t, "stamp-tlvs-reflector.hex")
	dirty := func(b []byte, parts ...[2]int) []byte {
		b = bytes.Clone(b)
		for _, p := range parts {
			copy(b[p[0]:p[1]], bytes.Repeat([]byte{0xff}, p[1]-p[0]))
		}
		return b
	}
	// The ports and the values of the sub-TLVs of Location, Timestamp
	// Information, Class of Service but for DSCP1, the two counters of the
	// reflector in Direct Measurement, and Follow-Up Telemetry.
	got := dirty(sender, [2]int{4, 8}, [2]int{12, 20}, [2]int{24, 40}, [2]int{44, 60}, [2]int{64, 68}, [2]int{73, 76}, [2]int{84, 92}, [2]int{96, 112})
	got[72] |= 3 // the first bits of DSCP2
	facts := goldenTLVFacts()
	if dscp := facts.ReflectTLVs(got); dscp != 46 || !bytes.Equal(got, reflector) {
		t.Errorf("reply DSCP %d, answer\n got  %x\n want %x", dscp, got, reflector)
	}

	read := func(b []byte) (content []any) {
		wire.ReadTLVs(sender, b, nil, 0, func(typ wire.TLVType, status wire.TLVStatus, v wire.TLV) {
			content = append(content, status)
			switch {
			case v == nil:
			case typ == wire.TLVLocation:
				content = append(content, v.Location())
			case typ == wire.TLVClassOfService:
				content = append(content, v.ClassOfService())
			case typ == wire.TLVFollowUpTelemetry:
				content = append(content, v.FollowUp())
			}
		})
		return content
	}
	// The MBZ octets of the three addresses, and Reserved in Class of Service
	// and Follow-Up Telemetry.
	b := dirty(reflector, [2]int{18, 20}, [2]int{28, 40}, [2]int{48, 60}, [2]int{74, 76}, [2]int{109, 112})
	if got, want := read(b), read(reflector); !reflect.DeepEqual(got, want) {
		t.Errorf("read with MBZ octets set\n got  %+v\n want %+v", got, want)
	}
}
