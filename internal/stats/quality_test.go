package stats

import (
	"reflect"
	"slices"
	"testing"
	"time"
)

// TestQualityUsable: nothing is wrong with a good summary.
func TestQualityUsable(t *testing.T) {
	q := Criteria{}.quality(goodSummary(), false)
	want := map[string]uint64{"Loss": 100, "LossSplit": 100}
	for name, m := range metricQualities(q) {
		samples := uint64(99)
		if v, ok := want[name]; ok {
			samples = v
		}
		if !m.Usable() || m.Samples != samples {
			t.Errorf("%s: %+v, want %d samples", name, m, samples)
		}
	}
	if want := (OneWayAccuracy{SenderSynced: true, ReflectorSynced: true, ErrorKnown: true, ErrorBound: time.Millisecond}); q.OneWay != want {
		t.Errorf("one-way: %+v", q.OneWay)
	}
}

func metricQualities(q Quality) map[string]MetricQuality {
	m, v := map[string]MetricQuality{}, reflect.ValueOf(q)
	for i := range v.NumField() {
		if f, ok := v.Field(i).Interface().(MetricQuality); ok {
			m[v.Type().Field(i).Name] = f
		}
	}
	return m
}

// TestQualityOneWay: what spoils the one-way delays leaves the RTT usable.
func TestQualityOneWay(t *testing.T) {
	const ms = time.Millisecond
	for _, tc := range []struct {
		name   string
		change func(*Summary)
		budget time.Duration
		want   []Reason
		within bool
	}{
		{"on the budget", func(*Summary) {}, ms, nil, true},
		{"over the budget", func(*Summary) {}, ms - 1, []Reason{ReasonAccuracyBudgetExceeded}, false},
		{
			"not synchronized", func(s *Summary) { s.OWDValid, s.SenderSynced, s.ReflectorSynced = false, false, false }, 0,
			[]Reason{ReasonSenderNotSynchronized, ReasonReflectorNotSynchronized},
			false,
		},
		{
			"not synchronized, over the budget", func(s *Summary) { s.OWDValid, s.ReflectorSynced = false, false }, ms / 2,
			[]Reason{ReasonReflectorNotSynchronized, ReasonAccuracyBudgetExceeded},
			false,
		},
		// MaxClockError is then not the bound, however small.
		{"unknown bound", func(s *Summary) { s.OWDValid, s.MaxClockErrorUnknown = false, true }, 0, []Reason{ReasonErrorBoundUnknown}, false},
		{"unknown bound with a budget", func(s *Summary) { s.OWDValid, s.MaxClockErrorUnknown = false, true }, time.Hour, []Reason{ReasonErrorBoundUnknown}, false},
		{"valid, but some other packet had no bound, without a budget", func(s *Summary) { s.MaxClockErrorUnknown = true }, 0, []Reason{ReasonErrorBoundUnknown}, false},
		{"valid, but some other packet had no bound", func(s *Summary) { s.MaxClockErrorUnknown = true }, time.Hour, []Reason{ReasonErrorBoundUnknown}, false},
		{"negative", func(s *Summary) { s.OWDValid, s.NegativeOWD = false, 1 }, 0, []Reason{ReasonNegativeDelay}, false},
		{"time scale", func(s *Summary) { s.OWDValid = false }, 0, []Reason{ReasonTimeScaleUnknown}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := goodSummary()
			tc.change(s)
			q, v := judge(t, s, Criteria{AccuracyBudget: tc.budget}, "rtt.p95>1s,fwd_delay.p95>1s,rev_delay.p95>1s")
			if !slices.Equal(q.Forward.Reasons, tc.want) || !slices.Equal(q.Reverse.Reasons, tc.want) || q.OneWay.WithinBudget != tc.within {
				t.Errorf("%+v", q)
			}
			if !q.RTT.Usable() || !q.IPDVForward.Usable() || v.Results[0].Outcome != OutcomePassed {
				t.Errorf("the RTT is not usable: %+v %+v", q, v)
			}
			if passed := v.Outcome == OutcomePassed; passed != (tc.want == nil) || !passed && !slices.Equal(v.Results[1].Reasons, tc.want) {
				t.Errorf("%+v", v)
			}
			if s.MaxClockErrorUnknown && (q.OneWay.ErrorKnown || q.OneWay.ErrorBound != 0) {
				t.Errorf("an unknown bound is told: %+v", q.OneWay)
			}
		})
	}
}

// TestQualityNoReplies: without a reply there is no error bound either.
func TestQualityNoReplies(t *testing.T) {
	q := Criteria{AccuracyBudget: time.Hour}.quality(&Summary{Sent: 5, Lost: 5}, false)
	for name, m := range metricQualities(q) {
		var want []Reason
		switch name {
		case "Loss":
		case "LossSplit":
			want = []Reason{ReasonReflectorSequenceUnusable}
		default:
			want = []Reason{ReasonNoReplies}
		}
		if !slices.Equal(m.Reasons, want) {
			t.Errorf("%s: %+v, want %v", name, m, want)
		}
	}
	if q.OneWay != (OneWayAccuracy{Budget: time.Hour}) {
		t.Errorf("one-way: %+v", q.OneWay)
	}
}

// TestQualityMinSamples: a run without a gap gives every metric enough
// samples, also the differences of consecutive packets, of which there is
// one less than replies.
func TestQualityMinSamples(t *testing.T) {
	s := goodSummary()
	for _, d := range []*Distribution{&s.Jitter.IPDVRTT, &s.Jitter.IPDVForward, &s.Jitter.IPDVReverse} {
		d.Count = 98
	}
	for name, m := range metricQualities(Criteria{MinSamples: 99}.quality(s, false)) {
		if !m.Usable() {
			t.Errorf("99 replies are too few of 99: %s: %+v", name, m)
		}
	}
	for name, m := range metricQualities(Criteria{MinSamples: 100}.quality(s, false)) {
		if loss := name == "Loss" || name == "LossSplit"; m.Usable() != loss {
			t.Errorf("of 100, with 99 replies: %s: %+v", name, m)
		}
	}
}

// TestQualitySendErrors: the loss of the packets that left the host says
// nothing of those that it could not send, so that no threshold passes on it.
// The delays are those of the replies.
func TestQualitySendErrors(t *testing.T) {
	s := goodSummary()
	s.SendErrors = 1
	want := []Reason{ReasonSendErrors}
	q, v := judge(t, s, Criteria{}, "loss>1%,lost>5,rtt.p95>1s")
	for name, m := range metricQualities(q) {
		if loss := name == "Loss" || name == "LossSplit"; m.Usable() == loss || loss && !slices.Equal(m.Reasons, want) {
			t.Errorf("%s: %+v", name, m)
		}
	}
	if v.Outcome != OutcomeNotEvaluated || !slices.Equal(v.Results[0].Reasons, want) || !slices.Equal(v.Results[1].Reasons, want) || v.Results[2].Outcome != OutcomePassed {
		t.Errorf("%+v", v)
	}
	want = []Reason{ReasonNoPackets, ReasonSendErrors}
	if q := (Criteria{}).quality(&Summary{SendErrors: 5}, false); !slices.Equal(q.Loss.Reasons, want) || !slices.Equal(q.LossSplit.Reasons, want) {
		t.Errorf("nothing sent: %+v, %+v", q.Loss, q.LossSplit)
	}
}

// TestThresholdSendErrors: a threshold on the loss that is breached whatever
// had become of the packets that the host could not send is breached. No other
// is evaluated.
func TestThresholdSendErrors(t *testing.T) {
	half := goodSummary()
	half.Sent, half.Received, half.Lost, half.LostForward = 100, 50, 50, 50
	half.LossRatio = 0.5
	ok := *half
	half.SendErrors = 100 // the loss is at least 25%, of the 200 that were due
	for _, tc := range []struct {
		condition string
		criteria  Criteria
		want      Outcome
		value     float64
		reasons   []Reason
	}{
		{condition: "loss>1%", want: OutcomeBreached, value: 0.5},
		{condition: "loss>=25%", want: OutcomeBreached, value: 0.5},
		{condition: "loss>25%", want: OutcomeNotEvaluated, reasons: []Reason{ReasonSendErrors}},
		{condition: "loss>60%", want: OutcomeNotEvaluated, reasons: []Reason{ReasonSendErrors}},
		{condition: "lost>49", want: OutcomeBreached, value: 50},
		{condition: "lost>50", want: OutcomeNotEvaluated, reasons: []Reason{ReasonSendErrors}},
		{condition: "lost_forward_est>49", want: OutcomeBreached, value: 50},
		{condition: "lost_reverse_est>0", want: OutcomeNotEvaluated, reasons: []Reason{ReasonSendErrors}},
		{condition: "loss>1%", criteria: Criteria{MinSamples: 101}, want: OutcomeNotEvaluated, reasons: []Reason{ReasonTooFewSamples, ReasonSendErrors}},
		{condition: "loss>baseline+10%", criteria: Criteria{Baseline: &Baseline{Summary: goodSummary()}}, want: OutcomeBreached, value: 0.49},
		{condition: "loss>baseline+30%", criteria: Criteria{Baseline: &Baseline{Summary: goodSummary()}}, want: OutcomeNotEvaluated, reasons: []Reason{ReasonSendErrors}},
		{condition: "loss>baseline+1%", criteria: Criteria{Baseline: &Baseline{Summary: half}}, want: OutcomeNotEvaluated, reasons: []Reason{ReasonSendErrors, ReasonBaselineUnusable}},
	} {
		list, err := ParseComparisonThresholds(tc.condition)
		if err != nil {
			t.Fatal(err)
		}
		tc.criteria.Thresholds = list
		_, v := tc.criteria.Judge(half, false, false)
		if r := v.Results[0]; r.Outcome != tc.want || r.Value != tc.value || !slices.Equal(r.Reasons, tc.reasons) {
			t.Errorf("%s: %+v, want %s %v %v", tc.condition, r, tc.want, tc.value, tc.reasons)
		}
		// Neither the loss of an aborted run nor that of a baseline is a bound.
		if _, v := tc.criteria.Judge(half, true, false); v.Outcome != OutcomeNotEvaluated {
			t.Errorf("%s, aborted: %+v", tc.condition, v)
		}
	}
	list, err := ParseComparisonThresholds("loss>=baseline+0%")
	if err != nil {
		t.Fatal(err)
	}
	if _, v := (Criteria{Thresholds: list, Baseline: &Baseline{Summary: half}}).Judge(&ok, false, false); v.Outcome != OutcomeNotEvaluated {
		t.Errorf("a baseline with send errors: %+v", v)
	}
}
