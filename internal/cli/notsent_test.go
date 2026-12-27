package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// TestNotSentText: a summary tells how many packets the host refused for their
// size, the size of the IP packets with the headers of the family and mode,
// and the padding that fits. The other outputs have a short note.
func TestNotSentText(t *testing.T) {
	const at = "exceed the MTU of the sending host's interface"
	for name, tc := range map[string]struct {
		sum  *gotwampv1.RunSummary
		line string // empty for none
		note string
	}{
		"none": {&gotwampv1.RunSummary{Sent: 5}, "", ""},
		"IPv4": {
			&gotwampv1.RunSummary{Sent: 5, Lost: 5, NotSentTooLarge: 5, NotSentMtu: 1500, Spec: &gotwampv1.TestSpec{Padding: proto.Uint32(1486)}, Remote: &gotwampv1.Endpoint{Address: "192.0.2.1"}},
			"not sent 5 of them: IP packets of 1528 octets " + at + ", 1500; padding fits up to 1458", "5 not sent, above the MTU of 1500",
		},
		"IPv6": {
			&gotwampv1.RunSummary{Sent: 5, Lost: 5, NotSentTooLarge: 3, NotSentMtu: 1500, Spec: &gotwampv1.TestSpec{Padding: proto.Uint32(1439)}, Remote: &gotwampv1.Endpoint{Address: "2001:db8::1"}},
			"not sent 3 of them: IP packets of 1501 octets " + at + ", 1500; padding fits up to 1438", "3 not sent, above the MTU of 1500",
		},
		"authenticated": {
			&gotwampv1.RunSummary{
				Sent: 5, Lost: 5, NotSentTooLarge: 5, NotSentMtu: 1500, Spec: &gotwampv1.TestSpec{Padding: proto.Uint32(1425)}, Remote: &gotwampv1.Endpoint{Address: "192.0.2.1"},
				Negotiation: &gotwampv1.Negotiation{Security: gotwampv1.SecurityMode_SECURITY_MODE_AUTHENTICATED},
			},
			"not sent 5 of them: IP packets of 1501 octets " + at + ", 1500; padding fits up to 1424", "5 not sent, above the MTU of 1500",
		},
		"MTU not known": {
			&gotwampv1.RunSummary{Sent: 5, Lost: 5, NotSentTooLarge: 5, Spec: &gotwampv1.TestSpec{Padding: proto.Uint32(1486)}, Remote: &gotwampv1.Endpoint{Address: "192.0.2.1"}},
			"not sent 5 of them: IP packets of 1528 octets " + at, "5 not sent, above the MTU",
		},
	} {
		lines := strings.Split(summaryText("x", tc.sum), "\n")
		var got string
		for i, l := range lines {
			if strings.HasPrefix(l, "not sent") {
				got = l
				if !strings.Contains(lines[i-1], " sent, ") {
					t.Errorf("%s: the line follows %q, not the losses", name, lines[i-1])
				}
			}
		}
		if got != tc.line {
			t.Errorf("%s: %q, want %q", name, got, tc.line)
		}
		row := rowNote(&gotwampv1.ComparisonRow{Summary: tc.sum})
		for where, text := range map[string]string{"one line": summaryLine(tc.sum), "comparison": row} {
			if strings.Contains(text, "not sent") != (tc.note != "") || !strings.Contains(text, tc.note) {
				t.Errorf("%s, %s: %q, want %q", name, where, text, tc.note)
			}
		}
	}
}

// TestDontFragmentOldDaemon: a gotwampd that would fragment the test packets
// all the same is not asked to measure or to add a session.
func TestDontFragmentOldDaemon(t *testing.T) {
	file := filepath.Join(t.TempDir(), "s.yaml")
	if err := os.WriteFile(file, []byte("name: a\ntarget: 192.0.2.1\ndont_fragment: true\nschedule: {type: periodic, frequency: 60s}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, resolve := range map[string]func(*gotwampv1.TestSpec) *gotwampv1.ResolveTestResponse{
		"no ResolveTest": nil,
		"no dont_fragment": func(s *gotwampv1.TestSpec) *gotwampv1.ResolveTestResponse {
			s = proto.CloneOf(s)
			s.DontFragment = nil
			return &gotwampv1.ResolveTestResponse{Spec: s}
		},
	} {
		h := newHarness(t)
		h.fake.resolve = resolve
		for _, args := range [][]string{
			{"ping", "--dont-fragment", "192.0.2.1"},
			{"ping", "--dry-run", "--dont-fragment", "192.0.2.1"},
			{"session", "add", "a", "--target", "192.0.2.1", "--dont-fragment", "--frequency", "60s"},
			{"session", "update", "a", "--target", "192.0.2.1", "--dont-fragment", "--frequency", "60s"},
			{"session", "add", "-f", file},
		} {
			if code, _, stderr := h.run(t.Context(), args...); code != ExitProtocol || !strings.Contains(stderr, "too old for --dont-fragment") {
				t.Errorf("%s: %v: exit %d, %q", name, args, code, stderr)
			}
		}
		if s, a, u := h.fake.lastSpec(), h.fake.last("CreateSession"), h.fake.last("UpdateSession"); s != nil || a != nil || u != nil {
			t.Errorf("%s: gotwampd was asked for %v %v %v", name, s, a, u)
		}
	}
	// Asking for the default behavior needs no new gotwampd.
	h := newHarness(t)
	if h.run(t.Context(), "ping", "--dont-fragment=false", "192.0.2.1"); h.fake.lastSpec() == nil {
		t.Error("--dont-fragment=false was not sent")
	}
}
