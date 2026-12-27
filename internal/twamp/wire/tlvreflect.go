package wire

import (
	"net/netip"
	"slices"
)

// This file is the Session-Reflector's side of the STAMP TLVs (RFC 8972 §4):
// what it writes into the TLVs of a packet, and which it leaves alone.

// TLVFacts is what a Session-Reflector knows about a received packet and
// reports in the TLVs that ask for it.
type TLVFacts struct {
	// Location fills the Location TLV. Destination and Source also tell the
	// address family; ReportLocation false writes zeros instead, the "local
	// policy" of RFC 8972 §4.2.2.
	Location       Location
	ReportLocation bool
	// Timestamps fills the Timestamp Information TLV.
	Timestamps TimestampInfo
	// TOS is the TOS or Traffic Class octet of the received packet, -1 when
	// it is not known: Class of Service TLVs are then not processed.
	TOS int
	// OnlyDSCP is the one DSCP that the replies may have, -1 for any: the
	// "local policy" of RFC 8972 §4.4.
	OnlyDSCP int
	// Counted says that Received and Transmitted count the packets of the
	// session. Without them Direct Measurement TLVs are not processed.
	Counted               bool
	Received, Transmitted uint32
	// FollowUp fills the Follow-Up Telemetry TLV: the zero value when the
	// reflector is stateless or has sent no reply yet.
	FollowUp FollowUp
}

// ReflectTLVs processes b, the octets after the STAMP base packet of a
// request, into those of the reply in place (RFC 8972 §4). It returns the
// DSCP that a Class of Service TLV wants on the reply and may have, or -1.
//
// The octets are TLVs only when HasTLVs says so; otherwise they stay as they
// are. A TLV that is processed gets its answer and the U flag cleared. Access
// Report, HMAC and unknown types get the U flag and are otherwise unchanged.
// A malformed TLV gets the M flag beside U, since it was not processed, and
// what follows it is returned as received.
//
// With an HMAC TLV in the packet, no TLV is processed: the HMAC must be
// verified "before using any data in the included STAMP TLVs" (RFC 8972
// §4.8), and there is no key to do it with.
func (f *TLVFacts) ReflectTLVs(b []byte) (dscp int) {
	dscp = -1
	if !HasTLVs(b) {
		return dscp
	}
	hmac := containsHMAC(b)
	for {
		t, rest := NextTLV(b)
		if t == nil {
			return dscp
		}
		// Until it is processed, the TLV is one the reflector did not
		// understand. Whatever else the sender set is not for it to set.
		t[0] = TLVUnrecognized
		if t.overruns() || !hmac && slices.Contains(ReflectedTLVs, t.Type()) && t.Malformed() {
			t.markMalformed()
			return dscp
		}
		if !hmac && f.answer(t, &dscp) {
			t[0] = 0
		}
		b = rest
	}
}

// containsHMAC reports whether an HMAC TLV is among the TLVs in b.
func containsHMAC(b []byte) bool {
	for {
		t, rest := NextTLV(b)
		if t == nil {
			return false
		}
		if t.Type() == TLVHMAC {
			return true
		}
		b = rest
	}
}

// ReflectedTLVs are the types that ReflectTLVs processes.
var ReflectedTLVs = []TLVType{
	TLVExtraPadding, TLVLocation, TLVTimestampInformation, TLVClassOfService, TLVDirectMeasurement, TLVFollowUpTelemetry,
}

// answer processes one well-formed TLV and reports whether it did. dscp is
// the DSCP of the reply so far, which the first Class of Service TLV decides.
func (f *TLVFacts) answer(t TLV, dscp *int) bool {
	switch t.Type() {
	case TLVExtraPadding:
	case TLVLocation:
		f.answerLocation(t)
	case TLVTimestampInformation:
		t.putTimestampInfo(f.Timestamps)
		// RFC 8972 defines no sub-TLV of this TLV.
		for s, rest := NextTLV(t.Value()[tlvTimestampInfoSize:]); s != nil; s, rest = NextTLV(rest) {
			s[0] = TLVUnrecognized
		}
	case TLVClassOfService:
		if f.TOS < 0 {
			return false
		}
		c := ClassOfService{DSCP1: t.ClassOfService().DSCP1, DSCP2: uint8(f.TOS >> 2 & 63), ECN: uint8(f.TOS & 3)} //nolint:gosec // G115: masked
		want := int(c.DSCP1)
		if f.OnlyDSCP >= 0 && want != f.OnlyDSCP || *dscp >= 0 && want != *dscp {
			c.RP = 1
		} else {
			*dscp = want
		}
		t.putClassOfService(c)
	case TLVDirectMeasurement:
		if !f.Counted {
			return false
		}
		t.PutDirectMeasurement(DirectMeasurement{t.DirectMeasurement().SenderTx, f.Received, f.Transmitted})
	case TLVFollowUpTelemetry:
		t.putFollowUp(f.FollowUp)
	default:
		return false
	}
	return true
}

// answerLocation fills a Location TLV: the generic sub-TLVs a Session-Sender
// asks with become the specific ones of the packet's address family, of the
// same length (RFC 8972 §4.2.2). Any other sub-TLV is not understood.
func (f *TLVFacts) answerLocation(t TLV) {
	v := t.Value()
	l := f.Location
	if !f.ReportLocation {
		l.DestinationPort, l.SourcePort, l.SourceMAC = 0, 0, nil
	}
	v[0], v[1] = uint8(l.DestinationPort>>8), uint8(l.DestinationPort) //nolint:gosec // G115: the two octets
	v[2], v[3] = uint8(l.SourcePort>>8), uint8(l.SourcePort)           //nolint:gosec // G115: the two octets
	// "if the source IP address of the received extended test packet is of
	// the IPv4 address family" holds for both addresses.
	destination, source := uint8(subTLVDestinationIPv4), uint8(subTLVSourceIPv4)
	if !l.Source.Unmap().Is4() {
		destination, source = subTLVDestinationIPv6, subTLVSourceIPv6
	}
	for rest := v[tlvLocationSize:]; len(rest) > 0; {
		var s TLV
		s, rest = NextTLV(rest)
		s[0] = 0
		switch s[1] {
		case subTLVSourceMAC:
			// A packet without a source MAC address, or whose address is not
			// known, is reported as a zero EUI-64.
			s[1] = subTLVSourceEUI64
			if len(l.SourceMAC) == 6 {
				s[1] = subTLVSourceEUI48
			}
			clear(s.Value())
			copy(s.Value(), l.SourceMAC)
		case subTLVDestinationIP:
			s[1] = destination
			f.putAddress(s, l.Destination)
		case subTLVSourceIP:
			s[1] = source
			f.putAddress(s, l.Source)
		default:
			s[0] = TLVUnrecognized
		}
	}
}

// putAddress writes an address into a sub-TLV of 16 octets, zeros when it is
// not known or not reported.
func (f *TLVFacts) putAddress(s TLV, a netip.Addr) {
	clear(s.Value())
	if a.IsValid() && f.ReportLocation {
		copy(s.Value(), a.Unmap().AsSlice())
	}
}

// markMalformed sets the M flag on t, and on the sub-TLV that makes it
// malformed (RFC 8972 §4.2.1). A Follow-Up Telemetry TLV also gets its
// Sequence Number and Follow-Up Timestamp zeroed (§4.7).
func (t TLV) markMalformed() {
	t[0] |= TLVMalformed
	v := t.Value()
	switch t.Type() {
	case TLVFollowUpTelemetry:
		clear(v[:min(len(v), 12)])
	case TLVLocation, TLVTimestampInformation:
		if t.overruns() || len(v) < 4 {
			return
		}
		if at := malformedSubTLV(v[4:], t.Type() == TLVLocation); at >= 0 && len(v)-4-at >= tlvHeaderSize {
			v[4+at] |= TLVMalformed
		}
	}
}
