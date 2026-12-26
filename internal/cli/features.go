package cli

import (
	"fmt"
	"strings"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// extensionList lists extensions by their configuration names.
//
//declscope:shared // the one-line summaries name skipped extensions
func extensionList(exts []gotwampv1.Extension) string {
	return enumList(exts, "EXTENSION_")
}

// enumList lists enum values in lower case without their prefix, or says
// "none".
//
//declscope:shared // the summary names the timestamp formats with it
func enumList[E fmt.Stringer](values []E, prefix string) string {
	if len(values) == 0 {
		return "none"
	}
	names := make([]string, len(values))
	for i, v := range values {
		names[i] = strings.ToLower(strings.TrimPrefix(v.String(), prefix))
	}
	return strings.Join(names, ", ")
}

// skippedWarning tells which extensions a run asked for and goes without; it
// is empty when there are none.
//
//declscope:shared // runPing warns with it
func skippedWarning(n *gotwampv1.Negotiation) string {
	if len(n.GetSkipped()) == 0 {
		return ""
	}
	return "the server does not offer " + extensionList(n.GetSkipped()) + ": the test runs without (--require-extension makes it fail)"
}

// featuresText renders the lines of a summary on the features of the run:
// what is in use, apart from what the replies showed (SPEC §10.3).
//
//declscope:shared // the summary block holds it
func featuresText(s *gotwampv1.RunSummary) string {
	n := s.GetNegotiation()
	reported := false // whether the replies should report DSCP and ECN
	var text string
	switch n.GetState() {
	case gotwampv1.NegotiationState_NEGOTIATION_STATE_NEGOTIATED:
		text = "features " + enumList([]gotwampv1.SecurityMode{n.GetSecurity()}, "SECURITY_MODE_") + "; in use: " + extensionList(n.GetExtensions())
		if len(n.GetSkipped()) > 0 {
			text += "; not offered: " + extensionList(n.GetSkipped())
		}
		for _, e := range n.GetExtensions() {
			reported = reported || e == gotwampv1.Extension_EXTENSION_DSCP_ECN_MONITORING
		}
	case gotwampv1.NegotiationState_NEGOTIATION_STATE_CONFIGURED:
		text = "features assumed of the reflector, not negotiated: " + enumList(n.GetAssumed(), "ASSUMPTION_")
		for _, a := range n.GetAssumed() {
			reported = reported || a == gotwampv1.Assumption_ASSUMPTION_DSCP_ECN_MONITORING
		}
	default:
		text = "features not known"
	}
	text += "\n"
	if d := s.GetDscpReflected(); d.GetCount() > 0 || reported {
		text += fmt.Sprintf("dscp/ecn reported by %d of %d replies", d.GetCount(), s.GetReceived())
		if d.GetCount() > 0 {
			text += fmt.Sprintf(": dscp %s, %d remarked, %d congestion experienced", dscpName(d.GetMode()), d.GetRemarked(), d.GetCe())
		}
		text += "\n"
	}
	return text
}
