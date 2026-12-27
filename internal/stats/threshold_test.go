package stats

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// goodSummary is a summary of 100 packets in which every metric is usable.
//
//declscope:shared // the tests of the quality spoil it too
func goodSummary() *Summary {
	d := func(ms int) Distribution {
		unit := time.Duration(ms) * time.Millisecond
		return Distribution{Count: 99, Min: unit, Mean: 2 * unit, Median: 3 * unit, StdDev: 4 * unit, P95: 5 * unit, P99: 6 * unit, P999: 7 * unit, Max: 8 * unit}
	}
	return &Summary{
		Sent: 100, Received: 99, Lost: 1, LossRatio: 0.01, LostForward: 1, LossSplitValid: true,
		DupForward: 1, DupReverse: 2, Reordered: 4,
		RTT: d(1), Forward: d(10), Reverse: d(100), ReflectorDelay: d(1000),
		OWDValid: true, SenderSynced: true, ReflectorSynced: true, MaxClockError: time.Millisecond,
		Jitter: Jitter{IPDVRTT: d(1), IPDVForward: d(10), IPDVReverse: d(100), PDV: d(2), RFC3550: 9 * time.Millisecond, P95P50: 11 * time.Millisecond},
	}
}

//declscope:shared // the tests of the quality look at the verdict too
func judge(t *testing.T, s *Summary, c Criteria, thresholds string) (Quality, Verdict) {
	t.Helper()
	var err error
	if c.Thresholds, err = ParseThresholds(thresholds); err != nil {
		t.Fatal(err)
	}
	return c.Judge(s, false, false)
}

func TestParseThresholds(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want []string // conditions, or the error
	}{
		{"", nil},
		{" ", nil},
		{"loss>1%", []string{"loss>1%"}},
		{" loss > 1% , rtt.p95 >= 20ms ", []string{"loss>1%", "rtt.p95>=20ms"}},
		{"loss>=0.015", []string{"loss>=0.015"}},
		{"jitter.pdv_rtt_p999>1.5µs,dup>0", []string{"jitter.pdv_rtt_p999>1.5µs", "dup>0"}},
	} {
		list, err := ParseThresholds(tc.in)
		var got []string
		for _, c := range list {
			got = append(got, c.text)
		}
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("%q: %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
	for in, want := range map[string]string{
		"loss>1%,":                             "a condition is empty",
		",":                                    "a condition is empty",
		"loss":                                 "is not METRIC>LIMIT or METRIC>=LIMIT",
		"loss<1%":                              "is not METRIC>LIMIT or METRIC>=LIMIT",
		"loss=1%":                              "is not METRIC>LIMIT or METRIC>=LIMIT",
		"rtt.p95>-20ms":                        "is not METRIC>LIMIT or METRIC>=LIMIT",
		"loss>1e3":                             "is neither a percentage",
		"rtt.p95>20":                           "is not a time with its unit",
		"rtt.p95>20%":                          "is not a time with its unit",
		"rtt.p95>9999999h":                     "is not a time with its unit",
		"loss>101%":                            "is neither a percentage",
		"loss>1.5":                             "is neither a percentage",
		"loss>1.":                              "is neither a percentage",
		"loss>5ms":                             "is neither a percentage",
		"lost>1.5":                             "is not a number of packets",
		"lost>1%":                              "is not a number of packets",
		"lost>4294967296":                      "is not a number of packets",
		"rtt>20ms":                             "rtt has the statistics min, mean, median, max, p95, p99, stddev",
		"rtt.p90>20ms":                         "rtt has the statistics min, mean, median, max, p95, p99, stddev",
		"latency>20ms":                         `"latency" is not one of the metrics loss, lost, lost_forward_est, lost_reverse_est, dup, reordered, rtt.*, fwd_delay.*, rev_delay.*, reflector_delay.*, jitter.*`,
		strings.Repeat("dup>1,", 16) + "dup>1": "more than 16 conditions",
		"loss>0." + strings.Repeat("9", 250):   "take more than 256 octets",
	} {
		if _, err := ParseThresholds(in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", in, err, want)
		}
	}
}

// TestThresholdMetrics compares the value of every metric with the summary.
func TestThresholdMetrics(t *testing.T) {
	want := map[string]float64{
		"loss": 0.01, "lost": 1, "lost_forward_est": 1, "lost_reverse_est": 0, "dup": 3, "reordered": 4,
		"jitter.ipdv_rtt_mean": 0.002, "jitter.ipdv_rtt_max": 0.008, "jitter.ipdv_rtt_p95": 0.005,
		"jitter.ipdv_fwd_mean": 0.02, "jitter.ipdv_fwd_max": 0.08, "jitter.ipdv_fwd_p95": 0.05,
		"jitter.ipdv_rev_mean": 0.2, "jitter.ipdv_rev_max": 0.8, "jitter.ipdv_rev_p95": 0.5,
		"jitter.pdv_rtt_p95": 0.01, "jitter.pdv_rtt_p99": 0.012, "jitter.pdv_rtt_p999": 0.014,
		"jitter.jitter_rfc3550": 0.009, "jitter.jitter_p95_p50": 0.011,
	}
	for name, v := range map[string][7]float64{
		"rtt":             {0.001, 0.002, 0.003, 0.004, 0.005, 0.006, 0.008},
		"fwd_delay":       {0.01, 0.02, 0.03, 0.04, 0.05, 0.06, 0.08},
		"rev_delay":       {0.1, 0.2, 0.3, 0.4, 0.5, 0.6, 0.8},
		"reflector_delay": {1, 2, 3, 4, 5, 6, 8},
	} {
		for i, statistic := range []string{"min", "mean", "median", "stddev", "p95", "p99", "max"} {
			want[name+"."+statistic] = v[i]
		}
	}
	for _, m := range thresholdMetrics {
		limit := map[Unit]string{UnitRatio: "0", UnitPackets: "0", UnitSeconds: "0s"}[m.unit]
		_, v := judge(t, goodSummary(), Criteria{}, m.name+">="+limit)
		r := v.Results[0]
		if w, ok := want[m.name]; !ok || r.Value != w || r.Outcome != OutcomeBreached || r.Metric != m.name || r.Unit != m.unit {
			t.Errorf("%s: %+v, want value %v", m.name, r, w)
		}
		delete(want, m.name)
	}
	if len(want) > 0 {
		t.Errorf("no metric for %v", want)
	}
}

// TestThresholdLimit: a value on the limit passes with > and not with >=,
// also where the limit is no binary fraction.
func TestThresholdLimit(t *testing.T) {
	loss := func(sent, lost uint64) *Summary {
		s := goodSummary()
		s.Sent, s.Lost, s.Received = sent, lost, sent-lost
		return s
	}
	for _, tc := range []struct {
		s         *Summary
		threshold string
		want      Outcome
	}{
		{loss(100, 1), "loss>1%", OutcomePassed},
		{loss(100, 1), "loss>=1%", OutcomeBreached},
		{loss(1000, 1), "loss>0.1%", OutcomePassed},
		{loss(1000, 1), "loss>=0.001", OutcomeBreached},
		{loss(1000, 7), "loss>0.7%", OutcomePassed},
		{loss(1000, 7), "loss>=0.7%", OutcomeBreached},
		{loss(1000, 8), "loss>0.7%", OutcomeBreached},
		{loss(100, 100), "loss>=100%", OutcomeBreached},
		{loss(100, 0), "loss>0", OutcomePassed},
		{goodSummary(), "rtt.p95>5ms", OutcomePassed},
		{goodSummary(), "rtt.p95>=5ms", OutcomeBreached},
		{goodSummary(), "rtt.p95>4.999999ms", OutcomeBreached},
		{goodSummary(), "rtt.p95>=5.000001ms", OutcomePassed},
		{goodSummary(), "dup>3", OutcomePassed},
		{goodSummary(), "dup>=3", OutcomeBreached},
	} {
		_, v := judge(t, tc.s, Criteria{}, tc.threshold)
		if v.Outcome != tc.want || v.Results[0].Outcome != tc.want || v.Results[0].Reasons != nil {
			t.Errorf("%d of %d lost, %s: %+v, want %s", tc.s.Lost, tc.s.Sent, tc.threshold, v, tc.want)
		}
	}
}

func TestThresholdNotEvaluated(t *testing.T) {
	const all = "loss>1%,lost_forward_est>0,dup>0,reordered>0,rtt.mean>1ms,rtt.stddev>1ms,fwd_delay.min>1ms,rev_delay.max>1ms," +
		"reflector_delay.p99>1ms,jitter.ipdv_rtt_mean>1ms,jitter.jitter_rfc3550>1ms"
	for _, tc := range []struct {
		name             string
		change           func(*Summary)
		criteria         Criteria
		aborted, invalid bool
		thresholds       string
		want             Reason
	}{
		{"nothing sent", func(s *Summary) { *s = Summary{} }, Criteria{}, false, false, "loss>1%,lost>0,lost_reverse_est>0", ReasonNoPackets},
		{"all pending", func(s *Summary) { *s = Summary{Sent: 3, Pending: 3} }, Criteria{}, false, false, "loss>1%", ReasonNoPackets},
		{"no reply", func(s *Summary) { *s = Summary{Sent: 3, Lost: 3} }, Criteria{}, false, false, "dup>0,reordered>0,rtt.p95>1ms,fwd_delay.max>1ms,jitter.pdv_rtt_p95>1ms", ReasonNoReplies},
		{"no usable timestamps", func(s *Summary) { s.RTT, s.Forward, s.OWDValid = Distribution{}, Distribution{}, false }, Criteria{}, false, false, "rtt.p95>1ms,fwd_delay.max>1ms", ReasonUnusableTimestamps},
		{"loss split", func(s *Summary) { s.LossSplitValid = false }, Criteria{}, false, false, "lost_forward_est>0,lost_reverse_est>0", ReasonReflectorSequenceUnusable},
		{"too few", func(*Summary) {}, Criteria{MinSamples: 101}, false, false, all, ReasonTooFewSamples},
		{"one sample varies in nothing", func(s *Summary) { s.RTT.Count = 1 }, Criteria{}, false, false, "rtt.stddev>1ms,jitter.jitter_p95_p50>1ms", ReasonTooFewSamples},
		{"no pair", func(s *Summary) { s.Jitter.IPDVRTT = Distribution{} }, Criteria{}, false, false, "jitter.ipdv_rtt_max>1ms", ReasonTooFewSamples},
		{"not synchronized", func(s *Summary) { s.OWDValid, s.SenderSynced = false, false }, Criteria{}, false, false, "fwd_delay.p95>1ms,rev_delay.p95>1ms", ReasonSenderNotSynchronized},
		{"aborted", func(*Summary) {}, Criteria{}, true, false, all, ReasonAbortedRun},
		{"invalid", func(*Summary) {}, Criteria{}, false, true, all, ReasonInvalidRun},
		{"aborted and invalid", func(*Summary) {}, Criteria{}, true, true, all, ReasonInvalidRun},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, c := goodSummary(), tc.criteria
			tc.change(s)
			c.Thresholds, _ = ParseThresholds(tc.thresholds)
			_, v := c.Judge(s, tc.aborted, tc.invalid)
			if v.Outcome != OutcomeNotEvaluated || len(v.Results) != strings.Count(tc.thresholds, ",")+1 {
				t.Errorf("%+v", v)
			}
			for _, r := range v.Results {
				if r.Outcome != OutcomeNotEvaluated || !slices.Equal(r.Reasons, []Reason{tc.want}) || r.Value != 0 {
					t.Errorf("%+v, want %s", r, tc.want)
				}
			}
		})
	}
}

func TestVerdictOutcome(t *testing.T) {
	for thresholds, want := range map[string]Outcome{
		"":                                    "",
		"lost>1":                              OutcomePassed,
		"lost>1,dup>3":                        OutcomePassed,
		"lost>1,fwd_delay.max>1s":             OutcomeNotEvaluated,
		"fwd_delay.max>1s,lost>1":             OutcomeNotEvaluated,
		"lost>0,fwd_delay.max>1s":             OutcomeBreached,
		"fwd_delay.max>1s,lost>0,reordered>9": OutcomeBreached,
	} {
		s := goodSummary()
		s.OWDValid, s.ReflectorSynced = false, false
		if _, v := judge(t, s, Criteria{}, thresholds); v.Outcome != want {
			t.Errorf("%q: %+v, want %s", thresholds, v, want)
		}
	}
}

// TestRelativeThresholds: a condition on the difference to the baseline is
// exact, and is not evaluated when either result has no usable value.
func TestRelativeThresholds(t *testing.T) {
	row := func(change func(*Summary)) *Summary { s := goodSummary(); change(s); return s }
	same := func(*Summary) {}
	slower := func(s *Summary) { s.RTT.P95 += 5 * time.Millisecond }
	lossy := func(s *Summary) { s.Lost, s.Received = 3, 97 }
	silent := func(s *Summary) { *s = Summary{Sent: 100, Lost: 100} }
	for _, tc := range []struct {
		name       string
		row, base  *Summary
		baseline   Baseline // its Aborted and Invalid
		criteria   Criteria
		threshold  string
		want       Outcome
		value      float64
		noBaseline bool
		reasons    []Reason
	}{
		{name: "on the limit", row: row(slower), base: row(same), threshold: "rtt.p95>baseline+5ms", want: OutcomePassed, value: 0.005},
		{name: "on the limit, inclusive", row: row(slower), base: row(same), threshold: "rtt.p95>=baseline+5ms", want: OutcomeBreached, value: 0.005},
		{name: "above", row: row(slower), base: row(same), threshold: "rtt.p95>baseline+4.999999ms", want: OutcomeBreached, value: 0.005},
		{name: "better than the baseline", row: row(same), base: row(slower), threshold: "rtt.p95>baseline+0s", want: OutcomePassed, value: -0.005},
		{name: "loss in percentage points", row: row(lossy), base: row(same), threshold: "loss>=baseline+2%", want: OutcomeBreached, value: 0.02},
		{name: "loss, exact", row: row(lossy), base: row(same), threshold: "loss>baseline+0.02", want: OutcomePassed, value: 0.02},
		{name: "packets", row: row(lossy), base: row(same), threshold: "lost>baseline+1", want: OutcomeBreached, value: 2},
		{name: "row without replies", row: row(silent), base: row(same), threshold: "rtt.p95>baseline+5ms", want: OutcomeNotEvaluated, reasons: []Reason{ReasonNoReplies}},
		{name: "its loss still compares", row: row(silent), base: row(same), threshold: "loss>baseline+5%", want: OutcomeBreached, value: 0.99},
		{name: "baseline without replies", row: row(same), base: row(silent), threshold: "rtt.p95>baseline+5ms", want: OutcomeNotEvaluated, noBaseline: true, reasons: []Reason{ReasonBaselineUnusable}},
		{name: "neither has replies", row: row(silent), base: row(silent), threshold: "rtt.p95>baseline+5ms", want: OutcomeNotEvaluated, noBaseline: true, reasons: []Reason{ReasonNoReplies, ReasonBaselineUnusable}},
		{
			name: "too few in the baseline", row: row(same), base: row(func(s *Summary) { s.RTT.Count = 5 }), criteria: Criteria{MinSamples: 6},
			threshold: "rtt.p95>baseline+5ms", want: OutcomeNotEvaluated, noBaseline: true, reasons: []Reason{ReasonBaselineUnusable},
		},
		{name: "aborted baseline", row: row(same), base: row(same), baseline: Baseline{Aborted: true}, threshold: "loss>baseline+5%", want: OutcomeNotEvaluated, noBaseline: true, reasons: []Reason{ReasonBaselineUnusable}},
		{name: "invalid baseline", row: row(same), base: row(same), baseline: Baseline{Invalid: true}, threshold: "loss>baseline+5%", want: OutcomeNotEvaluated, noBaseline: true, reasons: []Reason{ReasonBaselineUnusable}},
		{name: "no baseline", row: row(same), threshold: "loss>baseline+5%", want: OutcomeNotEvaluated, noBaseline: true, reasons: []Reason{ReasonBaselineUnusable}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var err error
			c := tc.criteria
			if c.Thresholds, err = ParseComparisonThresholds(tc.threshold); err != nil || !c.Thresholds[0].Relative() {
				t.Fatalf("%v, %v", c.Thresholds, err)
			}
			if tc.base != nil {
				c.Baseline = &tc.baseline
				c.Baseline.Summary = tc.base
			}
			_, v := c.Judge(tc.row, false, false)
			if r := v.Results[0]; r.Outcome != tc.want || r.Value != tc.value || (r.Baseline == nil) != tc.noBaseline || !slices.Equal(r.Reasons, tc.reasons) || r.Condition != tc.threshold {
				t.Errorf("%+v, want %s with %v and %v", r, tc.want, tc.value, tc.reasons)
			}
		})
	}
}

// TestParseComparisonThresholds: the baseline extends the conditions, and
// only where there is one.
func TestParseComparisonThresholds(t *testing.T) {
	list, err := ParseComparisonThresholds("loss>1%, rtt.p95 >= baseline + 5ms")
	if err != nil || len(list) != 2 || list[0].Relative() || !list[1].Relative() || list[1].text != "rtt.p95>=baseline+5ms" {
		t.Errorf("%+v, %v", list, err)
	}
	for in, want := range map[string]string{
		"rtt.p95>baseline":       "is not METRIC>LIMIT",
		"rtt.p95>baseline-5ms":   "is not METRIC>LIMIT",
		"rtt.p95>baseline5ms":    "is not METRIC>LIMIT",
		"rtt.p95>baseline+5":     "is not a time with its unit",
		"loss>baseline+101%":     "is neither a percentage",
		"baseline>rtt.p95+5ms":   "is not METRIC>LIMIT",
		"latency>baseline+101ms": "is not one of the metrics",
	} {
		if _, err := ParseComparisonThresholds(in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", in, err, want)
		}
	}
	if _, err := ParseThresholds("loss>1%,rtt.p95>baseline+5ms"); err == nil || !strings.Contains(err.Error(), "only a comparison has a baseline") {
		t.Errorf("outside a comparison: %v", err)
	}
}

func FuzzParseThresholds(f *testing.F) {
	for _, s := range []string{"loss>1%,rtt.p95>=20ms", "lost > 3", "jitter.pdv_rtt_p95>1.5µs", ">", "loss>0.000000000000001%", "rtt.min>1h1m1s", "loss>baseline+1%"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		list, err := ParseComparisonThresholds(s)
		if err != nil {
			return
		}
		texts := make([]string, len(list))
		for i, c := range list {
			texts[i] = c.text
			if c.limit.Sign() < 0 {
				t.Errorf("%q has the negative limit %v", c.text, c.limit)
			}
		}
		again, err := ParseComparisonThresholds(strings.Join(texts, ","))
		if err != nil || len(again) != len(list) {
			t.Fatalf("%q does not parse as it is reported: %v", texts, err)
		}
		if _, v := (Criteria{Thresholds: list}).Judge(goodSummary(), false, false); len(v.Results) != len(list) {
			t.Errorf("%d results for %q", len(v.Results), texts)
		}
	})
}
