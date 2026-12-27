package wire

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"hash"

	"github.com/Akkanbe/gotwamp/internal/twamp/errest"
	"github.com/Akkanbe/gotwamp/internal/twamp/ntptime"
)

// This file is the integrity protection of STAMP: the authenticated base
// packets (RFC 8762 §4.2.2, §4.3.2, with the SSID of RFC 8972 §3) and the HMAC
// TLV (RFC 8972 §4.8). Both are HMAC-SHA-256 truncated to 128 bits under a
// key that the two ends are configured with, and nothing is encrypted. It is
// not the authenticated mode of TWAMP: that one derives the keys of each
// session, uses HMAC-SHA1 and AES, and its Session-Sender packet is shorter.

// STAMPAuthBaseSize is the authenticated STAMP base packet, Session-Sender and
// Session-Reflector alike: 96 octets that the HMAC covers, and the HMAC.
// Octets after it are TLVs.
const STAMPAuthBaseSize = AuthReflectorHeaderSize

// stampAuthCovered are the octets of an authenticated base packet that its
// HMAC covers, "the first six blocks" (RFC 8762 §4.4).
const stampAuthCovered = STAMPAuthBaseSize - hmacSize

// stampAuthSSIDAt is the offset of the SSID in an authenticated base packet
// (RFC 8972 Figures 3 and 4).
const stampAuthSSIDAt = 26

var errShortSTAMPAuthPacket = fmt.Errorf("authenticated stamp packet: %w", ErrShortBuffer)

var errSTAMPHMAC = fmt.Errorf("stamp packet hmac mismatch: %w", ErrIntegrity)

// PutAuthHeader writes the STAMPAuthBaseSize-octet authenticated base packet
// into b, MBZ octets and HMAC cleared, and leaves the TLVs after it untouched.
// STAMPAuth.SealBase fills the HMAC.
//
//	0 Sequence Number, 4–15 MBZ, 16 Timestamp, 24 Error Estimate, 26 SSID,
//	28–95 MBZ, 96 HMAC
func (p *STAMPSenderPacket) PutAuthHeader(b []byte) error {
	if len(b) < STAMPAuthBaseSize {
		return errShortSTAMPAuthPacket
	}
	clear(b[:STAMPAuthBaseSize])
	binary.BigEndian.PutUint32(b[0:], p.Seq)
	binary.BigEndian.PutUint64(b[16:], uint64(p.Timestamp))
	binary.BigEndian.PutUint16(b[24:], uint16(p.ErrorEstimate))
	binary.BigEndian.PutUint16(b[stampAuthSSIDAt:], p.SSID)
	return nil
}

// DecodeAuth decodes an authenticated base packet of at least
// STAMPAuthBaseSize octets. STAMPAuth.OpenBase tells whether it is genuine.
func (p *STAMPSenderPacket) DecodeAuth(b []byte) error {
	if len(b) < STAMPAuthBaseSize {
		return errShortSTAMPAuthPacket
	}
	p.Seq = binary.BigEndian.Uint32(b[0:])
	p.Timestamp = ntptime.Timestamp(binary.BigEndian.Uint64(b[16:]))
	p.ErrorEstimate = errest.Estimate(binary.BigEndian.Uint16(b[24:]))
	p.SSID = STAMPAuthSSID(b)
	return nil
}

// STAMPAuthSSID returns the SSID of an authenticated STAMP packet, sender or
// reflector (RFC 8972 §3). It is readable before the packet is verified, and
// so can choose the key. It is 0 for a packet too short to hold it.
func STAMPAuthSSID(b []byte) uint16 {
	if len(b) < stampAuthSSIDAt+2 {
		return 0
	}
	return binary.BigEndian.Uint16(b[stampAuthSSIDAt:])
}

// ReflectSTAMPAuth turns the authenticated STAMP Session-Sender packet in
// b[:n] into the Session-Reflector reply in place (RFC 8762 §4.3.2), as
// ReflectSTAMP does for the unauthenticated one: the fields are those of
// TWAMP's authenticated reply, and the SSID is copied. The reply has n octets.
// Its HMAC is cleared for STAMPAuth.SealBase, after PutAuthTimestamp.
func (p *ReflectorPacket) ReflectSTAMPAuth(b []byte, n int) (int, error) {
	if n < STAMPAuthBaseSize || n > len(b) {
		return 0, errShortSTAMPAuthPacket
	}
	a := AuthReflectorPacket{
		Seq: p.Seq, Timestamp: p.Timestamp, ErrorEstimate: p.ErrorEstimate, ReceiveTimestamp: p.ReceiveTimestamp,
		SenderTTL: p.SenderTTL, SymmetricalSize: true,
	}
	p.SSID = STAMPAuthSSID(b)
	reply, err := a.Reflect(b, n)
	if err != nil {
		return 0, err
	}
	binary.BigEndian.PutUint16(b[stampAuthSSIDAt:], p.SSID)
	p.SenderSeq, p.SenderTimestamp, p.SenderErrorEstimate = a.SenderSeq, a.SenderTimestamp, a.SenderErrorEstimate
	p.Padding = a.Padding
	return reply, nil
}

// DecodeSTAMPAuth decodes an authenticated STAMP Session-Reflector packet of
// at least STAMPAuthBaseSize octets. Padding, the TLVs, aliases b.
// STAMPAuth.OpenBase tells whether it is genuine.
func (p *ReflectorPacket) DecodeSTAMPAuth(b []byte) error {
	var a AuthReflectorPacket
	if a.Decode(b) != nil {
		return errShortSTAMPAuthPacket
	}
	*p = ReflectorPacket{
		Seq: a.Seq, Timestamp: a.Timestamp, ErrorEstimate: a.ErrorEstimate, ReceiveTimestamp: a.ReceiveTimestamp,
		SenderSeq: a.SenderSeq, SenderTimestamp: a.SenderTimestamp, SenderErrorEstimate: a.SenderErrorEstimate,
		SenderTTL: a.SenderTTL, SSID: STAMPAuthSSID(b), Padding: a.Padding,
	}
	return nil
}

// STAMPAuth computes and verifies the HMACs of STAMP packets with one key. It
// works without allocating and serves one goroutine: a Session-Sender that
// sends and receives in two needs two.
type STAMPAuth struct {
	mac hash.Hash
	sum [sha256.Size]byte
	seq [4]byte
}

// NewSTAMPAuth returns the protection with key, whose length RFC 8762 does
// not limit.
func NewSTAMPAuth(key []byte) *STAMPAuth {
	return &STAMPAuth{mac: hmac.New(sha256.New, key)}
}

// SealBase fills the HMAC of the authenticated base packet in b, sender or
// reflector. The Timestamp lies under the HMAC: write it first.
func (a *STAMPAuth) SealBase(b []byte) error {
	if len(b) < STAMPAuthBaseSize {
		return errShortSTAMPAuthPacket
	}
	copy(b[stampAuthCovered:STAMPAuthBaseSize], a.hmac(nil, b[:stampAuthCovered]))
	return nil
}

// OpenBase verifies the HMAC of the authenticated base packet in b, sender or
// reflector; a mismatch wraps ErrIntegrity.
func (a *STAMPAuth) OpenBase(b []byte) error {
	if len(b) < STAMPAuthBaseSize {
		return errShortSTAMPAuthPacket
	}
	if !hmac.Equal(a.hmac(nil, b[:stampAuthCovered]), b[stampAuthCovered:STAMPAuthBaseSize]) {
		return errSTAMPHMAC
	}
	return nil
}

// SealTLVs fills the HMAC TLV among the TLVs in b, the octets after a base
// packet with the Sequence Number seq. Without one it does nothing.
func (a *STAMPAuth) SealTLVs(b []byte, seq uint32) {
	if at := hmacTLVOffset(b); at >= 0 && len(b) >= at+tlvHeaderSize+tlvHMACSize {
		a.sealTLVs(b, at, seq)
	}
}

// sealTLVs fills the HMAC TLV at b[at:].
//
//declscope:shared // tlvreflect.go makes that of the reply
func (a *STAMPAuth) sealTLVs(b []byte, at int, seq uint32) {
	binary.BigEndian.PutUint32(a.seq[:], seq)
	copy(b[at+tlvHeaderSize:at+tlvHeaderSize+tlvHMACSize], a.hmac(a.seq[:], b[:at]))
}

// verifyTLVs reports whether the HMAC TLV at b[at:] is well formed, where it
// has to be and right: it "MUST follow all TLVs included in a STAMP test
// packet except for the Extra Padding TLV", and any other position is a
// failed verification (RFC 8972 §4.8).
//
//declscope:shared // tlvreflect.go verifies the request with it, tlvrequest.go the reply
func (a *STAMPAuth) verifyTLVs(b []byte, at int, seq uint32) bool {
	t, rest := NextTLV(b[at:])
	if t == nil || t.Flags()&TLVMalformed != 0 || t.Malformed() {
		return false
	}
	for next, rest := NextTLV(rest); next != nil; next, rest = NextTLV(rest) {
		if next.Type() != TLVExtraPadding {
			return false
		}
	}
	binary.BigEndian.PutUint32(a.seq[:], seq)
	return hmac.Equal(a.hmac(a.seq[:], b[:at]), t.Value())
}

// hmac returns the truncated HMAC of the concatenation of x and y, valid until
// the next call.
func (a *STAMPAuth) hmac(x, y []byte) []byte {
	a.mac.Reset()
	a.mac.Write(x)
	a.mac.Write(y)
	return a.mac.Sum(a.sum[:0])[:hmacSize]
}

// hmacTLVOffset returns the offset of the first HMAC TLV in b, or -1.
//
//declscope:shared // both ends look for it before they read a TLV
func hmacTLVOffset(b []byte) int {
	for at := 0; ; {
		t, _ := NextTLV(b[at:])
		if t == nil {
			return -1
		}
		if t.Type() == TLVHMAC {
			return at
		}
		at += len(t)
	}
}

// onlyExtraPadding reports whether b is a single Extra Padding TLV, the one
// extension that an authenticated packet may have without an HMAC TLV (RFC
// 8972 §4.8).
//
//declscope:shared // tlvreflect.go asks for the HMAC TLV otherwise
func onlyExtraPadding(b []byte) bool {
	t, rest := NextTLV(b)
	return t != nil && t.Type() == TLVExtraPadding && len(rest) == 0
}
