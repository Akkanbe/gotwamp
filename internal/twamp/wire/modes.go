package wire

import (
	"math/bits"
	"strconv"
	"strings"
)

// Modes is the Modes field of Server Greeting and the Mode field of
// Set-Up-Response (IANA "TWAMP-Modes", indexed by bit position).
type Modes uint32

// Mode bits.
const (
	ModeUnauthenticated          Modes = 1 << 0 // RFC 4656 §3.1
	ModeAuthenticated            Modes = 1 << 1 // RFC 4656 §3.1
	ModeEncrypted                Modes = 1 << 2 // RFC 4656 §3.1
	ModeMixed                    Modes = 1 << 3 // unauthenticated test, encrypted control, RFC 5618
	ModeIndividualSessionControl Modes = 1 << 4 // RFC 5938
	ModeReflectOctets            Modes = 1 << 5 // RFC 6038
	ModeSymmetricalSize          Modes = 1 << 6 // RFC 6038
	ModeIKEv2Derived             Modes = 1 << 7 // RFC 7717
	ModeDSCPECNMonitoring        Modes = 1 << 8 // RFC 7750
	ModePTPv2Timestamp           Modes = 1 << 9 // RFC 8186
)

// SecurityModes are the security mode bits (0–3): a server offers any of
// them, and a Set-Up-Response carries exactly one.
const SecurityModes = ModeUnauthenticated | ModeAuthenticated | ModeEncrypted | ModeMixed

var modeNames = [...]string{
	"unauthenticated",
	"authenticated",
	"encrypted",
	"mixed",
	"individual-session-control",
	"reflect-octets",
	"symmetrical-size",
	"ikev2-derived",
	"dscp-ecn-monitoring",
	"ptpv2-timestamp",
}

// modeRFCs are the numbers of the RFCs that define the bits, in the order of
// modeNames.
var modeRFCs = [len(modeNames)]int{4656, 4656, 4656, 5618, 5938, 6038, 6038, 7717, 7750, 8186}

// Definition returns the number of the one bit set in m and that of the RFC
// that defines it. It is false unless m is exactly one assigned bit.
func (m Modes) Definition() (bit, rfc int, ok bool) {
	bit = bits.TrailingZeros32(uint32(m))
	if bits.OnesCount32(uint32(m)) != 1 || bit >= len(modeRFCs) {
		return 0, 0, false
	}
	return bit, modeRFCs[bit], true
}

// Has reports whether every bit of want is set in m. Other bits, including
// unassigned ones, are ignored as RFC 4656 §3.1 requires.
func (m Modes) Has(want Modes) bool { return m&want == want }

// Security returns the security mode selected by m, and false unless exactly
// one of the security bits (0–3) is set.
func (m Modes) Security() (SecurityMode, bool) {
	s := m & SecurityModes
	if bits.OnesCount32(uint32(s)) != 1 {
		return 0, false
	}
	return SecurityMode(s), true
}

// String lists the set bits by name, joined with "|". Unassigned bits are
// shown as one hexadecimal remainder; zero is "0".
func (m Modes) String() string {
	if m == 0 {
		return "0"
	}
	var parts []string
	for i, name := range modeNames {
		if m&(1<<i) != 0 {
			parts = append(parts, name)
		}
	}
	if rest := m &^ (1<<len(modeNames) - 1); rest != 0 {
		parts = append(parts, "0x"+strconv.FormatUint(uint64(rest), 16))
	}
	return strings.Join(parts, "|")
}
