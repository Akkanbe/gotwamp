package testrun

import (
	"math/bits"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// negotiationProto reports the features a run uses. It is nil when they are
// not known, as for a result stored before gotwamp kept them.
//
//declscope:shared // the start event and the summaries carry it
func negotiationProto(n sender.Negotiation) *gotwampv1.Negotiation {
	switch n.State {
	case sender.NegotiationNegotiated:
		return &gotwampv1.Negotiation{
			State:                gotwampv1.NegotiationState_NEGOTIATION_STATE_NEGOTIATED,
			OfferedModes:         new(uint32(n.Offered)),
			OfferedSecurityModes: securityModesProto(n.Offered),
			OfferedExtensions:    extensionsProto(n.Offered),
			Security:             securityProto(n.Security),
			Extensions:           extensionsProto(n.InUse),
			Skipped:              extensionsProto(n.Skipped),
		}
	case sender.NegotiationConfigured:
		pn := &gotwampv1.Negotiation{State: gotwampv1.NegotiationState_NEGOTIATION_STATE_CONFIGURED}
		if n.AssumesDSCPECN {
			pn.Assumed = append(pn.Assumed, gotwampv1.Assumption_ASSUMPTION_DSCP_ECN_MONITORING)
		}
		if n.AssumesSTAMP {
			pn.Assumed = append(pn.Assumed, gotwampv1.Assumption_ASSUMPTION_STAMP)
		}
		return pn
	default:
		return nil
	}
}

// securityModesProto converts the security modes among m.
func securityModesProto(m wire.Modes) []gotwampv1.SecurityMode {
	var modes []gotwampv1.SecurityMode
	for _, s := range securityModes {
		if m.Has(s.Mode()) {
			modes = append(modes, securityProto(s))
		}
	}
	return modes
}

// securityProto converts a security mode. The enum numbers the modes in the
// order of their bits, from 1.
//
//declscope:shared // capabilities.go converts the modes with it
func securityProto(m wire.SecurityMode) gotwampv1.SecurityMode {
	return gotwampv1.SecurityMode(bits.Len32(uint32(m))) //nolint:gosec // G115: 0-4
}
