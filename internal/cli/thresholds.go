package cli

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/spf13/pflag"
	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/stats"
)

// thresholdFlags are the flags on what the results must be like (SPEC §7.7).
//
//declscope:shared // the test flags include them
type thresholdFlags struct {
	//declscope:private
	failOn []string
	//declscope:private
	minSamples uint32
	//declscope:private
	budget seconds
}

// register adds the flags to f.
//
//declscope:shared // the test flags include them
func (tf *thresholdFlags) register(f *pflag.FlagSet) {
	f.StringArrayVar(&tf.failOn, "fail-on", nil,
		"thresholds: `CONDITIONS` METRIC>LIMIT or METRIC>=LIMIT that the results must not meet, separated by commas, such as 'loss>1%,rtt.p95>20ms' (repeatable; quote them for the shell). With ping --compare also METRIC>baseline+LIMIT, against the first value")
	f.Uint32Var(&tf.minSamples, "min-samples", 1, "fewest samples a metric is usable with: a threshold on a metric with fewer is not evaluated")
	f.Var(&tf.budget, "accuracy-budget", "largest error of both clocks the one-way delays are usable with (default: any that is known)")
}

// apply sets in s what the flags give, and refuses thresholds that do not
// parse before anything is sent.
//
//declscope:shared // the test flags include them
func (tf *thresholdFlags) apply(set func(string) bool, s *gotwampv1.TestSpec) error {
	if set("fail-on") {
		// A second --fail-on adds to the first: dropping a condition would
		// pass what it was there to catch.
		conditions := strings.Join(tf.failOn, ",")
		parse := stats.ParseThresholds
		if s.GetCompare() != nil {
			parse = stats.ParseComparisonThresholds
		}
		if _, err := parse(conditions); err != nil {
			return exitf(ExitUsage, "--fail-on: %w", err)
		}
		s.Thresholds = &conditions
	}
	if set("min-samples") {
		s.MinSamples = &tf.minSamples
	}
	if set("accuracy-budget") {
		s.AccuracyBudget = durationpb.New(time.Duration(tf.budget))
	}
	return nil
}

// asksForQuality reports whether spec has a field of thresholdFlags that a
// gotwampd must know: one that leaves it out would pass every result.
//
//declscope:shared // daemonrun.go asks gotwampd whether it knows them
func asksForQuality(spec *gotwampv1.TestSpec) bool {
	return spec.GetThresholds() != "" || spec.MinSamples != nil || spec.AccuracyBudget != nil
}

// thresholdStatus returns the error a ping with this verdict ends with, nil
// when it passed or has no thresholds. quiet is set when the output has the
// verdict already.
//
//declscope:shared // ping exits with it
func thresholdStatus(v *gotwampv1.ThresholdVerdict, quiet bool) error {
	code, what := ExitNotEvaluated, "thresholds not evaluated"
	switch {
	case v == nil || v.GetOutcome() == gotwampv1.ThresholdOutcome_THRESHOLD_OUTCOME_PASSED:
		return nil
	case v.GetOutcome() == gotwampv1.ThresholdOutcome_THRESHOLD_OUTCOME_BREACHED:
		code, what = ExitBreached, "thresholds breached"
	}
	if quiet {
		return exitf(code, "")
	}
	var list []string
	for _, r := range v.GetConditions() {
		if r.GetOutcome() == v.GetOutcome() {
			list = append(list, r.GetCondition()+" ("+thresholdDetail(r)+")")
		}
	}
	return exitf(code, "%s: %s", what, strings.Join(list, ", "))
}

// thresholdsText renders the accuracy budget and the outcome of each
// threshold as lines; it is empty when the test has neither.
//
//declscope:shared // the summary ends with it
func thresholdsText(s *gotwampv1.RunSummary) string {
	var b strings.Builder
	if a := s.GetQuality().GetOneWay(); a.GetBudget() != nil {
		bound := "unknown"
		if a.GetErrorBound() != nil {
			bound = a.GetErrorBound().AsDuration().String()
		}
		verdict := "over"
		if a.GetWithinBudget() {
			verdict = "within"
		}
		fmt.Fprintf(&b, "accuracy of one-way delays: clock error %s, %s the budget of %v\n", bound, verdict, a.GetBudget().AsDuration())
	}
	for _, r := range s.GetThresholds().GetConditions() {
		outcome := thresholdOutcome(r.GetOutcome())
		if r.GetOutcome() == gotwampv1.ThresholdOutcome_THRESHOLD_OUTCOME_BREACHED {
			outcome = "BREACHED"
		}
		fmt.Fprintf(&b, "threshold %s: %s (%s)\n", r.GetCondition(), outcome, thresholdDetail(r))
	}
	return b.String()
}

// thresholdNotes lists the conditions that did not pass, by outcome.
//
//declscope:shared // the notes of a one-line summary have them
func thresholdNotes(v *gotwampv1.ThresholdVerdict) []string {
	var notes []string
	for _, o := range []gotwampv1.ThresholdOutcome{
		gotwampv1.ThresholdOutcome_THRESHOLD_OUTCOME_BREACHED, gotwampv1.ThresholdOutcome_THRESHOLD_OUTCOME_NOT_EVALUATED,
	} {
		var list []string
		for _, r := range v.GetConditions() {
			if r.GetOutcome() == o {
				list = append(list, r.GetCondition())
			}
		}
		if len(list) > 0 {
			notes = append(notes, thresholdOutcome(o)+": "+strings.Join(list, ", "))
		}
	}
	return notes
}

// demandsText renders the thresholds of a session definition; it is empty
// when there are none.
//
//declscope:shared // session show prints it
func demandsText(s *gotwampv1.TestSpec) string {
	text := s.GetThresholds()
	if text == "" {
		return ""
	}
	if n := s.GetMinSamples(); n > 1 {
		text += fmt.Sprintf(", at least %d samples", n)
	}
	if d := s.GetAccuracyBudget().AsDuration(); d > 0 {
		text += fmt.Sprintf(", accuracy budget %v", d)
	}
	return text
}

func thresholdOutcome(o gotwampv1.ThresholdOutcome) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimPrefix(o.String(), "THRESHOLD_OUTCOME_"), "_", " "))
}

// thresholdDetail is the value of a condition, or why there is none.
func thresholdDetail(r *gotwampv1.ThresholdResult) string {
	if r.Value == nil {
		return reasonsText(r.GetReasons())
	}
	value := thresholdValue(r.GetUnit(), r.GetValue())
	if r.Baseline == nil {
		return value
	}
	// Relative to the first row of a comparison.
	if r.GetValue() >= 0 {
		value = "+" + value
	}
	return fmt.Sprintf("%s: %s against %s", value, thresholdValue(r.GetUnit(), r.GetBaseline()+r.GetValue()), thresholdValue(r.GetUnit(), r.GetBaseline()))
}

func thresholdValue(unit gotwampv1.ThresholdUnit, v float64) string {
	switch unit {
	case gotwampv1.ThresholdUnit_THRESHOLD_UNIT_RATIO:
		return fmt.Sprintf("%.6g%%", 100*v)
	case gotwampv1.ThresholdUnit_THRESHOLD_UNIT_SECONDS:
		return time.Duration(math.Round(v * float64(time.Second))).String()
	default:
		return fmt.Sprintf("%.0f", v)
	}
}

// reasonsText lists reasons why a metric is not usable.
//
//declscope:shared // the rows of a comparison are noted with them
func reasonsText(reasons []gotwampv1.QualityReason) string {
	var list []string
	for _, q := range reasons {
		list = append(list, strings.ToLower(strings.ReplaceAll(strings.TrimPrefix(q.String(), "QUALITY_REASON_"), "_", " ")))
	}
	return strings.Join(list, ", ")
}
