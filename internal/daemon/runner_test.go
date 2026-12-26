package daemon

import (
	"testing"

	"github.com/Akkanbe/gotwamp/internal/store"
)

// TestRunSink: an error the scheduler makes itself, of a run that
// panicked, has a reason too, and one reason does not reach the next run.
func TestRunSink(t *testing.T) {
	var got []store.Event
	s := newRunSink(sinkFunc(func(e store.Event) { got = append(got, e) }))
	info := &store.SessionInfo{Name: "a"}
	s.set("a", runState{sid: []byte{1}})
	s.failed("a", "rejected")
	failure := &store.RunError{Stage: "request"}
	s.Publish(store.Event{Kind: store.EventRunError, Session: info, Error: failure})
	s.set("a", runState{})
	s.Publish(store.Event{Kind: store.EventRunError, Session: info, Error: &store.RunError{Stage: "internal"}})
	s.Publish(store.Event{Kind: store.EventRunError, Session: info, Error: &store.RunError{Stage: "request"}})
	s.forget("a")
	s.failed("a", "rejected")
	if len(got) != 3 || got[0].Error.Reason != "rejected" || len(got[0].SID) != 1 || got[1].Error.Reason != "internal" || got[1].SID != nil || got[2].Error.Reason != "" {
		t.Errorf("events %+v", got)
	}
	if failure.Reason != "" {
		t.Error("the scheduler's event was changed")
	}
	if len(s.runs) != 0 {
		t.Errorf("a deleted session is kept: %v", s.runs)
	}
}

// sinkFunc is a function as a store.ResultSink.
type sinkFunc func(store.Event)

func (f sinkFunc) Publish(e store.Event) { f(e) }
