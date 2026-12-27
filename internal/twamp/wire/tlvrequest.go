package wire

import "fmt"

// This file is the Session-Sender's side of the STAMP TLVs (RFC 8972 §4):
// the TLVs that ask a Session-Reflector for something, and what the reply
// says about each.

// RequestTLVs are the types that a Session-Sender can ask with (TLVRequest).
var RequestTLVs = []TLVType{TLVLocation, TLVTimestampInformation, TLVClassOfService, TLVDirectMeasurement, TLVFollowUpTelemetry}

// TLVRequest are the TLVs that a Session-Sender puts after the STAMP base
// packet to ask the Session-Reflector for something. An Extra Padding TLV may
// follow them (PutExtraPadding).
type TLVRequest struct {
	// Types are the TLVs in the order of the packet, each one of RequestTLVs.
	Types []TLVType
	// ReplyDSCP is the DSCP that a Class of Service TLV wants on the reply.
	ReplyDSCP uint8
	// HMAC adds an HMAC TLV behind the others, which protects them (RFC 8972
	// §4.8). STAMPAuth.SealTLVs fills it.
	HMAC bool
}

// locationRequest are the sub-TLVs a Location TLV asks with.
var locationRequest = [...]uint8{subTLVSourceMAC, subTLVDestinationIP, subTLVSourceIP}

// requestSize returns the octets of a TLV that asks for typ, header included.
func requestSize(typ TLVType) int {
	switch typ {
	case TLVLocation:
		n := tlvHeaderSize + tlvLocationSize
		for _, s := range locationRequest {
			n += tlvHeaderSize + locationSubTLVSize(s)
		}
		return n
	case TLVTimestampInformation:
		return tlvHeaderSize + tlvTimestampInfoSize
	case TLVClassOfService:
		return tlvHeaderSize + tlvClassOfServiceSize
	case TLVDirectMeasurement:
		return tlvHeaderSize + tlvDirectMeasurementSize
	case TLVFollowUpTelemetry:
		return tlvHeaderSize + tlvFollowUpSize
	}
	return 0 // not one of RequestTLVs
}

// Size returns the number of octets the TLVs of r take.
func (r TLVRequest) Size() int {
	n := 0
	for _, typ := range r.Types {
		n += requestSize(typ)
	}
	if r.HMAC {
		n += tlvHeaderSize + tlvHMACSize
	}
	return n
}

// Put writes the TLVs of r into the first r.Size() octets of b: the U flag
// set, and the information fields zero except DSCP1. The caller counts its
// packets with TLV.PutDirectMeasurement, and then seals the HMAC TLV.
func (r TLVRequest) Put(b []byte) error {
	if len(b) < r.Size() {
		return errShortSTAMPPacket
	}
	for _, typ := range r.Types {
		n := requestSize(typ)
		if n == 0 {
			return fmt.Errorf("no request with the stamp tlv %v", typ)
		}
		t := TLV(b[:n])
		b = b[n:]
		clear(t)
		_ = putTLV(t, typ) // cannot fail: the sizes are known
		switch typ {
		case TLVLocation:
			v := t.Value()[tlvLocationSize:]
			for _, s := range locationRequest {
				n := tlvHeaderSize + locationSubTLVSize(s)
				_ = putTLV(v[:n], TLVType(s))
				v = v[n:]
			}
		case TLVClassOfService:
			t.putClassOfService(ClassOfService{DSCP1: r.ReplyDSCP})
		}
	}
	if r.HMAC {
		t := b[:tlvHeaderSize+tlvHMACSize]
		clear(t)
		_ = putTLV(t, TLVHMAC) // cannot fail either
	}
	return nil
}

// TLVStatus is what became of one TLV of a request, as the reply tells it.
type TLVStatus uint8

// TLVStatus values.
const (
	// TLVMissing: the reply does not have the TLV where the request had it.
	// The reflector does not copy what follows the base packet, or moves it;
	// only the Extra Padding TLV may change places with the HMAC TLV.
	TLVMissing TLVStatus = iota
	// TLVAnswered: the reflector processed the TLV; its value may be read.
	TLVAnswered
	// TLVNotUnderstood: the U flag is set, and the TLV is to be skipped.
	TLVNotUnderstood
	// TLVRejected: the M flag is set, or the reply is malformed there. This
	// TLV and those after it are not to be processed.
	TLVRejected
	// TLVNotVerified: the integrity of the TLVs is not certain, which
	// discards all of them. A TLV of the reply has the I flag, or the reply
	// has not the HMAC TLV that the request asks for with its own, or not the
	// right one.
	TLVNotVerified
)

// String returns the name of s in the results.
func (s TLVStatus) String() string {
	return nameOf(uint8(s), "missing", "answered", "not_understood", "malformed", "not_verified")
}

// ReadTLVs validates the TLVs of a reply as RFC 8972 §4 tells a
// Session-Sender. sent and got are the octets after the base packet of the
// request and of the reply. For each TLV of sent it calls f with the status
// and, when the status is TLVAnswered, the TLV of the reply.
//
//   - "If the U flag is set, the STAMP system MUST skip the processing of the
//     TLV."
//   - "If the M flag is set, the STAMP system MUST stop processing the
//     remainder of the extended STAMP packet."
//   - "If the I flag is set, the STAMP system MUST discard all TLVs and MUST
//     stop processing the remainder of the extended STAMP packet."
//
// Where sent has an HMAC TLV, auth verifies that of the reply, whose Sequence
// Number is seq, before any TLV is TLVAnswered (RFC 8972 §4.8). Otherwise auth
// may be nil.
func ReadTLVs(sent, got []byte, auth *STAMPAuth, seq uint32, f func(typ TLVType, status TLVStatus, t TLV)) {
	end := TLVMissing // the status of what is left once the walk of got has ended
	verified := true
	if hmacTLVOffset(sent) >= 0 {
		// A reflector that knows nothing of the HMAC TLV returns it with the U
		// flag: that is no failure, but verifies nothing.
		verified = false
		if at := hmacTLVOffset(got); at >= 0 && got[at]&(TLVUnrecognized|TLVMalformed) == 0 {
			if verified = auth != nil && auth.verifyTLVs(got, at, seq); !verified {
				end = TLVNotVerified
			}
		}
	}
	if integrityFailed(got) {
		end = TLVNotVerified
	}
	if end == TLVNotVerified {
		got = nil
	}
	var passed TLV // the Extra Padding TLV that stood in front of the HMAC TLV
	for {
		var s, t TLV
		if s, sent = NextTLV(sent); s == nil {
			return
		}
		if t, passed = passed, nil; t == nil {
			t, got = NextTLV(got)
		}
		if t != nil && t.Type() == TLVExtraPadding && s.Type() == TLVHMAC {
			// "The HMAC TLV MUST follow all TLVs included in a STAMP test
			// packet except for the Extra Padding TLV" (RFC 8972 §4.8): the
			// reflector may choose the other side.
			passed = t
			t, got = NextTLV(got)
		}
		if t == nil || t.Type() != s.Type() || len(t) != len(s) && !t.overruns() {
			f(s.Type(), end, nil)
			got, passed = nil, nil
			continue
		}
		switch flags := t.Flags(); {
		case flags&TLVMalformed != 0 || t.Malformed():
			// The TLVs behind it cannot be trusted either.
			end, got, passed = TLVRejected, nil, nil
			f(s.Type(), end, nil)
		case flags&TLVUnrecognized != 0:
			f(s.Type(), TLVNotUnderstood, nil)
		case !verified:
			f(s.Type(), TLVNotVerified, nil)
		default:
			f(s.Type(), TLVAnswered, t)
		}
	}
}

// integrityFailed reports whether a TLV of b, up to a malformed one, has the
// I flag.
func integrityFailed(b []byte) bool {
	for {
		t, rest := NextTLV(b)
		if t == nil || t.Flags()&TLVMalformed != 0 {
			return false
		}
		if t.Flags()&tlvIntegrity != 0 {
			return true
		}
		b = rest
	}
}
