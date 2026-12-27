package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
)

// TestPingThresholds: the exit status tells a breach, a threshold that could
// not be evaluated and a failure of the run apart, with and without gotwampd,
// in every output format. sender.defaults has thresholds that every result
// breaches: a ping without --fail-on ignores them, and ends as before.
func TestPingThresholds(t *testing.T) {
	p := startPeer(t, func(c *config.Config) { c.Sender.Defaults.Thresholds = "rtt.max>=0s" })
	light := func(port uint16, more ...string) []string {
		return append([]string{"--light", "-r", fmt.Sprint(port), "-c", "4", "-i", "10ms", "-L", "300ms", "127.0.0.1"}, more...)
	}
	good, half, none := p.light.Port(), oddLoss(t, p.light).Port(), silent(t).Port()
	for _, tc := range []struct {
		name string
		args []string
		code int
		// table is in the text output, and other on stderr of the other formats.
		table, other string
	}{
		{"no thresholds", light(good), ExitOK, "4 sent, 0 lost", ""},
		{"no thresholds, some lost", light(half), ExitOK, "4 sent, 2 lost", ""},
		{"no thresholds, all lost", light(none), ExitFailure, "4 sent, 4 lost", ""},
		{"passed", light(good, "--fail-on", "loss>0,rtt.p95>5s", "--fail-on", "dup>0"), ExitOK, "threshold loss>0: passed (0%)\nthreshold rtt.p95>5s: passed (", ""},
		{"full, passed", []string{"-p", fmt.Sprint(p.control.Port()), "-c", "2", "-i", "10ms", "-L", "300ms", "--fail-on", "lost>=1", "127.0.0.1"}, ExitOK, "threshold lost>=1: passed (0)\n", ""},
		{"on the limit", light(half, "--fail-on", "loss>50%"), ExitOK, "threshold loss>50%: passed (50%)\n", ""},
		{"breached on the limit", light(half, "--fail-on", "loss>=50%"), ExitBreached, "threshold loss>=50%: BREACHED (50%)\n", "thresholds breached: loss>=50% (50%)\n"},
		{"breached beats not evaluated", light(half, "--fail-on", "rtt.max>5s,lost>1", "--min-samples", "3"), ExitBreached, "threshold rtt.max>5s: not evaluated (too few samples)\nthreshold lost>1: BREACHED (2)\n", "thresholds breached: lost>1 (2)\n"},
		{"too few samples", light(half, "--fail-on", "lost>2,rtt.max>5s", "--min-samples", "3"), ExitNotEvaluated, "threshold rtt.max>5s: not evaluated (too few samples)\n", "thresholds not evaluated: rtt.max>5s (too few samples)\n"},
		{"one-way delay over the budget", light(good, "--fail-on", "fwd_delay.max>5s", "--accuracy-budget", "1ns"), ExitNotEvaluated, "threshold fwd_delay.max>5s: not evaluated (", "thresholds not evaluated: fwd_delay.max>5s ("},
		{"RTT does not need the clocks", light(good, "--fail-on", "rtt.max>5s", "--accuracy-budget", "1ns"), ExitOK, "over the budget of 1ns\nthreshold rtt.max>5s: passed (", ""},
		{"all lost, breached", light(none, "--fail-on", "loss>1%,rtt.max>5s"), ExitBreached, "threshold loss>1%: BREACHED (100%)\nthreshold rtt.max>5s: not evaluated (no replies)\n", "thresholds breached: loss>1% (100%)\n"},
		{"all lost, not evaluated", light(none, "--fail-on", "rtt.max>5s"), ExitFailure, "threshold rtt.max>5s: not evaluated (no replies)\n", ""},
		{"the run fails", []string{"-p", refused(t), "--fail-on", "loss>1%", "127.0.0.1"}, ExitProtocol, "error in connect", "gotwamp: connect: "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			for _, format := range [][]string{nil, {"--output", "json"}, {"--output", "jsonl"}, {"-M"}, {"-R"}} {
				args := append(append([]string{"ping"}, tc.args...), format...)
				direct := gotwamp(t.Context(), nil, nil, append(slices.Clone(args), "--direct")...)
				through := gotwamp(t.Context(), nil, nil, append(slices.Clone(args), "--socket", p.socket)...)
				for way, o := range map[string]outcome{"--direct": direct, "gotwampd": through} {
					in, want := o.stdout, tc.table
					if format != nil {
						in, want = o.stderr, tc.other
					}
					if o.code != tc.code || !strings.Contains(in, want) || strings.Contains(o.stdout, "threshold rtt.max>=0s") {
						t.Errorf("%s %v: exit %d, want %d and %q:\n%s%s", way, format, o.code, tc.code, want, o.stdout, o.stderr)
					}
					if format != nil && tc.other == "" && strings.Contains(o.stderr, "threshold") {
						t.Errorf("%s %v: stderr %q", way, format, o.stderr)
					}
				}
			}
		})
	}
}

// TestPingThresholdsJSON: the JSON output tells a breach from a condition
// that was not evaluated, and has the quality of the metrics.
func TestPingThresholdsJSON(t *testing.T) {
	p := startPeer(t, nil)
	args := []string{
		"ping", "--output", "json", "--light", "-r", fmt.Sprint(oddLoss(t, p.light).Port()), "-c", "4", "-i", "10ms", "-L", "300ms",
		"--fail-on", "loss>1%, rtt.p99 > 5s", "--fail-on", "lost>9", "--min-samples", "3", "127.0.0.1",
	}
	for _, way := range [][]string{{"--direct"}, {"--socket", p.socket}} {
		o := gotwamp(t.Context(), nil, nil, append(slices.Clone(args), way...)...)
		var doc struct {
			Events []struct {
				Summary *struct {
					Quality struct {
						Loss, RTT struct {
							Usable  bool
							Reasons []string
							Samples int
						}
					}
					Thresholds struct {
						Outcome    string
						Conditions []struct {
							Condition, Outcome string
							Value              *float64
							Reasons            []string
						}
					}
				}
			}
		}
		if err := json.Unmarshal([]byte(o.stdout), &doc); err != nil || len(doc.Events) == 0 {
			t.Fatalf("%v: %v in %s%s", way, err, o.stdout, o.stderr)
		}
		s := doc.Events[len(doc.Events)-1].Summary
		if s == nil || o.code != ExitBreached {
			t.Fatalf("%v: exit %d, no summary at the end of %s", way, o.code, o.stdout)
		}
		if q := s.Quality; !q.Loss.Usable || q.Loss.Samples != 4 || q.RTT.Usable || q.RTT.Samples != 2 || !slices.Equal(q.RTT.Reasons, []string{"QUALITY_REASON_TOO_FEW_SAMPLES"}) {
			t.Errorf("%v: quality %+v", way, q)
		}
		got := s.Thresholds.Outcome
		for _, c := range s.Thresholds.Conditions {
			value := "null"
			if c.Value != nil {
				value = fmt.Sprint(*c.Value)
			}
			got += fmt.Sprintf(" %s=%s:%s%v", c.Condition, value, strings.TrimPrefix(c.Outcome, "THRESHOLD_OUTCOME_"), c.Reasons)
		}
		if want := "THRESHOLD_OUTCOME_BREACHED loss>1%=0.5:BREACHED[] rtt.p99>5s=null:NOT_EVALUATED[QUALITY_REASON_TOO_FEW_SAMPLES] lost>9=2:PASSED[]"; got != want {
			t.Errorf("%v: %s\nwant %s", way, got, want)
		}
	}
}

// TestThresholdUsageErrors: what is wrong with the flags is told before
// anything is sent, also in a dry run.
func TestThresholdUsageErrors(t *testing.T) {
	w := newTripwire(t)
	p := startPeer(t, nil)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--fail-on", ""}, ""}, // none
		{[]string{"--fail-on", "loss"}, `--fail-on: "loss" is not METRIC>LIMIT`},
		{[]string{"--fail-on", "loss<1%"}, "--fail-on"},
		{[]string{"--fail-on", "loss>1%", "--fail-on", "rtt.p50>1ms"}, "rtt has the statistics min, mean, median, max, p95, p99, stddev"},
		{[]string{"--fail-on", "rtt.p95>20"}, "such as 20ms"},
		{[]string{"--fail-on", "loss>1%,"}, "a condition is empty"},
		{[]string{"--fail-on", "loss>1%", "-c", "5", "--min-samples", "6"}, "min_samples: 6 is more than the 5 packets"},
		{[]string{"--min-samples", "0"}, "min_samples"},
		{[]string{"--accuracy-budget", "2h"}, "accuracy_budget"},
	} {
		for _, way := range [][]string{{"--direct"}, {"--socket", p.socket}, {"--direct", "--dry-run"}, {"--socket", p.socket, "--dry-run"}} {
			dry := len(way) > 1 && way[len(way)-1] == "--dry-run"
			if tc.want == "" && !dry {
				continue
			}
			args := append(append([]string{"ping", "-p", fmt.Sprint(w.port)}, tc.args...), way...)
			o := gotwamp(t.Context(), nil, nil, append(args, "127.0.0.1")...)
			code := ExitUsage
			if tc.want == "" {
				code = ExitOK
			}
			if o.code != code || !strings.Contains(o.stderr, tc.want) {
				t.Errorf("%v: exit %d, %q, want %q", args, o.code, o.stderr, tc.want)
			}
		}
	}
	if n := w.touched.Load(); n != 0 {
		t.Errorf("%d packets or connections", n)
	}
}

// TestThresholdsOldDaemon: a gotwampd that would ignore the thresholds is not
// asked to measure or to add a session.
func TestThresholdsOldDaemon(t *testing.T) {
	file := filepath.Join(t.TempDir(), "s.yaml")
	if err := os.WriteFile(file, []byte("name: a\ntarget: 192.0.2.1\nthresholds: loss>1%\nschedule: {type: periodic, frequency: 60s}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	commands := [][]string{
		{"ping", "--fail-on", "loss>1%", "192.0.2.1"},
		{"ping", "--min-samples", "2", "192.0.2.1"},
		{"ping", "--accuracy-budget", "1ms", "192.0.2.1"},
		{"ping", "--dry-run", "--fail-on", "loss>1%", "192.0.2.1"},
		{"session", "add", "a", "--target", "192.0.2.1", "--fail-on", "loss>1%", "--frequency", "60s"},
		{"session", "update", "a", "--target", "192.0.2.1", "--fail-on", "loss>1%", "--frequency", "60s"},
		{"session", "add", "-f", file},
	}
	for name, resolve := range map[string]func(*gotwampv1.TestSpec) *gotwampv1.ResolveTestResponse{
		"no ResolveTest": nil,
		"no thresholds": func(s *gotwampv1.TestSpec) *gotwampv1.ResolveTestResponse {
			s = proto.CloneOf(s)
			s.Thresholds, s.MinSamples, s.AccuracyBudget = nil, nil, nil
			return &gotwampv1.ResolveTestResponse{Spec: s}
		},
	} {
		h := newHarness(t)
		h.fake.resolve = resolve
		for _, args := range commands {
			code, _, stderr := h.run(t.Context(), args...)
			if code != ExitProtocol || !strings.Contains(stderr, "too old for thresholds") {
				t.Errorf("%s: %v: exit %d, %q", name, args, code, stderr)
			}
		}
		if s, a, u := h.fake.lastSpec(), h.fake.last("CreateSession"), h.fake.last("UpdateSession"); s != nil || a != nil || u != nil {
			t.Errorf("%s: gotwampd was asked for %v %v %v", name, s, a, u)
		}
	}
	// One that says it knows them, and then reports no outcome, does not pass.
	h := newHarness(t)
	h.fake.resolve = func(s *gotwampv1.TestSpec) *gotwampv1.ResolveTestResponse {
		return &gotwampv1.ResolveTestResponse{Spec: s}
	}
	h.fake.events = scriptedRun()
	if code, _, stderr := h.run(t.Context(), "ping", "--fail-on", "loss>99%", "192.0.2.10"); code != ExitProtocol || !strings.Contains(stderr, "too old") {
		t.Errorf("no outcome: exit %d, %q", code, stderr)
	}
}

// TestSessionThresholds: a monitoring session takes the thresholds of its
// flags, and shows them and what they came to.
func TestSessionThresholds(t *testing.T) {
	p := startPeer(t, nil)
	add := []string{
		"session", "add", "a", "--socket", p.socket, "--target", "127.0.0.1", "--light", "-r", fmt.Sprint(p.light.Port()), "-c", "2", "-i", "10ms", "-L", "100ms",
		"--frequency", "10s", "--fail-on", "rtt.max>=0s", "--fail-on", "fwd_delay.max>5s", "--accuracy-budget", "1ns", "--min-samples", "2",
	}
	if o := gotwamp(t.Context(), nil, nil, append(slices.Clone(add), "--min-samples", "3")...); o.code != ExitUsage || !strings.Contains(o.stderr, "3 is more than the 2 packets") {
		t.Errorf("too many samples: exit %d, %s", o.code, o.stderr)
	}
	if o := gotwamp(t.Context(), nil, nil, add...); o.code != ExitOK {
		t.Fatalf("exit %d: %s", o.code, o.stderr)
	}
	const notes = "(breached: rtt.max>=0s; not evaluated: fwd_delay.max>5s)"
	list := outcome{}
	for deadline := time.Now().Add(10 * time.Second); !strings.Contains(list.stdout, notes); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("session list has no %q: %s%s", notes, list.stdout, list.stderr)
		}
		list = gotwamp(t.Context(), nil, nil, "session", "list", "--socket", p.socket)
	}
	show := gotwamp(t.Context(), nil, nil, "session", "show", "a", "--socket", p.socket)
	stats := gotwamp(t.Context(), nil, nil, "stats", "a", "--socket", p.socket)
	if show.code != ExitOK || !strings.Contains(show.stdout, "thresholds rtt.max>=0s,fwd_delay.max>5s, at least 2 samples, accuracy budget 1ns\n") ||
		!strings.Contains(show.stdout, "threshold rtt.max>=0s: BREACHED (") {
		t.Errorf("show: exit %d\n%s%s", show.code, show.stdout, show.stderr)
	}
	if stats.code != ExitOK || !strings.Contains(stats.stdout, strings.Trim(notes, "()")) {
		t.Errorf("stats: exit %d\n%s%s", stats.code, stats.stdout, stats.stderr)
	}
}

// TestThresholdText: values keep their unit, and a bound that is not known is
// told from one over the budget.
func TestThresholdText(t *testing.T) {
	value := func(v float64) *float64 { return &v }
	s := &gotwampv1.RunSummary{
		Quality: &gotwampv1.ResultQuality{OneWay: &gotwampv1.OneWayAccuracy{Budget: durationpb.New(time.Millisecond), WithinBudget: proto.Bool(false)}},
		Thresholds: &gotwampv1.ThresholdVerdict{
			Outcome: gotwampv1.ThresholdOutcome_THRESHOLD_OUTCOME_NOT_EVALUATED,
			Conditions: []*gotwampv1.ThresholdResult{
				{Condition: "loss>1%", Outcome: gotwampv1.ThresholdOutcome_THRESHOLD_OUTCOME_PASSED, Unit: gotwampv1.ThresholdUnit_THRESHOLD_UNIT_RATIO, Value: value(0.001)},
				{Condition: "lost>9", Outcome: gotwampv1.ThresholdOutcome_THRESHOLD_OUTCOME_PASSED, Unit: gotwampv1.ThresholdUnit_THRESHOLD_UNIT_PACKETS, Value: value(3)},
				{Condition: "rtt.max>1s", Outcome: gotwampv1.ThresholdOutcome_THRESHOLD_OUTCOME_PASSED, Unit: gotwampv1.ThresholdUnit_THRESHOLD_UNIT_SECONDS, Value: value(0.000300007)},
				{Condition: "fwd_delay.max>1s", Outcome: gotwampv1.ThresholdOutcome_THRESHOLD_OUTCOME_NOT_EVALUATED, Reasons: []gotwampv1.QualityReason{
					gotwampv1.QualityReason_QUALITY_REASON_ERROR_BOUND_UNKNOWN, gotwampv1.QualityReason_QUALITY_REASON_SENDER_NOT_SYNCHRONIZED,
				}},
			},
		},
	}
	want := `accuracy of one-way delays: clock error unknown, over the budget of 1ms
threshold loss>1%: passed (0.1%)
threshold lost>9: passed (3)
threshold rtt.max>1s: passed (300.007µs)
threshold fwd_delay.max>1s: not evaluated (error bound unknown, sender not synchronized)
`
	if got := thresholdsText(s); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	s.Quality.OneWay.ErrorBound, s.Quality.OneWay.WithinBudget = durationpb.New(210*time.Microsecond), proto.Bool(true)
	if got := thresholdsText(s); !strings.HasPrefix(got, "accuracy of one-way delays: clock error 210µs, within the budget of 1ms\n") {
		t.Errorf("got %s", got)
	}
	// A verdict without conditions is no pass: a stored definition that this
	// version cannot read.
	unreadable := &gotwampv1.ThresholdVerdict{Outcome: gotwampv1.ThresholdOutcome_THRESHOLD_OUTCOME_NOT_EVALUATED}
	if err := thresholdStatus(unreadable, true); exitCode(err) != ExitNotEvaluated {
		t.Errorf("unreadable thresholds: %v", err)
	}
}
