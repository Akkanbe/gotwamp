//declscope:namespace validate

package config

import (
	"fmt"
	"slices"

	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// stampZeroSSID are the values of a test's stamp_zero_ssid.
var stampZeroSSID = []string{"continue", "stop"}

// STAMPProtected reports whether a test needs the key KeyID for STAMP: for
// the authenticated mode, or for an HMAC TLV.
func (p *TestParams) STAMPProtected() bool {
	return p.STAMP && (p.STAMPAuthenticated || p.STAMPHMACTLV)
}

// STAMPHMAC reports whether the test packets have an HMAC TLV: "All
// authenticated STAMP base packets … MUST additionally authenticate the
// optional TLVs", but for a single Extra Padding TLV (RFC 8972 §4.8).
func (p *TestParams) STAMPHMAC() bool {
	return p.STAMP && (p.STAMPHMACTLV || p.STAMPAuthenticated && len(p.STAMPTLVs) > 0)
}

// clearInheritedSTAMP makes a test without STAMP do without what it inherits
// of it. What it sets itself stays, and the validation refuses it.
//
//declscope:shared // Resolve (config.go) clears what a test inherits
func (p *TestParams) clearInheritedSTAMP(defaults *TestParams) {
	if p.SSID == defaults.SSID {
		p.SSID = 0
	}
	// A request through the API has no way to name no TLV.
	if slices.Equal(p.STAMPTLVs, defaults.STAMPTLVs) {
		p.STAMPTLVs = nil
	}
	if p.STAMPReplyDSCP == defaults.STAMPReplyDSCP {
		p.STAMPReplyDSCP = ""
	}
	if p.STAMPAuthenticated == defaults.STAMPAuthenticated {
		p.STAMPAuthenticated = false
	}
	if p.STAMPHMACTLV == defaults.STAMPHMACTLV {
		p.STAMPHMACTLV = false
	}
	if p.STAMPZeroSSID == defaults.STAMPZeroSSID {
		p.STAMPZeroSSID = stampZeroSSID[0]
	}
}

// stampPacketSize returns the octets of a STAMP test packet before its
// padding.
func stampPacketSize(p *TestParams) int {
	size := wire.STAMPBaseSize
	if p.STAMPAuthenticated {
		size = wire.STAMPAuthBaseSize
	}
	return size + wire.TLVRequest{Types: STAMPTLVs(p.STAMPTLVs), HMAC: p.STAMPHMAC()}.Size()
}

// testMode is the protection of the test packets, unauthenticated in the
// mixed mode.
func (p *TestParams) testMode() wire.SecurityMode {
	switch p.Security {
	case "authenticated":
		return wire.SecurityAuthenticated
	case "encrypted":
		return wire.SecurityEncrypted
	default:
		return wire.SecurityUnauthenticated
	}
}

// header returns the octets of a test packet before its padding (SPEC
// Appendix B), without those that Symmetrical Size adds.
//
//declscope:shared // params (validate.go) tells large packets with it
func (p *TestParams) header() int {
	if p.STAMP {
		return stampPacketSize(p)
	}
	return p.testMode().SenderHeaderSize()
}

// PacketSize returns the octets of the largest test packet, without the IP
// and UDP headers. A Full test that asks for Symmetrical Size has its octets
// only if the server offers it; they count here.
func (p *TestParams) PacketSize() int {
	header := p.header()
	if p.Mode == "full" && slices.Contains(p.Extensions, "symmetrical_size") {
		header = wire.PaddingLayout{SymmetricalSize: true, DSCPECN: p.DSCPECNMonitoring}.SenderHeaderSize(p.testMode())
	}
	return header + p.Padding
}

// stamp checks each STAMP parameter of a test by itself.
func (k *checker) stamp(path string, p *TestParams) {
	k.between(path+".ssid", p.SSID, 0, 65535)
	k.list(path+".stamp_tlvs", p.STAMPTLVs, stampTLVs)
	if p.STAMPReplyDSCP != "" {
		if _, err := ParseDSCP(p.STAMPReplyDSCP); err != nil {
			k.errorf(path+".stamp_reply_dscp", "%v", err)
		}
	}
	k.oneOf(path+".stamp_zero_ssid", p.STAMPZeroSSID, stampZeroSSID...)
}

// combinedSTAMP checks the STAMP parameters of a test against the others.
func (k *checker) combinedSTAMP(path string, p *TestParams) {
	switch {
	case p.STAMP && p.DSCPECNMonitoring:
		k.errorf(path+".stamp", "excludes dscp_ecn_monitoring: STAMP keeps offset 41 MBZ (RFC 8762 §4.3.1)")
	case p.STAMP && p.Padding > 0 && p.Padding < 4:
		k.errorf(path+".padding", "%d is shorter than the 4-octet STAMP Extra Padding TLV header", p.Padding)
	case p.SSID != 0 && !p.STAMP:
		k.errorf(path+".ssid", "needs stamp")
	case len(p.STAMPTLVs) > 0 && !p.STAMP:
		k.errorf(path+".stamp_tlvs", "needs stamp")
	case p.STAMPAuthenticated && !p.STAMP:
		k.errorf(path+".stamp_authenticated", "needs stamp")
	case p.STAMPHMACTLV && !p.STAMP:
		k.errorf(path+".stamp_hmac_tlv", "needs stamp")
	case p.STAMPZeroSSID == "stop" && !p.STAMP:
		k.errorf(path+".stamp_zero_ssid", "needs stamp")
	case p.STAMPReplyDSCP != "" && !slices.Contains(p.STAMPTLVs, "class_of_service"):
		k.errorf(path+".stamp_tlvs", "lacks class_of_service, the TLV that carries stamp_reply_dscp")
	}
	if p.STAMPProtected() && p.KeyID == "" {
		k.errorf(path+".key_id", "is required with %s", p.stampKeyUser())
	}
}

// lightKey refuses the key of a resolved Light test that nothing uses. The
// test would run without protection and name a key all the same. Resolve has
// cleared a key that the test only inherits.
func (k *checker) lightKey(path string, p *TestParams) {
	if p.Mode == "light" && p.KeyID != "" && !p.STAMPProtected() {
		k.errorf(path+".key_id", "a TWAMP Light test uses a key only with stamp_authenticated or stamp_hmac_tlv")
	}
}

// stampKeyUser names the parameter that needs the key.
func (p *TestParams) stampKeyUser() string {
	if p.STAMPAuthenticated {
		return "stamp_authenticated"
	}
	return "stamp_hmac_tlv"
}

// stampSessions checks the STAMP sessions against each other and against the
// keys file. defaults are those of s with their profile.
func (k *checker) stampSessions(s *Sender, defaults *TestParams) {
	if defaults.STAMPProtected() && s.KeysFile == "" {
		k.errorf("sender.keys_file", "is required with %s at sender.defaults", defaults.stampKeyUser())
	}
	first := map[int]int{}
	for i := range s.Sessions {
		ss := &s.Sessions[i]
		path := fmt.Sprintf("sender.sessions[%d]", i)
		if ss.STAMPProtected() && s.KeysFile == "" {
			k.errorf("sender.keys_file", "is required with %s at %s", ss.stampKeyUser(), path)
		}
		if !ss.STAMP || ss.SSID == 0 {
			continue
		}
		if j, dup := first[ss.SSID]; dup {
			k.warnf(path+".ssid", "%d is also the SSID of sender.sessions[%d]: RFC 8972 §3 wants another one for each STAMP session", ss.SSID, j)
			continue
		}
		first[ss.SSID] = i
	}
}

// lightSTAMP checks the STAMP keys of reflector.light.
func (k *checker) lightSTAMP(l *LightReflector) {
	const path = "reflector.light"
	if l.STAMP && l.DSCPECNMonitoring {
		k.errorf(path+".stamp", "excludes dscp_ecn_monitoring: STAMP keeps offset 41 MBZ (RFC 8762 §4.3.1)")
	}
	if l.STAMPAuthenticated {
		if !l.STAMP {
			k.errorf(path+".stamp_authenticated", "needs stamp")
		}
		if l.STAMPKeysFile == "" {
			k.errorf(path+".stamp_authenticated", "needs stamp_keys_file")
		}
	}
	if l.STAMPKeysFile != "" && !l.STAMP {
		k.warnf(path+".stamp_keys_file", "is unused: stamp is off")
	}
}
