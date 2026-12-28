package testrun

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/control/keystore"
	"github.com/Akkanbe/gotwamp/internal/schedule"
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/store"
	"github.com/Akkanbe/gotwamp/internal/ulid"
)

// AdHoc is one ad hoc test and the events of its run, which are those
// RunTest streams (SPEC §9.5). Its methods go in this order: ResolveTarget;
// Run, and End with what Run returned, on one goroutine; Deliver on another.
type AdHoc struct {
	// ID is the run ID, which every event carries.
	ID string
	// Params are the test parameters with every default resolved. Those of a
	// comparison are of all rows together, with the largest padding.
	Params config.TestParams

	// test is the stream of the test. That of a comparison only looks the
	// target up: each of its rows has a stream of its own.
	test stream
	spec *gotwampv1.TestSpec //declscope:shared // resolve.go reports it without a run
	rows *comparison         //declscope:shared(test) // comparison_test.go keeps its rows from spinning
	// queue holds the events on their way from Run to Deliver; ended is
	// closed once the last one is in it.
	queue *eventQueue
	ended chan struct{}
}

// NewAdHoc checks the request spec against the sender defaults and settings
// of cfg and plans its run, without touching the network. An error means
// that the request is invalid.
func NewAdHoc(cfg *config.Config, keys keystore.Store, spec *gotwampv1.TestSpec) (*AdHoc, error) {
	id := ulid.New(time.Now(), nil)
	a := &AdHoc{ID: id, queue: newEventQueue(id), ended: make(chan struct{})}
	if spec.GetCompare() != nil {
		rows, params, err := newComparison(cfg, keys, spec)
		if err != nil {
			return nil, fmt.Errorf("compare: %w", err)
		}
		a.Params, a.test, a.spec, a.rows = params, stream{plan: rows.lookup()}, rows.spec, rows
		return a, nil
	}
	plan, params, err := checkRequest(cfg, keys, spec)
	if err != nil {
		return nil, err
	}
	a.Params, a.test = params, newStream(plan, spec, params)
	a.spec = a.test.spec
	return a, nil
}

// Length is how long the run can take (config.TestParams.RunLength).
func (a *AdHoc) Length() time.Duration {
	length := a.Params.RunLength()
	if a.rows != nil {
		length = max(length, a.rows.length())
	}
	return length
}

// ResolveTarget looks up the address of the target, so that a target without
// one is an invalid request and not a failed run.
func (a *AdHoc) ResolveTarget(ctx context.Context, r *Runner) error {
	addr, err := r.target(ctx, &a.test.plan)
	if err != nil {
		return err
	}
	a.test.plan.addr = addr
	return nil
}

// Address is where the run connects and sends to, once ResolveTarget has
// looked it up: Run does not look it up again.
func (a *AdHoc) Address() netip.Addr { return a.test.plan.addr }

// Run carries out the run on r and queues its events. It never waits for
// Deliver. A panic is an error of the "internal" stage. The summary of a
// comparison only has the packet counts of all rows, and the first remote.
func (a *AdHoc) Run(ctx context.Context, r *Runner) (sender.Summary, error) {
	if a.rows != nil {
		return recovered(func() (sender.Summary, error) {
			return a.rows.run(ctx, r, a.Address(), a.ID, a.queue.offer, a.queue.put)
		})
	}
	return a.test.run(ctx, r, streamEvents{offer: a.queue.offer, put: a.queue.put, summary: func(sum sender.Summary) {
		s := SummaryProto(sum, "", a.ID, a.test.spec, a.test.sid, gotwampv1.SummaryKind_SUMMARY_KIND_RUN)
		a.queue.put(&gotwampv1.TestEvent{Event: &gotwampv1.TestEvent_Summary{Summary: s}})
	}})
}

// SID is the SID of the run once it is over; nil for Light, for a run that
// failed before Accept-Session and for a comparison, whose rows have one each.
func (a *AdHoc) SID() []byte { return a.test.sid }

// Comparison describes what the rows of a comparison differ in, such as
// "dscp=0,46"; it is empty for another test.
func (a *AdHoc) Comparison() string {
	if a.rows == nil {
		return ""
	}
	return a.rows.String()
}

// stream is a test stream with every parameter resolved.
//
//declscope:shared // a row of a comparison is one too
type stream struct {
	plan Plan
	spec *gotwampv1.TestSpec
	sid  []byte
}

// newStream returns the stream of the request spec with the parameters
// params, which plan carries out.
//
//declscope:shared // a comparison makes one for each row
func newStream(plan Plan, spec *gotwampv1.TestSpec, params config.TestParams) stream {
	return stream{plan: plan, spec: SpecProto(spec.GetTarget(), IPVName(spec.GetIpv()), spec.GetSourceAddress(), params)}
}

// streamEvents takes the events of a stream.
//
//declscope:shared // a comparison marks the events of each row
type streamEvents struct {
	// offer takes the events of packets, which may be dropped, and put the
	// others.
	offer, put func(*gotwampv1.TestEvent)
	// packet is told of every non-discarded reply; it may be nil.
	packet func(sender.PacketResult)
	// summary takes the result.
	summary func(sender.Summary)
	// ready is Observer.Ready.
	ready func(context.Context) (time.Time, error)
}

// run carries out the stream on r. A panic is an error of the "internal"
// stage.
//
//declscope:shared // a comparison runs its rows with it
func (s *stream) run(ctx context.Context, r *Runner, to streamEvents) (sender.Summary, error) {
	hooks := sender.Hooks{
		Packet: func(r sender.PacketResult) {
			if ev := PacketEvent(r); ev != nil {
				if to.packet != nil {
					to.packet(r)
				}
				to.offer(ev)
			}
		},
		Lost:    func(l sender.LostPacket) { to.offer(LostEvent(l)) },
		Summary: to.summary,
	}
	started := func(st Start) {
		s.sid = st.SID
		to.put(&gotwampv1.TestEvent{Event: &gotwampv1.TestEvent_Started{Started: &gotwampv1.RunStarted{
			Spec: s.spec, Local: Endpoint(st.Local), Remote: remoteEndpoint(st.Remote, s.spec), Sid: st.SID, StartedAt: timestamppb.Now(),
			Negotiation: negotiationProto(st.Negotiation),
		}}})
	}
	return recovered(func() (sender.Summary, error) {
		return r.Run(ctx, &s.plan, s.plan.Test, hooks, Observer{Started: started, Ready: to.ready})
	})
}

// End queues the error event of a run that failed with err and lets Deliver
// return. A canceled run has one only when no packet of it could be sent: its
// aborted summary says the rest.
func (a *AdHoc) End(err error) {
	defer close(a.ended)
	ev := failureEvent(err)
	if ev == nil {
		return
	}
	if row, ok := errors.AsType[rowError](err); ok {
		ev.Row = &row.row
	}
	a.queue.put(ev)
}

// failureEvent is the error event of a run that failed with err, nil for one
// that did not fail or was canceled. What kept a canceled run from sending any
// packet is a failure all the same.
//
//declscope:shared // a row of a comparison can fail by itself
func failureEvent(err error) *gotwampv1.TestEvent {
	if nothing, ok := errors.AsType[nothingSentError](err); ok {
		err = nothing.cause
	}
	if err == nil || errors.Is(err, context.Canceled) {
		return nil
	}
	re := store.RunError{Stage: "test", Message: err.Error(), Reason: ErrorReason(err)}
	if se, ok := errors.AsType[*schedule.StageError](err); ok {
		re.Stage, re.Message, re.Accept = se.Stage, se.Err.Error(), se.Accept
	}
	return ErrorEvent(re)
}

// Deliver hands the events to send, one at a time and in order, until End
// has been called and the last one is out. After a failed send it calls stop,
// which should cancel the run, discards the rest and returns that error.
func (a *AdHoc) Deliver(send func(*gotwampv1.TestEvent) error, stop func()) error {
	var sendErr error
	for {
		last := false
		select {
		case <-a.queue.ready():
		case <-a.ended:
			last = true
		}
		for _, ev := range a.queue.take() {
			if sendErr != nil {
				continue // the receiver is gone: discard
			}
			if sendErr = send(ev); sendErr != nil {
				stop() // nobody reads the results
			}
		}
		if last {
			return sendErr
		}
	}
}
