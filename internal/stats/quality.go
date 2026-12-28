package stats

import "time"

// Reason says why a metric of a Summary cannot be used, or why a threshold on
// it could not be evaluated. The values are those of the JSON output, in
// lower case (SPEC §7.7).
type Reason string

const (
	// ReasonNoPackets means that no packet was received or lost yet.
	ReasonNoPackets Reason = "no_packets"
	// ReasonNoReplies means that no reply arrived.
	ReasonNoReplies Reason = "no_replies"
	// ReasonUnusableTimestamps means that replies arrived, but none with timestamps to
	// compute a delay from (InvalidRTT, Unsupported).
	ReasonUnusableTimestamps Reason = "unusable_timestamps"
	// ReasonTooFewSamples means fewer values than Criteria.MinSamples, or than the
	// statistic needs.
	ReasonTooFewSamples Reason = "too_few_samples"
	// ReasonSenderNotSynchronized means that a packet left the sender without its S bit.
	ReasonSenderNotSynchronized Reason = "sender_not_synchronized"
	// ReasonReflectorNotSynchronized means that a reply came without the S bit.
	ReasonReflectorNotSynchronized Reason = "reflector_not_synchronized"
	// ReasonErrorBoundUnknown means that an end did not tell the error of its clock.
	ReasonErrorBoundUnknown Reason = "error_bound_unknown"
	// ReasonNegativeDelay means that a one-way delay was negative, so that the clocks
	// disagree by more than the delay.
	ReasonNegativeDelay Reason = "negative_delay"
	// ReasonTimeScaleUnknown means PTPv2 timestamps without a known TAI offset.
	ReasonTimeScaleUnknown Reason = "time_scale_unknown"
	// ReasonAccuracyBudgetExceeded means that the error of the clocks is larger than
	// Criteria.AccuracyBudget.
	ReasonAccuracyBudgetExceeded Reason = "accuracy_budget_exceeded"
	// ReasonReflectorSequenceUnusable means that the Reflector Sequence Numbers do not
	// tell the directions apart (LossSplitValid).
	ReasonReflectorSequenceUnusable Reason = "reflector_sequence_unusable"
	// ReasonAbortedRun means that the run was stopped before its end. It applies to
	// thresholds only: the metrics hold for the packets sent until then.
	ReasonAbortedRun Reason = "aborted_run"
	// ReasonInvalidRun means that the run failed, and its results are invalid.
	ReasonInvalidRun Reason = "invalid_run"
	// ReasonBaselineUnusable means that the first row of a comparison has no
	// usable value to compare with. It applies to thresholds only.
	ReasonBaselineUnusable Reason = "baseline_unusable"
	// ReasonSendErrors means that the host could not send some of the packets
	// (SendErrors): the loss is only that of the others. A threshold on it can
	// be breached, but not passed.
	ReasonSendErrors Reason = "send_errors"
)

// MetricQuality says whether a metric can be used.
type MetricQuality struct {
	// Samples is the number of values behind the metric.
	Samples uint64
	// Reasons say why the metric cannot be used. It can when there are none.
	Reasons []Reason
}

// Usable reports whether the metric can be used.
func (q MetricQuality) Usable() bool { return len(q.Reasons) == 0 }

// OneWayAccuracy is what is known of the accuracy of the one-way delays.
type OneWayAccuracy struct {
	// SenderSynced and ReflectorSynced are those of the Summary.
	SenderSynced, ReflectorSynced bool
	// ErrorKnown reports whether ErrorBound is known.
	ErrorKnown bool
	// ErrorBound is the largest sum of the Error Estimates of both ends.
	ErrorBound time.Duration
	// Budget is Criteria.AccuracyBudget, zero for none.
	Budget time.Duration
	// WithinBudget reports whether the ErrorBound is known and at most the
	// Budget. It means nothing without a Budget.
	WithinBudget bool
}

// Quality says for each metric of a Summary whether it can be used (SPEC
// §7.7).
type Quality struct {
	// Loss is that of Lost and LossRatio, LossSplit that of LostForward and
	// LostReverse.
	Loss, LossSplit MetricQuality
	// Duplicates is that of DupForward + DupReverse.
	Duplicates MetricQuality
	// Reordered is that of Summary.Reordered.
	Reordered MetricQuality
	// RTT, Forward, Reverse and ReflectorDelay are those of the delays.
	RTT, Forward, Reverse, ReflectorDelay MetricQuality
	// IPDVRTT, IPDVForward and IPDVReverse are those of the delay
	// differences of consecutive packets.
	IPDVRTT, IPDVForward, IPDVReverse MetricQuality
	// RTTVariation is that of the other statistics of how the RTT varies:
	// Jitter.PDV, RFC3550, P95P50 and the standard deviation.
	RTTVariation MetricQuality
	// OneWay is the accuracy of Forward and Reverse.
	OneWay OneWayAccuracy
}

// quality assesses the metrics of s.
//
//declscope:shared // Criteria.Judge evaluates the thresholds on it
func (c Criteria) quality(s *Summary, invalid bool) Quality {
	minimum := max(c.MinSamples, 1)
	metric := func(samples, need uint64, none ...Reason) MetricQuality {
		q := MetricQuality{Samples: samples}
		switch {
		case invalid:
			q.Reasons = []Reason{ReasonInvalidRun}
		case len(none) > 0:
			q.Reasons = none
		case samples < need:
			q.Reasons = []Reason{ReasonTooFewSamples}
		}
		return q
	}
	decided := s.Sent - min(s.Pending, s.Sent)
	var noLoss, noSplit, noReplies, noDelays []Reason
	if decided == 0 {
		noLoss = []Reason{ReasonNoPackets}
	}
	if s.Received == 0 {
		noReplies = []Reason{ReasonNoReplies}
	}
	switch {
	case s.Received == 0:
		noDelays = noReplies
	case s.RTT.Count == 0:
		noDelays = []Reason{ReasonUnusableTimestamps}
	}
	if s.SendErrors > 0 {
		if decided > 0 && decided < minimum {
			noLoss = append(noLoss, ReasonTooFewSamples)
		}
		noLoss = append(noLoss, ReasonSendErrors)
	}
	noSplit = noLoss
	if decided > 0 && !s.LossSplitValid {
		noSplit = append([]Reason{ReasonReflectorSequenceUnusable}, noLoss...)
	}
	// n replies in a row give n - 1 differences.
	pairs := max(minimum-1, 1)
	q := Quality{
		Loss:           metric(decided, minimum, noLoss...),
		LossSplit:      metric(decided, minimum, noSplit...),
		Duplicates:     metric(s.Received, minimum, noReplies...),
		Reordered:      metric(s.Received, minimum, noReplies...),
		RTT:            metric(s.RTT.Count, minimum, noDelays...),
		Forward:        metric(s.Forward.Count, minimum, noDelays...),
		Reverse:        metric(s.Reverse.Count, minimum, noDelays...),
		ReflectorDelay: metric(s.ReflectorDelay.Count, minimum, noDelays...),
		IPDVRTT:        metric(s.Jitter.IPDVRTT.Count, pairs, noDelays...),
		IPDVForward:    metric(s.Jitter.IPDVForward.Count, pairs, noDelays...),
		IPDVReverse:    metric(s.Jitter.IPDVReverse.Count, pairs, noDelays...),
		RTTVariation:   metric(s.RTT.Count, max(minimum, variationSamples), noDelays...),
		OneWay:         c.oneWayAccuracy(s),
	}
	if !invalid && len(noDelays) == 0 {
		clock := oneWayProblems(s, q.OneWay)
		q.Forward.Reasons = append(q.Forward.Reasons, clock...)
		q.Reverse.Reasons = append(q.Reverse.Reasons, clock...)
	}
	return q
}

// variationSamples is the fewest values that show a variation. The standard
// deviation of a single one is 0, which says nothing.
//
//declscope:shared // the thresholds on standard deviations need as many
const variationSamples = 2

func (c Criteria) oneWayAccuracy(s *Summary) OneWayAccuracy {
	a := OneWayAccuracy{
		SenderSynced: s.SenderSynced, ReflectorSynced: s.ReflectorSynced,
		// Without a reply there is no Error Estimate to add up.
		ErrorKnown: s.Received > 0 && !s.MaxClockErrorUnknown,
		Budget:     c.AccuracyBudget,
	}
	if a.ErrorKnown {
		a.ErrorBound = s.MaxClockError
	}
	a.WithinBudget = a.Budget > 0 && a.ErrorKnown && a.ErrorBound <= a.Budget
	return a
}

// oneWayProblems lists what makes the one-way delays of s unusable.
func oneWayProblems(s *Summary, a OneWayAccuracy) []Reason {
	var reasons []Reason
	add := func(when bool, r Reason) {
		if when {
			reasons = append(reasons, r)
		}
	}
	// Unlike OWDValid, this counts a reply without usable timestamps too.
	add(!a.ErrorKnown, ReasonErrorBoundUnknown)
	if !s.OWDValid {
		add(!s.SenderSynced, ReasonSenderNotSynchronized)
		add(!s.ReflectorSynced, ReasonReflectorNotSynchronized)
		add(s.NegativeOWD > 0, ReasonNegativeDelay)
		// What is left of the conditions of SPEC §7.4.
		add(len(reasons) == 0, ReasonTimeScaleUnknown)
	}
	add(a.Budget > 0 && a.ErrorKnown && !a.WithinBudget, ReasonAccuracyBudgetExceeded)
	return reasons
}
