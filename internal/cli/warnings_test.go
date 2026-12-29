package cli

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
)

// TestPingWarnings: what gotwampd warns of is on standard error, printable,
// and changes neither the output nor the exit status. gotwampd is not
// asked about a Light test that can have no warning, and an older one is no
// obstacle.
func TestPingWarnings(t *testing.T) {
	const line = "gotwamp: warning: key_id has no effect\\x1b\n"
	for _, output := range []string{"table", "json", "jsonl"} {
		ping := func(warnings []string, args ...string) (*harness, string, string) {
			h := newHarness(t)
			h.fake.events = []*gotwampv1.TestEvent{{Event: &gotwampv1.TestEvent_Summary{Summary: &gotwampv1.RunSummary{Sent: 2, Received: 2}}}}
			if warnings != nil {
				h.fake.resolve = func(spec *gotwampv1.TestSpec) *gotwampv1.ResolveTestResponse {
					return &gotwampv1.ResolveTestResponse{Spec: spec, Warnings: warnings}
				}
			}
			code, out, errs := h.run(t.Context(), append([]string{"ping", "192.0.2.1", "--output", output}, args...)...)
			if code != ExitOK {
				t.Errorf("%s: exit %d: %s", output, code, errs)
			}
			return h, out, errs
		}
		h, warned, errs := ping([]string{"key_id has no effect\x1b"}, "--key-id", "alice")
		if errs != line {
			t.Errorf("%s: standard error %q", output, errs)
		}
		if asked := h.fake.lastSpec(); asked.GetKeyId() != "alice" {
			t.Errorf("%s: ran %v", output, asked)
		}
		if _, plain, errs := ping(nil, "--key-id", "alice"); errs != "" || plain != warned {
			t.Errorf("%s: an older gotwampd: %q\n%s\nwith a warning\n%s", output, errs, plain, warned)
		}
		if _, _, errs := ping([]string{"not asked for"}, "--light", "-c", "2"); errs != "" {
			t.Errorf("%s: standard error %q", output, errs)
		}
	}
}

// TestSessionWarnings: the same for session add and session update.
func TestSessionWarnings(t *testing.T) {
	for _, verb := range []string{"add", "update"} {
		run := func(warnings ...string) (string, string) {
			h := newHarness(t)
			h.fake.warnings = warnings
			code, out, errs := h.run(t.Context(), "session", verb, "lab", "--target", "192.0.2.20", "--light", "--label", "__site=a")
			if code != ExitOK {
				t.Errorf("%s: exit %d: %s", verb, code, errs)
			}
			return out, errs
		}
		out, errs := run("one", "two\x1b")
		if want := "gotwamp: warning: one\ngotwamp: warning: two\\x1b\n"; errs != want {
			t.Errorf("%s: standard error %q, want %q", verb, errs, want)
		}
		if plain, errs := run(); errs != "" || plain != out {
			t.Errorf("%s: %q, output\n%s\nwith warnings\n%s", verb, errs, plain, out)
		}
	}
}

// TestPingWarningsMatch: --direct and a gotwampd give the same warnings of one
// test, with the output and the exit status of the test that has none, and
// --dry-run gives them too.
func TestPingWarningsMatch(t *testing.T) {
	p := startPeer(t, func(c *config.Config) { c.Sender.Defaults.EndDelay = time.Millisecond })
	light := []string{"ping", "127.0.0.1", "--light", "-r", fmt.Sprint(p.light.Port()), "-c", "2", "-i", "10ms", "-L", "300ms"}
	full := []string{"ping", "127.0.0.1", "-p", fmt.Sprint(p.control.Port()), "-c", "2", "-i", "10ms", "-L", "300ms"}
	const (
		key     = "gotwamp: warning: key_id has no effect: a TWAMP Full test with security unauthenticated uses no key\n"
		samples = "gotwamp: warning: min_samples decides no outcome, as the test has no thresholds: it only sets which metrics the results call usable\n"
	)
	for _, tc := range []struct {
		base []string
		more []string
		want string
	}{
		{light, []string{"--min-samples", "2"}, samples},
		{full, []string{"--key-id", "alice"}, key},
		{full, []string{"--key-id", "alice", "--security", "auth"}, ""},
		{light, []string{"--min-samples", "2", "--fail-on", "loss>0"}, ""},
	} {
		for _, way := range [][]string{{"--direct"}, {"--socket", p.socket}} {
			env := map[string]string{"GOTWAMP_KEYS_FILE": p.keysFile}
			args := slices.Concat(tc.base, tc.more, way)
			if got := gotwamp(t.Context(), nil, env, args...); got.code != ExitOK || got.stderr != tc.want || !strings.Contains(got.stdout, "2 sent, 0 lost") {
				t.Errorf("%v: exit %d, standard error %q, want %q\n%s", args, got.code, got.stderr, tc.want, got.stdout)
			}
			if got := gotwamp(t.Context(), nil, env, append(args, "--dry-run")...); got.code != ExitOK || got.stderr != tc.want {
				t.Errorf("%v --dry-run: exit %d, standard error %q, want %q", args, got.code, got.stderr, tc.want)
			}
		}
	}
}
