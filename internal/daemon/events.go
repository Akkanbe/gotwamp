package daemon

import (
	"math"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/store"
	"github.com/Akkanbe/gotwamp/internal/testrun"
)

// count32 converts a non-negative count.
//
//declscope:shared // the reflector service reports counts too
func count32(n int) uint32 { return uint32(min(max(n, 0), math.MaxUint32)) } //nolint:gosec // G115: clamped

// optTimestamp converts t, leaving a zero time unset.
//
//declscope:shared // the reflector service reports times too
func optTimestamp(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}
	return timestamppb.New(t)
}

// storeEvent converts a result of a monitoring session for WatchResults.
// A summary reports the TestSpec of the session definition the event was
// published under (eventSpec). Skipped runs have no event and yield nil.
//
//declscope:shared // WatchResults streams the store's events through it
func storeEvent(e store.Event) *gotwampv1.TestEvent {
	var ev *gotwampv1.TestEvent
	switch e.Kind {
	case store.EventRunSummary, store.EventWindowSummary:
		kind := gotwampv1.SummaryKind_SUMMARY_KIND_RUN
		if e.Kind == store.EventWindowSummary {
			kind = gotwampv1.SummaryKind_SUMMARY_KIND_WINDOW
		}
		ev = &gotwampv1.TestEvent{Event: &gotwampv1.TestEvent_Summary{Summary: testrun.SummaryProto(*e.Summary, e.Session.Name, e.RunID, eventSpec(e.Session), e.SID, kind)}}
	case store.EventRunError:
		ev = testrun.ErrorEvent(e.Error.Stage, e.Error.Message, e.Error.Accept)
	case store.EventPacket:
		ev = testrun.PacketEvent(e.Packet)
	case store.EventLost:
		ev = testrun.LostEvent(e.Lost)
	}
	if ev == nil {
		return nil
	}
	ev.Session, ev.RunId = e.Session.Name, e.RunID
	return ev
}

// eventSpec returns the TestSpec a session's result was measured with:
// that of the session definition it was published under, not the current
// one (Codex M4). It is built for each summary; summaries are few.
func eventSpec(info *store.SessionInfo) *gotwampv1.TestSpec {
	def, ok := info.Definition.(config.Session)
	if !ok {
		return nil
	}
	return testrun.SpecProto(def.Target, def.IPV, def.Source, def.TestParams)
}
