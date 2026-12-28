package stats

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Criteria are what a test demands of its results (SPEC §7.7). The zero value
// has no thresholds, and needs one sample per metric.
type Criteria struct {
	// Thresholds are the conditions that make a result fail.
	Thresholds []Threshold
	// MinSamples is the fewest samples a metric is usable with; 0 means 1.
	MinSamples uint64
	// AccuracyBudget is the largest clock error with which the one-way
	// delays are usable, zero for any that is known.
	AccuracyBudget time.Duration
	// Baseline is the result that the relative thresholds compare with. They
	// are not evaluated without one.
	Baseline *Baseline
}

// Baseline is the result of the first row of a comparison (SPEC §7.7.1).
type Baseline struct {
	// Summary is what the row measured.
	Summary *Summary
	// Aborted and Invalid are those of its run.
	Aborted, Invalid bool
}

// Threshold is a condition such as loss>1% that a result must not meet.
type Threshold struct {
	text      string
	metric    *thresholdMetric
	inclusive bool // >= rather than >
	relative  bool // about the difference to Criteria.Baseline
	limit     *big.Rat
}

// Relative reports whether the condition compares a row of a comparison with
// the baseline, as rtt.p95>baseline+5ms does.
func (t Threshold) Relative() bool { return t.relative }

// Unit is what the values of a metric are counted in.
type Unit string

const (
	// UnitRatio is a share of the packets, 0 to 1.
	UnitRatio Unit = "ratio"
	// UnitPackets is a number of packets.
	UnitPackets Unit = "packets"
	// UnitSeconds is a time in seconds.
	UnitSeconds Unit = "seconds"
)

// Outcome is what became of a threshold, or of all of a result.
type Outcome string

const (
	// OutcomePassed means that the value is known and does not meet the condition.
	OutcomePassed Outcome = "passed"
	// OutcomeBreached means that the value meets the condition.
	OutcomeBreached Outcome = "breached"
	// OutcomeNotEvaluated means that there is no usable value. It is no pass.
	OutcomeNotEvaluated Outcome = "not_evaluated"
)

// Outcomes are all outcomes, in the order in which reports list them.
var Outcomes = [...]Outcome{OutcomePassed, OutcomeBreached, OutcomeNotEvaluated}

// ThresholdResult is the outcome of one threshold.
type ThresholdResult struct {
	// Condition is the threshold as written, without white space.
	Condition string
	// Metric is the name of its metric.
	Metric string
	// Outcome is OutcomePassed, OutcomeBreached or OutcomeNotEvaluated.
	Outcome Outcome
	// Value is the value of the metric in Unit, or for a relative threshold
	// what it is above that of the baseline. It is meaningless when the
	// threshold was not evaluated.
	Value float64
	// Baseline is the value of the metric in the baseline of a relative
	// threshold; nil for another threshold and when there is none.
	Baseline *float64
	// Limit is the limit in Unit.
	Limit float64
	// Unit is that of Value and Limit.
	Unit Unit
	// Reasons say why the threshold was not evaluated.
	Reasons []Reason
}

// Verdict is the outcome of all thresholds of a result.
type Verdict struct {
	// Outcome is OutcomeBreached if any threshold is, else
	// OutcomeNotEvaluated if any could not be evaluated, else OutcomePassed.
	// It is empty when there are no thresholds.
	Outcome Outcome
	// Results has an entry per threshold, in the order of the Criteria.
	Results []ThresholdResult
}

// Judge assesses the metrics of s and evaluates the thresholds. aborted and
// invalid are those of the run: neither run can pass or breach a threshold.
func (c Criteria) Judge(s *Summary, aborted, invalid bool) (Quality, Verdict) {
	q := c.quality(s, invalid)
	row, base := measured{s, &q, aborted && !invalid}, measured{}
	if b := c.Baseline; b != nil {
		bq := c.quality(b.Summary, b.Invalid)
		base = measured{b.Summary, &bq, b.Aborted && !b.Invalid}
	}
	var v Verdict
	for _, t := range c.Thresholds {
		r := t.evaluate(row, base)
		v.Results = append(v.Results, r)
		switch {
		case v.Outcome == "", r.Outcome == OutcomeBreached,
			r.Outcome == OutcomeNotEvaluated && v.Outcome == OutcomePassed:
			v.Outcome = r.Outcome
		}
	}
	return q, v
}

// Conditions returns the conditions with the outcome o.
func (v Verdict) Conditions(o Outcome) []string {
	var list []string
	for _, r := range v.Results {
		if r.Outcome == o {
			list = append(list, r.Condition)
		}
	}
	return list
}

// measured is a result with its quality. The zero value is a result that is
// missing.
type measured struct {
	summary *Summary
	quality *Quality
	aborted bool
}

// valueIn returns the value of m in r, or why it cannot be used.
func (m *thresholdMetric) valueIn(r measured) (*big.Rat, []Reason) {
	if r.aborted {
		return nil, []Reason{ReasonAbortedRun}
	}
	mq := m.quality(r.quality)
	switch {
	case !mq.Usable():
		return nil, mq.Reasons
	case m.variation && mq.Samples < variationSamples:
		return nil, []Reason{ReasonTooFewSamples}
	}
	return m.value(r.summary), nil
}

// evaluate evaluates t for the result row; base is the baseline of the
// relative thresholds.
func (t Threshold) evaluate(row, base measured) ThresholdResult {
	r := ThresholdResult{Condition: t.text, Metric: t.metric.name, Outcome: OutcomeNotEvaluated, Unit: t.metric.unit}
	r.Limit, _ = t.limit.Float64()
	value, reasons := t.metric.valueIn(row)
	least := value
	if slices.Equal(reasons, []Reason{ReasonSendErrors}) {
		// The loss is at least what it would be with an answer to every packet
		// that the host could not send.
		answered := *row.summary
		answered.Sent += answered.SendErrors
		value, least = t.metric.value(row.summary), t.metric.value(&answered)
	}
	r.Reasons = reasons
	if t.relative {
		var below *big.Rat
		if base.summary != nil {
			below, _ = t.metric.valueIn(base)
		}
		if below == nil {
			r.Reasons = append(slices.Clone(reasons), ReasonBaselineUnusable)
			return r
		}
		f, _ := below.Float64()
		r.Baseline = &f
		if value != nil {
			value, least = new(big.Rat).Sub(value, below), new(big.Rat).Sub(least, below)
		}
	}
	if value == nil {
		return r
	}
	cmp := least.Cmp(t.limit)
	switch {
	case cmp > 0 || cmp == 0 && t.inclusive:
		r.Outcome, r.Reasons = OutcomeBreached, nil
	case len(reasons) > 0:
		return r
	default:
		r.Outcome = OutcomePassed
	}
	r.Value, _ = value.Float64()
	return r
}

// thresholdMetric is a metric that a threshold can name.
type thresholdMetric struct {
	name    string
	unit    Unit
	quality func(*Quality) *MetricQuality
	// value is exact, so that a value on the limit is told from one above.
	value func(*Summary) *big.Rat
	// variation is set for a standard deviation, which one sample does not
	// have.
	variation bool
}

// thresholdMetrics are the metrics in the order of the documentation. They
// have the names of the summary (RunSummary, JSON Lines).
var thresholdMetrics = func() []*thresholdMetric {
	packets := func(name string, q func(*Quality) *MetricQuality, v func(*Summary) uint64) *thresholdMetric {
		return &thresholdMetric{name: name, unit: UnitPackets, quality: q, value: func(s *Summary) *big.Rat {
			return new(big.Rat).SetInt(new(big.Int).SetUint64(v(s)))
		}}
	}
	delay := func(name string, q func(*Quality) *MetricQuality, v func(*Summary) time.Duration) *thresholdMetric {
		return &thresholdMetric{name: name, unit: UnitSeconds, quality: q, value: func(s *Summary) *big.Rat {
			return big.NewRat(int64(v(s)), int64(time.Second))
		}}
	}
	list := []*thresholdMetric{
		{
			name: "loss", unit: UnitRatio, quality: func(q *Quality) *MetricQuality { return &q.Loss },
			value: func(s *Summary) *big.Rat {
				sent, lost := new(big.Int).SetUint64(s.Sent-s.Pending), new(big.Int).SetUint64(s.Lost)
				return new(big.Rat).SetFrac(lost, sent) // Quality.Loss needs a packet
			},
		},
		packets("lost", func(q *Quality) *MetricQuality { return &q.Loss }, func(s *Summary) uint64 { return s.Lost }),
		packets("lost_forward_est", func(q *Quality) *MetricQuality { return &q.LossSplit }, func(s *Summary) uint64 { return s.LostForward }),
		packets("lost_reverse_est", func(q *Quality) *MetricQuality { return &q.LossSplit }, func(s *Summary) uint64 { return s.LostReverse }),
		packets("dup", func(q *Quality) *MetricQuality { return &q.Duplicates }, func(s *Summary) uint64 { return s.DupForward + s.DupReverse }),
		packets("reordered", func(q *Quality) *MetricQuality { return &q.Reordered }, func(s *Summary) uint64 { return s.Reordered }),
	}
	for _, d := range []struct {
		name    string
		quality func(*Quality) *MetricQuality
		of      func(*Summary) *Distribution
	}{
		{"rtt", func(q *Quality) *MetricQuality { return &q.RTT }, func(s *Summary) *Distribution { return &s.RTT }},
		{"fwd_delay", func(q *Quality) *MetricQuality { return &q.Forward }, func(s *Summary) *Distribution { return &s.Forward }},
		{"rev_delay", func(q *Quality) *MetricQuality { return &q.Reverse }, func(s *Summary) *Distribution { return &s.Reverse }},
		{"reflector_delay", func(q *Quality) *MetricQuality { return &q.ReflectorDelay }, func(s *Summary) *Distribution { return &s.ReflectorDelay }},
	} {
		statistic := func(name string, v func(*Distribution) time.Duration) *thresholdMetric {
			return delay(d.name+"."+name, d.quality, func(s *Summary) time.Duration { return v(d.of(s)) })
		}
		stddev := statistic("stddev", func(d *Distribution) time.Duration { return d.StdDev })
		stddev.variation = true
		list = append(list,
			statistic("min", func(d *Distribution) time.Duration { return d.Min }),
			statistic("mean", func(d *Distribution) time.Duration { return d.Mean }),
			statistic("median", func(d *Distribution) time.Duration { return d.Median }),
			statistic("max", func(d *Distribution) time.Duration { return d.Max }),
			statistic("p95", func(d *Distribution) time.Duration { return d.P95 }),
			statistic("p99", func(d *Distribution) time.Duration { return d.P99 }),
			stddev)
	}
	for _, d := range []struct {
		name    string
		quality func(*Quality) *MetricQuality
		of      func(*Summary) *Distribution
	}{
		{"ipdv_rtt", func(q *Quality) *MetricQuality { return &q.IPDVRTT }, func(s *Summary) *Distribution { return &s.Jitter.IPDVRTT }},
		{"ipdv_fwd", func(q *Quality) *MetricQuality { return &q.IPDVForward }, func(s *Summary) *Distribution { return &s.Jitter.IPDVForward }},
		{"ipdv_rev", func(q *Quality) *MetricQuality { return &q.IPDVReverse }, func(s *Summary) *Distribution { return &s.Jitter.IPDVReverse }},
	} {
		list = append(list,
			delay("jitter."+d.name+"_mean", d.quality, func(s *Summary) time.Duration { return d.of(s).Mean }),
			delay("jitter."+d.name+"_max", d.quality, func(s *Summary) time.Duration { return d.of(s).Max }),
			delay("jitter."+d.name+"_p95", d.quality, func(s *Summary) time.Duration { return d.of(s).P95 }))
	}
	variation := func(q *Quality) *MetricQuality { return &q.RTTVariation }
	return append(list,
		delay("jitter.pdv_rtt_p95", variation, func(s *Summary) time.Duration { return s.Jitter.PDV.P95 }),
		delay("jitter.pdv_rtt_p99", variation, func(s *Summary) time.Duration { return s.Jitter.PDV.P99 }),
		delay("jitter.pdv_rtt_p999", variation, func(s *Summary) time.Duration { return s.Jitter.PDV.P999 }),
		delay("jitter.jitter_rfc3550", variation, func(s *Summary) time.Duration { return s.Jitter.RFC3550 }),
		delay("jitter.jitter_p95_p50", variation, func(s *Summary) time.Duration { return s.Jitter.P95P50 }))
}()

const (
	// maxThresholds bounds the conditions of a test, and maxThresholdText
	// their text in octets: every summary repeats them.
	maxThresholds    = 16
	maxThresholdText = 256
)

var (
	thresholdRE = regexp.MustCompile(`^([a-z0-9_.]+)\s*(>=|>)\s*(baseline\s*\+\s*)?([0-9][0-9a-zµμ.]*%?)$`)
	decimalRE   = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)
)

// ParseThresholds parses a comma-separated list of conditions such as
// "loss>1%,rtt.p95>=20ms" (SPEC §7.7). A string of white space has none.
// Relative conditions are an error: only a comparison has a baseline.
func ParseThresholds(s string) ([]Threshold, error) {
	list, err := ParseComparisonThresholds(s)
	if err != nil {
		return nil, err
	}
	for _, t := range list {
		if t.relative {
			return nil, fmt.Errorf("%q: only a comparison has a baseline, its first value", t.text)
		}
	}
	return list, nil
}

// ParseComparisonThresholds is ParseThresholds for the rows of a comparison,
// whose conditions can be relative to the first row, such as
// "rtt.p95>baseline+5ms" (SPEC §7.7.1).
func ParseComparisonThresholds(s string) ([]Threshold, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	if len(s) > maxThresholdText {
		return nil, fmt.Errorf("the conditions take more than %d octets", maxThresholdText)
	}
	var list []Threshold
	for part := range strings.SplitSeq(s, ",") {
		if len(list) == maxThresholds {
			return nil, fmt.Errorf("more than %d conditions", maxThresholds)
		}
		t, err := parseThreshold(strings.TrimSpace(part))
		if err != nil {
			return nil, err
		}
		list = append(list, t)
	}
	return list, nil
}

func parseThreshold(s string) (Threshold, error) {
	if s == "" {
		return Threshold{}, errors.New("a condition is empty")
	}
	m := thresholdRE.FindStringSubmatch(s)
	if m == nil {
		return Threshold{}, fmt.Errorf("%q is not METRIC>LIMIT or METRIC>=LIMIT (several are separated by commas), such as loss>1%%,rtt.p95>20ms", s)
	}
	t := Threshold{text: m[1] + m[2] + m[4], inclusive: m[2] == ">=", relative: m[3] != ""}
	if t.relative {
		t.text = m[1] + m[2] + "baseline+" + m[4]
	}
	for _, c := range thresholdMetrics {
		if c.name == m[1] {
			t.metric = c
		}
	}
	if t.metric == nil {
		return Threshold{}, unknownMetric(s, m[1])
	}
	limit, err := t.metric.unit.limit(m[4])
	if err != nil {
		return Threshold{}, fmt.Errorf("%q: %w", s, err)
	}
	t.limit = limit
	return t, nil
}

// unknownMetric names the statistics when only that part is wrong or missing,
// and otherwise the metrics.
func unknownMetric(condition, name string) error {
	first := func(name string) string { first, _, _ := strings.Cut(name, "."); return first }
	var statistics, metrics []string
	for _, c := range thresholdMetrics {
		group, statistic, ok := strings.Cut(c.name, ".")
		if ok && group == first(name) {
			statistics = append(statistics, statistic)
		}
		if ok {
			group += ".*"
		}
		if len(metrics) == 0 || metrics[len(metrics)-1] != group {
			metrics = append(metrics, group)
		}
	}
	if len(statistics) > 0 {
		return fmt.Errorf("%q: %s has the statistics %s", condition, first(name), strings.Join(statistics, ", "))
	}
	return fmt.Errorf("%q: %q is not one of the metrics %s", condition, name, strings.Join(metrics, ", "))
}

// limit parses a limit in the unit u.
func (u Unit) limit(s string) (*big.Rat, error) {
	switch u {
	case UnitPackets:
		n, err := strconv.ParseUint(s, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("the limit is not a number of packets up to %d", uint32(math.MaxUint32))
		}
		return new(big.Rat).SetInt64(int64(n)), nil //nolint:gosec // G115: 32 bits
	case UnitRatio:
		number, percent := strings.CutSuffix(s, "%")
		limit, ok := new(big.Rat), decimalRE.MatchString(number)
		if ok {
			_, ok = limit.SetString(number)
		}
		if percent {
			limit.Quo(limit, big.NewRat(100, 1))
		}
		if !ok || limit.Cmp(big.NewRat(1, 1)) > 0 {
			return nil, errors.New("the limit is neither a percentage from 0% to 100% nor a ratio from 0 to 1")
		}
		return limit, nil
	default:
		d, err := time.ParseDuration(s)
		if err != nil {
			return nil, errors.New("the limit is not a time with its unit, such as 20ms")
		}
		return big.NewRat(int64(d), int64(time.Second)), nil
	}
}
