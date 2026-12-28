package otlp

import (
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/store"
)

// TestSeriesReset: a deleted or redefined session starts a new series, whose
// start time tells the receiver that the counters are back at zero.
func TestSeriesReset(t *testing.T) {
	at := func(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }
	sum := func(info *store.SessionInfo, m int) store.Event {
		return summaryEvent(store.EventRunSummary, info, at(m))
	}
	c := newCounts(false, t0)
	check := func(what string, r result, sent uint64, since time.Time) {
		t.Helper()
		if r.tally.packets[0] != sent || !r.since.Equal(since) {
			t.Errorf("%s: sent %d since %v, want %d since %v", what, r.tally.packets[0], r.since, sent, since)
		}
	}
	check("first", c.add(sum(alpha, 1)), 100, t0)
	same := *alpha
	same.Count = 5
	check("another count", c.add(sum(&same, 2)), 200, t0)
	moved := *alpha
	moved.Target = "192.0.2.99"
	check("another target", c.add(sum(&moved, 3)), 100, at(3).Add(-10*time.Second))
	check("the target back", c.add(sum(alpha, 4)), 100, at(4).Add(-10*time.Second))

	c.forget("nobody", at(5))
	check("another session", c.add(sum(beta, 5)), 100, t0)
	c.forget("alpha", at(6))
	check("deleted and made again", c.add(sum(alpha, 8)), 100, at(6))
	check("a run that began before the epoch", newCounts(false, at(9)).add(sum(alpha, 9)), 100, at(9).Add(-10*time.Second))
}

// TestSeriesAfterClockStep: once the clock is set back to before the start of
// the counters, they start anew, as a sum cannot start after its own time. A
// smaller step, and one with delta temporality, change nothing.
func TestSeriesAfterClockStep(t *testing.T) {
	at := func(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }
	c := newCounts(false, t0)
	add := func(e store.Event, runs, skipped uint64, since time.Time) {
		t.Helper()
		r := c.add(e)
		if r.tally.runs[runOK] != runs || r.tally.runs[runSkipped] != skipped || !r.since.Equal(since) || !r.since.Before(r.end) || r.beforeSkip {
			t.Errorf("%d runs, %d skipped, from %v to %v, beforeSkip %v: want %d and %d from %v", r.tally.runs[runOK], r.tally.runs[runSkipped], r.since, r.end, r.beforeSkip, runs, skipped, since)
		}
	}
	run := func(m int) store.Event { return summaryEvent(store.EventRunSummary, alpha, at(m)) }
	add(run(1), 1, 0, t0)
	add(run(9), 2, 0, t0)
	add(run(5), 3, 0, t0) // set back, but not before the start
	add(store.Event{Kind: store.EventRunSkipped, Time: at(6), Session: alpha}, 3, 1, t0)
	began := at(-60).Add(-10 * time.Second)
	add(run(-60), 1, 0, began) // set back by more
	add(run(-59), 2, 0, began)
	add(run(10), 3, 0, began) // set forward again
	add(store.Event{Kind: store.EventRunSkipped, Time: at(-120), Session: alpha}, 0, 1, at(-120).Add(-time.Nanosecond))

	d := newCounts(true, t0)
	d.add(run(1))
	if r := d.add(run(-60)); r.tally.runs[runOK] != 1 || !r.since.Equal(began) {
		t.Errorf("delta: %d runs since %v", r.tally.runs[runOK], r.since)
	}
}
