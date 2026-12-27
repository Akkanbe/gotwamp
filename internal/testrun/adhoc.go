package testrun

import (
	"context"
	"errors"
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
	// Params are the test parameters with every default resolved.
	Params config.TestParams

	plan Plan
	spec *gotwampv1.TestSpec //declscope:shared // resolve.go reports it without a run
	sid  []byte
	// queue holds the events on their way from Run to Deliver; ended is
	// closed once the last one is in it.
	queue *eventQueue
	ended chan struct{}
}

// NewAdHoc checks the request spec against the sender defaults and settings
// of cfg and plans its run, without touching the network. An error means
// that the request is invalid.
func NewAdHoc(cfg *config.Config, keys keystore.Store, spec *gotwampv1.TestSpec) (*AdHoc, error) {
	plan, params, err := checkRequest(cfg, keys, spec)
	if err != nil {
		return nil, err
	}
	id := ulid.New(time.Now(), nil)
	return &AdHoc{
		ID: id, Params: params, plan: plan,
		spec:  SpecProto(spec.GetTarget(), IPVName(spec.GetIpv()), spec.GetSourceAddress(), params),
		queue: newEventQueue(id), ended: make(chan struct{}),
	}, nil
}

// ResolveTarget looks up the address of the target, so that a target without
// one is an invalid request and not a failed run.
func (a *AdHoc) ResolveTarget(ctx context.Context, r *Runner) error {
	addr, err := r.target(ctx, &a.plan)
	if err != nil {
		return err
	}
	a.plan.addr = addr
	return nil
}

// Address is where the run connects and sends to, once ResolveTarget has
// looked it up: Run does not look it up again.
func (a *AdHoc) Address() netip.Addr { return a.plan.addr }

// Run carries out the run on r and queues its events. It never waits for
// Deliver. A panic is an error of the "internal" stage.
func (a *AdHoc) Run(ctx context.Context, r *Runner) (sender.Summary, error) {
	hooks := sender.Hooks{
		Packet: func(r sender.PacketResult) {
			if ev := PacketEvent(r); ev != nil {
				a.queue.offer(ev)
			}
		},
		Lost: func(l sender.LostPacket) { a.queue.offer(LostEvent(l)) },
		Summary: func(sum sender.Summary) {
			a.queue.put(&gotwampv1.TestEvent{Event: &gotwampv1.TestEvent_Summary{
				Summary: SummaryProto(sum, "", a.ID, a.spec, a.sid, gotwampv1.SummaryKind_SUMMARY_KIND_RUN),
			}})
		},
	}
	started := func(s Start) {
		a.sid = s.SID
		a.queue.put(&gotwampv1.TestEvent{Event: &gotwampv1.TestEvent_Started{Started: &gotwampv1.RunStarted{
			Spec: a.spec, Local: Endpoint(s.Local), Remote: Endpoint(s.Remote), Sid: s.SID, StartedAt: timestamppb.Now(),
			Negotiation: negotiationProto(s.Negotiation),
		}}})
	}
	return recovered(func() (sender.Summary, error) {
		return r.Run(ctx, &a.plan, a.plan.Test, hooks, Observer{Started: started})
	})
}

// SID is the SID of the run once it is over; nil for Light and for a run
// that failed before Accept-Session.
func (a *AdHoc) SID() []byte { return a.sid }

// End queues the error event of a run that failed with err and lets Deliver
// return. A canceled run has no error event: its aborted summary says it.
func (a *AdHoc) End(err error) {
	defer close(a.ended)
	if err == nil || errors.Is(err, context.Canceled) {
		return
	}
	re := store.RunError{Stage: "test", Message: err.Error(), Reason: ErrorReason(err)}
	if se, ok := errors.AsType[*schedule.StageError](err); ok {
		re.Stage, re.Message, re.Accept = se.Stage, se.Err.Error(), se.Accept
	}
	a.queue.put(ErrorEvent(re))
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
