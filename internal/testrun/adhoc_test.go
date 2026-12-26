package testrun

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/schedule"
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
	}{
		{nil, 0},
		{&schedule.StageError{Stage: "connect", Err: context.Canceled}, 0},
		{&schedule.StageError{Stage: "request", Accept: 5, Err: errors.New("refused")}, gotwampv1.RunStage_RUN_STAGE_REQUEST},
		{errors.New("sendmsg: no route"), gotwampv1.RunStage_RUN_STAGE_TEST},
	} {
		a := deadEnd(t, 1)
		a.End(tc.err)
		var stage gotwampv1.RunStage
		if err := a.Deliver(func(ev *gotwampv1.TestEvent) error { stage = ev.GetError().GetStage(); return nil }, nil); err != nil || stage != tc.stage {
			t.Errorf("End(%v): stage %v, want %v (%v)", tc.err, stage, tc.stage, err)
		}
	}
}
