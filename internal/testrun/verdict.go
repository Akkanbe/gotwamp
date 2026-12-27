package testrun

import (
	"strings"

	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/stats"
)

// verdictProto assesses a summary by what the test spec demands of it (SPEC
// §7.7). The verdict is nil when the test has no thresholds.
//
//declscope:shared // SummaryProto reports both, for every way to run a test
func verdictProto(s sender.Summary, spec *gotwampv1.TestSpec) (*gotwampv1.ResultQuality, *gotwampv1.ThresholdVerdict) {
	thresholds, err := stats.ParseThresholds(spec.GetThresholds())
	q, v := judge(s, spec, thresholds, nil)
	if err != nil {
		// Validated before the run, so it is a stored result of another
		// version. What cannot be read did not pass.
		v = &gotwampv1.ThresholdVerdict{Outcome: gotwampv1.ThresholdOutcome_THRESHOLD_OUTCOME_NOT_EVALUATED}
	}
	return q, v
}

// judge assesses a summary by the thresholds and the other demands of spec.
// base is the baseline of relative thresholds, nil without one.
//
//declscope:shared // the rows of a comparison have a baseline
func judge(s sender.Summary, spec *gotwampv1.TestSpec, thresholds []stats.Threshold, base *stats.Baseline) (*gotwampv1.ResultQuality, *gotwampv1.ThresholdVerdict) {
	c := stats.Criteria{
		Thresholds: thresholds, MinSamples: uint64(spec.GetMinSamples()), AccuracyBudget: spec.GetAccuracyBudget().AsDuration(), Baseline: base,
	}
	q, v := c.Judge(&s.Summary, s.Aborted, s.Invalid)
	if v.Outcome == "" {
		return qualityProto(&q), nil
	}
	verdict := &gotwampv1.ThresholdVerdict{Outcome: outcomeProto(v.Outcome)}
	for _, r := range v.Results {
		p := &gotwampv1.ThresholdResult{
			Condition: r.Condition,
			Metric:    r.Metric,
			Outcome:   outcomeProto(r.Outcome),
			Limit:     r.Limit,
			Unit:      gotwampv1.ThresholdUnit(enumValue(gotwampv1.ThresholdUnit_value, "THRESHOLD_UNIT_", string(r.Unit))),
			Reasons:   reasonsProto(r.Reasons),
			Baseline:  r.Baseline,
		}
		if r.Outcome != stats.OutcomeNotEvaluated {
			p.Value = ptr(r.Value)
		}
		verdict.Conditions = append(verdict.Conditions, p)
	}
	return qualityProto(&q), verdict
}

func qualityProto(q *stats.Quality) *gotwampv1.ResultQuality {
	metric := func(m stats.MetricQuality) *gotwampv1.MetricQuality {
		return &gotwampv1.MetricQuality{Usable: m.Usable(), Reasons: reasonsProto(m.Reasons), Samples: clamp32(m.Samples)}
	}
	oneWay := &gotwampv1.OneWayAccuracy{SenderSynced: q.OneWay.SenderSynced, ReflectorSynced: q.OneWay.ReflectorSynced}
	if q.OneWay.ErrorKnown {
		oneWay.ErrorBound = durationpb.New(q.OneWay.ErrorBound)
	}
	if q.OneWay.Budget > 0 {
		oneWay.Budget, oneWay.WithinBudget = durationpb.New(q.OneWay.Budget), ptr(q.OneWay.WithinBudget)
	}
	return &gotwampv1.ResultQuality{
		Loss: metric(q.Loss), LossSplit: metric(q.LossSplit), Dup: metric(q.Duplicates), Reordered: metric(q.Reordered),
		Rtt: metric(q.RTT), FwdDelay: metric(q.Forward), RevDelay: metric(q.Reverse), ReflectorDelay: metric(q.ReflectorDelay),
		IpdvRtt: metric(q.IPDVRTT), IpdvFwd: metric(q.IPDVForward), IpdvRev: metric(q.IPDVReverse), RttVariation: metric(q.RTTVariation),
		OneWay: oneWay,
	}
}

func outcomeProto(o stats.Outcome) gotwampv1.ThresholdOutcome {
	return gotwampv1.ThresholdOutcome(enumValue(gotwampv1.ThresholdOutcome_value, "THRESHOLD_OUTCOME_", string(o)))
}

func reasonsProto(reasons []stats.Reason) []gotwampv1.QualityReason {
	var list []gotwampv1.QualityReason
	for _, r := range reasons {
		list = append(list, gotwampv1.QualityReason(enumValue(gotwampv1.QualityReason_value, "QUALITY_REASON_", string(r))))
	}
	return list
}

// enumValue finds the value of an enum whose names are those of the JSON
// Lines files in upper case.
func enumValue(values map[string]int32, prefix, name string) int32 {
	return values[prefix+strings.ToUpper(name)]
}
