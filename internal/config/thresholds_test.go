package config

import (
	"strings"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/stats"
)

// TestThresholdKeys: a session takes the thresholds of sender.defaults, sets
// its own, or drops them.
func TestThresholdKeys(t *testing.T) {
	c, err := Parse([]byte(`
sender:
  enabled: true
  defaults: {thresholds: "loss>1%", min_samples: 5, accuracy_budget: 1ms}
  sessions:
    - {name: inherits, target: x, schedule: {frequency: 1m}}
    - {name: own, target: x, thresholds: "rtt.p95>20ms,lost>=3", min_samples: 1, accuracy_budget: 0s, schedule: {frequency: 1m}}
    - {name: none, target: x, thresholds: "", count: 2, schedule: {frequency: 1m}}
    - {name: windows, target: x, count: 0, interval: 1s, schedule: {type: continuous, window: 10s}}
`))
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []struct {
		conditions int
		minSamples uint64
		budget     time.Duration
	}{{1, 5, time.Millisecond}, {2, 1, 0}, {0, 5, time.Millisecond}, {1, 5, time.Millisecond}} {
		s := c.Sender.Sessions[i]
		got, err := s.Criteria()
		if err != nil || len(got.Thresholds) != want.conditions || got.MinSamples != want.minSamples || got.AccuracyBudget != want.budget {
			t.Errorf("%s: %+v, %v", s.Name, got, err)
		}
	}
	if d := Default().Sender.Defaults; d.Thresholds != "" || d.MinSamples != 1 || d.AccuracyBudget != 0 {
		t.Errorf("defaults %q %d %v", d.Thresholds, d.MinSamples, d.AccuracyBudget)
	}
	// Parameters stored before the keys existed need one sample.
	if got, err := (&TestParams{}).Criteria(); err != nil || got.MinSamples != 1 || got.Thresholds != nil {
		t.Errorf("zero parameters: %+v, %v", got, err)
	}
	if _, err := (&TestParams{Thresholds: "loss"}).Criteria(); err == nil {
		t.Error("Criteria accepted a condition without a limit")
	}
}

func TestThresholdKeyErrors(t *testing.T) {
	_, err := Parse([]byte(`
sender:
  enabled: true
  defaults: {thresholds: "loss>200%", min_samples: 0, accuracy_budget: 2h}
  sessions:
    - {name: a, target: x, thresholds: "rtt.p50>1ms", min_samples: 1000001, accuracy_budget: -1s, schedule: {frequency: 1m}}
    - {name: b, target: x, thresholds: "loss>1%", min_samples: 11, count: 10, accuracy_budget: 0s, schedule: {frequency: 1m}}
    - {name: c, target: x, thresholds: "loss>1%", min_samples: 11, count: 0, interval: 1s, accuracy_budget: 0s, schedule: {type: continuous, window: 10s}}
    - {name: d, target: x, thresholds: "", min_samples: 11, count: 10, accuracy_budget: 0s, schedule: {frequency: 1m}}
`))
	if err == nil {
		t.Fatal("accepted")
	}
	for _, w := range []string{
		`sender.defaults.thresholds: "loss>200%"`, "sender.defaults.min_samples: 0 is out of range 1-1000000", "sender.defaults.accuracy_budget: 2h0m0s exceeds",
		"sender.sessions[0].thresholds: ", "sender.sessions[0].min_samples: 1000001 is out of range", "sender.sessions[0].accuracy_budget: ",
		"sender.sessions[1].min_samples: 11 is more than the 10 packets", "sender.sessions[2].min_samples: 11 is more than the 10 packets",
	} {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("missing %q in:\n%v", w, err)
		}
	}
	if strings.Contains(err.Error(), "sessions[3]") {
		t.Errorf("a session without thresholds may have any min_samples:\n%v", err)
	}
}

// TestCriteriaJudge: the parameters reach the evaluation.
func TestCriteriaJudge(t *testing.T) {
	c, err := (&TestParams{Thresholds: "lost>1", MinSamples: 4}).Criteria()
	if err != nil {
		t.Fatal(err)
	}
	for sent, want := range map[uint64]stats.Outcome{3: stats.OutcomeNotEvaluated, 4: stats.OutcomeBreached} {
		if _, v := c.Judge(&stats.Summary{Sent: sent, Lost: 2, Received: sent - 2}, false, false); v.Outcome != want {
			t.Errorf("%d sent: %s, want %s", sent, v.Outcome, want)
		}
	}
}
