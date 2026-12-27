package wire

import (
	"encoding/binary"
	"fmt"

	"github.com/Akkanbe/gotwamp/internal/twamp/errest"
	"github.com/Akkanbe/gotwamp/internal/twamp/ntptime"
)

// This file is the unauthenticated STAMP base packet (RFC 8762 §4.2.1,
// §4.3.1) with the SSID of RFC 8972 §3. The TLVs that follow it are in
// stamptlv.go. STAMP packets are TWAMP-Test packets on the wire (RFC 8972
// §3): the Session-Reflector fields are at the same offsets, offset 14–15
// carries the SSID, and both base packets are 44 octets.

// STAMPBaseSize is the unauthenticated STAMP base packet, Session-Sender and
// Session-Reflector alike. Octets after it are TLVs (RFC 8972 §4).
const STAMPBaseSize = 44

//declscope:shared // tlvrequest.go returns it for a packet too short for its TLVs
var errShortSTAMPPacket = fmt.Errorf("stamp packet: %w", ErrShortBuffer)

// STAMPSenderPacket is the unauthenticated STAMP Session-Sender base packet
// (RFC 8762 §4.2.1, RFC 8972 §3).
//
//	0 Sequence Number, 4 Timestamp, 12 Error Estimate, 14 SSID, 16–43 MBZ
type STAMPSenderPacket struct {
	Seq           uint32
	Timestamp     ntptime.Timestamp
	ErrorEstimate errest.Estimate
	// SSID identifies the session to the reflector; 0 means none.
	SSID uint16
}

// PutHeader writes the STAMPBaseSize-octet base packet into b, MBZ octets
// cleared, and leaves the TLVs after it untouched.
func (p *STAMPSenderPacket) PutHeader(b []byte) error {
	if len(b) < STAMPBaseSize {
		return errShortSTAMPPacket
	}
	clear(b[:STAMPBaseSize])
	binary.BigEndian.PutUint32(b[0:], p.Seq)
	binary.BigEndian.PutUint64(b[4:], uint64(p.Timestamp))
	binary.BigEndian.PutUint16(b[12:], uint16(p.ErrorEstimate))
	binary.BigEndian.PutUint16(b[14:], p.SSID)
	return nil
}

// PutExtraPadding writes an Extra Padding TLV filling b, whose value is left
// as it is (RFC 8972 §4.1): the Session-Sender sets the U flag. b must hold
// at least the 4-octet TLV header and at most 65535 octets of value.
func PutExtraPadding(b []byte) error {
	return putTLV(b, TLVExtraPadding)
}

// STAMPSSID returns the SSID of a STAMP packet, sender or reflector (RFC
// 8972 §3), which is MBZ in TWAMP. It is 0 for a packet too short to hold it.
func STAMPSSID(b []byte) uint16 {
	if len(b) < SenderHeaderSize+2 {
		return 0
	}
	return binary.BigEndian.Uint16(b[SenderHeaderSize:])
}

// ReflectSTAMP turns the STAMP Session-Sender packet in b[:n] into the
// Session-Reflector reply in place (RFC 8762 §4.3.1) and returns its length,
// max(n, STAMPBaseSize). Like Reflect, the header takes Seq, Timestamp,
// ErrorEstimate, ReceiveTimestamp and SenderTTL from p and the Sender
// fields from the packet; the SSID is copied from offset 14 (RFC 8972 §3)
// and offsets 41–43 are MBZ, so HasDSCPECN does not apply. A request shorter
// than the base gets the base packet; the octets after the base stay where
// they are, to be reflected (RFC 8762 §4.6). p.Padding is set to them; process
// them with TLVFacts.ReflectTLVs.
func (p *ReflectorPacket) ReflectSTAMP(b []byte, n int) (int, error) {
	if n < SenderHeaderSize || n > len(b) || len(b) < STAMPBaseSize {
		return 0, errShortSTAMPPacket
	}
	p.SenderSeq = binary.BigEndian.Uint32(b[0:])
	p.SenderTimestamp = ntptime.Timestamp(binary.BigEndian.Uint64(b[4:]))
	p.SenderErrorEstimate = errest.Estimate(binary.BigEndian.Uint16(b[12:]))
	p.SSID = STAMPSSID(b[:n])
	reply := max(n, STAMPBaseSize)
	clear(b[n:reply])
	h := *p
	h.HasDSCPECN = false
	h.putHeader(b[:ReflectorHeaderSize])
	clear(b[ReflectorHeaderSize:STAMPBaseSize])
	p.Padding = b[STAMPBaseSize:reply]
	return reply, nil
}
