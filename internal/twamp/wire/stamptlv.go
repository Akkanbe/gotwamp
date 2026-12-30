package wire

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"strconv"

	"github.com/Akkanbe/gotwamp/internal/twamp/ntptime"
)

// This file is the codec of the STAMP TLVs (RFC 8972 §4): the walk over the
// octets after a base packet, and the value of each type. A TLV is read and
// written in the memory of its packet.

// tlvHeaderSize is the Flags, Type and Length of a TLV.
//
//declscope:shared // tlvrequest.go and tlvreflect.go step over it
const tlvHeaderSize = 4

// Flags of a STAMP TLV (RFC 8972 §4, Table 3).
const (
	// TLVUnrecognized (U) is set by the Session-Sender on every TLV and by
	// the Session-Reflector on the TLVs it did not process.
	TLVUnrecognized = 0x80
	// TLVMalformed (M) is set by the Session-Reflector on a TLV whose length
	// is wrong for its type or runs past the packet; it processes no further
	// TLV.
	TLVMalformed = 0x40
	// tlvIntegrity (I) is set by the Session-Reflector on every TLV of a
	// packet whose HMAC TLV did not verify.
	//
	//declscope:shared // ReadTLVs (tlvrequest.go) looks for it, tlvreflect.go sets it
	tlvIntegrity = 0x20
)

// TLVType is the type of a STAMP TLV (RFC 8972 Table 2).
type TLVType uint8

// TLVType values.
const (
	TLVExtraPadding         TLVType = 1
	TLVLocation             TLVType = 2
	TLVTimestampInformation TLVType = 3
	TLVClassOfService       TLVType = 4
	TLVDirectMeasurement    TLVType = 5
	TLVAccessReport         TLVType = 6
	TLVFollowUpTelemetry    TLVType = 7
	TLVHMAC                 TLVType = 8
)

// tlvNames are the types by the names of the configuration.
var tlvNames = map[TLVType]string{
	TLVExtraPadding:         "extra_padding",
	TLVLocation:             "location",
	TLVTimestampInformation: "timestamp_information",
	TLVClassOfService:       "class_of_service",
	TLVDirectMeasurement:    "direct_measurement",
	TLVAccessReport:         "access_report",
	TLVFollowUpTelemetry:    "follow_up_telemetry",
	TLVHMAC:                 "hmac",
}

// String returns the name of t, or its number.
func (t TLVType) String() string {
	if s, ok := tlvNames[t]; ok {
		return s
	}
	return strconv.Itoa(int(t))
}

// Lengths of the value of each type. Extra Padding has any length; Location
// and Timestamp Information have at least the one here, sub-TLVs following.
//
//declscope:shared // tlvrequest.go sizes the requests with them
const (
	tlvLocationSize          = 4
	tlvTimestampInfoSize     = 4
	tlvClassOfServiceSize    = 4
	tlvDirectMeasurementSize = 12
	tlvFollowUpSize          = 16
)

const tlvAccessReportSize = 4

// tlvHMACSize is the HMAC TLV without its header.
//
//declscope:shared // stampauth.go verifies and fills it
const tlvHMACSize = 16

// The types for Private Use, of TLVs and of sub-TLVs (RFC 8972 Tables 1 and
// 4), whose value begins with the SMI enterprise code of the vendor (§4).
const (
	tlvPrivateUseFirst    TLVType = 252
	tlvPrivateUseLast     TLVType = 254
	tlvEnterpriseCodeSize         = 4
)

// TLV is one STAMP TLV, header included, in the memory of its packet.
// NextTLV returns it; it has at least a header.
type TLV []byte

// HasTLVs reports whether b, the octets after a STAMP base packet, are taken
// for TLVs: the first octet must carry the flags every Session-Sender sets
// (100xxxxx, RFC 8972 §4). Otherwise they are the padding of a TWAMP Light
// sender, which is how SR Linux tells the two apart (SPEC §6.7).
func HasTLVs(b []byte) bool {
	return len(b) >= tlvHeaderSize && b[0]&(TLVUnrecognized|TLVMalformed|tlvIntegrity) == TLVUnrecognized
}

// NextTLV splits the first TLV off b. A TLV that runs past b takes all of it,
// and is malformed. Fewer octets than a header hold no TLV: it returns nil.
func NextTLV(b []byte) (t TLV, rest []byte) {
	if len(b) < tlvHeaderSize {
		return nil, b
	}
	n := min(len(b), tlvHeaderSize+int(binary.BigEndian.Uint16(b[2:])))
	return TLV(b[:n:n]), b[n:]
}

// Flags returns the flags octet.
func (t TLV) Flags() uint8 { return t[0] }

// Type returns the type.
func (t TLV) Type() TLVType { return TLVType(t[1]) }

// Value returns the value, shorter than the Length field says when the TLV
// runs past the packet.
func (t TLV) Value() []byte { return t[tlvHeaderSize:] }

// overruns reports whether the TLV runs past the packet.
//
//declscope:shared // tlvreflect.go marks such a TLV whatever its type
func (t TLV) overruns() bool {
	return int(binary.BigEndian.Uint16(t[2:])) != len(t)-tlvHeaderSize
}

// Malformed reports whether the TLV runs past the packet or its length is
// not valid for its type (RFC 8972 §4), the sub-TLVs of Location and
// Timestamp Information included. A type for Private Use has room for the
// enterprise code of its vendor. The length of any other type that RFC 8972
// does not define is not known to be wrong.
func (t TLV) Malformed() bool {
	if t.overruns() {
		return true
	}
	n := len(t.Value())
	switch t.Type() {
	case TLVLocation:
		return n < tlvLocationSize || malformedSubTLV(t.Value()[tlvLocationSize:], true) >= 0
	case TLVTimestampInformation:
		return n < tlvTimestampInfoSize || malformedSubTLV(t.Value()[tlvTimestampInfoSize:], false) >= 0
	case TLVClassOfService:
		return n != tlvClassOfServiceSize
	case TLVDirectMeasurement:
		return n != tlvDirectMeasurementSize
	case TLVAccessReport:
		return n != tlvAccessReportSize
	case TLVFollowUpTelemetry:
		return n != tlvFollowUpSize
	case TLVHMAC:
		return n != tlvHMACSize
	}
	return t.lacksEnterpriseCode()
}

// lacksEnterpriseCode reports whether t, a TLV or a sub-TLV, has a type for
// Private Use but no room for the enterprise code: "the length MUST be at
// least 4" (RFC 8972 §4).
func (t TLV) lacksEnterpriseCode() bool {
	return t.Type() >= tlvPrivateUseFirst && t.Type() <= tlvPrivateUseLast && len(t.Value()) < tlvEnterpriseCodeSize
}

// malformedSubTLV returns the offset of the first malformed sub-TLV in b, or
// -1. One that arrived with the M flag is, which has the same effect as on a
// TLV (RFC 8972 §4.2.1), and so are octets too few for a header. location
// checks the length of the types of the Location TLV.
//
//declscope:shared // tlvreflect.go marks the sub-TLV with it
func malformedSubTLV(b []byte, location bool) int {
	rest := b
	for len(rest) > 0 {
		at := len(b) - len(rest)
		var s TLV
		if s, rest = NextTLV(rest); s == nil || s.Flags()&TLVMalformed != 0 || s.overruns() || s.lacksEnterpriseCode() {
			return at
		}
		if n := locationSubTLVSize(s[1]); location && n > 0 && len(s) != tlvHeaderSize+n {
			return at
		}
	}
	return -1
}

// Sub-TLV types of the Location TLV (RFC 8972 Table 5). The Session-Sender
// asks with the generic types, and the Session-Reflector answers with the
// type of the address it has.
//
//declscope:shared // tlvrequest.go asks with them and tlvreflect.go answers
const (
	subTLVSourceMAC       = 1
	subTLVSourceEUI48     = 2
	subTLVSourceEUI64     = 3
	subTLVDestinationIP   = 4
	subTLVDestinationIPv4 = 5
	subTLVDestinationIPv6 = 6
	subTLVSourceIP        = 7
	subTLVSourceIPv4      = 8
	subTLVSourceIPv6      = 9
)

// locationSubTLVSize returns the length of the value of a Location sub-TLV,
// 0 for a type RFC 8972 does not define.
//
//declscope:shared // tlvrequest.go sizes the request with it
func locationSubTLVSize(subType uint8) int {
	switch {
	case subType >= subTLVSourceMAC && subType <= subTLVSourceEUI64:
		return 8
	case subType >= subTLVDestinationIP && subType <= subTLVSourceIPv6:
		return 16
	}
	return 0
}

// Location is the content of a Location TLV (RFC 8972 §4.2): where the
// Session-Reflector saw the packet come from and arrive at. The zero value of
// a field means it was not asked for or not reported.
type Location struct {
	DestinationPort, SourcePort uint16
	Destination, Source         netip.Addr
	// SourceMAC is the source EUI-48 or EUI-64 address, 6 or 8 octets.
	SourceMAC []byte
}

// Location decodes the value of a Location TLV that is not malformed.
func (t TLV) Location() Location {
	v := t.Value()
	l := Location{DestinationPort: binary.BigEndian.Uint16(v), SourcePort: binary.BigEndian.Uint16(v[2:])}
	for rest := v[tlvLocationSize:]; len(rest) > 0; {
		var s TLV
		s, rest = NextTLV(rest)
		if s.Flags()&TLVUnrecognized != 0 || allZero(s.Value()) {
			continue
		}
		switch b := s.Value(); s[1] {
		case subTLVSourceEUI48:
			l.SourceMAC = append([]byte(nil), b[:6]...)
		case subTLVSourceEUI64:
			l.SourceMAC = append([]byte(nil), b...)
		case subTLVDestinationIPv4:
			l.Destination = netip.AddrFrom4([4]byte(b))
		case subTLVDestinationIPv6:
			l.Destination = netip.AddrFrom16([16]byte(b))
		case subTLVSourceIPv4:
			l.Source = netip.AddrFrom4([4]byte(b))
		case subTLVSourceIPv6:
			l.Source = netip.AddrFrom16([16]byte(b))
		}
	}
	return l
}

// allZero reports whether b holds zeros only.
func allZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

// SyncSource is what a clock is synchronized to (RFC 8972 Table 7).
type SyncSource uint8

// SyncSource values. 0 is reserved: gotwamp writes it when the source is not
// known.
const (
	SyncUnknown     SyncSource = 0
	SyncNTP         SyncSource = 1
	SyncPTP         SyncSource = 2
	SyncSSUBITS     SyncSource = 3
	SyncGNSS        SyncSource = 4
	SyncFreeRunning SyncSource = 5
)

// String returns the name of s in the results, or its number.
func (s SyncSource) String() string {
	return nameOf(uint8(s), "not_reported", "ntp", "ptp", "ssu_bits", "gnss", "free_running")
}

// nameOf returns the name of v, the index of names, or its number.
//
//declscope:shared // tlvrequest.go names the states with it
func nameOf(v uint8, names ...string) string {
	if int(v) < len(names) {
		return names[v]
	}
	return strconv.Itoa(int(v))
}

// TimestampMethod is how a timestamp was taken (RFC 8972 Table 9).
type TimestampMethod uint8

// TimestampMethod values. 0 is reserved: no timestamp, or not known.
const (
	TimestampMethodUnknown TimestampMethod = 0
	TimestampHWAssist      TimestampMethod = 1
	TimestampSWLocal       TimestampMethod = 2
	TimestampControlPlane  TimestampMethod = 3
)

// String returns the name of m in the results, or its number.
func (m TimestampMethod) String() string {
	return nameOf(uint8(m), "not_reported", "hw_assist", "sw_local", "control_plane")
}

// TimestampInfo is the content of a Timestamp Information TLV (RFC 8972
// §4.3): the clock and the method behind T2 (in) and T3 (out).
type TimestampInfo struct {
	SyncIn    SyncSource
	MethodIn  TimestampMethod
	SyncOut   SyncSource
	MethodOut TimestampMethod
}

// TimestampInfo decodes a Timestamp Information TLV that is not malformed.
func (t TLV) TimestampInfo() TimestampInfo {
	v := t.Value()
	return TimestampInfo{SyncSource(v[0]), TimestampMethod(v[1]), SyncSource(v[2]), TimestampMethod(v[3])}
}

// putTimestampInfo writes i into a Timestamp Information TLV that is not
// malformed.
//
//declscope:shared // tlvreflect.go fills the TLV with it
func (t TLV) putTimestampInfo(i TimestampInfo) {
	v := t.Value()
	v[0], v[1], v[2], v[3] = uint8(i.SyncIn), uint8(i.MethodIn), uint8(i.SyncOut), uint8(i.MethodOut)
}

// ClassOfService is the content of a Class of Service TLV (RFC 8972 §4.4).
type ClassOfService struct {
	// DSCP1 is the DSCP the Session-Sender wants on the reply.
	DSCP1 uint8
	// DSCP2 and ECN are what the packet arrived with at the
	// Session-Reflector.
	DSCP2, ECN uint8
	// RP is 1 when the Session-Reflector did not use DSCP1.
	RP uint8
}

// ClassOfService decodes a Class of Service TLV that is not malformed.
func (t TLV) ClassOfService() ClassOfService {
	v := binary.BigEndian.Uint16(t.Value())
	return ClassOfService{DSCP1: uint8(v >> 10), DSCP2: uint8(v >> 4 & 63), ECN: uint8(v >> 2 & 3), RP: uint8(v & 3)} //nolint:gosec // G115: masked
}

// putClassOfService writes c into a Class of Service TLV that is not
// malformed.
//
//declscope:shared // tlvrequest.go and tlvreflect.go fill the TLV with it
func (t TLV) putClassOfService(c ClassOfService) {
	v := t.Value()
	binary.BigEndian.PutUint16(v, uint16(c.DSCP1&63)<<10|uint16(c.DSCP2&63)<<4|uint16(c.ECN&3)<<2|uint16(c.RP&3))
	v[2], v[3] = 0, 0
}

// DirectMeasurement is the content of a Direct Measurement TLV (RFC 8972
// §4.5), three counters of the in-profile packets.
type DirectMeasurement struct {
	// SenderTx is S_TxC, the packets the Session-Sender transmitted.
	SenderTx uint32
	// ReflectorRx and ReflectorTx are R_RxC and R_TxC, the packets the
	// Session-Reflector received and transmitted.
	ReflectorRx, ReflectorTx uint32
}

// DirectMeasurement decodes a Direct Measurement TLV that is not malformed.
func (t TLV) DirectMeasurement() DirectMeasurement {
	v := t.Value()
	return DirectMeasurement{binary.BigEndian.Uint32(v), binary.BigEndian.Uint32(v[4:]), binary.BigEndian.Uint32(v[8:])}
}

// PutDirectMeasurement writes d into a Direct Measurement TLV that is not
// malformed.
func (t TLV) PutDirectMeasurement(d DirectMeasurement) {
	v := t.Value()
	binary.BigEndian.PutUint32(v, d.SenderTx)
	binary.BigEndian.PutUint32(v[4:], d.ReflectorRx)
	binary.BigEndian.PutUint32(v[8:], d.ReflectorTx)
}

// AccessReport is the content of an Access Report TLV (RFC 8972 §4.6).
type AccessReport struct {
	// ID is 1 for a 3GPP access and 2 for a non-3GPP access.
	ID uint8
	// ReturnCode is 1 when the access is available and 2 when it is not.
	ReturnCode uint8
}

// AccessReport decodes an Access Report TLV that is not malformed.
func (t TLV) AccessReport() AccessReport {
	v := t.Value()
	return AccessReport{ID: v[0] >> 4, ReturnCode: v[1]}
}

// FollowUp is the content of a Follow-Up Telemetry TLV (RFC 8972 §4.7), the
// zero value when the Session-Reflector has no earlier reply to report.
type FollowUp struct {
	// Seq is the Session-Reflector Sequence Number of the last reply.
	Seq uint32
	// Timestamp is when that reply was sent, in the format of the reply that
	// carries the TLV.
	Timestamp ntptime.Timestamp
	// Method is how Timestamp was taken.
	Method TimestampMethod
}

// FollowUp decodes a Follow-Up Telemetry TLV that is not malformed.
func (t TLV) FollowUp() FollowUp {
	v := t.Value()
	return FollowUp{binary.BigEndian.Uint32(v), ntptime.Timestamp(binary.BigEndian.Uint64(v[4:])), TimestampMethod(v[12])}
}

// putFollowUp writes f into a Follow-Up Telemetry TLV that is not malformed.
//
//declscope:shared // tlvreflect.go fills the TLV with it
func (t TLV) putFollowUp(f FollowUp) {
	v := t.Value()
	binary.BigEndian.PutUint32(v, f.Seq)
	binary.BigEndian.PutUint64(v[4:], uint64(f.Timestamp))
	binary.BigEndian.PutUint32(v[12:], uint32(f.Method)<<24)
}

// putTLV writes the header of a TLV that fills b as a Session-Sender does:
// U set, M and I clear (RFC 8972 §4). b must hold the header and at most
// 65535 octets of value, which is left as it is.
//
//declscope:shared // stamp.go and tlvrequest.go write their TLVs with it
func putTLV(b []byte, typ TLVType) error {
	if len(b) < tlvHeaderSize || len(b)-tlvHeaderSize > 0xffff {
		return fmt.Errorf("tlv of %d octets: %w", len(b), ErrShortBuffer)
	}
	b[0], b[1] = TLVUnrecognized, uint8(typ)
	binary.BigEndian.PutUint16(b[2:], uint16(len(b)-tlvHeaderSize)) //nolint:gosec // G115: bounded above
	return nil
}
