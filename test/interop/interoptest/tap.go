//go:build interop

package interoptest

import (
	"encoding/binary"
	"net/netip"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/tstamp"
)

// Datagram is one UDP payload that passed a Tap, with what the kernel
// reported about it when it was received.
type Datagram struct {
	Data []byte
	// TTL and TOS are -1 for a datagram sent.
	TTL, TOS int
	// n numbers the datagrams of a tap in the order they passed it.
	//
	//declscope:shared // capture.go puts them back into that order
	n int
}

// SenderSeq returns the Sender Sequence Number at offset at: 0 in a
// Session-Sender packet, 24 in a Session-Reflector one.
func (d Datagram) SenderSeq(at int) uint32 {
	if len(d.Data) < at+4 {
		return ^uint32(0)
	}
	return binary.BigEndian.Uint32(d.Data[at:])
}

// Tap is gotwamp's own socket with every datagram recorded: a capture at the
// socket, which needs no privileges and changes neither TTL nor TOS.
type Tap struct {
	tstamp.Conn
	// LoseSent, when set, picks the packets that are lost on the way out: the
	// caller sees them sent, and the network never does.
	LoseSent func(d Datagram) bool
	// LoseReceived does the same on the way in: the caller never sees them.
	LoseReceived func(d Datagram) bool

	mu             sync.Mutex
	sent, received []Datagram
}

// ListenTap opens a socket of gotwamp and taps it.
func ListenTap(network string, local netip.AddrPort, opts tstamp.Options) (*Tap, error) {
	conn, err := tstamp.Listen(network, local, opts)
	if err != nil {
		return nil, err
	}
	return &Tap{Conn: conn}, nil
}

// WriteTo implements tstamp.Conn.
func (c *Tap) WriteTo(b []byte, to netip.AddrPort, tos int) (time.Time, error) {
	d := Datagram{Data: slices.Clone(b), TTL: -1, TOS: -1}
	c.mu.Lock()
	d.n = len(c.sent) + len(c.received)
	c.sent = append(c.sent, d)
	c.mu.Unlock()
	if c.LoseSent != nil && c.LoseSent(d) {
		return time.Now(), nil
	}
	return c.Conn.WriteTo(b, to, tos)
}

// ReadFrom implements tstamp.Conn.
func (c *Tap) ReadFrom(b []byte) (int, netip.AddrPort, tstamp.RxMeta, error) {
	for {
		n, from, meta, err := c.Conn.ReadFrom(b)
		if err != nil {
			return n, from, meta, err
		}
		d := Datagram{Data: slices.Clone(b[:n]), TTL: meta.TTL, TOS: meta.TOS}
		c.mu.Lock()
		d.n = len(c.sent) + len(c.received)
		c.received = append(c.received, d)
		c.mu.Unlock()
		if c.LoseReceived == nil || !c.LoseReceived(d) {
			return n, from, meta, nil
		}
	}
}

// Capture returns the datagrams sent and received so far, the lost ones too.
func (c *Tap) Capture() (sent, received []Datagram) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.sent), slices.Clone(c.received)
}

// MatchReplies pairs each request with the reply that carries its Sequence
// Number, and fails unless every request got exactly one.
func MatchReplies(t *testing.T, requests, replies []Datagram, count int) map[uint32][2]Datagram {
	t.Helper()
	if len(requests) != count || len(replies) != count {
		t.Fatalf("captured %d requests and %d replies, want %d of each", len(requests), len(replies), count)
	}
	pairs := map[uint32][2]Datagram{}
	for i, req := range requests {
		if seq := req.SenderSeq(0); seq != uint32(i) {
			t.Fatalf("request %d has Sequence Number %d", i, seq)
		}
		j := slices.IndexFunc(replies, func(d Datagram) bool { return d.SenderSeq(24) == uint32(i) })
		if j < 0 {
			t.Fatalf("no reply carries Sender Sequence Number %d", i)
		}
		pairs[uint32(i)] = [2]Datagram{req, replies[j]}
	}
	return pairs
}
