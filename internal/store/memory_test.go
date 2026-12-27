package store

import (
	"slices"
	"strconv"
	"testing"
	"time"
	"unsafe"

	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/stats"
)

var (
	t0    = time.Date(2026, 10, 4, 12, 0, 0, 0, time.UTC)
	alpha = &SessionInfo{Name: "alpha", Target: "192.0.2.10", Mode: "light"}
	beta  = &SessionInfo{Name: "beta", Target: "192.0.2.11", Mode: "full"}
	adhoc = &SessionInfo{Target: "192.0.2.12", Mode: "light"}
)

func summaryAt(info *SessionInfo, i int) Event {
	return Event{
		Kind: EventRunSummary, Time: t0.Add(time.Duration(i) * time.Minute), Session: info,
		RunID: "run", Summary: &sender.Summary{Summary: stats.Summary{Sent: uint64(i)}},
	}
}

func sents(events []Event) []uint64 {
	var out []uint64
	for _, e := range events {
		out = append(out, e.Summary.Sent)
	}
	return out
}

func TestHistory(t *testing.T) {
	m := NewMemory(3, 0)
	for i := range 5 {
		m.Publish(summaryAt(alpha, i))
	}
	m.Publish(Event{Kind: EventRunError, Time: t0, Session: beta, Error: &RunError{Stage: "connect"}})
	m.Publish(summaryAt(adhoc, 9))
	m.Publish(Event{Kind: EventRunSkipped, Time: t0, Session: alpha})

	if got := sents(m.Recent("alpha", 0)); !slices.Equal(got, []uint64{2, 3, 4}) {
		t.Errorf("Recent(all) = %v", got)
	}
	if got := sents(m.Recent("alpha", 2)); !slices.Equal(got, []uint64{3, 4}) {
		t.Errorf("Recent(2) = %v", got)
	}
	if got := sents(m.Recent("alpha", 10)); len(got) != 3 {
		t.Errorf("Recent(10) = %v", got)
	}
	if got := sents(m.Range("alpha", t0.Add(3*time.Minute), t0.Add(4*time.Minute))); !slices.Equal(got, []uint64{3}) {
		t.Errorf("Range = %v", got)
	}
	if got := m.Recent("beta", 0); len(got) != 1 || got[0].Error.Stage != "connect" {
		t.Errorf("beta = %+v", got)
	}
	if got := m.Sessions(); !slices.Equal(got, []string{"alpha", "beta"}) {
		t.Errorf("Sessions = %v (ad hoc results are not kept)", got)
	}
	m.Delete("alpha")
	if m.Recent("alpha", 0) != nil || m.Range("alpha", t0, t0.Add(time.Hour)) != nil || m.Packets("alpha") != nil {
		t.Error("alpha still has results after Delete")
	}

	small := NewMemory(0, 0)
	if small.history != defaultHistory || small.maxPackets != defaultMaxPackets {
		t.Errorf("defaults %d %d", small.history, small.maxPackets)
	}
}

func packetEvent(run string, window int, seq uint32) Event {
	return Event{
		Kind: EventPacket, Session: alpha, RunID: run,
		Packet: sender.PacketResult{Window: window, Record: stats.PacketRecord{SenderSeq: seq}},
	}
}

func TestPacketSample(t *testing.T) {
	if size := unsafe.Sizeof(PacketSample{}); size > 64 {
		t.Errorf("PacketSample is %d octets, more than SPEC §9.4 plans", size)
	}
	p := sender.PacketResult{
		Window: 2,
		Record: stats.PacketRecord{
			SenderSeq: 7, ReflectorSeq: 6, T4: t0, SenderTTL: 250, ReplyTTL: 60, DSCPECN: 46<<2 | 1, HasDSCPECN: true,
		},
		Result: stats.Result{
			Kind: stats.KindDupForward, Reordered: true,
			Metrics: stats.Metrics{RTT: time.Millisecond, Forward: 2, Reverse: 3, ReflectorDelay: 4, OWDValid: true, DelayUsable: true},
		},
		T1FromKernel: true,
	}
	want := PacketSample{
		T4: t0.UnixNano(), RTT: time.Millisecond, Forward: 2, Reverse: 3, ReflectorDelay: 4,
		Seq: 7, ReflectorSeq: 6, Window: 2, Kind: uint8(stats.KindDupForward), SenderTTL: 250, ReplyTTL: 60,
		Flags:   packetOWDValid | packetReordered | packetT1FromKernel | packetDelayUsable | packetDSCPECN,
		DSCPECN: 46<<2 | 1,
	}
	if got := sampleOf(p); got != want {
		t.Errorf("sampleOf = %+v", got)
	}
	// Back to a PacketResult: everything the sample keeps survives.
	back := want.Result()
	if !back.Record.T4.Equal(t0) || back.Record.T4.Location() != time.UTC {
		t.Errorf("T4 %v (time.Local %t), want %v in time.UTC", back.Record.T4, back.Record.T4.Location() == time.Local, t0)
	}
	back.Record.T4 = p.Record.T4
	if back != p {
		t.Errorf("Result =\n %+v\nwant\n %+v", back, p)
	}
	if l, ok := want.Lost(); ok {
		t.Errorf("Lost of a reply = %+v", l)
	}
	lost := sender.LostPacket{Window: 3, Seq: 9, T1: t0}
	if l, ok := lostSampleOf(lost).Lost(); !ok || l != lost {
		t.Errorf("Lost = %+v, %t, want %+v", l, ok, lost)
	}
}

// TestWatchSessions: a watch of several sessions takes the events of those
// alone: the others neither fill its buffer nor count as dropped (B31). Its
// buffer does not grow with every name, since it is allocated at once.
func TestWatchSessions(t *testing.T) {
	m := NewMemory(10, 10)
	w := m.Watch(WatchOptions{Sessions: []string{"a", "b", "a"}, Buffer: 2})
	defer w.Close()
	for _, name := range []string{"c", "c", "a", "b"} {
		m.Publish(Event{Kind: EventRunSkipped, Time: time.Now(), Session: &SessionInfo{Name: name}})
	}
	if a, b := (<-w.C()).Session.Name, (<-w.C()).Session.Name; a != "a" || b != "b" || w.Dropped() != 0 {
		t.Errorf("got %q and %q, dropped %d", a, b, w.Dropped())
	}

	names := make([]string, 1024)
	for i := range names {
		names[i] = "s" + strconv.Itoa(i)
	}
	for n, want := range map[int]int{0: 256, 1: 256, 3: 768, 16: 4096, 1024: 4096} {
		w := m.Watch(WatchOptions{Sessions: names[:n]})
		if got := cap(w.C()); got != want {
			t.Errorf("a watch of %d sessions buffers %d events, want %d", n, got, want)
		}
		w.Close()
	}
}

func TestWatch(t *testing.T) {
	m := NewMemory(0, 0)
	all := m.Watch(WatchOptions{Packets: true, Buffer: 10})
	onlyAlpha := m.Watch(WatchOptions{Sessions: []string{"alpha"}})
	tiny := m.Watch(WatchOptions{Buffer: 1})

	m.Publish(summaryAt(alpha, 1))
	m.Publish(packetEvent("r", 0, 1))
	m.Publish(Event{Kind: EventLost, Session: alpha})
	m.Publish(summaryAt(beta, 2))
	m.Publish(summaryAt(adhoc, 3))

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
	m.Publish(summaryAt(alpha, 4))
	if len(onlyAlpha.C()) != 1 {
		t.Error("other watchers stopped receiving")
	}
	if onlyAlpha.opts.Buffer != defaultWatchBuffer {
		t.Errorf("default buffer %d", onlyAlpha.opts.Buffer)
	}
}

// TestStoredResultSize keeps the history entry small: with result_history
// entries per session it decides the memory of a daemon with many sessions
// (SPEC §12.1). An Event is over four times this size.
func TestStoredResultSize(t *testing.T) {
	const limit = 96
	if got := unsafe.Sizeof(storedResult{}); got > limit {
		t.Errorf("a history entry takes %d octets, want at most %d", got, limit)
	}
}

// BenchmarkPublishDuringPackets is a publisher while another session's full
// set of per-packet records is being read.
func BenchmarkPublishDuringPackets(b *testing.B) {
	const samples = 100_000
	m := NewMemory(0, samples)
	info := &SessionInfo{Name: "read"}
	for i := range samples + samples/2 {
		e := packetEvent("r", 0, uint32(i))
		e.Session = info
		m.Publish(e)
	}
	m.Publish(Event{Kind: EventRunSummary, Session: info, RunID: "r", Summary: &sender.Summary{}})
	if n := len(m.Packets("read")); n != samples {
		b.Fatalf("%d records, want %d", n, samples)
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				m.Packets("read")
			}
		}
	}()
	e := summaryAt(&SessionInfo{Name: "published"}, 1)
	b.ReportAllocs()
	for b.Loop() {
		m.Publish(e)
	}
	close(stop)
	<-done
}

// BenchmarkPackets reads the full set of per-packet records of a session.
func BenchmarkPackets(b *testing.B) {
	const samples = 100_000
	m := NewMemory(0, samples)
	for i := range samples + samples/2 {
		m.Publish(packetEvent("r", 0, uint32(i)))
	}
	e := packetEvent("r", 0, 0)
	m.Publish(Event{Kind: EventRunSummary, Session: e.Session, RunID: "r", Summary: &sender.Summary{}})
	b.ReportAllocs()
	for b.Loop() {
		if n := len(m.Packets(e.Session.Name)); n != samples {
			b.Fatalf("%d records, want %d", n, samples)
		}
	}
}
