package testrun

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/stats"
)

// judged is the summary of a run with 2 of 4 packets lost, under spec.
func judged(spec *gotwampv1.TestSpec, edit func(*sender.Summary)) *gotwampv1.RunSummary {
	delay := stats.Distribution{Count: 2, Max: 30 * time.Millisecond, StdDev: time.Millisecond}
	s := sender.Summary{Summary: stats.Summary{
		Sent: 4, Received: 2, Lost: 2, LossRatio: 0.5, RTT: delay, Forward: delay, Reverse: delay,
		SenderSynced: true, ReflectorSynced: true, OWDValid: true, MaxClockError: time.Millisecond,
	}}
	if edit != nil {
		edit(&s)
	}
	return SummaryProto(s, "", "r", spec, nil, gotwampv1.SummaryKind_SUMMARY_KIND_RUN)
}

// verdictText is the outcome of v, and of each condition with its value and
// limit or its reasons.
func verdictText(v *gotwampv1.ThresholdVerdict) string {
	if v == nil {
		return "none"
	}
	short := func(e fmt.Stringer, prefix string) string { return strings.TrimPrefix(e.String(), prefix) }
	text := short(v.GetOutcome(), "THRESHOLD_OUTCOME_")
	for _, c := range v.GetConditions() {
		text += fmt.Sprintf("; %s %s", c.GetCondition(), short(c.GetOutcome(), "THRESHOLD_OUTCOME_"))
		if c.Value != nil {
			text += fmt.Sprintf(" %v of %v %s", c.GetValue(), c.GetLimit(), short(c.GetUnit(), "THRESHOLD_UNIT_"))
		}
		for _, r := range c.GetReasons() {
			text += " " + short(r, "QUALITY_REASON_")
		}
	}
	return text
}

// TestVerdictProto: the verdict of a summary follows from the definition of
// its test. One that this version cannot read is no pass.
func TestVerdictProto(t *testing.T) {
	spec := func(thresholds string) *gotwampv1.TestSpec { return &gotwampv1.TestSpec{Thresholds: &thresholds} }
	for _, tc := range []struct {
		spec *gotwampv1.TestSpec
		edit func(*sender.Summary)
		want string
	}{
		{nil, nil, "none"},
		{spec(""), nil, "none"},
		{spec("loss>50%,rtt.max>30ms"), nil, "PASSED; loss>50% PASSED 0.5 of 0.5 RATIO; rtt.max>30ms PASSED 0.03 of 0.03 SECONDS"},
		{spec("lost>=2,rtt.max>31ms"), nil, "BREACHED; lost>=2 BREACHED 2 of 2 PACKETS; rtt.max>31ms PASSED 0.03 of 0.031 SECONDS"},
		{spec("lost>1"), func(s *sender.Summary) { s.Aborted = true }, "NOT_EVALUATED; lost>1 NOT_EVALUATED ABORTED_RUN"},
		{spec("lost>1"), func(s *sender.Summary) { s.Invalid = true }, "NOT_EVALUATED; lost>1 NOT_EVALUATED INVALID_RUN"},
		{spec("lost>>1"), nil, "NOT_EVALUATED"},
		{
			&gotwampv1.TestSpec{Thresholds: proto.String("fwd_delay.max>1s,rtt.max>1s"), AccuracyBudget: durationpb.New(time.Microsecond)},
			nil, "NOT_EVALUATED; fwd_delay.max>1s NOT_EVALUATED ACCURACY_BUDGET_EXCEEDED; rtt.max>1s PASSED 0.03 of 1 SECONDS",
		},
	} {
		if got := verdictText(judged(tc.spec, tc.edit).GetThresholds()); got != tc.want {
			t.Errorf("%v: %s\nwant %s", tc.spec, got, tc.want)
		}
	}
}

// TestQualityProto: every summary has the quality of its metrics, also one
// whose test is not known. What is not known of the clocks is unset.
func TestQualityProto(t *testing.T) {
	q := judged(nil, nil).GetQuality()
	one := q.GetOneWay()
	if !q.GetRtt().GetUsable() || q.GetRtt().GetSamples() != 2 || !q.GetFwdDelay().GetUsable() || q.GetLoss().GetSamples() != 4 ||
		q.GetLossSplit().GetUsable() || one.GetErrorBound().AsDuration() != time.Millisecond || one.Budget != nil || one.WithinBudget != nil {
		t.Errorf("quality %v", q)
	}
	budget := &gotwampv1.TestSpec{AccuracyBudget: durationpb.New(time.Hour)}
	if one := judged(budget, nil).GetQuality().GetOneWay(); !one.GetWithinBudget() || one.GetBudget().AsDuration() != time.Hour {
		t.Errorf("within the budget: %v", one)
	}
	q = judged(budget, func(s *sender.Summary) { s.MaxClockErrorUnknown, s.OWDValid = true, false }).GetQuality()
	if one := q.GetOneWay(); one.ErrorBound != nil || one.WithinBudget == nil || one.GetWithinBudget() || q.GetFwdDelay().GetUsable() || !q.GetRtt().GetUsable() {
		t.Errorf("unknown bound: %v", q)
	}
}

// TestQualityEnums: every value of the evaluation has one in the API.
func TestQualityEnums(t *testing.T) {
	reasons := []stats.Reason{
		stats.ReasonNoPackets, stats.ReasonNoReplies, stats.ReasonUnusableTimestamps, stats.ReasonTooFewSamples,
		stats.ReasonSenderNotSynchronized, stats.ReasonReflectorNotSynchronized, stats.ReasonErrorBoundUnknown, stats.ReasonNegativeDelay,
		stats.ReasonTimeScaleUnknown, stats.ReasonAccuracyBudgetExceeded, stats.ReasonReflectorSequenceUnusable, stats.ReasonAbortedRun, stats.ReasonInvalidRun,
		stats.ReasonBaselineUnusable, stats.ReasonSendErrors,
	}
	seen := map[gotwampv1.QualityReason]bool{}
	for i, r := range reasonsProto(reasons) {
		if r == gotwampv1.QualityReason_QUALITY_REASON_UNSPECIFIED || seen[r] {
			t.Errorf("%s is %v", reasons[i], r)
		}
		seen[r] = true
	}
	if len(seen) != len(gotwampv1.QualityReason_name)-1 {
		t.Errorf("%d of the %d reasons of the API occur", len(seen), len(gotwampv1.QualityReason_name)-1)
	}
	for _, o := range stats.Outcomes {
		if outcomeProto(o) == gotwampv1.ThresholdOutcome_THRESHOLD_OUTCOME_UNSPECIFIED {
			t.Errorf("no outcome %s", o)
		}
	}
}

// TestAdHocThresholds: an ad hoc test does not take the thresholds of
// sender.defaults, which are for the monitoring sessions, but the rest.
func TestAdHocThresholds(t *testing.T) {
	cfg := config.Default()
	d := &cfg.Sender.Defaults
	d.Thresholds, d.MinSamples, d.AccuracyBudget = "loss>1%", 7, time.Millisecond
	for _, tc := range []struct{ thresholds, want string }{{"", ""}, {"dup>0", "dup>0"}} {
		spec := &gotwampv1.TestSpec{Target: "h"}
		if tc.thresholds != "" {
			spec.Thresholds = &tc.thresholds
		}
		r, err := Resolve(cfg, nil, spec)
		if err != nil {
			t.Fatal(err)
		}
		// All three are set: how a client tells that they are known.
		if s := r.GetSpec(); s.Thresholds == nil || s.GetThresholds() != tc.want || s.GetMinSamples() != 7 || s.GetAccuracyBudget().AsDuration() != time.Millisecond {
			t.Errorf("thresholds %q: resolved to %v", tc.thresholds, s)
		}
	}
	if _, err := Resolve(cfg, nil, &gotwampv1.TestSpec{Target: "h", Thresholds: proto.String("loss>1%"), Count: proto.Uint32(6)}); err == nil || !strings.Contains(err.Error(), "7 is more than the 6 packets") {
		t.Errorf("fewer packets than samples: %v", err)
	}
	if _, err := Resolve(cfg, nil, &gotwampv1.TestSpec{Target: "h", Count: proto.Uint32(6)}); err != nil {
		t.Errorf("without thresholds: %v", err)
	}
}
