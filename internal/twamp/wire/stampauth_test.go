//declscope:namespace golden

package wire_test

import (
	"bytes"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/Akkanbe/gotwamp/internal/twamp/errest"
	"github.com/Akkanbe/gotwamp/internal/twamp/ntptime"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// stampAuthKey is the key of the golden packets of stamp-auth.py.
var stampAuthKey = seqBytes(32, 0x20)

// TestGoldenSTAMPAuth: the authenticated packets of both ends, with an HMAC
// TLV, as Python computed them.
func TestGoldenSTAMPAuth(t *testing.T) {
	sender, reflector := readGolden(t, "stamp-auth-sender.hex"), readGolden(t, "stamp-auth-reflector.hex")
	auth := wire.NewSTAMPAuth(stampAuthKey)

	b := bytes.Repeat([]byte{0xee}, len(sender))
	s := wire.STAMPSenderPacket{Seq: 7, Timestamp: goldenTime, ErrorEstimate: goldenEE, SSID: 0x1234}
	if err := s.PutAuthHeader(b); err != nil {
		t.Fatal(err)
	}
	tlvs := b[wire.STAMPAuthBaseSize:]
	req := wire.TLVRequest{Types: []wire.TLVType{wire.TLVClassOfService}, ReplyDSCP: 46, HMAC: true}
	if err := req.Put(tlvs); err != nil {
		t.Fatal(err)
	}
	copy(tlvs[req.Size()+4:], []byte{0xde, 0xad, 0xbe, 0xef})
	if err := wire.PutExtraPadding(tlvs[req.Size():]); err != nil {
		t.Fatal(err)
	}
	auth.SealTLVs(tlvs, 7)
	if err := auth.SealBase(b); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b, sender) {
		t.Errorf("sender\n got  %x\n want %x", b, sender)
	}

	buf := make([]byte, 2048)
	n := copy(buf, sender)
	if err := auth.OpenBase(buf[:n]); err != nil {
		t.Fatal(err)
	}
	var in wire.STAMPSenderPacket
	if err := in.DecodeAuth(buf[:n]); err != nil || in != s {
		t.Errorf("decoded %+v, %v", in, err)
	}
	p := goldenReplyFields()
	p.Seq, p.SenderTTL = 0, 64
	m, err := p.ReflectSTAMPAuth(buf, n)
	if err != nil || m != n {
		t.Fatal(m, err)
	}
	facts := goldenTLVFacts()
	facts.Auth, facts.Authenticated, facts.RequestSeq, facts.ReplySeq = auth, true, 7, 0
	if dscp := facts.ReflectTLVs(p.Padding); dscp != 46 {
		t.Errorf("reply DSCP %d", dscp)
	}
	_ = wire.PutAuthTimestamp(buf[:m], goldenT3)
	_ = auth.SealBase(buf[:m])
	if !bytes.Equal(buf[:m], reflector) {
		t.Errorf("reflector\n got  %x\n want %x", buf[:m], reflector)
	}

	if err := auth.OpenBase(reflector); err != nil {
		t.Fatal(err)
	}
	var r wire.ReflectorPacket
	if err := r.DecodeSTAMPAuth(reflector); err != nil {
		t.Fatal(err)
	}
	p.Timestamp = goldenT3
	if !reflect.DeepEqual(r, p) {
		t.Errorf("decoded\n got  %+v\n want %+v", r, p)
	}
	// A Session-Sender ignores the MBZ octets, which the HMAC covers.
	dirty := bytes.Clone(reflector)
	for _, mbz := range [][2]int{{4, 16}, {28, 32}, {40, 48}, {52, 64}, {74, 80}, {81, 96}} {
		for i := mbz[0]; i < mbz[1]; i++ {
			dirty[i] = 0xff
		}
	}
	_ = auth.SealBase(dirty)
	var d wire.ReflectorPacket
	if err := errors.Join(auth.OpenBase(dirty), d.DecodeSTAMPAuth(dirty)); err != nil || !reflect.DeepEqual(d, r) {
		t.Errorf("decoded with MBZ octets set: %v\n got  %+v\n want %+v", err, d, r)
	}
	// A Session-Reflector ignores those of the request, and its reply has zeros.
	request := bytes.Clone(sender)
	for _, mbz := range [][2]int{{4, 16}, {28, 96}} {
		for i := mbz[0]; i < mbz[1]; i++ {
			request[i] = 0xff
		}
	}
	_ = auth.SealBase(request)
	q := goldenReplyFields()
	q.Seq, q.SenderTTL = 0, 64
	if err := errors.Join(auth.OpenBase(request), in.DecodeAuth(request)); err != nil || in != s {
		t.Errorf("decoded with MBZ octets set: %+v, %v", in, err)
	}
	_, err = q.ReflectSTAMPAuth(request, n)
	_ = wire.PutAuthTimestamp(request, goldenT3)
	_ = auth.SealBase(request)
	if base := wire.STAMPAuthBaseSize; err != nil || !bytes.Equal(request[:base], reflector[:base]) {
		t.Errorf("reflected with MBZ octets set: %v\n got  %x\n want %x", err, request[:base], reflector[:base])
	}
	var seen []wire.TLVStatus
	wire.ReadTLVs(sender[wire.STAMPAuthBaseSize:], r.Padding, auth, r.Seq, func(_ wire.TLVType, status wire.TLVStatus, _ wire.TLV) { seen = append(seen, status) })
	if want := []wire.TLVStatus{wire.TLVAnswered, wire.TLVAnswered, wire.TLVAnswered}; !reflect.DeepEqual(seen, want) {
		t.Errorf("statuses %v", seen)
	}
}

// TestSTAMPAuthBase: every octet of the base packet is protected, by the key.
func TestSTAMPAuthBase(t *testing.T) {
	packet := readGolden(t, "stamp-auth-sender.hex")
	auth := wire.NewSTAMPAuth(stampAuthKey)
	for i := range wire.STAMPAuthBaseSize {
		b := bytes.Clone(packet)
		b[i] ^= 1
		if err := auth.OpenBase(b); !errors.Is(err, wire.ErrIntegrity) {
			t.Errorf("octet %d changed: %v", i, err)
		}
	}
	if err := wire.NewSTAMPAuth([]byte{1}).OpenBase(packet); !errors.Is(err, wire.ErrIntegrity) {
		t.Errorf("another key: %v", err)
	}

	short := packet[:wire.STAMPAuthBaseSize-1]
	var s wire.STAMPSenderPacket
	var r wire.ReflectorPacket
	_, reflect := r.ReflectSTAMPAuth(short, len(short))
	for name, err := range map[string]error{
		"seal": auth.SealBase(short), "open": auth.OpenBase(short), "put": s.PutAuthHeader(short), "decode sender": s.DecodeAuth(short),
		"decode reflector": r.DecodeSTAMPAuth(short), "reflect": reflect,
	} {
		if !errors.Is(err, wire.ErrShortBuffer) {
			t.Errorf("%s of a short packet: %v", name, err)
		}
	}
	if _, err := r.ReflectSTAMPAuth(packet, len(packet)+1); err == nil {
		t.Error("reflected more than the buffer")
	}
	if wire.STAMPAuthSSID(packet[:27]) != 0 || wire.STAMPAuthSSID(packet) != 0x1234 {
		t.Error("SSID")
	}
}

// sealedTLVs concatenates TLVs and fills the HMAC TLV among them.
func sealedTLVs(auth *wire.STAMPAuth, seq uint32, parts ...[]byte) []byte {
	b := bytes.Join(parts, nil)
	auth.SealTLVs(b, seq)
	return b
}

// TestReflectTLVsHMAC: which requests a reflector with a key takes for
// genuine, and the flags where it does not (RFC 8972 §4.8).
func TestReflectTLVsHMAC(t *testing.T) {
	auth := wire.NewSTAMPAuth(stampAuthKey)
	hmac := append([]byte{0x80, 8, 0, 16}, make([]byte, 16)...)
	short := []byte{0x80, 8, 0, 4, 1, 2, 3, 4}
	cos, answered := []byte{0x80, 4, 0, 4, 0xb8, 0, 0, 0}, []byte{0, 4, 0, 4, 0xb8, 0, 0, 0}
	padding, wrong := []byte{0x80, 1, 0, 1, 9}, []byte{0x80, 4, 0, 1, 9}
	changed := sealedTLVs(auth, 5, cos, hmac)
	changed[4] ^= 0x80
	flagged := sealedTLVs(auth, 5, cos, hmac)
	flagged[8] |= wire.TLVMalformed
	// flags sets the flags of the TLVs in b, in their order.
	flags := func(b []byte, f ...byte) []byte {
		b = bytes.Clone(b)
		rest := b
		for i := range f {
			var v wire.TLV
			if v, rest = wire.NextTLV(rest); v == nil {
				rest[0] = f[i]
				break
			}
			v[0] = f[i]
		}
		return b
	}
	const failed = 0xa0
	for _, c := range []struct {
		name          string
		authenticated bool
		in, want      []byte
		dscp          int
	}{
		{"verified", false, sealedTLVs(auth, 5, cos, hmac), flags(sealedTLVs(auth, 6, answered, hmac), 0, 0), 46},
		{"verified, padding behind", true, sealedTLVs(auth, 5, cos, hmac, padding), flags(sealedTLVs(auth, 6, answered, hmac, padding), 0, 0, 0), 46},
		{"alone", false, sealedTLVs(auth, 5, hmac), flags(sealedTLVs(auth, 6, hmac), 0), -1},
		{"changed on the way", false, changed, flags(changed, failed, failed), -1},
		{"another sequence number", false, sealedTLVs(auth, 4, cos, hmac), flags(sealedTLVs(auth, 4, cos, hmac), failed, failed), -1},
		{"not the last", false, sealedTLVs(auth, 5, hmac, cos), flags(sealedTLVs(auth, 5, hmac, cos), failed, failed), -1},
		{"two of them", false, sealedTLVs(auth, 5, hmac, hmac), flags(sealedTLVs(auth, 5, hmac, hmac), failed, failed), -1},
		{"of the wrong length", false, bytes.Join([][]byte{cos, short}, nil), flags(bytes.Join([][]byte{cos, short}, nil), failed, failed), -1},
		{"with the M flag", false, flagged, flags(flagged, failed, failed), -1},
		{"none, not authenticated", false, cos, answered, 46},
		{"none, authenticated", true, cos, flags(cos, failed), -1},
		{"none, authenticated, one padding", true, padding, flags(padding, 0), -1},
		{"none, authenticated, two paddings", true, bytes.Repeat(padding, 2), flags(bytes.Repeat(padding, 2), failed, failed), -1},
		{"none, authenticated, octets left", true, append(bytes.Clone(padding), 7, 7), append(flags(padding, failed), failed|0x40, 7), -1},
		{"none, authenticated, past the packet", true, []byte{0x80, 4, 0, 9, 1}, []byte{failed | 0x40, 4, 0, 9, 1}, -1},
		{"malformed one before it", false, sealedTLVs(auth, 5, wrong, cos, hmac), flags(sealedTLVs(auth, 6, flags(wrong, 0xc0), cos, hmac), 0xc0, 0x80, 0), -1},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := wire.TLVFacts{OnlyDSCP: -1, Auth: auth, Authenticated: c.authenticated, RequestSeq: 5, ReplySeq: 6}
			got := bytes.Clone(c.in)
			if dscp := f.ReflectTLVs(got); dscp != c.dscp || !bytes.Equal(got, c.want) {
				t.Errorf("reply DSCP %d\n got  %x\n want %x", dscp, got, c.want)
			}
		})
	}
}

// TestReadTLVsHMAC: a Session-Sender that asked with an HMAC TLV takes no
// answer that the one of the reply does not cover.
func TestReadTLVsHMAC(t *testing.T) {
	auth := wire.NewSTAMPAuth(stampAuthKey)
	sent := make([]byte, 28)
	req := wire.TLVRequest{Types: []wire.TLVType{wire.TLVClassOfService}, HMAC: true}
	if req.Size() != len(sent) || req.Put(sent) != nil {
		t.Fatalf("%d octets", req.Size())
	}
	reply := func(cos, hmac byte) []byte {
		b := bytes.Clone(sent)
		b[0] = cos
		auth.SealTLVs(b, 6)
		b[8] = hmac
		return b
	}
	changed := reply(0, 0)
	changed[5]++
	first := slices.Concat(sent[8:], sent[:8])
	first[0], first[20] = 0, 0
	auth.SealTLVs(first, 6)
	const missing, ok, u, m, i = wire.TLVMissing, wire.TLVAnswered, wire.TLVNotUnderstood, wire.TLVRejected, wire.TLVNotVerified
	for _, c := range []struct {
		name string
		auth *wire.STAMPAuth
		got  []byte
		want []wire.TLVStatus
	}{
		{"right", auth, reply(0, 0), []wire.TLVStatus{ok, ok}},
		{"changed", auth, changed, []wire.TLVStatus{i, i}},
		{"not the last", auth, first, []wire.TLVStatus{i, i}},
		{"another key", wire.NewSTAMPAuth([]byte{1}), reply(0, 0), []wire.TLVStatus{i, i}},
		{"no key", nil, reply(0, 0), []wire.TLVStatus{i, i}},
		{"I flags", auth, reply(0xa0, 0xa0), []wire.TLVStatus{i, i}},
		{"HMAC not understood", auth, reply(0, 0x80), []wire.TLVStatus{i, u}},
		{"nothing understood", auth, reply(0x80, 0x80), []wire.TLVStatus{u, u}},
		{"malformed, and verified", auth, reply(0xc0, 0), []wire.TLVStatus{m, m}},
		{"without the HMAC TLV", auth, reply(0, 0)[:8], []wire.TLVStatus{i, missing}},
		{"nothing", auth, nil, []wire.TLVStatus{missing, missing}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var got []wire.TLVStatus
			wire.ReadTLVs(sent, c.got, c.auth, 6, func(_ wire.TLVType, status wire.TLVStatus, _ wire.TLV) { got = append(got, status) })
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("statuses %v, want %v", got, c.want)
			}
		})
	}
}

// TestReadTLVsMovedPadding: the HMAC TLV follows "all TLVs included in a STAMP
// test packet except for the Extra Padding TLV" (RFC 8972 §4.8), which may be
// on either side of it. stamp-suite puts it in front when it reflects, and
// then the HMAC covers it.
func TestReadTLVsMovedPadding(t *testing.T) {
	auth := wire.NewSTAMPAuth(stampAuthKey)
	req := wire.TLVRequest{Types: []wire.TLVType{wire.TLVClassOfService}, HMAC: true}
	sent := make([]byte, req.Size()+12)
	if err := req.Put(sent); err != nil {
		t.Fatal(err)
	}
	if err := wire.PutExtraPadding(sent[req.Size():]); err != nil {
		t.Fatal(err)
	}
	moved := slices.Concat(sent[:8], sent[28:], sent[8:28])
	moved[0], moved[8], moved[20] = 0, 0, 0
	auth.SealTLVs(moved, 6)
	changed := bytes.Clone(moved)
	changed[15]++ // in the padding, under the HMAC
	const missing, ok, i = wire.TLVMissing, wire.TLVAnswered, wire.TLVNotVerified
	for _, c := range []struct {
		name string
		got  []byte
		want []wire.TLVStatus
	}{
		{"in front of the HMAC TLV", moved, []wire.TLVStatus{ok, ok, ok}},
		{"changed", changed, []wire.TLVStatus{i, i, i}},
		{"without the HMAC TLV", moved[:20], []wire.TLVStatus{i, missing, missing}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var got []wire.TLVStatus
			var types []wire.TLVType
			wire.ReadTLVs(sent, c.got, auth, 6, func(typ wire.TLVType, status wire.TLVStatus, v wire.TLV) {
				if status == ok && v.Type() != typ {
					t.Errorf("TLV %v read as %v", v.Type(), typ)
				}
				got, types = append(got, status), append(types, typ)
			})
			if !slices.Equal(got, c.want) || !slices.Equal(types, []wire.TLVType{wire.TLVClassOfService, wire.TLVHMAC, wire.TLVExtraPadding}) {
				t.Errorf("statuses %v of %v, want %v", got, types, c.want)
			}
		})
	}
}

// FuzzSTAMPAuth: whatever a reflector with a key receives, it neither leaves
// the packet nor answers what it has not verified, and the sender takes the
// answers of a request that it sealed.
func FuzzSTAMPAuth(f *testing.F) {
	f.Add(readGolden(f, "stamp-auth-sender.hex"), true)
	f.Add(append(make([]byte, wire.STAMPAuthBaseSize), 0x80, 8, 0, 16, 1), true)
	f.Add(append(make([]byte, wire.STAMPAuthBaseSize), 0x80, 8, 0, 16, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 0x80, 1, 0), false)
	f.Fuzz(func(t *testing.T, b []byte, seal bool) {
		auth := wire.NewSTAMPAuth(stampAuthKey)
		var in wire.STAMPSenderPacket
		if in.DecodeAuth(b) != nil {
			return
		}
		if seal {
			auth.SealTLVs(b[wire.STAMPAuthBaseSize:], in.Seq)
			_ = auth.SealBase(b)
		}
		genuine := auth.OpenBase(b) == nil
		if seal && !genuine {
			t.Fatal("the sealed packet does not open")
		}
		request := bytes.Clone(b[wire.STAMPAuthBaseSize:])
		p := wire.ReflectorPacket{Seq: 9, ErrorEstimate: errest.Unknown, Timestamp: ntptime.New(1, 2)}
		n, err := p.ReflectSTAMPAuth(b, len(b))
		if err != nil || n != len(b) || p.SSID != in.SSID || p.SenderSeq != in.Seq || !bytes.Equal(p.Padding, request) {
			t.Fatalf("reply of %d octets: %+v, %v", n, p, err)
		}
		facts := wire.TLVFacts{TOS: 0xb9, OnlyDSCP: -1, Counted: true, Auth: auth, Authenticated: true, RequestSeq: in.Seq, ReplySeq: p.Seq}
		facts.ReflectTLVs(p.Padding)
		if len(p.Padding) != len(request) || !wire.HasTLVs(request) && !bytes.Equal(p.Padding, request) {
			t.Fatal("changed octets that are no TLVs")
		}
		wire.ReadTLVs(request, p.Padding, auth, p.Seq, func(typ wire.TLVType, status wire.TLVStatus, v wire.TLV) {
			if (status == wire.TLVAnswered) != (v != nil) || status == wire.TLVMissing {
				t.Fatalf("type %d: status %d, %x", typ, status, v)
			}
		})
	})
}

// BenchmarkReflectTLVs answers a STAMP request that asks for everything, with
// and without the HMAC TLV.
func BenchmarkReflectTLVs(b *testing.B) {
	auth := wire.NewSTAMPAuth(stampAuthKey)
	for name, hmac := range map[string]bool{"plain": false, "hmac": true} {
		r := wire.TLVRequest{Types: wire.RequestTLVs, HMAC: hmac}
		request := make([]byte, r.Size())
		if err := r.Put(request); err != nil {
			b.Fatal(err)
		}
		auth.SealTLVs(request, 7)
		facts := wire.TLVFacts{TOS: 0xb8, OnlyDSCP: -1, Counted: true, ReportLocation: true, Auth: auth, RequestSeq: 7}
		buf := make([]byte, len(request))
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				copy(buf, request)
				facts.ReflectTLVs(buf)
			}
		})
	}
}
