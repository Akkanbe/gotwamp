package cli

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
)

// TestPingComparison: a comparison has the same output and exit status with
// and without gotwampd, and the status tells a breach of any row from a row
// that could not be compared. The path loses every packet of more than 1000
// octets, and every other one of more than 400.
func TestPingComparison(t *testing.T) {
	t.Parallel()
	p := startPeer(t, nil)
	single := startPeer(t, func(c *config.Config) { c.Reflector.Control.MaxSessionsPerConnection = 1 })
	path := lossy(t, p.light, func(b []byte) bool {
		return len(b) > 1000 || len(b) > 400 && binary.BigEndian.Uint32(b)%2 == 1
	})
	light := func(port uint16, more ...string) []string {
		return append([]string{"--light", "-r", fmt.Sprint(port), "-q", "-c", "12", "-i", "5ms", "-L", "300ms", "127.0.0.1"}, more...)
	}
	good, bad, none := p.light.Port(), path.Port(), silent(t).Port()
	for _, tc := range []struct {
		name string
		args []string
		code int
		want []string // in the text output, or on stderr of a usage error
	}{
		{"classes", light(good, "--compare", "dscp=be,af41,ef"), ExitOK, []string{
			fmt.Sprintf("TWAMP light 127.0.0.1:%d: comparison of dscp be,af41,ef, 12 packets in turn, interval 5ms, padding 27\n", good),
			"12 sent, 0 lost (0.000%), 3 rows of dscp, compared with be\nDSCP ", "\nbe *  4     0 (0.000%)", "\naf41  4     0 (0.000%)", "\nef    4     0 (0.000%)",
		}},
		{"full", []string{"-p", fmt.Sprint(p.control.Port()), "-q", "-c", "5", "-i", "5ms", "--dscp-ecn", "--compare", "DSCP = 0, 46", "127.0.0.1"}, ExitOK, []string{
			fmt.Sprintf("TWAMP full 127.0.0.1:%d: comparison of dscp be,ef, 5 packets in turn", p.control.Port()), "be/be", "ef/ef",
		}},
		{"full, one session per connection", []string{"-p", fmt.Sprint(single.control.Port()), "-q", "-c", "6", "-i", "5ms", "--compare", "padding=0,50,100", "127.0.0.1"}, ExitOK, []string{
			"3 rows of padding, compared with 0\n3 control connections, one for each value: the server did not take them on one (request: rejected by server: accept-session accept=4 (permanent resource limitation))\nPADDING ",
		}},
		{"loss without thresholds", light(bad, "--compare", "padding=0,500,1400"), ExitOK, []string{
			"12 sent, 6 lost (50.000%), 3 rows of padding, compared with 0\n", "\n500      4     2 (50.000%)", "\n1400     4     4 (100.000%)", "no replies\n",
		}},
		{"passed", light(good, "--compare", "padding=0,500", "--fail-on", "loss>1%,loss>baseline+1%"), ExitOK, []string{
			"\n0: threshold loss>1%: passed (0%)\n500: threshold loss>1%: passed (0%)\n500: threshold loss>baseline+1%: passed (+0%: 0% against 0%)\n",
		}},
		{"one breaches, another lacks samples", light(bad, "--compare", "padding=0,500,1400", "--fail-on", "lost>=baseline+2,rtt.p95>baseline+5s"), ExitBreached, []string{
			"\n500: threshold lost>=baseline+2: BREACHED (+2: 2 against 0)\n", "\n1400: threshold rtt.p95>baseline+5s: not evaluated (no replies)\n",
		}},
		{"one lacks samples", light(bad, "--compare", "padding=0,500,1400", "--fail-on", "rtt.p95>baseline+5s"), ExitNotEvaluated, []string{
			"\n500: threshold rtt.p95>baseline+5s: passed (", "\n1400: threshold rtt.p95>baseline+5s: not evaluated (no replies)\n",
		}},
		{"too few samples", light(bad, "--compare", "padding=0,500", "--fail-on", "rtt.p95>baseline+5s", "--min-samples", "4"), ExitNotEvaluated, []string{
			"too few samples\n", "\n500: threshold rtt.p95>baseline+5s: not evaluated (too few samples)\n",
		}},
		{"the baseline lacks samples", light(bad, "--compare", "padding=1400,0", "--fail-on", "rtt.p95>baseline+5s"), ExitNotEvaluated, []string{
			"\n0: threshold rtt.p95>baseline+5s: not evaluated (baseline unusable)\n",
		}},
		{"all lost", light(none, "--compare", "padding=0,500"), ExitFailure, []string{"12 sent, 12 lost"}},
		{"all lost, not evaluated", light(none, "--compare", "padding=0,500", "--fail-on", "rtt.p95>baseline+5s"), ExitFailure, []string{"12 sent, 12 lost"}},
		{"all lost, breached", light(none, "--compare", "padding=0,500", "--fail-on", "loss>1%"), ExitBreached, []string{"12 sent, 12 lost"}},
		{"control refused", []string{"-p", refused(t), "--compare", "dscp=0,46", "--fail-on", "loss>1%", "127.0.0.1"}, ExitProtocol, []string{"error in connect: dial"}},

		{"one value", light(good, "--compare", "dscp=0"), ExitUsage, []string{"compare: 1 values; a comparison has 2 to 8"}},
		{"a value twice", light(good, "--compare", "dscp=0,be"), ExitUsage, []string{"0 is there twice"}},
		{"no dimension", light(good, "--compare", "0,46"), ExitUsage, []string{"is not DIMENSION=VALUE"}},
		{"another dimension", light(good, "--compare", "ttl=1,2"), ExitUsage, []string{`"ttl" cannot be compared: dscp and padding can`}},
		{"no DSCP", light(good, "--compare", "dscp=0,gold"), ExitUsage, []string{"--compare: ", "gold"}},
		{"no number", light(good, "--compare", "padding=0,-1"), ExitUsage, []string{`"-1" is not a number of octets`}},
		{"the flag as well", light(good, "--compare", "dscp=0,46", "-D", "ef"), ExitUsage, []string{"--dscp (-D) excludes it"}},
		{"the other flag as well", light(good, "--compare", "padding=0,46", "-s", "0"), ExitUsage, []string{"--padding (-s) excludes it"}},
		{"sender port", light(good, "--compare", "dscp=0,46", "--sender-port", "50000"), ExitUsage, []string{"sender_port must be 0"}},
		{"interval of a row", light(good, "--compare", "dscp=0,46", "-i", "40m"), ExitUsage, []string{"compare: 2 rows with an interval of 40m0s make a cycle of 1h20m0s, above the limit of 1h0m0s"}},
		{"thresholds", light(good, "--compare", "dscp=0,46", "--fail-on", "loss>baseline"), ExitUsage, []string{"--fail-on: "}},
		{"a baseline without a comparison", light(good, "--fail-on", "loss>baseline+1%"), ExitUsage, []string{"--fail-on: ", "only a comparison has a baseline"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"ping"}, tc.args...)
			direct := gotwamp(t.Context(), nil, nil, append(slices.Clone(args), "--direct")...)
			through := gotwamp(t.Context(), nil, nil, append(slices.Clone(args), "--socket", p.socket)...)
			for way, o := range map[string]outcome{"--direct": direct, "gotwampd": through} {
				text := o.stdout
				if tc.code == ExitUsage {
					text = o.stderr
				}
				for _, want := range tc.want {
					if !strings.Contains(text, want) {
						t.Errorf("%s: no %q", way, want)
					}
				}
				if o.code != tc.code || t.Failed() {
					t.Errorf("%s: exit %d, want %d:\n%s%s", way, o.code, tc.code, o.stdout, o.stderr)
				}
			}
		})
	}
}

// TestPingComparisonJSON: the events tell their row, and the last one has the
// verdict of each. The other formats say on stderr which row is why the
// status is not 0.
func TestPingComparisonJSON(t *testing.T) {
	p := startPeer(t, nil)
	path := lossy(t, p.light, func(b []byte) bool { return len(b) > 1000 })
	args := []string{
		"ping", "--output", "jsonl", "--light", "-r", fmt.Sprint(path.Port()), "-c", "7", "-i", "5ms", "-L", "300ms", "127.0.0.1",
		"--compare", "padding=0,1400", "--fail-on", "loss>baseline+10%,rtt.p95>baseline+5s",
	}
	for _, way := range [][]string{{"--direct"}, {"--socket", p.socket}} {
		o := gotwamp(t.Context(), nil, nil, append(slices.Clone(args), way...)...)
		if want := "gotwamp: thresholds breached: 1400: loss>baseline+10% (+100%: 100% against 0%)\n"; o.code != ExitBreached || o.stderr != want {
			t.Errorf("%v: exit %d, %q, want %q", way, o.code, o.stderr, want)
		}
		kinds := map[string]int{}
		dec := json.NewDecoder(strings.NewReader(o.stdout))
		for dec.More() {
			var ev map[string]any
			if err := dec.Decode(&ev); err != nil {
				t.Fatal(err)
			}
			for _, kind := range []string{"started", "packet", "lost", "summary", "comparison", "error"} {
				if ev[kind] != nil {
					kinds[fmt.Sprint(kind, " ", ev["row"])]++
				}
			}
		}
		if got, want := fmt.Sprint(kinds), "map[comparison <nil>:1 lost 1:3 packet 0:4 started 0:1 started 1:1]"; got != want {
			t.Errorf("%v: events %s, want %s", way, got, want)
		}
	}
}

// TestComparisonOldDaemon: a gotwampd that would ignore compare and measure
// one value is not asked to.
func TestComparisonOldDaemon(t *testing.T) {
	for name, resolve := range map[string]func(*gotwampv1.TestSpec) *gotwampv1.ResolveTestResponse{
		"no ResolveTest": nil,
		"no comparisons": func(s *gotwampv1.TestSpec) *gotwampv1.ResolveTestResponse {
			s = proto.CloneOf(s)
			s.Compare = nil
			return &gotwampv1.ResolveTestResponse{Spec: s}
		},
	} {
		for _, more := range [][]string{nil, {"--fail-on", "loss>baseline+1%"}, {"--dry-run"}} {
			h := newHarness(t)
			h.fake.resolve = resolve
			code, _, stderr := h.run(t.Context(), append([]string{"ping", "--compare", "dscp=0,46", "192.0.2.1"}, more...)...)
			if code != ExitProtocol || !strings.Contains(stderr, "too old for comparisons") || h.fake.lastSpec() != nil {
				t.Errorf("%s: %v: exit %d, %q, gotwampd was asked for %v", name, more, code, stderr, h.fake.lastSpec())
			}
		}
	}
}

// TestComparisonNoSession: a monitoring session has no comparison.
func TestComparisonNoSession(t *testing.T) {
	h := newHarness(t)
	if code, _, stderr := h.run(t.Context(), "session", "add", "a", "--target", "192.0.2.1", "--compare", "dscp=0,46"); code != ExitUsage || !strings.Contains(stderr, "unknown flag: --compare") {
		t.Errorf("exit %d, %q", code, stderr)
	}
}

// TestComparisonDryRun: a dry run shows the comparison, warns of its largest
// packets once and sends nothing.
func TestComparisonDryRun(t *testing.T) {
	w := newTripwire(t)
	p := startPeer(t, nil)
	for _, way := range [][]string{{"--direct"}, {"--socket", p.socket}} {
		args := append([]string{"ping", "--dry-run", "-p", fmt.Sprint(w.port), "--compare", "padding=0,1500,100", "127.0.0.1"}, way...)
		o := gotwamp(t.Context(), nil, nil, args...)
		text := unspaced(o.stdout)
		if o.code != ExitOK || !strings.Contains(text, "comparepadding=0,1500,100commandline") || !strings.Contains(text, "padding-eachrowhasitsown") ||
			strings.Count(o.stderr, "exceed 1472") != 1 {
			t.Errorf("%v: exit %d\n%s%s", way, o.code, o.stdout, o.stderr)
		}
	}
	if n := w.touched.Load(); n != 0 {
		t.Errorf("%d packets or connections", n)
	}
	o := gotwamp(t.Context(), nil, nil, "ping", "--dry-run", "--direct", "127.0.0.1")
	if strings.Contains(o.stdout, "compare") {
		t.Errorf("another test shows a comparison:\n%s", o.stdout)
	}
}

// TestComparisonStatus: a row that failed decides, whatever the thresholds
// say, and a failure on the other end over one here.
func TestComparisonStatus(t *testing.T) {
	const passed, breached = gotwampv1.ThresholdOutcome_THRESHOLD_OUTCOME_PASSED, gotwampv1.ThresholdOutcome_THRESHOLD_OUTCOME_BREACHED
	good := &gotwampv1.ComparisonRow{Summary: &gotwampv1.RunSummary{Received: 1}}
	failed := func(stage gotwampv1.RunStage, sum *gotwampv1.RunSummary) *gotwampv1.ComparisonRow {
		return &gotwampv1.ComparisonRow{Summary: sum, Error: &gotwampv1.RunError{Stage: stage, Message: "it broke"}}
	}
	here, there := failed(gotwampv1.RunStage_RUN_STAGE_TEST, &gotwampv1.RunSummary{Aborted: true}), failed(gotwampv1.RunStage_RUN_STAGE_STOP, nil)
	for _, tc := range []struct {
		name       string
		rows       []*gotwampv1.ComparisonRow
		outcome    *gotwampv1.ThresholdOutcome
		thresholds string
		code       int
		text       string
	}{
		{"good", []*gotwampv1.ComparisonRow{good, good}, nil, "", ExitOK, ""},
		{"passed", []*gotwampv1.ComparisonRow{good, good}, new(passed), "loss>1%", ExitOK, ""},
		{"no outcome", []*gotwampv1.ComparisonRow{good, good}, nil, "loss>1%", ExitProtocol, "too old"},
		{"failed here", []*gotwampv1.ComparisonRow{good, here}, new(breached), "loss>1%", ExitFailure, "ef: test: it broke"},
		{"failed there too", []*gotwampv1.ComparisonRow{here, there}, new(breached), "loss>1%", ExitProtocol, "ef: stop: it broke"},
		{"invalid", []*gotwampv1.ComparisonRow{good, {Summary: &gotwampv1.RunSummary{Received: 1, Invalid: true}}}, new(breached), "loss>1%", ExitProtocol, "ef: the results are invalid"},
	} {
		sum := &gotwampv1.ComparisonSummary{Spec: &gotwampv1.TestSpec{Compare: &gotwampv1.TestComparison{
			Dimension: gotwampv1.ComparisonDimension_COMPARISON_DIMENSION_DSCP, Values: []uint32{0, 46},
		}}, Rows: tc.rows, Outcome: tc.outcome, Received: 1}
		err := comparisonStatus(sum, &gotwampv1.TestSpec{Thresholds: &tc.thresholds}, false)
		if exitCode(err) != tc.code || err != nil && !strings.Contains(err.Error(), tc.text) {
			t.Errorf("%s: exit %d, %v, want %d", tc.name, exitCode(err), err, tc.code)
		}
		if _, err := comparisonSummary(sum); err != nil {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
}

func TestComparisonPending(t *testing.T) {
	c, err := parseComparison("dscp=be,ef")
	if err != nil {
		t.Fatal(err)
	}
	s := &gotwampv1.ComparisonSummary{
		Spec: &gotwampv1.TestSpec{Compare: c}, Sent: 4, Received: 1, Lost: 1, Aborted: true,
		Rows: []*gotwampv1.ComparisonRow{
			{Summary: &gotwampv1.RunSummary{Sent: 2, Received: 1, Aborted: true}},
			{Value: 46, Summary: &gotwampv1.RunSummary{Sent: 2, Lost: 1, LossRatio: 1, Aborted: true}},
		},
	}
	got, err := comparisonSummary(s)
	if err != nil || !strings.Contains(got, "4 sent, 1 lost (50.000%)") {
		t.Errorf("loss excluding pending packets: %v\n%s", err, got)
	}
}

// FuzzParseComparison: no value of --compare makes the parser panic, and what
// it accepts has a value for each one typed and reads back the same as a dry
// run prints it.
func FuzzParseComparison(f *testing.F) {
	for _, s := range []string{
		"dscp=be,ef", "dscp=0,46", "dscp=be,af41,ef", "DSCP = cs1 , 0x2e", "padding=0,1500,100", "padding=0,4294967295", "padding=0,4294967296",
		"dscp=64", "dscp=", "padding=,", "padding=-1", "ttl=1,2", "dscp", "=", "",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		c, err := parseComparison(s)
		if err != nil {
			if c != nil {
				t.Errorf("%q: %v with the error %v", s, c, err)
			}
			return
		}
		if n := strings.Count(s, ",") + 1; len(c.GetValues()) != n {
			t.Errorf("%q: %d values, want %d", s, len(c.GetValues()), n)
		}
		switch c.GetDimension() {
		case gotwampv1.ComparisonDimension_COMPARISON_DIMENSION_DSCP:
			if slices.Max(c.GetValues()) > 63 {
				t.Errorf("%q: DSCPs %v", s, c.GetValues())
			}
		case gotwampv1.ComparisonDimension_COMPARISON_DIMENSION_PADDING:
		default:
			t.Errorf("%q: dimension %v", s, c.GetDimension())
		}
		text := comparisonText(c)
		if again, err := parseComparison(text); err != nil || !proto.Equal(again, c) {
			t.Errorf("%q reads back from %q as %v, %v", s, text, again, err)
		}
	})
}
