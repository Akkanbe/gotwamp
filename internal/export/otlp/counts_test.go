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
