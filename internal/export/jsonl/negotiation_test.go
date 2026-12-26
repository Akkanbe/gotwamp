package jsonl

import (
	"encoding/json"
	"testing"

	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// TestNegotiationRecord: what a run settled, what it assumed, and null for
// what is not known.
func TestNegotiationRecord(t *testing.T) {
	for _, tc := range []struct {
		n    sender.Negotiation
		want string
	}{
		{sender.Negotiation{}, `null`},
		{
			sender.Negotiation{
				State: sender.NegotiationNegotiated, Offered: wire.ModeUnauthenticated | wire.ModeMixed | wire.ModeSymmetricalSize | wire.ModeIKEv2Derived,
				Security: wire.SecurityMixed, InUse: wire.ModeSymmetricalSize, Skipped: wire.ModeIndividualSessionControl | wire.ModeDSCPECNMonitoring,
			},
			`{"state":"negotiated","offered_modes":201,"offered_security_modes":["unauthenticated","mixed"],"offered_extensions":["symmetrical_size"],` +
				`"security":"mixed","extensions":["symmetrical_size"],"skipped":["individual_session_control","dscp_ecn_monitoring"]}`,
		},
		{
			sender.Negotiation{State: sender.NegotiationNegotiated, Offered: wire.ModeUnauthenticated, Security: wire.SecurityUnauthenticated},
			`{"state":"negotiated","offered_modes":1,"offered_security_modes":["unauthenticated"],"offered_extensions":[],` +
				`"security":"unauthenticated","extensions":[],"skipped":[]}`,
		},
		{sender.Negotiation{State: sender.NegotiationConfigured}, `{"state":"configured","assumed":[]}`},
		{
			sender.Negotiation{State: sender.NegotiationConfigured, AssumesDSCPECN: true, AssumesSTAMP: true},
			`{"state":"configured","assumed":["dscp_ecn_monitoring","stamp"]}`,
		},
	} {
		got, err := json.Marshal(negotiation(tc.n))
		if err != nil || string(got) != tc.want {
			t.Errorf("negotiation(%+v)\n got %s (%v)\nwant %s", tc.n, got, err, tc.want)
		}
	}
}
