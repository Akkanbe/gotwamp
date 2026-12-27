// Package storetest is the contract every store.Store implementation meets:
// one table of cases that the tests of the in-memory store and of each
// persistent one run (SPEC §13). It is for tests only.
package storetest

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/stats"
	"github.com/Akkanbe/gotwamp/internal/store"
)

// Factory returns an empty store keeping history summaries per session and
// maxPackets records of a run or window, which the test may use until it
// ends: a store that needs closing closes itself with t.Cleanup.
type Factory func(t *testing.T, history, maxPackets int) store.Store

// T0 is the time of the first event of the cases.
var T0 = time.Date(2026, 10, 4, 12, 0, 0, 0, time.UTC)

// Sessions of the cases. The ad hoc one has no name.
var (
	Alpha = &store.SessionInfo{Name: "alpha", Target: "192.0.2.10", Mode: "light", Labels: map[string]string{"site": "tokyo"}}
	Beta  = &store.SessionInfo{Name: "beta", Target: "192.0.2.11", Mode: "full", ControlPort: 862}
	adHoc = &store.SessionInfo{Target: "192.0.2.12", Mode: "light"}
)

// SummaryAt returns the run summary of info i minutes after T0, with Sent
// = i to tell them apart.
func SummaryAt(info *store.SessionInfo, i int) store.Event {
	return store.Event{
		Kind: store.EventRunSummary, Time: T0.Add(time.Duration(i) * time.Minute), Session: info,
		RunID: "run", Summary: &sender.Summary{Summary: stats.Summary{Sent: uint64(i)}}, //nolint:gosec // G115: small test values
	}
}

// Sents returns the Sent of each summary of events, -1 for other events.
func Sents(events []store.Event) []int {
	var out []int
	for _, e := range events {
		if e.Summary == nil {
			out = append(out, -1)
			continue
		}
		out = append(out, int(e.Summary.Sent)) //nolint:gosec // G115: small test values
	}
	return out
}

func packetEvent(run string, window int, seq uint32) store.Event {
	return store.Event{
		Kind: store.EventPacket, Session: Alpha, RunID: run,
		Packet: sender.PacketResult{Window: window, Record: stats.PacketRecord{SenderSeq: seq}},
	}
}

func lostEvent(run string, window int, seq uint32) store.Event {
	return store.Event{
		Kind: store.EventLost, Session: Alpha, RunID: run, Time: T0,
		Lost: sender.LostPacket{Window: window, Seq: seq, T1: T0},
	}
}

func summaryOf(run string, window int) store.Event {
	return store.Event{
		Kind: store.EventWindowSummary, Session: Alpha, RunID: run, Time: T0,
		Summary: &sender.Summary{Window: window},
	}
}

func runError(run string) store.Event {
	return store.Event{Kind: store.EventRunError, Session: Alpha, RunID: run, Time: T0, Error: &store.RunError{Stage: "test"}}
}

// Run runs every case of the contract on stores from newStore.
func Run(t *testing.T, newStore Factory) {
	t.Run("history", func(t *testing.T) { history(t, newStore) })
	t.Run("range", func(t *testing.T) { timeRange(t, newStore) })
	t.Run("range bounds", func(t *testing.T) { timeRangeBounds(t, newStore) })
	t.Run("page", func(t *testing.T) { page(t, newStore) })
	t.Run("page of last", func(t *testing.T) { pageLast(t, newStore) })
	t.Run("page after changes", func(t *testing.T) { pageChanges(t, newStore) })
	t.Run("packets", func(t *testing.T) { packets(t, newStore) })
	t.Run("packets lost", func(t *testing.T) { packetsLost(t, newStore) })
	t.Run("packets after a run error", func(t *testing.T) { packetsRunError(t, newStore) })
	t.Run("packets of windows", func(t *testing.T) { packetsWindows(t, newStore) })
	t.Run("packets evicted", func(t *testing.T) { packetsEvicted(t, newStore) })
	t.Run("watch", func(t *testing.T) { watch(t, newStore) })
	t.Run("delete", func(t *testing.T) { deleteSession(t, newStore) })
}

// history: Recent keeps the latest summaries and run errors per session,
// oldest first; skipped runs, packets and ad hoc results are not kept.
func history(t *testing.T, newStore Factory) {
	s := newStore(t, 3, 0)
	for i := range 5 {
		s.Publish(SummaryAt(Alpha, i))
	}
	s.Publish(store.Event{Kind: store.EventRunError, Time: T0, Session: Beta, RunID: "r", Error: &store.RunError{Stage: "connect", Message: "refused", Accept: 0}})
	s.Publish(SummaryAt(adHoc, 9))
	s.Publish(store.Event{Kind: store.EventRunSkipped, Time: T0, Session: Alpha})
	s.Publish(packetEvent("run", 0, 1))

	if got := Sents(s.Recent("alpha", 0)); !slices.Equal(got, []int{2, 3, 4}) {
		t.Errorf("Recent(all) = %v", got)
	}
	if got := Sents(s.Recent("alpha", 2)); !slices.Equal(got, []int{3, 4}) {
		t.Errorf("Recent(2) = %v", got)
	}
	if got := Sents(s.Recent("alpha", 10)); len(got) != 3 {
		t.Errorf("Recent(10) = %v", got)
	}
	if got := s.Recent("beta", 0); len(got) != 1 || *got[0].Error != (store.RunError{Stage: "connect", Message: "refused"}) || got[0].Kind != store.EventRunError {
		t.Errorf("beta = %+v", got)
	}
	if got := s.Recent("nobody", 0); len(got) != 0 {
		t.Errorf("unknown session = %v", got)
	}
	if got := s.Sessions(); !slices.Equal(got, []string{"alpha", "beta"}) {
		t.Errorf("Sessions = %v (ad hoc results are not kept)", got)
	}
	e := s.Recent("alpha", 1)[0]
	if e.Session.Name != "alpha" || e.Session.Target != Alpha.Target || e.Session.Labels["site"] != "tokyo" || e.RunID != "run" || !e.Time.Equal(T0.Add(4*time.Minute)) {
		t.Errorf("event %+v, session %+v", e, e.Session)
	}
}

// timeRange: Range returns the summaries in [from, to), oldest first.
func timeRange(t *testing.T, newStore Factory) {
	s := newStore(t, 10, 0)
	for i := range 6 {
		s.Publish(SummaryAt(Alpha, i))
	}
	s.Publish(store.Event{Kind: store.EventWindowSummary, Time: T0.Add(150 * time.Second), Session: Alpha, RunID: "w", Summary: &sender.Summary{Window: 2}})
	got := Sents(s.Range("alpha", T0.Add(time.Minute), T0.Add(3*time.Minute)))
	if !slices.Equal(got, []int{1, 2, 0}) {
		t.Errorf("Range = %v, want 1, 2 and the window summary at 2:30", got)
	}
	future := time.Date(2300, 1, 1, 0, 0, 0, 0, time.UTC)
	if got := Sents(s.Range("alpha", time.Time{}, future)); !slices.Equal(got, []int{0, 1, 2, 0, 3, 4, 5}) {
		t.Errorf("wide range in time order = %v", got)
	}
	if got := s.Range("alpha", T0.Add(time.Hour), T0.Add(2*time.Hour)); len(got) != 0 {
		t.Errorf("empty range = %v", got)
	}
	if got := s.Range("beta", T0, T0.Add(time.Hour)); len(got) != 0 {
		t.Errorf("unknown session = %v", got)
	}
}

// timeRangeBounds: Range keeps the order of publication between results of
// one time, and takes bounds that are empty, reversed or outside the times a
// backend can store.
func timeRangeBounds(t *testing.T, newStore Factory) {
	s := newStore(t, 10, 0)
	at := func(sent int, when time.Time) store.Event {
		e := SummaryAt(Alpha, sent)
		e.Time = when
		return e
	}
	last := time.Unix(0, math.MaxInt64) // the last time in nanoseconds since 1970
	for i, when := range []time.Time{T0.Add(time.Minute), T0, T0, T0, last} {
		s.Publish(at(i, when))
	}
	year := func(y int) time.Time { return time.Date(y, 1, 1, 0, 0, 0, 0, time.UTC) }
	for _, tc := range []struct {
		name     string
		from, to time.Time
		want     []int
	}{
		{"same time, in publication order", T0, T0.Add(time.Second), []int{1, 2, 3}},
		{"from equals to", T0, T0, nil},
		{"from after to", T0.Add(time.Minute), T0, nil},
		{"after every time that can be stored", year(2300), year(2400), nil},
		{"before every time that can be stored", year(1), T0, nil},
		{"from year 1", year(1), T0.Add(time.Nanosecond), []int{1, 2, 3}},
		{"to is exclusive at the last time", T0.Add(time.Second), last, []int{0}},
		{"past the last time", T0.Add(time.Second), last.Add(time.Nanosecond), []int{0, 4}},
		{"to year 2300", last, year(2300), []int{4}},
	} {
		if got := Sents(s.Range("alpha", tc.from, tc.to)); !slices.Equal(got, tc.want) {
			t.Errorf("%s: Range = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// pageSents returns the Sent of each summary of a page.
func pageSents(page []store.PageEntry) []int {
	out := make([]int, 0, len(page))
	for _, e := range page {
		out = append(out, int(e.Event.Summary.Sent)) //nolint:gosec // G115: small test values
	}
	return out
}

// page: the pages of Page together are the summaries of Range, or without a
// Since those of Recent, each in its order, whatever the size of the pages.
func page(t *testing.T, newStore Factory) {
	s := newStore(t, 0, 0)
	rnd := rand.New(rand.NewPCG(3, 4)) //nolint:gosec // G404: a test
	const results = 200
	for i := range results {
		if rnd.IntN(4) == 0 {
			s.Publish(runError("failed"))
			continue
		}
		e := SummaryAt(Alpha, i)
		if i%2 == 0 {
			e.Kind = store.EventWindowSummary
		}
		e.Time = T0.Add(time.Duration(i/2+rnd.IntN(10)) * time.Second) // neither in order nor different
		s.Publish(e)
	}
	s.Publish(SummaryAt(Beta, 1))
	summaries := func(events []store.Event) []int {
		return slices.DeleteFunc(Sents(events), func(sent int) bool { return sent < 0 })
	}
	end := T0.Add(time.Hour)
	for _, tc := range []struct {
		name  string
		since time.Time
		want  []int
	}{
		{"recent", time.Time{}, summaries(s.Recent("alpha", 0))},
		{"since the start", T0, summaries(s.Range("alpha", T0, end))},
		{"since 1700", time.Date(1700, 1, 1, 0, 0, 0, 0, time.UTC), summaries(s.Range("alpha", T0, end))},
		{"since the middle", T0.Add(50 * time.Second), summaries(s.Range("alpha", T0.Add(50*time.Second), end))},
		{"since the end", end, nil},
		{"since 2300", time.Date(2300, 1, 1, 0, 0, 0, 0, time.UTC), nil},
	} {
		for _, limit := range []int{1, 7, len(tc.want), results} {
			if limit == 0 {
				continue
			}
			var got []int
			q := store.PageQuery{Since: tc.since, Limit: limit}
			for {
				p := s.Page("alpha", q)
				got = append(got, pageSents(p)...)
				if len(p) < limit {
					break
				}
				q.After = p[len(p)-1].Position
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("%s, pages of %d: %v, want %v", tc.name, limit, got, tc.want)
			}
		}
	}
	for _, since := range []time.Time{{}, T0} {
		if p := s.Page("nobody", store.PageQuery{Since: since, Limit: 1}); len(p) != 0 {
			t.Errorf("unknown session = %v", p)
		}
	}
}

// pageLast: Last counts summaries only, from the end of the order asked for.
func pageLast(t *testing.T, newStore Factory) {
	s := newStore(t, 0, 0)
	for _, minute := range []int{0, 1, 3, 2} {
		s.Publish(SummaryAt(Alpha, minute))
		s.Publish(runError("failed"))
	}
	for _, tc := range []struct {
		last, limit  int
		recent, time []int
	}{
		{0, 10, []int{0, 1, 3, 2}, []int{0, 1, 2, 3}},
		{1, 10, []int{2}, []int{3}},
		{3, 10, []int{1, 3, 2}, []int{1, 2, 3}},
		{3, 2, []int{1, 3}, []int{1, 2}},
		{4, 10, []int{0, 1, 3, 2}, []int{0, 1, 2, 3}},
		{5, 10, []int{0, 1, 3, 2}, []int{0, 1, 2, 3}},
	} {
		if got := pageSents(s.Page("alpha", store.PageQuery{Last: tc.last, Limit: tc.limit})); !slices.Equal(got, tc.recent) {
			t.Errorf("last %d, limit %d = %v, want %v", tc.last, tc.limit, got, tc.recent)
		}
		if got := pageSents(s.Page("alpha", store.PageQuery{Since: T0, Last: tc.last, Limit: tc.limit})); !slices.Equal(got, tc.time) {
			t.Errorf("since, last %d, limit %d = %v, want %v", tc.last, tc.limit, got, tc.time)
		}
	}
	first := s.Page("alpha", store.PageQuery{Limit: 1})[0].Position
	if got := pageSents(s.Page("alpha", store.PageQuery{After: first, Last: 1, Limit: 10})); !slices.Equal(got, []int{1, 3, 2}) {
		t.Errorf("Last with After = %v, want no effect", got)
	}
}

// pageChanges: a page goes on after the one before while results come and go,
// also when all of that one, or the whole session, is gone.
func pageChanges(t *testing.T, newStore Factory) {
	s := newStore(t, 4, 0)
	next := func(q *store.PageQuery) []int {
		p := s.Page("alpha", *q)
		if len(p) > 0 {
			q.After = p[len(p)-1].Position
		}
		return pageSents(p)
	}
	for i := range 4 {
		s.Publish(SummaryAt(Alpha, i))
	}
	recent, since := store.PageQuery{Limit: 2}, store.PageQuery{Since: T0, Limit: 2}
	if a, b := next(&recent), next(&since); !slices.Equal(a, []int{0, 1}) || !slices.Equal(b, a) {
		t.Fatalf("first pages %v and %v", a, b)
	}
	s.Publish(SummaryAt(Alpha, 4)) // pushes 0 out of a history of 4
	if a, b := next(&recent), next(&since); !slices.Equal(a, []int{2, 3}) || !slices.Equal(b, a) {
		t.Errorf("after a new result: %v and %v", a, b)
	}
	for i := range 4 {
		s.Publish(SummaryAt(Alpha, 5+i)) // the history is 5 to 8
	}
	if a := next(&recent); !slices.Equal(a, []int{5, 6}) {
		t.Errorf("after the next page has left the history: %v, want 5, 6", a)
	}
	s.Delete("alpha")
	if a, b := next(&recent), next(&since); len(a)+len(b) != 0 {
		t.Errorf("after Delete: %v and %v", a, b)
	}
	for i := range 3 {
		s.Publish(SummaryAt(Alpha, 9+i))
	}
	if a, b := next(&recent), next(&since); !slices.Equal(a, []int{9, 10}) || !slices.Equal(b, a) {
		t.Errorf("results of a session of the same name: %v and %v", a, b)
	}
}

// checkRecords compares the records of session alpha: the sequence numbers of
// the replies, and of the lost packets as negative numbers, −1 for 0.
func checkRecords(t *testing.T, s store.Store, when string, want ...int) {
	t.Helper()
	var got []int
	for _, p := range s.Packets("alpha") {
		if _, ok := p.Lost(); ok {
			got = append(got, -1-int(p.Seq))
			continue
		}
		got = append(got, int(p.Seq))
	}
	if !slices.Equal(got, want) {
		t.Errorf("%s: records %v, want %v", when, got, want)
	}
}

// packets: the records are those of the run or window of the latest summary
// (SPEC §9.4), its latest maxPackets.
func packets(t *testing.T, newStore Factory) {
	s := newStore(t, 0, 3)
	s.Publish(packetEvent("r1", 0, 0))
	s.Publish(packetEvent("r1", 0, 1))
	checkRecords(t, s, "before the first summary")
	s.Publish(summaryOf("r1", 0))
	checkRecords(t, s, "after the summary", 0, 1)
	for i := range 7 {
		s.Publish(packetEvent("r2", 0, uint32(i))) //nolint:gosec // G115: small test values
	}
	checkRecords(t, s, "next run under way", 0, 1)
	s.Publish(summaryOf("r2", 0))
	checkRecords(t, s, "more than maxPackets", 4, 5, 6)
	s.Publish(summaryOf("r3", 0))
	checkRecords(t, s, "a run stopped before its first packet")
}

// packetsLost: a run that loses every packet has a record of each.
func packetsLost(t *testing.T, newStore Factory) {
	s := newStore(t, 0, 3)
	s.Publish(packetEvent("r1", 0, 7))
	s.Publish(summaryOf("r1", 0))
	s.Publish(lostEvent("r2", 0, 0))
	s.Publish(lostEvent("r2", 0, 1))
	checkRecords(t, s, "before the summary", 7)
	s.Publish(summaryOf("r2", 0))
	checkRecords(t, s, "every packet lost", -1, -2)

	// Lost packets and replies share maxPackets.
	s.Publish(lostEvent("r3", 0, 0))
	s.Publish(packetEvent("r3", 0, 1))
	s.Publish(lostEvent("r3", 0, 2))
	s.Publish(packetEvent("r3", 0, 3))
	s.Publish(summaryOf("r3", 0))
	checkRecords(t, s, "some packets lost", 1, -3, 3)
	if l, ok := s.Packets("alpha")[1].Lost(); !ok || l.Seq != 2 || l.Window != 0 || !l.T1.Equal(T0) {
		t.Errorf("lost packet %+v, %t", l, ok)
	}
}

// packetsRunError: a run without a summary leaves the records with the
// summary before it, whether it failed before it sent anything or after; one
// that fails after its summary keeps its own.
func packetsRunError(t *testing.T, newStore Factory) {
	s := newStore(t, 0, 0)
	s.Publish(runError("r0"))
	checkRecords(t, s, "no summary yet")
	s.Publish(packetEvent("r1", 0, 1))
	s.Publish(summaryOf("r1", 0))
	s.Publish(runError("r2"))
	checkRecords(t, s, "failed before sending", 1)
	s.Publish(packetEvent("r3", 0, 2))
	s.Publish(runError("r3"))
	checkRecords(t, s, "failed without a summary", 1)
	s.Publish(packetEvent("r4", 0, 3))
	s.Publish(summaryOf("r4", 0))
	s.Publish(runError("r4"))
	checkRecords(t, s, "failed after the summary", 3)
}

// packetsWindows: the records of a continuous run change with its window
// summaries, not with the packets of a window just opened.
func packetsWindows(t *testing.T, newStore Factory) {
	s := newStore(t, 0, 0)
	s.Publish(packetEvent("r1", 0, 0))
	s.Publish(packetEvent("r1", 1, 10))
	w := s.Watch(store.WatchOptions{Packets: true})
	defer w.Close()
	s.Publish(packetEvent("r1", 0, 1)) // a delayed reply of the window before
	if len(w.C()) != 1 || (<-w.C()).Packet.Record.SenderSeq != 1 {
		t.Error("watch missed the delayed reply")
	}
	s.Publish(summaryOf("r1", 0))
	checkRecords(t, s, "window 0", 0, 1)
	s.Publish(packetEvent("r1", 1, 11))
	checkRecords(t, s, "window 1 open", 0, 1)
	s.Publish(summaryOf("r1", 1))
	checkRecords(t, s, "window 1", 10, 11)
	s.Publish(summaryOf("r1", 2))
	checkRecords(t, s, "window 2 without a record")

	// A short window can be decided before a longer wait in the one before.
	s.Publish(packetEvent("r1", 3, 30))
	s.Publish(packetEvent("r1", 4, 40))
	s.Publish(summaryOf("r1", 4))
	checkRecords(t, s, "window 4 first", 40)
	s.Publish(lostEvent("r1", 3, 31))
	s.Publish(summaryOf("r1", 3))
	checkRecords(t, s, "window 3 last", 30, -32)

	// The run breaks off with window 5 open; the next one starts at 0.
	s.Publish(packetEvent("r1", 5, 50))
	s.Publish(runError("r1"))
	checkRecords(t, s, "ended without a summary of window 5", 30, -32)
	s.Publish(packetEvent("r2", 0, 0))
	s.Publish(summaryOf("r2", 0))
	checkRecords(t, s, "new run at a lower window index", 0)
}

// packetsEvicted: the records go with their summary when run errors push it
// out of the history.
func packetsEvicted(t *testing.T, newStore Factory) {
	s := newStore(t, 2, 0)
	s.Publish(packetEvent("r1", 0, 1))
	s.Publish(summaryOf("r1", 0))
	s.Publish(packetEvent("r2", 0, 2))
	s.Publish(summaryOf("r2", 0))
	s.Publish(runError("r3"))
	checkRecords(t, s, "summary still in the history", 2)
	s.Publish(runError("r4"))
	if got := Sents(s.Recent("alpha", 0)); !slices.Equal(got, []int{-1, -1}) {
		t.Fatalf("history = %v, want run errors only", got)
	}
	checkRecords(t, s, "summary gone from the history")
	s.Publish(packetEvent("r5", 0, 5))
	s.Publish(summaryOf("r5", 0))
	checkRecords(t, s, "next summary", 5)
}

// watch: watchers see new events by their filters, and drop what does not
// fit their buffer.
func watch(t *testing.T, newStore Factory) {
	s := newStore(t, 0, 0)
	all := s.Watch(store.WatchOptions{Packets: true, Buffer: 10})
	onlyAlpha := s.Watch(store.WatchOptions{Sessions: []string{"alpha"}})
	tiny := s.Watch(store.WatchOptions{Buffer: 1})
	defer onlyAlpha.Close()
	defer tiny.Close()

	s.Publish(SummaryAt(Alpha, 1))
	s.Publish(packetEvent("r", 0, 1))
	s.Publish(store.Event{Kind: store.EventLost, Session: Alpha})
	s.Publish(SummaryAt(Beta, 2))
	s.Publish(SummaryAt(adHoc, 3))

	if n := len(all.C()); n != 5 {
		t.Errorf("all got %d events", n)
	}
	if n := len(onlyAlpha.C()); n != 1 || (<-onlyAlpha.C()).Summary.Sent != 1 {
		t.Errorf("alpha got %d events", n)
	}
	if tiny.Dropped() != 2 || all.Dropped() != 0 {
		t.Errorf("dropped %d / %d", tiny.Dropped(), all.Dropped())
	}
	all.Close()
	all.Close()
	for range all.C() {
	}
	s.Publish(SummaryAt(Alpha, 4))
	if len(onlyAlpha.C()) != 1 {
		t.Error("other watchers stopped receiving")
	}
}

// deleteSession: Delete forgets every result of the session.
func deleteSession(t *testing.T, newStore Factory) {
	s := newStore(t, 0, 0)
	s.Publish(SummaryAt(Alpha, 1))
	s.Publish(SummaryAt(Beta, 1))
	s.Publish(packetEvent("r", 0, 1))
	s.Delete("alpha")
	if s.Recent("alpha", 0) != nil || s.Range("alpha", T0, T0.Add(time.Hour)) != nil || s.Packets("alpha") != nil {
		t.Error("alpha still has results after Delete")
	}
	if got := s.Sessions(); !slices.Equal(got, []string{"beta"}) {
		t.Errorf("Sessions = %v", got)
	}
	s.Publish(SummaryAt(Alpha, 2))
	if got := Sents(s.Recent("alpha", 0)); !slices.Equal(got, []int{2}) {
		t.Errorf("after Delete and a new summary: %v", got)
	}
}
