package wire_test

import (
	"bytes"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// tlvFacts are what a reflector knows about an ordinary packet.
func tlvFacts() wire.TLVFacts {
	return wire.TLVFacts{
		Location:       wire.Location{DestinationPort: 1, SourcePort: 2, Destination: netip.MustParseAddr("2001:db8::1"), Source: netip.MustParseAddr("2001:db8::2")},
		ReportLocation: true, TOS: 0, OnlyDSCP: -1, Counted: true, Received: 3, Transmitted: 4,
	}
}

// TestReflectTLVs: the flags a Session-Reflector sets in each case of RFC
// 8972 §4, and where it stops.
func TestReflectTLVs(t *testing.T) {
	hmac := append([]byte{0x80, 8, 0, 16}, make([]byte, 16)...)
	followUp := append([]byte{0x80, 7, 0, 17}, bytes.Repeat([]byte{9}, 17)...)
	for _, c := range []struct {
		name     string
		in, want []byte
	}{
		{"processed, unknown, later one without U", []byte{0x80, 1, 0, 1, 0xaa, 0x80, 99, 0, 0, 0x00, 200, 0, 1, 5}, []byte{0, 1, 0, 1, 0xaa, 0x80, 99, 0, 0, 0x80, 200, 0, 1, 5}},
		{"reserved flags are ignored and zeroed, I too", []byte{0x9f, 1, 0, 0, 0xbf, 99, 0, 0}, []byte{0, 1, 0, 0, 0x80, 99, 0, 0}},
		{"M on a later one stops", []byte{0x80, 1, 0, 0, 0xc0, 4, 0, 4, 0xb8, 0, 0, 0, 0x80, 1, 0, 0}, []byte{0, 1, 0, 0, 0xc0, 4, 0, 4, 0xb8, 0, 0, 0, 0x80, 1, 0, 0}},
		{"M without U on a later one stops", []byte{0x80, 1, 0, 0, 0x40, 1, 0, 0, 0, 1, 0, 0}, []byte{0, 1, 0, 0, 0xc0, 1, 0, 0, 0, 1, 0, 0}},
		{"access report of the wrong length", []byte{0x80, 6, 0, 5, 0x10, 1, 0, 0, 0, 0x80, 1, 0, 0}, []byte{0xc0, 6, 0, 5, 0x10, 1, 0, 0, 0, 0x80, 1, 0, 0}},
		{"hmac of the wrong length", []byte{0x80, 8, 0, 1, 7}, []byte{0xc0, 8, 0, 1, 7}},
		{"private use without an enterprise code", []byte{0x80, 252, 0, 3, 0, 0, 1, 0x80, 1, 0, 0}, []byte{0xc0, 252, 0, 3, 0, 0, 1, 0x80, 1, 0, 0}},
		{"private use", []byte{0x80, 254, 0, 4, 0, 0, 0, 9}, []byte{0x80, 254, 0, 4, 0, 0, 0, 9}},
		{"past the packet", []byte{0x80, 1, 0, 1, 0xaa, 0x00, 1, 0, 9, 1, 2, 3}, []byte{0, 1, 0, 1, 0xaa, 0xc0, 1, 0, 9, 1, 2, 3}},
		{"unknown type past the packet", []byte{0x80, 99, 0xff, 0xff, 1}, []byte{0xc0, 99, 0xff, 0xff, 1}},
		{"wrong length stops", []byte{0x80, 4, 0, 5, 1, 1, 1, 1, 1, 0x80, 1, 0, 0}, []byte{0xc0, 4, 0, 5, 1, 1, 1, 1, 1, 0x80, 1, 0, 0}},
		{"direct measurement of the wrong length", []byte{0x80, 5, 0, 0}, []byte{0xc0, 5, 0, 0}},
		{"timestamp information too short", []byte{0x80, 3, 0, 3, 1, 1, 1}, []byte{0xc0, 3, 0, 3, 1, 1, 1}},
		{"timestamp information with a sub-tlv", []byte{0x80, 3, 0, 9, 0, 0, 0, 0, 0, 1, 0, 1, 8}, []byte{0, 3, 0, 9, 0, 0, 0, 0, 0x80, 1, 0, 1, 8}},
		{"location too short", []byte{0x80, 2, 0, 2, 0, 0}, []byte{0xc0, 2, 0, 2, 0, 0}},
		{"location without sub-tlvs", []byte{0x80, 2, 0, 4, 0, 0, 0, 0}, []byte{0, 2, 0, 4, 0, 1, 0, 2}},
		{"location with a sub-tlv of the wrong length", []byte{0x80, 2, 0, 9, 0, 0, 0, 0, 0x80, 1, 0, 1, 0}, []byte{0xc0, 2, 0, 9, 0, 0, 0, 0, 0xc0, 1, 0, 1, 0}},
		{"location with a sub-tlv past its end", []byte{0x80, 2, 0, 8, 0, 0, 0, 0, 0x80, 77, 0, 1, 0x80, 1, 0, 0}, []byte{0xc0, 2, 0, 8, 0, 0, 0, 0, 0xc0, 77, 0, 1, 0x80, 1, 0, 0}},
		{"location with a sub-tlv for private use, no enterprise code", []byte{0x80, 2, 0, 11, 0, 0, 0, 0, 0x80, 252, 0, 3, 0, 0, 1}, []byte{0xc0, 2, 0, 11, 0, 0, 0, 0, 0xc0, 252, 0, 3, 0, 0, 1}},
		{"timestamp information with a sub-tlv for private use, no enterprise code", []byte{0x80, 3, 0, 8, 0, 0, 0, 0, 0x80, 254, 0, 0}, []byte{0xc0, 3, 0, 8, 0, 0, 0, 0, 0xc0, 254, 0, 0}},
		{"location with a sub-tlv for private use", []byte{0x80, 2, 0, 12, 0, 0, 0, 0, 0x80, 252, 0, 4, 0, 0, 0, 9}, []byte{0, 2, 0, 12, 0, 1, 0, 2, 0x80, 252, 0, 4, 0, 0, 0, 9}},
		{"location with trailing octets", []byte{0x80, 2, 0, 6, 0, 0, 0, 0, 0x80, 1}, []byte{0xc0, 2, 0, 6, 0, 0, 0, 0, 0x80, 1}},
		{"location with an answer type and an unknown one", []byte{0x80, 2, 0, 20, 0, 0, 0, 0, 0, 3, 0, 8, 1, 1, 1, 1, 1, 1, 1, 1, 0, 99, 0, 0}, []byte{0, 2, 0, 20, 0, 1, 0, 2, 0x80, 3, 0, 8, 1, 1, 1, 1, 1, 1, 1, 1, 0x80, 99, 0, 0}},
		{"location, source mac address not known", []byte{0x80, 2, 0, 16, 0, 0, 0, 0, 0x80, 1, 0, 8, 1, 1, 1, 1, 1, 1, 1, 1}, []byte{0, 2, 0, 16, 0, 1, 0, 2, 0, 3, 0, 8, 0, 0, 0, 0, 0, 0, 0, 0}},
		{"follow-up of the wrong length is zeroed", followUp, append([]byte{0xc0, 7, 0, 17, 12 + 4 - 1: 0}, 9, 9, 9, 9, 9)},
		{"hmac leaves every tlv unprocessed", append([]byte{0x80, 1, 0, 0, 0x80, 4, 0, 4, 0xb8, 0, 0, 0}, hmac...), append([]byte{0x80, 1, 0, 0, 0x80, 4, 0, 4, 0xb8, 0, 0, 0}, hmac...)},
		{"wrong length beside an hmac", append([]byte{0x80, 1, 0, 0, 0x80, 5, 0, 1, 7}, hmac...), append([]byte{0x80, 1, 0, 0, 0xc0, 5, 0, 1, 7}, hmac...)},
		{"octets too few for a header", []byte{0x80, 1, 0, 0, 0x80, 1, 0}, []byte{0, 1, 0, 0, 0xc0, 1, 0}},
		{"one octet left", []byte{0x80, 1, 0, 0, 0}, []byte{0, 1, 0, 0, 0xc0}},
		{"padding of zeros", []byte{0, 1, 0, 0}, []byte{0, 1, 0, 0}},
		{"padding 0xa5", []byte{0xa5, 1, 0, 0}, []byte{0xa5, 1, 0, 0}},
		{"padding 0xc0", []byte{0xc0, 1, 0, 0}, []byte{0xc0, 1, 0, 0}},
		{"padding 0xff", []byte{0xff, 1, 0, 0}, []byte{0xff, 1, 0, 0}},
		{"three octets", []byte{0x80, 1, 0}, []byte{0x80, 1, 0}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := tlvFacts()
			got := bytes.Clone(c.in)
			if dscp := f.ReflectTLVs(got); dscp != -1 {
				t.Errorf("reply DSCP %d", dscp)
			}
			if !bytes.Equal(got, c.want) {
				t.Errorf("\n got  %x\n want %x", got, c.want)
			}
		})
	}
}

// TestReflectTLVsWithoutFacts: a TLV that the reflector lacks the facts for
// is not processed, so U stays.
func TestReflectTLVsWithoutFacts(t *testing.T) {
	in := append([]byte{0x80, 4, 0, 4, 0xb8, 0, 0, 0, 0x80, 5, 0, 12}, make([]byte, 12)...)
	got := bytes.Clone(in)
	f := wire.TLVFacts{TOS: -1, OnlyDSCP: -1}
	if dscp := f.ReflectTLVs(got); dscp != -1 || !bytes.Equal(got, in) {
		t.Errorf("reply DSCP %d, %x", dscp, got)
	}
}

// TestReflectClassOfService: which DSCP the reply gets, and when RP says that
// it is not the one asked for (RFC 8972 §4.4).
func TestReflectClassOfService(t *testing.T) {
	cos := func(dscp1 uint8) []byte { return []byte{0x80, 4, 0, 4, dscp1 << 2, 0, 0, 0} }
	for _, c := range []struct {
		name string
		only int
		in   []byte
		dscp int
		rp   []uint8
	}{
		{"any", -1, cos(46), 46, []uint8{0}},
		{"default class", -1, cos(0), 0, []uint8{0}},
		{"not permitted", 10, cos(46), -1, []uint8{1}},
		{"the permitted one", 46, cos(46), 46, []uint8{0}},
		{"the first decides", -1, append(append(cos(46), cos(10)...), cos(46)...), 46, []uint8{0, 1, 0}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := tlvFacts()
			f.TOS, f.OnlyDSCP = 34<<2|3, c.only
			b := bytes.Clone(c.in)
			if got := f.ReflectTLVs(b); got != c.dscp {
				t.Errorf("reply DSCP %d, want %d", got, c.dscp)
			}
			for i, rest := 0, b; i < len(c.rp); i++ {
				var v wire.TLV
				v, rest = wire.NextTLV(rest)
				want := wire.ClassOfService{DSCP1: c.in[8*i+4] >> 2, DSCP2: 34, ECN: 3, RP: c.rp[i]}
				if got := v.ClassOfService(); got != want || v.Flags() != 0 {
					t.Errorf("tlv %d: %+v, flags %#x, want %+v", i, got, v.Flags(), want)
				}
			}
		})
	}
}

// TestReflectLocation: IPv6 addresses, an EUI-64, and the policy that keeps
// the location back. The octets are those of RFC 8972 §4.2.1.
func TestReflectLocation(t *testing.T) {
	req := wire.TLVRequest{Types: []wire.TLVType{wire.TLVLocation}}
	sent := make([]byte, req.Size())
	_ = req.Put(sent)
	read := func(f wire.TLVFacts) (l wire.Location) {
		got := bytes.Clone(sent)
		f.ReflectTLVs(got)
		wire.ReadTLVs(sent, got, nil, 0, func(_ wire.TLVType, status wire.TLVStatus, v wire.TLV) {
			if status != wire.TLVAnswered {
				t.Fatalf("status %d", status)
			}
			l = v.Location()
		})
		return l
	}
	f := tlvFacts()
	f.Location.SourceMAC = []byte{1, 2, 3, 4, 5, 6, 7, 8}
	want := slices.Concat([]byte{0, 2, 0, 56, 0, 1, 0, 2}, []byte{0, 3, 0, 8}, f.Location.SourceMAC,
		[]byte{0, 6, 0, 16}, f.Location.Destination.AsSlice(), []byte{0, 9, 0, 16}, f.Location.Source.AsSlice())
	answer := bytes.Clone(sent)
	if f.ReflectTLVs(answer); !bytes.Equal(answer, want) {
		t.Errorf("answer\n got  %x\n want %x", answer, want)
	}
	if got := read(f); !reflect.DeepEqual(got, f.Location) {
		t.Errorf("location %+v, want %+v", got, f.Location)
	}
	f.ReportLocation = false
	if got := read(f); !reflect.DeepEqual(got, wire.Location{}) {
		t.Errorf("kept back, but got %+v", got)
	}
	// The zeros take the place of whatever the request had there.
	answer, want = bytes.Clone(sent), slices.Concat([]byte{0, 2, 0, 56, 0, 0, 0, 0}, []byte{0, 3, 0, 8}, make([]byte, 8),
		[]byte{0, 6, 0, 16}, make([]byte, 16), []byte{0, 9, 0, 16}, make([]byte, 16))
	for _, at := range [][2]int{{4, 8}, {12, 20}, {24, 40}, {44, 60}} {
		copy(answer[at[0]:at[1]], bytes.Repeat([]byte{0xff}, 16))
	}
	if f.ReflectTLVs(answer); !bytes.Equal(answer, want) {
		t.Errorf("kept back\n got  %x\n want %x", answer, want)
	}
}

// TestReflectLocationReserved: both ends ignore the I flag of the sub-TLVs
// and what stands in their MBZ octets (RFC 8972 §4.2.1).
func TestReflectLocationReserved(t *testing.T) {
	const integrity = 0x20
	req := wire.TLVRequest{Types: []wire.TLVType{wire.TLVLocation}}
	sent := make([]byte, req.Size())
	_ = req.Put(sent)
	f := tlvFacts()
	f.Location.Destination, f.Location.Source = netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("192.0.2.2")
	f.Location.SourceMAC = []byte{1, 2, 3, 4, 5, 6}
	want := bytes.Clone(sent)
	f.ReflectTLVs(want)

	each := func(b []byte, do func(sub wire.TLV)) {
		tlv, _ := wire.NextTLV(b)
		for s, rest := wire.NextTLV(tlv.Value()[4:]); s != nil; s, rest = wire.NextTLV(rest) {
			do(s)
		}
	}
	got := bytes.Clone(sent)
	each(got, func(s wire.TLV) {
		s[0] |= integrity
		copy(s.Value(), bytes.Repeat([]byte{0xff}, len(s.Value())))
	})
	f.ReflectTLVs(got)
	if !bytes.Equal(got, want) {
		t.Errorf("answer\n got  %x\n want %x", got, want)
	}
	addressSize := map[byte]int{2: 6, 5: 4, 8: 4} // of the sub-TLVs in the answer: source EUI-48, destination and source IPv4
	each(got, func(s wire.TLV) {
		s[0] |= integrity
		n := addressSize[s[1]]
		if n == 0 {
			t.Fatalf("sub-TLV %x", []byte(s))
		}
		delete(addressSize, s[1])
		mbz := s.Value()[n:]
		copy(mbz, bytes.Repeat([]byte{0xff}, len(mbz)))
	})
	if len(addressSize) != 0 {
		t.Errorf("sub-TLVs %v not in the answer", addressSize)
	}
	wire.ReadTLVs(sent, got, nil, 0, func(_ wire.TLVType, status wire.TLVStatus, v wire.TLV) {
		if status != wire.TLVAnswered {
			t.Fatalf("status %v", status)
		}
		if l := v.Location(); !reflect.DeepEqual(l, f.Location) {
			t.Errorf("location %+v, want %+v", l, f.Location)
		}
	})
}

// TestLocationSubTLVLength: "The value of the Length field MUST be equal to" 8
// or 16 in each sub-TLV (RFC 8972 §4.2.1): both ends take another length for
// malformed.
func TestLocationSubTLVLength(t *testing.T) {
	for typ := uint8(1); typ <= 9; typ++ {
		size := 8
		if typ >= 4 {
			size = 16
		}
		for _, n := range []int{size - 4, size, size + 4} {
			b := append([]byte{0x80, 2, 0, uint8(8 + n), 0, 0, 0, 0, 0x80, typ, 0, uint8(n)}, make([]byte, n)...)
			request := bytes.Clone(b)
			f := tlvFacts()
			f.ReflectTLVs(b)
			if got := b[0]&b[8]&wire.TLVMalformed != 0; got != (n != size) {
				t.Errorf("reflector: type %d of %d octets: malformed %v, %x", typ, n, got, b)
			}
			reply := bytes.Clone(request)
			reply[0], reply[8] = 0, 0
			want := wire.TLVAnswered
			if n != size {
				want = wire.TLVRejected
			}
			wire.ReadTLVs(request, reply, nil, 0, func(_ wire.TLVType, got wire.TLVStatus, _ wire.TLV) {
				if got != want {
					t.Errorf("sender: type %d of %d octets: %v, want %v", typ, n, got, want)
				}
			})
		}
	}
}

// TestLocationSubTLVFlags: "Handling of the U and M flags in the sub-TLV is as
// defined in Section 4" (RFC 8972 §4.2.1): U skips the sub-TLV, M ends the
// processing of the packet, at both ends.
func TestLocationSubTLVFlags(t *testing.T) {
	req := wire.TLVRequest{Types: []wire.TLVType{wire.TLVLocation, wire.TLVClassOfService}}
	sent := make([]byte, req.Size())
	if err := req.Put(sent); err != nil {
		t.Fatal(err)
	}
	f := tlvFacts()
	f.Location.SourceMAC = []byte{1, 2, 3, 4, 5, 6}
	answer := bytes.Clone(sent)
	f.ReflectTLVs(answer)
	read := func(at int, flag byte) (statuses []wire.TLVStatus, l wire.Location) {
		b := bytes.Clone(answer)
		b[at] |= flag
		wire.ReadTLVs(sent, b, nil, 0, func(typ wire.TLVType, status wire.TLVStatus, v wire.TLV) {
			statuses = append(statuses, status)
			if v != nil && typ == wire.TLVLocation {
				l = v.Location()
			}
		})
		return statuses, l
	}
	want := f.Location
	want.SourceMAC = nil
	if s, l := read(8, wire.TLVUnrecognized); !slices.Equal(s, []wire.TLVStatus{wire.TLVAnswered, wire.TLVAnswered}) || !reflect.DeepEqual(l, want) {
		t.Errorf("sender, U on the source MAC address: %v, %+v; want %+v", s, l, want)
	}
	for _, at := range []int{8, 20, 40} {
		if s, _ := read(at, wire.TLVMalformed); !slices.Equal(s, []wire.TLVStatus{wire.TLVRejected, wire.TLVRejected}) {
			t.Errorf("sender, M on the sub-TLV at %d: %v", at, s)
		}
		// The flag comes back, on the TLV as well, and the rest as received.
		got := bytes.Clone(sent)
		got[at] |= wire.TLVMalformed
		want := bytes.Clone(got)
		want[0] |= wire.TLVMalformed
		if dscp := f.ReflectTLVs(got); dscp != -1 || !bytes.Equal(got, want) {
			t.Errorf("reflector, M on the sub-TLV at %d: DSCP %d\n got  %x\n want %x", at, dscp, got, want)
		}
	}
}

// TestReadTLVs: what a Session-Sender makes of the flags of a reply (RFC 8972
// §4), and of a reply that does not hold the TLVs it sent.
func TestReadTLVs(t *testing.T) {
	sent := []byte{0x80, 4, 0, 4, 0, 0, 0, 0, 0x80, 3, 0, 4, 0, 0, 0, 0, 0x80, 1, 0, 0}
	reply := func(flags ...byte) []byte {
		b := bytes.Clone(sent)
		b[0], b[8], b[16] = flags[0], flags[1], flags[2]
		return b
	}
	otherLength := reply(0, 0, 0)
	otherLength[11] = 8 // the second TLV now ends elsewhere, and holds the third
	long := reply(0, 0, 0)
	long[3] = 200
	const (
		missing, ok, u, m, i = wire.TLVMissing, wire.TLVAnswered, wire.TLVNotUnderstood, wire.TLVRejected, wire.TLVNotVerified
	)
	for _, c := range []struct {
		name string
		got  []byte
		want []wire.TLVStatus
	}{
		{"answered", reply(0, 0, 0), []wire.TLVStatus{ok, ok, ok}},
		{"U skips one", reply(0, 0x80, 0), []wire.TLVStatus{ok, u, ok}},
		{"M stops", reply(0, 0x40, 0), []wire.TLVStatus{ok, m, m}},
		{"U and M", reply(0xc0, 0, 0), []wire.TLVStatus{m, m, m}},
		{"I discards all", reply(0, 0, 0x20), []wire.TLVStatus{i, i, i}},
		{"I behind M is not reached", reply(0x40, 0x20, 0), []wire.TLVStatus{m, m, m}},
		{"reserved flags", reply(0x1f, 0, 0), []wire.TLVStatus{ok, ok, ok}},
		{"no octets", nil, []wire.TLVStatus{missing, missing, missing}},
		{"truncated between tlvs", reply(0, 0, 0)[:8], []wire.TLVStatus{ok, missing, missing}},
		{"truncated within one", reply(0, 0, 0)[:14], []wire.TLVStatus{ok, m, m}},
		{"zeros", make([]byte, len(sent)), []wire.TLVStatus{missing, missing, missing}},
		{"another length", otherLength, []wire.TLVStatus{ok, missing, missing}},
		{"past the reply", long, []wire.TLVStatus{m, m, m}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var got []wire.TLVStatus
			wire.ReadTLVs(sent, c.got, nil, 0, func(typ wire.TLVType, status wire.TLVStatus, v wire.TLV) {
				got = append(got, status)
				if (status == wire.TLVAnswered) != (v != nil) || typ != wire.TLVType([]byte{4, 3, 1}[len(got)-1]) {
					t.Errorf("type %d status %d: %x", typ, status, v)
				}
			})
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("statuses %v, want %v", got, c.want)
			}
		})
	}
}

func TestTLVMalformed(t *testing.T) {
	for _, c := range []struct {
		typ  wire.TLVType
		size int
		want bool
	}{
		{wire.TLVAccessReport, 4, false},
		{wire.TLVAccessReport, 5, true},
		{wire.TLVHMAC, 16, false},
		{wire.TLVHMAC, 15, true},
		{wire.TLVFollowUpTelemetry, 16, false},
		{251, 0, false},
		{252, 3, true},
		{252, 4, false},
		{254, 0, true},
		{255, 0, false},
	} {
		v, _ := wire.NextTLV(append([]byte{0x80, uint8(c.typ), 0, uint8(c.size)}, make([]byte, c.size)...))
		if v.Malformed() != c.want {
			t.Errorf("type %d of %d octets: malformed %v", c.typ, c.size, !c.want)
		}
	}
	if (wire.TLVRequest{Types: []wire.TLVType{wire.TLVLocation}}).Put(make([]byte, 59)) == nil {
		t.Error("Put into a buffer too short for the TLVs")
	}
	if err := (wire.TLVRequest{Types: []wire.TLVType{wire.TLVHMAC}}).Put(nil); err == nil || !strings.Contains(err.Error(), "hmac") {
		t.Errorf("request with an HMAC TLV: %v", err)
	}
	if s := wire.TLVType(77).String(); s != "77" {
		t.Errorf("name of type 77: %q", s)
	}
	for got, want := range map[string]string{
		wire.SyncGNSS.String(): "gnss", wire.SyncUnknown.String(): "not_reported", wire.SyncSource(9).String(): "9",
		wire.TimestampControlPlane.String(): "control_plane", wire.TLVRejected.String(): "malformed", wire.TLVNotVerified.String(): "not_verified",
	} {
		if got != want {
			t.Errorf("name %q, want %q", got, want)
		}
	}
}
