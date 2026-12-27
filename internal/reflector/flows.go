//declscope:namespace light

package reflector

import (
	"net/netip"
	"sync"
	"time"

	"github.com/Akkanbe/gotwamp/internal/control/server"
)

// Flow is a snapshot of one Light flow (SPEC §6.6), as ListReflectorSessions
// reports it.
type Flow struct {
	// Source is the Session-Sender address and port.
	Source netip.AddrPort
	// Destination is the address and port the packets arrived at: the
	// listener's, or for a wildcard listener the address the socket reported.
	Destination netip.AddrPort
	// Interface is the network interface or VRF the listener is bound to, or
	// empty.
	Interface string
	// SSID is the STAMP Session-Sender Identifier that tells the session from
	// others of the same addresses (RFC 8972 §3), 0 for none.
	SSID uint16
	// NextSeq is the Reflector Sequence Number of the next reply.
	NextSeq uint32
	// Received counts packets accepted into the flow.
	Received uint64
	// Reflected counts replies sent for the flow.
	Reflected uint64
	// FirstReceived and LastReceived are the first and last arrival times.
	FirstReceived time.Time
	LastReceived  time.Time
}

// flowKey identifies a flow by its 4-tuple, by the interface its listener is
// bound to, since two VRFs may use the same addresses, and by the SSID of a
// STAMP packet (RFC 8972 §3).
type flowKey struct {
	src, dst netip.AddrPort
	ifname   string
	ssid     uint16
}

// flow is the state of one flow.
type flow struct {
	Flow
	// last is the reply sent last. Its time has a monotonic reading, which the
	// arrival times of the socket lack: LastReceived cannot tell an idle flow
	// from a clock that was set.
	last sentReply
	// unanswered is when the last packet that got no reply was handled, with a
	// monotonic reading too; zero for none.
	unanswered time.Time
}

// sentReply is what a flow remembers of a reply: its Reflector Sequence
// Number and T3, the zero value when there was none.
type sentReply struct {
	seq uint32
	at  time.Time
}

// flowPacket is what the flow table knows about a packet it recorded.
type flowPacket struct {
	// seq is the Reflector Sequence Number to use.
	seq uint32
	// stateful is false when the table, or the share of the source, was full:
	// the rest is then zero.
	stateful bool
	// received counts the packets of the flow, this one included, and
	// reflected the replies before it.
	received, reflected uint64
	// last is the reply before this one.
	last sentReply
}

// flowTable holds the per-flow state of the Light reflector. A flow idle for
// longer than timeout is forgotten: the next packet starts it again from
// sequence 0. Once max flows exist, or maxPerSource of one source, packets of
// new flows get no state.
type flowTable struct {
	mu           sync.Mutex
	flows        map[flowKey]*flow
	timeout      time.Duration
	max          int
	maxPerSource int // 0 means no limit, and perSource is not kept
	perSource    map[sourceKey]int
	ipv6Prefix   int
	overflow     uint64
}

// newFlowTable returns an empty table with the limits of cfg.
func newFlowTable(cfg Config) *flowTable {
	return &flowTable{
		flows: make(map[flowKey]*flow), timeout: cfg.FlowTimeout, max: cfg.MaxFlows,
		maxPerSource: cfg.MaxFlowsPerSource, perSource: make(map[sourceKey]int), ipv6Prefix: cfg.IPv6SourcePrefix,
	}
}

// receive records a packet of the flow k arriving at now and returns the
// Reflector Sequence Number to use and the state of the flow. A stateless
// packet (a limit is reached) gets senderSeq. With copySender the sequence
// number is always senderSeq, but the flow is still counted.
//
// The arrival times only hint at an idle flow: they jump when the clock is set.
// The monotonic clock decides, and is read only when they do, not per packet.
func (t *flowTable) receive(k flowKey, now time.Time, senderSeq uint32, copySender bool) flowPacket {
	t.mu.Lock()
	defer t.mu.Unlock()
	f, ok := t.flows[k]
	if ok {
		if gap := now.Sub(f.LastReceived); (gap > t.timeout || gap < 0) && t.idle(f, time.Now()) {
			t.remove(k)
			ok = false
		}
	}
	if !ok {
		if !t.admit(k) {
			t.overflow++
			return flowPacket{seq: senderSeq}
		}
		f = &flow{Flow: Flow{Source: k.src, Destination: k.dst, Interface: k.ifname, SSID: k.ssid, FirstReceived: now}}
		t.flows[k] = f
	}
	f.LastReceived = now
	f.Received++
	if copySender {
		f.NextSeq = senderSeq
	}
	return flowPacket{seq: f.NextSeq, stateful: true, received: f.Received, reflected: f.Reflected, last: f.last}
}

// reflected counts and remembers a reply sent for the flow k. Only a reply
// that was sent uses up its Reflector Sequence Number: the reflector "counts the
// transmitted STAMP-Test packets" (RFC 8762 §4.3.1), and in TWAMP the number is
// that of the transmit order. A number lost with a reply that the socket refused
// would look like a loss on the way back. The packets of a flow arrive at one
// listener, which handles one at a time.
func (t *flowTable) reflected(k flowKey, r sentReply) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if f, ok := t.flows[k]; ok {
		f.Reflected++
		f.NextSeq = r.seq + 1
		f.last = r
	}
}

// unanswered records that no reply was sent for a packet of the flow k, handled
// at the time at, which has a monotonic reading: the flow is not idle.
func (t *flowTable) unanswered(k flowKey, at time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if f, ok := t.flows[k]; ok {
		f.unanswered = at
	}
}

// admit counts a new flow of the key k for its source, unless the table or the
// share of the source is full. The caller holds mu.
func (t *flowTable) admit(k flowKey) bool {
	if len(t.flows) >= t.max {
		return false
	}
	if t.maxPerSource == 0 {
		return true
	}
	src := t.source(k)
	if t.perSource[src] >= t.maxPerSource {
		return false
	}
	t.perSource[src]++
	return true
}

// remove forgets the flow k, which exists. The caller holds mu.
func (t *flowTable) remove(k flowKey) {
	delete(t.flows, k)
	if t.maxPerSource == 0 {
		return
	}
	if src := t.source(k); t.perSource[src] > 1 {
		t.perSource[src]--
	} else {
		delete(t.perSource, src)
	}
}

// source returns what the limit per source counts a flow of the key k for.
func (t *flowTable) source(k flowKey) sourceKey {
	return sourceKey{server.Source(k.src.Addr(), t.ipv6Prefix), k.ifname}
}

// idle reports whether f has been idle for longer than the timeout at now, a
// time with a monotonic reading. A flow whose first packet is still being
// answered counts from now on. The caller holds mu.
func (t *flowTable) idle(f *flow, now time.Time) bool {
	if f.last.at.IsZero() && f.unanswered.IsZero() {
		f.unanswered = now
	}
	return now.Sub(f.last.at) > t.timeout && now.Sub(f.unanswered) > t.timeout
}

// expire forgets the flows idle for longer than the timeout at now, a time with
// a monotonic reading.
func (t *flowTable) expire(now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for k, f := range t.flows {
		if t.idle(f, now) {
			t.remove(k)
		}
	}
}

// list returns a snapshot of the flows not yet expired at now, a time with a
// monotonic reading, unordered.
func (t *flowTable) list(now time.Time) []Flow {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]Flow, 0, len(t.flows))
	for _, f := range t.flows {
		if !t.idle(f, now) {
			out = append(out, f.Flow)
		}
	}
	return out
}

// stats returns the number of flows with state and the overflow count.
func (t *flowTable) stats() (active int, overflow uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.flows), t.overflow
}
