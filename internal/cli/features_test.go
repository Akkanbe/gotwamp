package cli

import (
	"strings"
	"testing"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// TestFeaturesText: the summary tells apart what is in use, what a Light
// test assumes, what the replies showed, and what is not known.
func TestFeaturesText(t *testing.T) {
	const (
		symmetrical = gotwampv1.Extension_EXTENSION_SYMMETRICAL_SIZE
		dscpECN     = gotwampv1.Extension_EXTENSION_DSCP_ECN_MONITORING
	)
	light := &gotwampv1.Negotiation{
		State:   gotwampv1.NegotiationState_NEGOTIATION_STATE_CONFIGURED,
		Assumed: []gotwampv1.Assumption{gotwampv1.Assumption_ASSUMPTION_DSCP_ECN_MONITORING},
	}
	for _, tc := range []struct {
		sum  *gotwampv1.RunSummary
		want string
	}{
		{&gotwampv1.RunSummary{}, "features not known\n"},
		{
			&gotwampv1.RunSummary{Negotiation: &gotwampv1.Negotiation{
				State: gotwampv1.NegotiationState_NEGOTIATION_STATE_NEGOTIATED, Security: gotwampv1.SecurityMode_SECURITY_MODE_MIXED,
				Extensions: []gotwampv1.Extension{dscpECN}, Skipped: []gotwampv1.Extension{symmetrical},
			}, Received: 3, DscpReflected: &gotwampv1.DscpReflected{Count: 2, Mode: 46, Remarked: 1, Ce: 1}},
			"features mixed; in use: dscp_ecn_monitoring; not offered: symmetrical_size\n" +
				"dscp/ecn reported by 2 of 3 replies: dscp ef, 1 remarked, 1 congestion experienced\n",
		},
		{
			&gotwampv1.RunSummary{Negotiation: light, Received: 3},
			"features assumed of the reflector, not negotiated: dscp_ecn_monitoring\ndscp/ecn reported by 0 of 3 replies\n",
		},
	} {
		if got := featuresText(tc.sum); got != tc.want {
			t.Errorf("featuresText(%v)\n got %q\nwant %q", tc.sum, got, tc.want)
		}
		if got := summaryText("x", tc.sum); !strings.Contains(got, tc.want) {
			t.Errorf("summary without replies lacks %q:\n%s", tc.want, got)
		}
	}
	skipping := &gotwampv1.RunSummary{Aborted: true, Negotiation: &gotwampv1.Negotiation{Skipped: []gotwampv1.Extension{symmetrical, dscpECN}}}
	if got := summaryLine(skipping); !strings.HasSuffix(got, " (aborted; not offered: symmetrical_size, dscp_ecn_monitoring)") {
		t.Errorf("summaryLine = %q", got)
	}
}
