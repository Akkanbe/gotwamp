//declscope:namespace light

package reflector

import (
	"net/netip"
	"sync"
	"time"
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
	// last is the reply sent last.
	last sentReply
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
	// stateful is false when the table was full: the rest is then zero.
	stateful bool
	// received counts the packets of the flow, this one included, and
	// reflected the replies before it.
	received, reflected uint64
	// last is the reply before this one.
	last sentReply
}

// flowTable holds the per-flow state of the Light reflector. A flow idle for
// longer than timeout is forgotten: the next packet starts it again from
// sequence 0. Once max flows exist, packets of new flows get no state.
type flowTable struct {
	mu       sync.Mutex
	flows    map[flowKey]*flow
	timeout  time.Duration
	max      int
	overflow uint64
}

// newFlowTable returns an empty table.
func newFlowTable(timeout time.Duration, maxFlows int) *flowTable {
	return &flowTable{flows: make(map[flowKey]*flow), timeout: timeout, max: maxFlows}
}

// receive records a packet of the flow k arriving at now and returns the
// Reflector Sequence Number to use and the state of the flow. A stateless
// packet (the table is full) gets senderSeq. With copySender the sequence
// number is always senderSeq, but the flow is still counted.
func (t *flowTable) receive(k flowKey, now time.Time, senderSeq uint32, copySender bool) flowPacket {
	t.mu.Lock()
	defer t.mu.Unlock()
	f, ok := t.flows[k]
	if ok && now.Sub(f.LastReceived) > t.timeout {
		delete(t.flows, k)
		ok = false
	}
	if !ok {
		if len(t.flows) >= t.max {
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

// expire forgets the flows idle for longer than the timeout at now.
func (t *flowTable) expire(now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for k, f := range t.flows {
		if now.Sub(f.LastReceived) > t.timeout {
			delete(t.flows, k)
		}
	}
}

// list returns a snapshot of the flows not yet expired at now, unordered.
func (t *flowTable) list(now time.Time) []Flow {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]Flow, 0, len(t.flows))
	for _, f := range t.flows {
		if now.Sub(f.LastReceived) <= t.timeout {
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
