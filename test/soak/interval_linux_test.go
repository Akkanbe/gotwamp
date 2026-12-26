//go:build soak && linux

package soak

import (
	"encoding/csv"
	"fmt"
	"math"
	"os"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/stats"
	"github.com/Akkanbe/gotwamp/internal/store"
)

// minJudgedIntervals is how many intervals a session needs before its own
// p99 is held to the bound: below it, p99 rests on fewer than ten values.
const minJudgedIntervals = 1000

// intervalMeter is a result sink that measures the send-interval error of
// NFR-02 from the send times T1 of the answered packets. For two packets of
// a run with consecutive sequence numbers the error is the distance of
// T1(n+1) − T1(n) from the configured interval. Around a lost packet no
// interval is measured, since the time in between belongs to two.
//
//declscope:shared // TestSoak publishes to it and samples it
type intervalMeter struct {
	//declscope:private
	interval time.Duration
	// sessions is fixed once built.
	//
	//declscope:private
	sessions map[string]*sessionIntervals

	//declscope:private
	mu sync.Mutex
	// period holds the errors of every session since the last takePeriod.
	//
	//declscope:private
	period errorHistogram
}

// sessionIntervals is the state of one session.
type sessionIntervals struct {
	mu     sync.Mutex
	runID  string // of the last packet; empty before the first
	seq    uint32
	t1     time.Time
	total  errorHistogram
	gaps   uint64 // intervals not measured because of a missing reply
	kernel uint64 // packets whose T1 is a kernel transmit timestamp
	user   uint64
}

// newIntervalMeter measures the named sessions, which all send at interval.
//
//declscope:shared // TestSoak builds it from its sessions
func newIntervalMeter(interval time.Duration, names []string) *intervalMeter {
	m := &intervalMeter{interval: interval, sessions: make(map[string]*sessionIntervals, len(names))}
	for _, n := range names {
		m.sessions[n] = &sessionIntervals{}
	}
	return m
}

// Publish implements store.ResultSink.
func (m *intervalMeter) Publish(e store.Event) {
	if e.Kind != store.EventPacket {
		return
	}
	if k := e.Packet.Result.Kind; k != stats.KindAccepted && k != stats.KindLate {
		return
	}
	s := m.sessions[e.Session.Name]
	if s == nil {
		return
	}
	rec := e.Packet.Record
	s.mu.Lock()
	defer s.mu.Unlock()
	if e.Packet.T1FromKernel {
		s.kernel++
	} else {
		s.user++
	}
	if e.RunID == s.runID {
		step := int32(rec.SenderSeq - s.seq) // the sequence number may wrap
		if step <= 0 {
			return // reordered: its interval was given up as a gap
		}
		if step == 1 {
			dev := (rec.T1.Sub(s.t1) - m.interval).Abs()
			s.total.add(dev)
			m.mu.Lock()
			m.period.add(dev)
			m.mu.Unlock()
		} else {
			s.gaps += uint64(step)
		}
	}
	s.runID, s.seq, s.t1 = e.RunID, rec.SenderSeq, rec.T1
}

// takePeriod returns the errors of every session since the last call.
//
//declscope:shared // TestSoak puts them into each sample
func (m *intervalMeter) takePeriod() errorHistogram {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.period
	m.period = errorHistogram{}
	return p
}

// sessionReport is the result of one session.
type sessionReport struct {
	name   string
	errors errorHistogram
	gaps   uint64
}

// reports returns the sessions, the largest p99 first.
func (m *intervalMeter) reports() (out []sessionReport, kernel, user uint64) {
	for name, s := range m.sessions {
		s.mu.Lock()
		out = append(out, sessionReport{name: name, errors: s.total, gaps: s.gaps})
		kernel += s.kernel
		user += s.user
		s.mu.Unlock()
	}
	slices.SortFunc(out, func(a, b sessionReport) int {
		if d := b.errors.quantile(0.99) - a.errors.quantile(0.99); d != 0 {
			return int(d)
		}
		return int(b.errors.max - a.errors.max)
	})
	return out, kernel, user
}

// writeSessions replaces the per-session CSV file at path. It goes through a
// temporary file, so that an interrupted run leaves a whole one.
//
//declscope:shared // TestSoak calls it at each sample
func (m *intervalMeter) writeSessions(path string) error {
	reports, _, _ := m.reports()
	slices.SortFunc(reports, func(a, b sessionReport) int {
		if a.name < b.name {
			return -1
		}
		return 1
	})
	f, err := os.Create(path + ".tmp")
	if err != nil {
		return fmt.Errorf("interval csv: %w", err)
	}
	defer f.Close()
	w := csv.NewWriter(f)
	_ = w.Write(append([]string{"session", "gaps"}, errorColumns...))
	for _, r := range reports {
		_ = w.Write(append([]string{r.name, strconv.FormatUint(r.gaps, 10)}, r.errors.csv()...))
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return fmt.Errorf("interval csv: %w", err)
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return fmt.Errorf("interval csv: %w", err)
	}
	return nil
}

// report logs the errors of the whole run and of the worst sessions. With
// limit above zero it fails the test when the p99 of all sessions together,
// or of one session with enough intervals, reaches limit.
//
//declscope:shared // TestSoak ends with it
func (m *intervalMeter) report(t *testing.T, limit time.Duration) {
	t.Helper()
	const worst = 10
	reports, kernel, user := m.reports()
	var all errorHistogram
	var gaps uint64
	for _, r := range reports {
		all.merge(&r.errors)
		gaps += r.gaps
	}
	t.Logf("send-interval error against %v, all sessions: %v; %d intervals not measured (missing replies); T1 from the kernel for %d packets, from user space for %d",
		m.interval, &all, gaps, kernel, user)
	for i, r := range reports {
		if i == worst {
			t.Logf("  … %d more sessions with a smaller p99", len(reports)-worst)
			break
		}
		t.Logf("  %s: %v", r.name, &r.errors)
	}
	if limit <= 0 {
		return
	}
	if all.count == 0 {
		t.Error("no send interval was measured")
	}
	if p := all.quantile(0.99); p >= limit {
		t.Errorf("send-interval error p99 %v over all sessions, not below %v (NFR-02)", p, limit)
	}
	above, judged := 0, 0
	for _, r := range reports {
		if r.errors.count < minJudgedIntervals {
			continue
		}
		judged++
		if r.errors.quantile(0.99) >= limit {
			above++
		}
	}
	if above > 0 {
		t.Errorf("send-interval error p99 not below %v in %d of the %d sessions with at least %d intervals (NFR-02)",
			limit, above, judged, minJudgedIntervals)
	}
}

func TestIntervalMeter(t *testing.T) {
	const interval = 100 * time.Millisecond
	m := newIntervalMeter(interval, []string{"a", "b"})
	t0 := time.Unix(1_800_000_000, 0)
	info := &store.SessionInfo{Name: "a"}
	packet := func(run string, seq uint32, at time.Duration, kind stats.Kind) {
		e := store.Event{Kind: store.EventPacket, Session: info, RunID: run}
		e.Packet.Record.SenderSeq, e.Packet.Record.T1, e.Packet.Result.Kind = seq, t0.Add(at), kind
		m.Publish(e)
	}
	packet("1", math.MaxUint32, 0, stats.KindAccepted)
	packet("1", 0, interval+time.Millisecond, stats.KindAccepted)        // +1ms, across the wrap
	packet("1", 0, 9*interval, stats.KindDupForward)                     // ignored
	packet("1", 1, 2*interval, stats.KindAccepted)                       // −1ms
	packet("1", 4, 5*interval+time.Millisecond, stats.KindAccepted)      // two lost: no interval
	packet("1", 3, 4*interval, stats.KindAccepted)                       // reordered: ignored
	packet("1", 5, 6*interval+3*time.Millisecond, stats.KindLate)        // +2ms
	packet("2", 6, 50*interval, stats.KindAccepted)                      // another run: no interval
	packet("2", 7, 51*interval+4*time.Millisecond, stats.KindDupReverse) // ignored
	packet("2", 7, 51*interval, stats.KindAccepted)                      // 0

	reports, _, user := m.reports()
	a := reports[0]
	if a.name != "a" || a.errors.count != 4 || a.gaps != 3 || user != 8 {
		t.Fatalf("session %s: %d intervals, %d gaps, %d packets; want a, 4, 3, 8", a.name, a.errors.count, a.gaps, user)
	}
	if a.errors.mean() != time.Millisecond || a.errors.max != 2*time.Millisecond || a.errors.quantile(1) != 2*time.Millisecond {
		t.Errorf("errors %v; want mean 1ms, max 2ms", &a.errors)
	}
	if p := m.takePeriod(); p.count != 4 {
		t.Errorf("period holds %d intervals, want 4", p.count)
	}
	if p := m.takePeriod(); p.count != 0 {
		t.Errorf("next period holds %d intervals, want 0", p.count)
	}
}
