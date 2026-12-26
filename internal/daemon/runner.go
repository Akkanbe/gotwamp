package daemon

import (
	"context"
	"fmt"
	"net/netip"
	"sync"
	"time"

	"github.com/Akkanbe/gotwamp/internal/schedule"
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/store"
	"github.com/Akkanbe/gotwamp/internal/testrun"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
)

// runner carries out the runs of the monitoring sessions (schedule.Runner)
// and holds the testrun.Runner that ad hoc tests share with them.
//
//declscope:shared // Start builds it; RunTest and the scheduler run through it
type runner struct {
	tests testrun.Runner
	// runs is told of the latest run of each session.
	//
	//declscope:private
	runs *runSink
	// controlSetup observes the time from connecting to Start-Ack of a Full
	// session run; it may be nil.
	//
	//declscope:private
	controlSetup func(*store.SessionInfo, time.Duration)
}

// openFunc opens a test socket that sends to target, which is the zero Addr
// when the local address already follows from the control connection.
//
//declscope:shared // readbuffer.go wraps the runner's
type openFunc = func(network string, local netip.AddrPort, opts tstamp.Options, target netip.Addr) (tstamp.Conn, error)

// newRunner returns a runner whose test sockets open opens. clock and tai
// report the state and the TAI offset of the local clock.
//
//declscope:shared // Start builds it
func newRunner(clock func() (bool, time.Duration), tai func() (time.Duration, bool), open openFunc, runs *runSink, controlSetup func(*store.SessionInfo, time.Duration)) *runner {
	return &runner{tests: testrun.Runner{Clock: clock, TAIOffset: tai, Listen: open}, runs: runs, controlSetup: controlSetup}
}

// Run implements schedule.Runner for monitoring sessions.
func (r *runner) Run(ctx context.Context, spec *schedule.SessionSpec, hooks sender.Hooks) (sender.Summary, error) {
	opts, ok := spec.Options.(sessionOptions)
	if !ok {
		return sender.Summary{}, fmt.Errorf("session %s has no plan", spec.Name)
	}
	// A run starts without a SID, so that the events of a run that fails
	// before Accept-Session carry none. The SID stays after the run returns:
	// the scheduler publishes a periodic run's summary only then.
	r.runs.set(spec.Name, runState{})
	obs := testrun.Observer{Started: func(s testrun.Start) { r.runs.set(spec.Name, runState{sid: s.SID}) }}
	if r.controlSetup != nil {
		obs.ControlSetup = func(d time.Duration) { r.controlSetup(&spec.Info, d) }
	}
	sum, err := r.tests.Run(ctx, &opts.plan, spec.Test, hooks, obs)
	if err != nil {
		r.runs.failed(spec.Name, testrun.ErrorReason(err))
	}
	return sum, err
}

// runSink fills in, in the events it passes on, what the scheduler publishes
// them without: the SID of a Full session's latest run, and the reason of a
// failed run.
type runSink struct {
	next store.ResultSink
	mu   sync.Mutex
	runs map[string]runState
}

// runState is what a runSink knows of the latest run of a session.
type runState struct {
	sid    []byte
	reason string
}

// newRunSink returns a runSink passing events to next.
//
//declscope:shared // Start puts it in front of the result sinks
func newRunSink(next store.ResultSink) *runSink {
	return &runSink{next: next, runs: make(map[string]runState)}
}

// set records the state of session's latest run.
func (s *runSink) set(session string, st runState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.runs[session] = st
}

// failed records why session's latest run failed.
func (s *runSink) failed(session, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st, ok := s.runs[session]; ok { // not deleted meanwhile
		st.reason = reason
		s.runs[session] = st
	}
}

// forget drops the state of a deleted session.
//
//declscope:shared // Start's drop calls it
func (s *runSink) forget(session string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.runs, session)
}

// Publish implements store.ResultSink.
func (s *runSink) Publish(e store.Event) {
	if e.Session == nil {
		s.next.Publish(e)
		return
	}
	s.mu.Lock()
	st := s.runs[e.Session.Name]
	s.mu.Unlock()
	if e.SID == nil {
		e.SID = st.sid
	}
	if e.Kind == store.EventRunError && e.Error.Reason == "" {
		re := *e.Error
		re.Reason = st.reason
		if re.Stage == "internal" {
			// The scheduler recovered a panic: the run has not returned.
			re.Reason = re.Stage
		}
		e.Error = &re
	}
	s.next.Publish(e)
}
