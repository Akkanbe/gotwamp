package wire

import "fmt"

// PaddingLayout describes the test packets of a session under RFC 6038
// Reflect Octets (Modes bit 5) and Symmetrical Size (Modes bit 6), from the
// Request-TW-Session fields and the Modes negotiated. The zero value is the
// plain RFC 5357 layout, where all the padding is ordinary padding.
//
// Padding Length counts the same octets in every layout: those after the
// Session-Sender header (RFC 6038 §4.2). Under Symmetrical Size the header
// grows by the MBZ octets that stand in for the larger reflector header, 27
// or 64 when authenticated (RFC 6038 §5.1.4, EID 5549); the reflector then
// keeps the padding in place, so both packets have the same length
// (§5.2.2). Without it, the reflector drops the last 27 or 64 octets of the
// padding (RFC 5357 §4.2.1, RFC 6038 §5.2.1, EID 6410).
//
// DSCP and ECN Monitoring makes the unauthenticated reflector header 44
// octets, so there the reflector drops 30 octets, but never one of the
// octets to be reflected: the padding only has to leave the 27 octets of
// RFC 6038, and a reply to one that leaves 27 to 29 is up to three octets
// longer than the packet it answers (see ReplySize). Under Symmetrical Size
// the MBZ octets are the 28 of RFC 7750 Figure 4, two short of that header:
// the reflector moves the padding by two octets and drops its last two, and
// the lengths match from a Padding Length of 2. The authenticated header
// does not grow.
type PaddingLayout struct {
	// SymmetricalSize is set when Symmetrical Size is in use.
	SymmetricalSize bool
	// DSCPECN is set when DSCP and ECN Monitoring (RFC 7750, Modes bit 8)
	// is in use.
	DSCPECN bool
	// ReflectLength is "Length of padding to reflect" (Reflect Octets): the
	// octets at the start of the padding that the reflector returns
	// verbatim at the start of its own.
	ReflectLength uint16
}

// SenderHeaderSize returns the Session-Sender header of mode under l: the
// header of the security mode, plus the MBZ octets of Symmetrical Size.
func (l PaddingLayout) SenderHeaderSize(mode SecurityMode) int {
	switch {
	case !l.SymmetricalSize:
		return mode.SenderHeaderSize()
	case l.DSCPECN && mode.TestMode() == SecurityUnauthenticated:
		return symmetricalDSCPECNHeaderSize
	default:
		return mode.SenderHeaderSize() + mode.PaddingTruncation()
	}
}

// growsReply reports whether a reply in mode may be longer than its request
// to hold all the octets to be reflected: only with the 44-octet header of
// DSCP and ECN Monitoring, for which RFC 6038 does not reserve padding.
func (l PaddingLayout) growsReply(mode SecurityMode) bool {
	return l.DSCPECN && !l.SymmetricalSize && mode.TestMode() == SecurityUnauthenticated
}

// ReplySize returns the length of the Session-Reflector packet that answers a
// Session-Sender packet of n octets in mode: n, or the reflector header where
// that is longer. With DSCP and ECN Monitoring but not Symmetrical Size, an
// unauthenticated reply also holds every octet to be reflected that the
// request carries, max(n, 44 + ReflectLength) for a valid Padding Length.
func (l PaddingLayout) ReplySize(mode SecurityMode, n int) int {
	if l.growsReply(mode) {
		carried := max(0, min(int(l.ReflectLength), n-SenderHeaderSize))
		return max(n, ReflectorDSCPECNHeaderSize+carried)
	}
	header := mode.ReflectorHeaderSize()
	if l.DSCPECN && mode.TestMode() == SecurityUnauthenticated {
		header = ReflectorDSCPECNHeaderSize
	}
	return max(n, header)
}

// reserved returns how many octets of padding a request must have after the
// octets to be reflected, for the reflector to drop: 27 or 64 (RFC 6038 §4.2,
// EID 6409), with DSCP and ECN Monitoring too. RFC 7750 §2.2.2 asks for no
// more than a SHOULD of 28 octets in all, so the reply grows instead. Under
// Symmetrical Size it is 0, or the 2 that DSCP and ECN Monitoring drops.
func (l PaddingLayout) reserved(mode SecurityMode) int {
	switch {
	case !l.SymmetricalSize:
		return mode.PaddingTruncation()
	case l.DSCPECN && mode.TestMode() == SecurityUnauthenticated:
		return ReflectorDSCPECNHeaderSize - symmetricalDSCPECNHeaderSize
	default:
		return 0
	}
}

// Sender splits the Packet Padding of a Session-Sender packet, the octets
// after SenderHeaderSize, into the octets to be reflected and the additional
// padding. Parts the padding is too short for are shortened. The slices
// alias padding.
func (l PaddingLayout) Sender(padding []byte) (reflected, additional []byte) {
	return cut(padding, int(l.ReflectLength))
}

// Reflector splits the Packet Padding of a Session-Reflector packet into the
// reflected octets and the additional padding (RFC 6038 §5.2.1). The
// slices alias padding.
func (l PaddingLayout) Reflector(padding []byte) (reflected, additional []byte) {
	return cut(padding, int(l.ReflectLength))
}

// Validate checks the Padding Length of a session that uses Reflect Octets
// against the layout in mode (RFC 6038 §4.2, EID 6409): it must exceed the
// length to reflect, which may be 0, and, where the reflector truncates,
// also leave 27 octets, or 64 when authenticated (2 under both Symmetrical
// Size and unauthenticated DSCP and ECN Monitoring). An error means Accept
// 3. Without Reflect Octets every Padding Length is valid.
func (l PaddingLayout) Validate(mode SecurityMode, paddingLength uint32) error {
	least := uint32(l.ReflectLength) + uint32(max(1, l.reserved(mode))) //nolint:gosec // G115: at most 64
	if paddingLength < least {
		return fmt.Errorf("padding %d is too short for reflect octets with %d octets to reflect (at least %d)", paddingLength, l.ReflectLength, least)
	}
	return nil
}

// cut splits b after n octets, or at its end when it is shorter.
func cut(b []byte, n int) (head, tail []byte) {
	n = min(n, len(b))
	return b[:n:n], b[n:]
}
