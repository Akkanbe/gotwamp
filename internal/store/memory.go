package store

import (
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/stats"
)

// Defaults of SPEC Appendix A.
const (
	// defaultHistory is result_history: the summaries kept per session.
	defaultHistory = 1440
	// defaultMaxPackets is max_samples_per_run: the per-packet records kept
	// of a run or window.
	defaultMaxPackets = 100_000
	// defaultWatchBuffer is the event buffer of a Watcher, for each session
	// it names up to maxBufferedSessions of them: the buffer is allocated
	// with the Watcher, which a client that only reads may ask for.
	defaultWatchBuffer  = 256
	maxBufferedSessions = 16
)

// Store is the query side of a result store. A persistent implementation
// can replace Memory behind it (SPEC §13).
//
// A store keeps the instant of each time, not its Location or monotonic
// reading. Events still held in memory, those of Memory and those a
// persistent store has not yet had to read back, carry the times they were
// published with. The times read back from a database, and the T4 of a
// PacketSample, are in UTC, whatever the time zone of the host. Compare
// times with Equal, Before or UnixNano, not by their Location.
type Store interface {
	ResultSink
	// Recent returns up to n of the latest summaries and run errors of
	// session, oldest first. n ≤ 0 returns all of them.
	Recent(session string, n int) []Event
	// Range returns the summaries and run errors of session whose Time is
	// in [from, to), oldest first.
	Range(session string, from, to time.Time) []Event
	// Packets returns the per-packet records, replies and lost packets, of
	// the run or window of the latest summary that Recent returns for
	// session, in the order they were decided. They change with that summary
	// only: the records of a run or window under way are not returned yet,
	// and those of one that ends without a summary never are. There are none
	// without a summary in the history, and none for a summary read back from
	// a database, which does not keep them.
	Packets(session string) []PacketSample
	// Sessions returns the names of the sessions with results, sorted.
	Sessions() []string
	// Delete forgets every result of session.
	Delete(session string)
	// Watch subscribes to new events.
	Watch(opts WatchOptions) *Watcher
}

// Memory is the in-memory Store. Its methods are safe for concurrent use.
// Summaries of ad hoc measurements (empty session name) are not kept, but
// watchers see them.
type Memory struct {
	history    int
	maxPackets int

	mu       sync.Mutex
	sessions map[string]*sessionResults
	watchers map[*Watcher]struct{}
}

// sessionResults is the history of one session.
type sessionResults struct {
	// ring holds the summaries and errors; next is where the next one goes.
	ring []storedResult
	next int
	full bool
	// latest is the latest summary in ring, nil when it has none, and
	// records are the per-packet records of its run or window, which do not
	// change any more.
	latest  *sender.Summary
	records packetRing
	// open holds the records of the windows of openRun that have no summary
	// yet: one in a periodic run, and in a continuous one several while the
	// replies of earlier windows are awaited.
	open    []openWindow
	openRun string
}

// openWindow holds the records of a run or window without a summary yet.
type openWindow struct {
	window  int
	records packetRing
}

// packetRing holds the latest per-packet records of a run or window; next
// is where the next one goes once it is full.
type packetRing struct {
	samples []PacketSample
	next    int
}

// NewMemory returns a Memory keeping history summaries per session and
// maxPackets per-packet records of a run or window. Values ≤ 0 select
// 1440 and 100,000 (SPEC appendix A).
func NewMemory(history, maxPackets int) *Memory {
	if history <= 0 {
		history = defaultHistory
	}
	if maxPackets <= 0 {
		maxPackets = defaultMaxPackets
	}
	return &Memory{
		history:    history,
		maxPackets: maxPackets,
		sessions:   make(map[string]*sessionResults),
		watchers:   make(map[*Watcher]struct{}),
	}
}

// Publish stores e and passes it to the watchers. The Summary and Error
// it points to must not be modified afterwards.
func (m *Memory) Publish(e Event) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if name := e.Session.Name; name != "" {
		switch e.Kind {
		case EventRunSummary, EventWindowSummary, EventRunError:
			m.results(name).add(e, m.history)
		case EventPacket:
			m.results(name).record(e.RunID, sampleOf(e.Packet), m.maxPackets)
		case EventLost:
			m.results(name).record(e.RunID, lostSampleOf(e.Lost), m.maxPackets)
		case EventRunSkipped:
			// No result: for the watchers only.
		}
	}
	for w := range m.watchers {
		w.offer(e)
	}
}

func (m *Memory) results(name string) *sessionResults {
	r := m.sessions[name]
	if r == nil {
		r = &sessionResults{}
		m.sessions[name] = r
	}
	return r
}

// storedResult is what the history keeps of a summary or run error: an
// Event without its per-packet fields, which take three quarters of it and
// are never set on these kinds. With result_history entries per session,
// that is what the memory of a daemon with many sessions comes down to
// (SPEC §12.1).
type storedResult struct {
	kind    EventKind
	time    time.Time
	session *SessionInfo
	runID   string
	sid     []byte
	summary *sender.Summary
	err     *RunError
}

func (s storedResult) event() Event {
	return Event{Kind: s.kind, Time: s.time, Session: s.session, RunID: s.runID, SID: s.sid, Summary: s.summary, Error: s.err}
}

func (r *sessionResults) add(e Event, history int) {
	if e.Summary != nil {
		r.settle(e.RunID, e.Summary)
	} else {
		// The run is over: what it left open never gets a summary.
		r.open = nil
	}
	s := storedResult{kind: e.Kind, time: e.Time, session: e.Session, runID: e.RunID, sid: e.SID, summary: e.Summary, err: e.Error}
	if len(r.ring) < history {
		r.ring = append(r.ring, s)
		return
	}
	if r.latest != nil && r.ring[r.next].summary == r.latest {
		// Run errors fill the history: the records go with their summary.
		r.latest, r.records = nil, packetRing{}
	}
	r.ring[r.next] = s
	r.next = (r.next + 1) % history
	r.full = true
}

// settle makes sum the latest summary, and the records of its run or window,
// possibly none, the ones the store shows.
func (r *sessionResults) settle(run string, sum *sender.Summary) {
	r.latest, r.records = sum, packetRing{}
	r.enter(run)
	if i := r.openIndex(sum.Window); i >= 0 {
		r.records = r.open[i].records
		r.open = slices.Delete(r.open, i, i+1)
	}
}

// record adds a record to the open window it belongs to, which keeps the
// latest limit of them.
func (r *sessionResults) record(run string, p PacketSample, limit int) {
	r.enter(run)
	i := r.openIndex(int(p.Window))
	if i < 0 {
		i = len(r.open)
		r.open = append(r.open, openWindow{window: int(p.Window)})
	}
	r.open[i].records.add(p, limit)
}

// enter drops what another run left open. The runs of a session follow one
// another, so that run is over.
func (r *sessionResults) enter(run string) {
	if run != r.openRun {
		r.open, r.openRun = nil, run
	}
}

func (r *sessionResults) openIndex(window int) int {
	return slices.IndexFunc(r.open, func(o openWindow) bool { return o.window == window })
}

func (r *packetRing) add(p PacketSample, limit int) {
	if len(r.samples) < limit {
		r.samples = append(r.samples, p)
		return
	}
	r.samples[r.next] = p
	r.next = (r.next + 1) % limit
}

// ordered returns a copy of the records, oldest first.
func (r *packetRing) ordered() []PacketSample {
	return slices.Concat(r.samples[r.next:], r.samples[:r.next])
}

// last returns the last n results of the ring, all of them when n is 0 or
// less, oldest first.
func (r *sessionResults) last(n int) []Event {
	if len(r.ring) == 0 {
		return nil
	}
	if n <= 0 || n > len(r.ring) {
		n = len(r.ring)
	}
	out := make([]Event, 0, n)
	start := 0
	if r.full {
		start = r.next
	}
	for i := len(r.ring) - n; i < len(r.ring); i++ {
		out = append(out, r.ring[(start+i)%len(r.ring)].event())
	}
	return out
}

// PacketSample is the record the store keeps of one reply or lost packet: 64
// octets rather than the 280 of sender.PacketResult, so that
// max_samples_per_run records of a session stay within the 64 octets each of
// SPEC §9.4. Lost tells the two apart and turns the record of a lost packet
// back into a sender.LostPacket, and Result that of a reply into a
// sender.PacketResult.
type PacketSample struct {
	// T4 is the receive time in Unix nanoseconds; the send time T1 of a lost
	// packet.
	T4 int64
	// RTT, Forward, Reverse and ReflectorDelay are the delays; zero when
	// DelayUsable is clear.
	RTT, Forward, Reverse, ReflectorDelay time.Duration
	// Seq and ReflectorSeq are the sequence numbers.
	Seq, ReflectorSeq uint32
	// Window is the window of the packet.
	Window int32
	// Kind classifies the reply: a stats.Kind, or kindLost for a lost packet.
	Kind uint8
	// SenderTTL and ReplyTTL are the TTLs (0: unknown).
	SenderTTL, ReplyTTL uint8
	// Flags holds the packetOWDValid, packetReordered, packetT1FromKernel,
	// packetDelayUsable and packetDSCPECN bits; Result reads them.
	Flags uint8
	// DSCPECN is the S-DSCP-ECN octet of the reply (RFC 7750), valid with
	// packetDSCPECN.
	DSCPECN uint8
}

// Bits of PacketSample.Flags.
const (
	packetOWDValid uint8 = 1 << iota
	packetReordered
	packetT1FromKernel
	packetDelayUsable
	packetDSCPECN
)

// kindLost is the Kind of the record of a lost packet, which is no kind of
// reply: no stats.Kind has this value.
const kindLost = math.MaxUint8

func lostSampleOf(l sender.LostPacket) PacketSample {
	return PacketSample{T4: l.T1.UnixNano(), Seq: l.Seq, Window: int32(l.Window), Kind: kindLost} //nolint:gosec // G115: windows of a run fit
}

// Lost returns the sender.LostPacket the sample was made from, with T1 in
// UTC, and reports whether it was: false for the sample of a reply.
func (p PacketSample) Lost() (sender.LostPacket, bool) {
	if p.Kind != kindLost {
		return sender.LostPacket{}, false
	}
	return sender.LostPacket{Window: int(p.Window), Seq: p.Seq, T1: time.Unix(0, p.T4).UTC()}, true
}

func sampleOf(p sender.PacketResult) PacketSample {
	m := p.Result.Metrics
	s := PacketSample{
		T4: p.Record.T4.UnixNano(), RTT: m.RTT, Forward: m.Forward, Reverse: m.Reverse, ReflectorDelay: m.ReflectorDelay,
		Seq: p.Record.SenderSeq, ReflectorSeq: p.Record.ReflectorSeq, Window: int32(p.Window), //nolint:gosec // G115: windows of a run fit
		Kind:      uint8(p.Result.Kind), //nolint:gosec // G115: a handful of kinds
		SenderTTL: p.Record.SenderTTL, ReplyTTL: p.Record.ReplyTTL, DSCPECN: p.Record.DSCPECN,
	}
	for _, f := range []struct {
		on  bool
		bit uint8
	}{
		{m.OWDValid, packetOWDValid},
		{p.Result.Reordered, packetReordered},
		{p.T1FromKernel, packetT1FromKernel},
		{m.DelayUsable, packetDelayUsable},
		{p.Record.HasDSCPECN, packetDSCPECN},
	} {
		if f.on {
			s.Flags |= f.bit
		}
	}
	return s
}

// Result returns the sender.PacketResult the sample of a reply was made
// from, with what the sample keeps: the sequence numbers, T4, the TTLs, the
// DSCP and ECN, the delays and flags, with T4 in UTC. T1–T3, the Error
// Estimates, the clock offset and the hop counts are not kept and come back
// zero.
func (p PacketSample) Result() sender.PacketResult {
	has := func(bit uint8) bool { return p.Flags&bit != 0 }
	return sender.PacketResult{
		Window: int(p.Window),
		Record: stats.PacketRecord{
			SenderSeq: p.Seq, ReflectorSeq: p.ReflectorSeq, T4: time.Unix(0, p.T4).UTC(),
			SenderTTL: p.SenderTTL, ReplyTTL: p.ReplyTTL, DSCPECN: p.DSCPECN, HasDSCPECN: has(packetDSCPECN),
		},
		Result: stats.Result{
			Kind: stats.Kind(p.Kind),
			Metrics: stats.Metrics{
				RTT: p.RTT, Forward: p.Forward, Reverse: p.Reverse, ReflectorDelay: p.ReflectorDelay,
				OWDValid: has(packetOWDValid), DelayUsable: has(packetDelayUsable),
			},
			Reordered: has(packetReordered),
		},
		T1FromKernel: has(packetT1FromKernel),
	}
}

// Recent implements Store.
func (m *Memory) Recent(session string, n int) []Event {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.sessions[session]
	if r == nil {
		return nil
	}
	return r.last(n)
}

// Range implements Store.
func (m *Memory) Range(session string, from, to time.Time) []Event {
	// Work on a snapshot so sorting does not block publishers. Match
	// SQLite's time order, preserving publication order for ties.
	var out []Event
	for _, e := range m.Recent(session, 0) {
		at := e.Time.Round(0)
		if !at.Before(from) && at.Before(to) {
			out = append(out, e)
		}
	}
	slices.SortStableFunc(out, func(a, b Event) int {
		return a.Time.Round(0).Compare(b.Time.Round(0))
	})
	return out
}

// Packets implements Store.
func (m *Memory) Packets(session string) []PacketSample {
	// Copy the records, up to 6 MB of them, without blocking publishers.
	records := m.settled(session)
	return records.ordered()
}

// settled returns the records of the latest summary of session.
func (m *Memory) settled(session string) packetRing {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.sessions[session]; r != nil {
		return r.records
	}
	return packetRing{}
}

// Sessions implements Store.
func (m *Memory) Sessions() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	names := make([]string, 0, len(m.sessions))
	for name := range m.sessions {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// Delete implements Store.
func (m *Memory) Delete(session string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.sessions, session)
}

// WatchOptions selects the events of a Watcher.
type WatchOptions struct {
	// Sessions limits the events to those of these sessions; empty means
	// every session, ad hoc measurements included.
	Sessions []string
	// Packets adds the EventPacket and EventLost events.
	Packets bool
	// Buffer is the channel capacity; ≤ 0 means 256 for each of Sessions, up
	// to 16 of them.
	Buffer int
}

// Watcher receives new events. Events that find its channel full are
// dropped and counted, so that a slow subscriber never holds up a run.
type Watcher struct {
	m        *Memory
	opts     WatchOptions
	sessions map[string]struct{} // opts.Sessions; nil for every session
	c        chan Event
	dropped  atomic.Uint64
	closed   bool
}

// Watch implements Store.
func (m *Memory) Watch(opts WatchOptions) *Watcher {
	if opts.Buffer <= 0 {
		opts.Buffer = defaultWatchBuffer * min(max(len(opts.Sessions), 1), maxBufferedSessions)
	}
	w := &Watcher{m: m, opts: opts, c: make(chan Event, opts.Buffer)}
	if len(opts.Sessions) > 0 {
		w.sessions = make(map[string]struct{}, len(opts.Sessions))
		for _, name := range opts.Sessions {
			w.sessions[name] = struct{}{}
		}
	}
	m.mu.Lock()
	m.watchers[w] = struct{}{}
	m.mu.Unlock()
	return w
}

// offer delivers e unless it is filtered out or the channel is full. m.mu
// is held.
func (w *Watcher) offer(e Event) {
	if w.sessions != nil {
		if _, watched := w.sessions[e.Session.Name]; !watched {
			return
		}
	}
	if !w.opts.Packets && (e.Kind == EventPacket || e.Kind == EventLost) {
		return
	}
	select {
	case w.c <- e:
	default:
		w.dropped.Add(1)
	}
}

// C returns the channel of events. It is closed by Close.
func (w *Watcher) C() <-chan Event {
	return w.c
}

// Dropped returns the number of events dropped because the channel was full.
func (w *Watcher) Dropped() uint64 {
	return w.dropped.Load()
}

// Close unsubscribes w and closes its channel. It may be called more than
// once.
func (w *Watcher) Close() {
	w.m.mu.Lock()
	defer w.m.mu.Unlock()
	if w.closed {
		return
	}
	w.closed = true
	delete(w.m.watchers, w)
	close(w.c)
}
