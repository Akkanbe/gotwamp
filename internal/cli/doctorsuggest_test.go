package cli

import (
	"strings"
	"testing"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// TestSuggest: every reason of a run error has a suggestion, and discards
// take the place of the causes of silence.
func TestSuggest(t *testing.T) {
	for n, name := range gotwampv1.RunErrorReason_name {
		p := &probe{mode: gotwampv1.Mode_MODE_FULL, spec: &gotwampv1.TestSpec{ControlPort: 862}, runErr: &gotwampv1.RunError{Reason: gotwampv1.RunErrorReason(n)}}
		if s := suggest(p, nil); len(s) != 1 || s[0] == "" {
			t.Errorf("%s: %q", name, s)
		}
	}
	p := &probe{mode: gotwampv1.Mode_MODE_LIGHT, summary: &gotwampv1.RunSummary{Sent: 5, RepliesDiscarded: &gotwampv1.RepliesDiscarded{Malformed: 5}}}
	if s := suggest(p, nil); len(s) != 1 || !strings.HasPrefix(s[0], "malformed: shorter than the 41 octets") {
		t.Errorf("discards: %q", s)
	}
	if s := suggest(&probe{timedOut: true}, nil); len(s) != 1 || !strings.Contains(s[0], "tells nothing about the cause") {
		t.Errorf("time limit: %q", s)
	}
}
