//declscope:namespace sqlite

package sqlite

import (
	"math"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/store"
)

// pageStart is the time of the first result of the tests of Page.
var pageStart = time.Date(2026, 10, 4, 12, 0, 0, 0, time.UTC)

// pageStore returns a store with n summaries, a second apart, of which the
// memory has the last history.
func pageStore(tb testing.TB, n, history int) *Store {
	tb.Helper()
	s, err := Open(Config{Path: filepath.Join(tb.TempDir(), "results.db"), Retention: -1, History: history, Buffer: n + 1})
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = s.Close() })
	info := &store.SessionInfo{Name: "alpha", Mode: "light"}
	for i := range n {
		at := pageStart.Add(time.Duration(i) * time.Second)
		sum := realistic(i)
		sum.Sent = uint64(i) //nolint:gosec // G115: small test values
		s.Publish(store.Event{Kind: store.EventRunSummary, Time: at, Session: info, RunID: "r", Summary: sum})
	}
	if !s.queue(op{}) || s.Stats().Written != uint64(n) { //nolint:gosec // G115: small test values
		tb.Fatalf("stats %+v, want %d results written", s.Stats(), n)
	}
	return s
}

// pageOf returns the Sent of each summary that Page returns for q.
func pageOf(s *Store, q store.PageQuery) []uint64 {
	var sent []uint64
	for _, e := range s.Page("alpha", q) {
		sent = append(sent, e.Event.Summary.Sent)
	}
	return sent
}

// TestPageBeyondHistory: with a time a page comes from the database, and
// without one from memory; a database that cannot be read, or is closed, leaves
// what memory has.
func TestPageBeyondHistory(t *testing.T) {
	s := pageStore(t, 10, 3)
	since := store.PageQuery{Since: pageStart.Add(time.Second), Limit: 4}
	if got := pageOf(s, since); !slices.Equal(got, []uint64{1, 2, 3, 4}) {
		t.Errorf("since = %v", got)
	}
	since.Last = 5
	if got := pageOf(s, since); !slices.Equal(got, []uint64{5, 6, 7, 8}) {
		t.Errorf("since, last 5 = %v", got)
	}
	if got := pageOf(s, store.PageQuery{Limit: 4}); !slices.Equal(got, []uint64{7, 8, 9}) {
		t.Errorf("recent = %v", got)
	}
	since.Last = 0
	if _, err := s.db.Exec(`ALTER TABLE results RENAME TO elsewhere`); err != nil {
		t.Fatal(err)
	}
	for _, last := range []int{0, 2} {
		since.Last = last
		if got, want := pageOf(s, since), []uint64{7, 8, 9}; !slices.Equal(got, want[max(0, 3-last)%3:]) {
			t.Errorf("last %d, unreadable database = %v", last, got)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	since.Last = 0
	if got := pageOf(s, since); !slices.Equal(got, []uint64{7, 8, 9}) {
		t.Errorf("closed = %v", got)
	}
}

// TestPageUnreadable: results that cannot be decoded are left out, and do not
// make a page look like the last one.
func TestPageUnreadable(t *testing.T) {
	s := pageStore(t, 10, 3)
	if _, err := s.db.Exec(`UPDATE results SET data = x'ff' WHERE id BETWEEN 2 AND 6`); err != nil {
		t.Fatal(err)
	}
	q := store.PageQuery{Since: pageStart, Limit: 2}
	if got := pageOf(s, q); !slices.Equal(got, []uint64{0, 6}) {
		t.Errorf("page = %v, want 0, 6", got)
	}
	q.Limit = 20
	if got := pageOf(s, q); !slices.Equal(got, []uint64{0, 6, 7, 8, 9}) {
		t.Errorf("all = %v", got)
	}
	// The last ones are those that can be decoded: an earlier result takes the
	// place of one that cannot.
	if _, err := s.db.Exec(`UPDATE results SET data = x'ff' WHERE id = 10`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		last, limit int
		since       time.Duration
		want        []uint64
	}{
		{1, 20, 0, []uint64{8}},
		{3, 20, 0, []uint64{6, 7, 8}},
		{4, 20, 0, []uint64{0, 6, 7, 8}},
		{9, 20, 0, []uint64{0, 6, 7, 8}},
		{4, 2, 0, []uint64{0, 6}},
		{3, 1, 0, []uint64{6}},
		{4, 20, time.Second, []uint64{6, 7, 8}},
		{1, 20, 9 * time.Second, nil},
	} {
		q := store.PageQuery{Since: pageStart.Add(tc.since), Last: tc.last, Limit: tc.limit}
		if got := pageOf(s, q); !slices.Equal(got, tc.want) {
			t.Errorf("last %d, limit %d, since %v = %v, want %v", tc.last, tc.limit, tc.since, got, tc.want)
		}
	}
}

// TestPageRestart: a page goes on where the one before ended when gotwampd has
// restarted, though the history in memory counts its results anew.
func TestPageRestart(t *testing.T) {
	s := pageStore(t, 10, 6)
	first := s.Page("alpha", store.PageQuery{Limit: 2})
	since := s.Page("alpha", store.PageQuery{Since: pageStart, Limit: 2})
	path := s.cfg.Path
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(Config{Path: path, Retention: -1, History: 6})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := pageOf(s, store.PageQuery{After: first[1].Position, Limit: 10}); !slices.Equal(got, []uint64{6, 7, 8, 9}) {
		t.Errorf("recent = %v, want 6 to 9", got)
	}
	if got := pageOf(s, store.PageQuery{Since: pageStart, After: since[1].Position, Limit: 10}); !slices.Equal(got, []uint64{2, 3, 4, 5, 6, 7, 8, 9}) {
		t.Errorf("since = %v, want 2 to 9", got)
	}
}

// TestPagePlan: the queries of a page follow the index: they neither read the
// whole table nor sort.
func TestPagePlan(t *testing.T) {
	s := pageStore(t, 1, 1)
	for q, args := range map[string][]any{pageQuery: {"alpha", 0, 0, 10}, lastQuery: {"alpha", 0, math.MaxInt64, math.MaxInt64, 10}} {
		rows, err := s.db.Query("EXPLAIN QUERY PLAN "+q, args...)
		if err != nil {
			t.Fatal(err)
		}
		var plan []string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			plan = append(plan, detail)
		}
		if err := rows.Close(); err != nil {
			t.Fatal(err)
		}
		if len(plan) != 1 || !strings.HasPrefix(plan[0], "SEARCH results USING INDEX results_by_session_time (session=? AND ") {
			t.Errorf("%s: %q", q, plan)
		}
	}
}

// BenchmarkPage reads a page of 1,000 from the start, the middle and the end
// of 50,000 summaries in the database.
func BenchmarkPage(b *testing.B) {
	const results = 50_000
	s := pageStore(b, results, 1)
	for name, first := range map[string]int{"first": 0, "middle": results / 2, "last": results - 1000} {
		q := store.PageQuery{Since: pageStart, Limit: 1000}
		if first > 0 {
			q.After = store.Position{Time: pageStart.Add(time.Duration(first-1) * time.Second).UnixNano(), ID: int64(first)}
		}
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if p := s.Page("alpha", q); len(p) != 1000 || p[0].Event.Summary.Sent != uint64(first) { //nolint:gosec // G115: small test values
					b.Fatalf("%d summaries", len(p))
				}
			}
		})
	}
}
