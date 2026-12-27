package daemon

import (
	"log/slog"
	"sync"
	"time"

	"github.com/Akkanbe/gotwamp/internal/stats"
	"github.com/Akkanbe/gotwamp/internal/store"
)

// thresholdLogInterval is how often thresholdLog repeats an outcome other than
// passed while it stays the same (SPEC §9.8).
const thresholdLogInterval = time.Hour

// thresholdLog is the store.ResultSink that logs what becomes of the
// thresholds of the monitoring sessions: the outcome of the first run or
// window, every change, and once per thresholdLogInterval that a session still
// breaches a threshold or has one that cannot be evaluated (SPEC §9.8). A run
// cut short or failed has a log line of its own that says so.
type thresholdLog struct {
	log      *slog.Logger
	mu       sync.Mutex
	sessions map[string]*thresholdLogState
}

// newThresholdLog returns a thresholdLog writing to log.
//
//declscope:shared // Start puts it among the sinks of the scheduler
func newThresholdLog(log *slog.Logger) *thresholdLog {
	return &thresholdLog{log: log, sessions: make(map[string]*thresholdLogState)}
}

// Publish implements store.ResultSink.
func (l *thresholdLog) Publish(e store.Event) {
	s := e.Summary
	if s == nil || s.Aborted || s.Invalid {
		return
	}
	_, v := e.Session.Criteria.Judge(&s.Summary, false, false)
	if v.Outcome == "" { // the session has no thresholds
		return
	}
	results, ok := l.due(e.Session, v.Outcome)
	if !ok {
		return
	}
	log := l.log.With("session", e.Session.Name, "run_id", e.RunID, "target", e.Session.Target, "window", s.Window, "results", results)
	if v.Outcome == stats.OutcomePassed {
		log.Info("thresholds passed")
		return
	}
	msg := "thresholds breached"
	if v.Outcome == stats.OutcomeNotEvaluated {
		msg = "thresholds not evaluated"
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
	log.Warn(msg, "breached", values, "not_evaluated", reasons)
}

// forget drops the state of a session that was deleted or stopped: the
// first result it has after that is logged as that of a new session.
//
//declscope:shared // Start's drop calls it, and StopSession
func (l *thresholdLog) forget(session string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.sessions, session)
}

// due counts a result of session and reports whether it is to be logged, and
// for how many results with the same outcome that record stands.
func (l *thresholdLog) due(session *store.SessionInfo, outcome stats.Outcome) (results int, ok bool) {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	st := l.sessions[session.Name]
	if st == nil || st.info != session || st.outcome != outcome {
		l.sessions[session.Name] = &thresholdLogState{info: session, outcome: outcome, logged: now}
		return 1, true
	}
	st.results++
	if outcome == stats.OutcomePassed || now.Sub(st.logged) < thresholdLogInterval {
		return 0, false
	}
	results = st.results
	st.logged, st.results = now, 0
	return results, true
}

// thresholdLogState is what a thresholdLog knows of a session.
type thresholdLogState struct {
	// info is the session as of its latest result. One that was redefined
	// has another, and starts afresh; one that was stopped was forgotten.
	info    *store.SessionInfo
	outcome stats.Outcome
	// logged is when the outcome was last logged, and results how many results
	// have had it since then.
	logged  time.Time
	results int
}
