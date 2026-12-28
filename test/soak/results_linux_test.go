//go:build soak && linux

package soak

import (
	"flag"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Akkanbe/gotwamp/internal/schedule"
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/stats"
	"github.com/Akkanbe/gotwamp/internal/store"
)

var flagMinResults = flag.Float64("soak.min-results", 0.99, "smallest acceptable share of the results and of the packets that are due in each session")

// resultMeter is a result sink that counts what each session measured, so
// that a run in which sessions stop measuring cannot pass for one without
// loss.
type resultMeter struct {
	start  time.Time
	window time.Duration
	mu     sync.Mutex
	// elapsed is how long the sessions ran, once stop has been called.
	elapsed  time.Duration
	sessions map[string]*sessionResults
}

// sessionResults is what one session measured.
type sessionResults struct {
	perResult int // packets that a complete run or window sends

	complete, aborted, skipped int
	sent                       uint64
	last                       time.Duration // when the last complete result came; 0 before the first
	gap                        time.Duration // longest time before a complete result without another
}

// newResultMeter counts the results of sessions, which each have one per
// window and start now.
//
//declscope:shared // TestSoak builds it from its sessions
func newResultMeter(sessions []schedule.SessionSpec, window time.Duration) *resultMeter {
	m := &resultMeter{start: time.Now(), window: window, sessions: make(map[string]*sessionResults, len(sessions))}
	for _, s := range sessions {
		n := int(window / s.Test.Interval)
		if s.Schedule.Type == schedule.Periodic {
			n = int(s.Test.Count)
		}
		m.sessions[s.Name] = &sessionResults{perResult: n}
	}
	return m
}

// Publish implements store.ResultSink.
func (m *resultMeter) Publish(e store.Event) {
	if e.Kind != store.EventRunSummary && e.Kind != store.EventWindowSummary && e.Kind != store.EventRunSkipped {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[e.Session.Name]
	switch {
	case s == nil || m.elapsed > 0:
	case e.Kind == store.EventRunSkipped:
		s.skipped++
	case e.Summary.Aborted:
		s.aborted++
	default:
		s.complete++
		s.sent += e.Summary.Sent
		now := time.Since(m.start)
		s.gap = max(s.gap, now-s.last)
		s.last = now
	}
}

// stop ends the count. It is called before the sessions are stopped, which
// aborts the runs under way.
//
//declscope:shared // TestSoak calls it before it stops the sessions
func (m *resultMeter) stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.elapsed = time.Since(m.start)
}

// report fails the test for each session that did not measure as it should.
//
//declscope:shared // TestSoak ends with it
func (m *resultMeter) report(t *testing.T) {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	t.Logf("each session had to complete at least %.0f%% of %d results", *flagMinResults*100, m.due())
	const listed = 10
	bad := 0
	for name, s := range m.sessions {
		wrong := m.judge(s)
		if len(wrong) == 0 {
			continue
		}
		if bad++; bad <= listed {
			t.Errorf("%s: %s", name, strings.Join(wrong, "; "))
		}
	}
	if bad > listed {
		t.Errorf("%d of %d sessions did not measure as they should", bad, len(m.sessions))
	}
}

// first is when each session has completed its first result at the latest. The
// first run ends within two windows, as it starts within one; the first window
// of a continuous session starts within a second and is reported up to a
// quarter of a window after its end (specs).
func (m *resultMeter) first() time.Duration {
	return max(2*m.window, m.window*5/4+2*time.Second)
}

// due is how many results each session has completed by now if nothing went
// wrong.
func (m *resultMeter) due() int {
	first := m.first()
	if m.elapsed < first {
		return 0
	}
	return int((m.elapsed-first)/m.window) + 1
}

// judge returns what is wrong with the results of s.
func (m *resultMeter) judge(s *sessionResults) (wrong []string) {
	due := m.due()
	if packets := due * s.perResult; float64(s.complete) < *flagMinResults*float64(due) || float64(s.sent) < *flagMinResults*float64(packets) {
		wrong = append(wrong, fmt.Sprintf("%d results with %d packets, of %d with %d that were due", s.complete, s.sent, due, packets))
	}
	// The share above allows for a quarter of an hour of a day.
	if silent := max(s.gap, m.elapsed-s.last); silent > max(3*m.window, m.first()) {
		wrong = append(wrong, fmt.Sprintf("no result for %v", silent.Round(time.Second)))
	}
	if s.skipped > 0 {
		wrong = append(wrong, fmt.Sprintf("%d runs skipped", s.skipped))
	}
	if s.aborted > 0 {
		wrong = append(wrong, fmt.Sprintf("%d results aborted before the end", s.aborted))
	}
	return wrong
}

// TestResultMeter: a session that does not measure for a few windows is seen,
// also in a day-long run where the share allows for some.
func TestResultMeter(t *testing.T) {
	const window = 10 * time.Second
	spec := schedule.SessionSpec{Name: "a", Schedule: schedule.Schedule{Type: schedule.Periodic}, Test: sender.Config{Count: 65, Interval: time.Second / 10}}
	publish := func(m *resultMeter, kind store.EventKind, sum sender.Summary) {
		m.Publish(store.Event{Kind: kind, Session: &store.SessionInfo{Name: "a"}, Summary: &sum})
	}
	none := func(int) bool { return false }
	between := func(from, to int) func(int) bool { return func(i int) bool { return from <= i && i <= to } }
	for _, tt := range []struct {
		name             string
		elapsed          time.Duration
		packets          uint64         // of each result
		missing          func(int) bool // whether no result comes after so many windows; the first is due after two
		aborted, skipped int
		want             string // "" when the session is as it should be
	}{
		{"a minute", time.Minute, 65, none, 0, 0, ""},
		{"a result missing", time.Minute, 65, between(4, 4), 0, 0, "4 results with 260 packets, of 5 with 325 that were due"},
		{"packets missing", time.Minute, 60, none, 0, 0, "5 results with 300 packets"},
		{"too short for a result", window, 65, none, 0, 0, ""},
		{"a day with some missing", 24 * time.Hour, 65, func(i int) bool { return i%200 == 0 }, 0, 0, ""},
		{"two in a row missing", 24 * time.Hour, 65, between(4000, 4001), 0, 0, ""},
		{"three in a row missing", 24 * time.Hour, 65, between(4000, 4002), 0, 0, "no result for 40s"},
		{"started late", 24 * time.Hour, 65, between(0, 3), 0, 0, "no result for 40s"},
		{"stopped after the first window", 24 * time.Hour, 65, between(3, 8640), 0, 0, "no result for 23h59m40s"},
		{"stopped near the end of a day", 24 * time.Hour, 65, between(8637, 8640), 0, 0, "no result for 40s"},
		{"a run skipped", 24 * time.Hour, 65, none, 0, 1, "1 runs skipped"},
		{"a window aborted", 24 * time.Hour, 65, none, 1, 0, "1 results aborted before the end"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newResultMeter([]schedule.SessionSpec{spec}, window)
				for i := 1; i <= int(tt.elapsed/window); i++ {
					time.Sleep(window)
					if i >= 2 && !tt.missing(i) {
						publish(m, store.EventRunSummary, sender.Summary{Summary: stats.Summary{Sent: tt.packets}})
					}
				}
				for range tt.aborted {
					publish(m, store.EventWindowSummary, sender.Summary{Aborted: true})
				}
				for range tt.skipped {
					publish(m, store.EventRunSkipped, sender.Summary{})
				}
				m.stop()
				publish(m, store.EventRunSummary, sender.Summary{Aborted: true}) // the shutdown aborts what is under way
				got := strings.Join(m.judge(m.sessions["a"]), "; ")
				if (tt.want == "") != (got == "") || !strings.Contains(got, tt.want) {
					t.Errorf("wrong: %q, want %q", got, tt.want)
				}
			})
		})
	}
}
