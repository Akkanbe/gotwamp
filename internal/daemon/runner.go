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
	// sids holds the SID of the run in progress of each Full session.
	//
	//declscope:private
	sids *sidSink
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

// newRunner returns a runner whose test sockets open opens.
//
//declscope:shared // Start builds it
func newRunner(clock func() (bool, time.Duration), open openFunc, sids *sidSink, controlSetup func(*store.SessionInfo, time.Duration)) *runner {
	return &runner{tests: testrun.Runner{Clock: clock, Listen: open}, sids: sids, controlSetup: controlSetup}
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
	r.sids.set(spec.Name, nil)
	obs := testrun.Observer{Started: func(_, _ netip.AddrPort, sid []byte) { r.sids.set(spec.Name, sid) }}
	if r.controlSetup != nil {
		obs.ControlSetup = func(d time.Duration) { r.controlSetup(&spec.Info, d) }
	}
	return r.tests.Run(ctx, &opts.plan, spec.Test, hooks, obs)
}

// sidSink fills in the SID of the run in progress of each Full session in
// the events it passes on, which the scheduler publishes without one.
type sidSink struct {
	next store.ResultSink
	mu   sync.Mutex
	sids map[string][]byte
}

// newSIDSink returns a sidSink passing events to next.
//
//declscope:shared // Start puts it in front of the result sinks
func newSIDSink(next store.ResultSink) *sidSink {
	return &sidSink{next: next, sids: make(map[string][]byte)}
}

// set records the SID of session's current run; nil forgets it.
//
//declscope:shared // a deleted session's SID is forgotten in Start's drop
func (s *sidSink) set(session string, sid []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sid == nil {
		delete(s.sids, session)
		return
	}
	s.sids[session] = sid
}

// Publish implements store.ResultSink.
func (s *sidSink) Publish(e store.Event) {
	if e.SID == nil && e.Session != nil {
		s.mu.Lock()
		e.SID = s.sids[e.Session.Name]
		s.mu.Unlock()
	}
	s.next.Publish(e)
}
