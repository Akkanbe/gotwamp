package testrun

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"syscall"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/control/client"
	"github.com/Akkanbe/gotwamp/internal/schedule"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
)

// deadEnd is a Light test of count packets to a port that never answers,
// with its target resolved.
func deadEnd(t *testing.T, count uint32) *AdHoc {
	t.Helper()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	a, err := NewAdHoc(config.Default(), nil, &gotwampv1.TestSpec{
		Target: "127.0.0.1", Mode: gotwampv1.Mode_MODE_LIGHT, ReceiverPort: proto.Uint32(uint32(c.LocalAddr().(*net.UDPAddr).Port)),
		Count: proto.Uint32(count), Interval: durationpb.New(time.Millisecond), Timeout: durationpb.New(50 * time.Millisecond),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.ResolveTarget(t.Context(), &Runner{}); err != nil {
		t.Fatal(err)
	}
	return a
}

// TestAdHocEvents: a run delivers its start, its packets and its summary in
// order, all with its run ID.
func TestAdHocEvents(t *testing.T) {
	a := deadEnd(t, 3)
	go func() {
		_, err := a.Run(t.Context(), &Runner{})
		a.End(err)
	}()
	var evs []*gotwampv1.TestEvent
	if err := a.Deliver(func(ev *gotwampv1.TestEvent) error { evs = append(evs, ev); return nil }, func() { t.Error("stopped") }); err != nil {
		t.Fatal(err)
	}
	if len(evs) != 5 || evs[0].GetStarted() == nil || evs[1].GetLost() == nil || evs[4].GetSummary().GetLost() != 3 || a.SID() != nil {
		t.Fatalf("events = %v", evs)
	}
	for _, ev := range evs {
		if ev.GetRunId() != a.ID || a.ID == "" {
			t.Errorf("run ID %q, want %q", ev.GetRunId(), a.ID)
		}
	}
}

// TestAdHocNothingSent: a test of which no packet can be sent fails with the
// cause. Its results are not invalid: there are none.
func TestAdHocNothingSent(t *testing.T) {
	a := deadEnd(t, 3)
	r := &Runner{Listen: func(network string, local netip.AddrPort, o tstamp.Options, _ netip.Addr) (tstamp.Conn, error) {
		c, err := tstamp.Listen(network, local, o)
		return refusingConn{c}, err
	}}
	go func() {
		_, err := a.Run(t.Context(), r)
		a.End(err)
	}()
	var evs []*gotwampv1.TestEvent
	if err := a.Deliver(func(ev *gotwampv1.TestEvent) error { evs = append(evs, ev); return nil }, func() { t.Error("stopped") }); err != nil {
		t.Fatal(err)
	}
	if len(evs) != 3 {
		t.Fatalf("events = %v", evs)
	}
	s, e := evs[1].GetSummary(), evs[2].GetError()
	if s.GetSendErrors() != 3 || s.GetSent() != 0 || s.GetInvalid() || s.GetQuality().GetLoss().GetUsable() {
		t.Errorf("summary = %v", s)
	}
	if e.GetStage() != gotwampv1.RunStage_RUN_STAGE_TEST || e.GetReason() != gotwampv1.RunErrorReason_RUN_ERROR_REASON_LOCAL_FAILURE || e.GetMessage() != "no packet could be sent: operation not permitted" {
		t.Errorf("error = %v", e)
	}
}

// TestAdHocNothingSentStopped: a test that is stopped while no packet could be
// sent tells the cause as well, also in the error of the run, which gotwampd
// logs. That is still the one of a stopped test.
func TestAdHocNothingSentStopped(t *testing.T) {
	const cause = "no packet could be sent: operation not permitted"
	a := deadEnd(t, 100_000)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	r := &Runner{Listen: func(network string, local netip.AddrPort, o tstamp.Options, _ netip.Addr) (tstamp.Conn, error) {
		c, err := tstamp.Listen(network, local, o)
		return &stoppingConn{refusingConn: refusingConn{c}, stop: stop}, err
	}}
	go func() {
		_, err := a.Run(ctx, r)
		if !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), cause) {
			t.Errorf("Run = %v", err)
		}
		a.End(err)
	}()
	var evs []*gotwampv1.TestEvent
	if err := a.Deliver(func(ev *gotwampv1.TestEvent) error { evs = append(evs, ev); return nil }, func() { t.Error("stopped") }); err != nil {
		t.Fatal(err)
	}
	if len(evs) != 3 || !evs[1].GetSummary().GetAborted() || evs[1].GetSummary().GetInvalid() {
		t.Fatalf("events = %v", evs)
	}
	if e := evs[2].GetError(); e.GetMessage() != cause || e.GetStage() != gotwampv1.RunStage_RUN_STAGE_TEST || e.GetReason() != gotwampv1.RunErrorReason_RUN_ERROR_REASON_LOCAL_FAILURE {
		t.Errorf("error = %v", e)
	}
}

// stoppingConn stops the run at the third packet.
type stoppingConn struct {
	refusingConn
	refused int
	stop    func()
}

func (c *stoppingConn) WriteTo(b []byte, to netip.AddrPort, id int) (time.Time, error) {
	if c.refused++; c.refused == 3 {
		c.stop()
	}
	return c.refusingConn.WriteTo(b, to, id)
}

// refusingConn is a socket behind a packet filter that lets nothing out.
type refusingConn struct{ tstamp.Conn }

func (refusingConn) WriteTo([]byte, netip.AddrPort, int) (time.Time, error) {
	return time.Now(), syscall.EPERM
}

// TestAdHocReceiverGone: a failed send stops the run, and Deliver still
// waits for its end.
func TestAdHocReceiverGone(t *testing.T) {
	a := deadEnd(t, 100_000)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	go func() {
		sum, err := a.Run(ctx, &Runner{})
		if !sum.Aborted || !errors.Is(err, context.Canceled) {
			t.Errorf("run = %+v, %v", sum, err)
		}
		a.End(err)
	}()
	gone, sends := errors.New("gone"), 0
	if err := a.Deliver(func(*gotwampv1.TestEvent) error { sends++; return gone }, stop); !errors.Is(err, gone) || sends != 1 {
		t.Errorf("Deliver = %v after %d sends", err, sends)
	}
}

// TestAdHocEnd: a failure is an error event of its stage; a cancellation is
// none.
func TestAdHocEnd(t *testing.T) {
	for _, tc := range []struct {
		err   error
		stage gotwampv1.RunStage // 0: no event
		// reason is that of the event.
		reason gotwampv1.RunErrorReason
	}{
		{nil, 0, 0},
		{&schedule.StageError{Stage: "connect", Err: context.Canceled}, 0, 0},
		{
			&schedule.StageError{Stage: "request", Accept: 5, Err: fmt.Errorf("%w: accept=5", client.ErrRejected)},
			gotwampv1.RunStage_RUN_STAGE_REQUEST, gotwampv1.RunErrorReason_RUN_ERROR_REASON_REJECTED,
		},
		{errors.New("sendmsg: no route"), gotwampv1.RunStage_RUN_STAGE_TEST, gotwampv1.RunErrorReason_RUN_ERROR_REASON_LOCAL_FAILURE},
	} {
		a := deadEnd(t, 1)
		a.End(tc.err)
		var got *gotwampv1.RunError
		if err := a.Deliver(func(ev *gotwampv1.TestEvent) error { got = ev.GetError(); return nil }, nil); err != nil || got.GetStage() != tc.stage || got.GetReason() != tc.reason {
			t.Errorf("End(%v): %v, want stage %v and reason %v (%v)", tc.err, got, tc.stage, tc.reason, err)
		}
	}
}

// TestAdHocSlowReceiver: a receiver that takes nothing while the run goes on
// gets the start, the count of the packet events it missed and the summary,
// and does not hold up the run.
func TestAdHocSlowReceiver(t *testing.T) {
	const count = eventQueueSize + 76
	a := deadEnd(t, count)
	sum, err := a.Run(t.Context(), &Runner{}) // nobody delivers yet
	a.End(err)
	if err != nil || sum.Lost != count {
		t.Fatalf("run = %+v, %v", sum, err)
	}
	var started, summaries int
	var lost, dropped uint64
	if err := a.Deliver(func(ev *gotwampv1.TestEvent) error {
		switch {
		case ev.GetStarted() != nil:
			started++
		case ev.GetLost() != nil:
			lost++
		case ev.GetDropped() != nil:
			dropped += ev.GetDropped().GetCount()
		case ev.GetSummary() != nil:
			summaries++
		}
		return nil
	}, nil); err != nil {
		t.Fatal(err)
	}
	if started != 1 || summaries != 1 || dropped == 0 || lost+dropped != count {
		t.Errorf("%d starts, %d losses, %d dropped, %d summaries; want 1, %d in all and 1", started, lost, dropped, summaries, count)
	}
}

// TestAdHocTargetWithoutAddress: a target that does not resolve is reported
// before the run.
func TestAdHocTargetWithoutAddress(t *testing.T) {
	a, err := NewAdHoc(config.Default(), nil, &gotwampv1.TestSpec{Target: "reflector.example"})
	if err != nil {
		t.Fatal(err)
	}
	noHost := errors.New("no such host")
	r := &Runner{Resolve: func(context.Context, string, string) ([]netip.Addr, error) { return nil, noHost }}
	if err := a.ResolveTarget(t.Context(), r); !errors.Is(err, noHost) {
		t.Errorf("ResolveTarget = %v, want %v", err, noHost)
	}
	if _, err := NewAdHoc(config.Default(), nil, &gotwampv1.TestSpec{}); err == nil {
		t.Error("a request without a target was accepted")
	}
}
