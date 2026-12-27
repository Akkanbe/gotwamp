package daemon

import (
	"log/slog"

	"github.com/Akkanbe/gotwamp/internal/stats"
	"github.com/Akkanbe/gotwamp/internal/store"
)

// thresholdLog is the store.ResultSink that logs the runs and windows of the
// monitoring sessions that breach a threshold, or that a threshold could not
// be evaluated on (SPEC §9.8). A run cut short or failed has a log line of its
// own that says so.
//
//declscope:shared // Start puts it among the sinks of the scheduler
type thresholdLog struct {
	log *slog.Logger
}

// Publish implements store.ResultSink.
func (l thresholdLog) Publish(e store.Event) {
	s := e.Summary
	if s == nil || s.Aborted || s.Invalid {
		return
	}
	_, v := e.Session.Criteria.Judge(&s.Summary, false, false)
	var msg string
	switch v.Outcome {
	case stats.OutcomeBreached:
		msg = "thresholds breached"
	case stats.OutcomeNotEvaluated:
		msg = "thresholds not evaluated"
	default:
		return
	}
	values := map[string]float64{}
	reasons := map[string][]stats.Reason{}
	for _, r := range v.Results {
		switch r.Outcome {
		case stats.OutcomeBreached:
			values[r.Condition] = r.Value
		case stats.OutcomeNotEvaluated:
			reasons[r.Condition] = r.Reasons
		}
	}
	l.log.Warn(msg, "session", e.Session.Name, "run_id", e.RunID, "target", e.Session.Target, "window", s.Window,
		"breached", values, "not_evaluated", reasons)
}
