package testrun

import (
	"testing"

	"google.golang.org/protobuf/proto"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// TestNegotiationProto: an unknown negotiation has no message, a Full one
// tells offered, used and skipped features apart, and a Light one lists its
// assumptions only.
func TestNegotiationProto(t *testing.T) {
	const (
		isc         = gotwampv1.Extension_EXTENSION_INDIVIDUAL_SESSION_CONTROL
		octets      = gotwampv1.Extension_EXTENSION_REFLECT_OCTETS
		symmetrical = gotwampv1.Extension_EXTENSION_SYMMETRICAL_SIZE
		dscpECN     = gotwampv1.Extension_EXTENSION_DSCP_ECN_MONITORING
		ptpv2       = gotwampv1.Extension_EXTENSION_PTPV2_TIMESTAMP
	)
	for name, tc := range map[string]struct {
		n    sender.Negotiation
		want *gotwampv1.Negotiation
	}{
		"unknown": {sender.Negotiation{}, nil},
		"full": {
			sender.Negotiation{
				State: sender.NegotiationNegotiated, Security: wire.SecurityMixed,
				Offered: wire.SecurityModes | wire.ModeSymmetricalSize | wire.ModeReflectOctets | wire.ModePTPv2Timestamp | 1<<20,
				InUse:   wire.ModeSymmetricalSize, Skipped: wire.ModeIndividualSessionControl | wire.ModeDSCPECNMonitoring,
			},
			&gotwampv1.Negotiation{
				State: gotwampv1.NegotiationState_NEGOTIATION_STATE_NEGOTIATED, OfferedModes: proto.Uint32(0x10026f),
				OfferedSecurityModes: []gotwampv1.SecurityMode{
					gotwampv1.SecurityMode_SECURITY_MODE_UNAUTHENTICATED, gotwampv1.SecurityMode_SECURITY_MODE_AUTHENTICATED,
					gotwampv1.SecurityMode_SECURITY_MODE_ENCRYPTED, gotwampv1.SecurityMode_SECURITY_MODE_MIXED,
				},
				OfferedExtensions: []gotwampv1.Extension{octets, symmetrical, ptpv2},
				Security:          gotwampv1.SecurityMode_SECURITY_MODE_MIXED,
				Extensions:        []gotwampv1.Extension{symmetrical},
				Skipped:           []gotwampv1.Extension{isc, dscpECN},
			},
		},
		"light": {
			sender.Negotiation{State: sender.NegotiationConfigured},
			&gotwampv1.Negotiation{State: gotwampv1.NegotiationState_NEGOTIATION_STATE_CONFIGURED},
		},
		"light with assumptions": {
			sender.Negotiation{State: sender.NegotiationConfigured, AssumesDSCPECN: true, AssumesSTAMP: true},
			&gotwampv1.Negotiation{
				State:   gotwampv1.NegotiationState_NEGOTIATION_STATE_CONFIGURED,
				Assumed: []gotwampv1.Assumption{gotwampv1.Assumption_ASSUMPTION_DSCP_ECN_MONITORING, gotwampv1.Assumption_ASSUMPTION_STAMP},
			},
		},
	} {
		got := SummaryProto(sender.Summary{Negotiation: tc.n}, "", "r", nil, nil, gotwampv1.SummaryKind_SUMMARY_KIND_RUN).GetNegotiation()
		if (got == nil) != (tc.want == nil) || !proto.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}
