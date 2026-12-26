package jsonl

import (
	"strings"

	"github.com/Akkanbe/gotwamp/internal/control/client"
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// negotiationRecord tells which features the run used (SPEC §9.7). The
// fields of the other TWAMP mode are left out.
//
//declscope:shared // the summary record holds it
type negotiationRecord struct {
	State string `json:"state"`
	*negotiatedRecord
	*configuredRecord
}

// negotiatedRecord is what a TWAMP Full run settled with the server.
type negotiatedRecord struct {
	OfferedModes         uint32   `json:"offered_modes"`
	OfferedSecurityModes []string `json:"offered_security_modes"`
	OfferedExtensions    []string `json:"offered_extensions"`
	Security             string   `json:"security"`
	Extensions           []string `json:"extensions"`
	Skipped              []string `json:"skipped"`
}

// configuredRecord is what a TWAMP Light run assumed of the reflector.
type configuredRecord struct {
	Assumed []string `json:"assumed"`
}

// negotiation returns the record of n, or nil when it is not known.
//
//declscope:shared // summary calls it
func negotiation(n sender.Negotiation) *negotiationRecord {
	switch n.State {
	case sender.NegotiationNegotiated:
		return &negotiationRecord{State: "negotiated", negotiatedRecord: &negotiatedRecord{
			OfferedModes:         uint32(n.Offered),
			OfferedSecurityModes: modeNames(n.Offered & wire.SecurityModes),
			OfferedExtensions:    modeNames(n.Offered & client.FeatureModes),
			Security:             strings.Join(modeNames(n.Security.Mode()), ""),
			Extensions:           modeNames(n.InUse),
			Skipped:              modeNames(n.Skipped),
		}}
	case sender.NegotiationConfigured:
		assumed := []string{}
		if n.AssumesDSCPECN {
			assumed = append(assumed, modeNames(wire.ModeDSCPECNMonitoring)...)
		}
		if n.AssumesSTAMP {
			assumed = append(assumed, "stamp")
		}
		return &negotiationRecord{State: "configured", configuredRecord: &configuredRecord{Assumed: assumed}}
	default:
		return nil
	}
}

// modeNames lists the bits of m by their configuration names, which are the
// names of wire.Modes with underscores.
func modeNames(m wire.Modes) []string {
	if m == 0 {
		return []string{}
	}
	return strings.Split(strings.ReplaceAll(m.String(), "-", "_"), "|")
}
