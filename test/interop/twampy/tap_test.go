//go:build interop

package twampy_test

import (
	"encoding/binary"
	"net/netip"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/tstamp"
)

// datagram is one UDP payload that passed a tap, with what the kernel
// reported about it when it was received.
//
//declscope:shared // the tests of both directions check the octets
type datagram struct {
	data []byte
	// ttl and tos are -1 for a datagram sent.
	ttl, tos int
	// n numbers the datagrams of a tap in the order they passed it.
	n int
}

// senderSeq returns the Sender Sequence Number at offset at: 0 in a
// Session-Sender packet, 24 in a Session-Reflector one.
func (d datagram) senderSeq(at int) uint32 {
	if len(d.data) < at+4 {
		return ^uint32(0)
	}
	return binary.BigEndian.Uint32(d.data[at:])
}

// loseSome loses the requests 3 and 7 and the reply to request 11: 2 packets on
// the way to the reflector and 1 on the way back. Its caller says whether the
// tap is on the socket of the reflector.
//
//declscope:shared // the tests of every direction lose the same packets
func loseSome(reflector bool) func(datagram) bool {
	return func(d datagram) bool {
		if received := d.ttl >= 0; received == reflector {
			seq := d.senderSeq(0)
			return seq == 3 || seq == 7
		}
		return d.senderSeq(24) == 11
	}
}

// tap is gotwamp's own socket with every datagram recorded: a capture at the
// socket, which needs no privileges and changes neither TTL nor TOS.
//
//declscope:shared // gotwamp's sender and reflector run on one
type tap struct {
	tstamp.Conn
	// lose, when set, picks the packets that are lost, in either direction:
	// the caller sees one it wrote as sent, and never sees one it should have
	// received.
	lose func(d datagram) bool

	//declscope:private
	mu sync.Mutex
	//declscope:private
	sent, received []datagram
}

// listenTap opens a socket of gotwamp and taps it.
//
//declscope:shared // see tap
func listenTap(network string, local netip.AddrPort, opts tstamp.Options) (*tap, error) {
	conn, err := tstamp.Listen(network, local, opts)
	if err != nil {
		return nil, err
	}
	return &tap{Conn: conn}, nil
}

// WriteTo implements tstamp.Conn.
func (c *tap) WriteTo(b []byte, to netip.AddrPort, tos int) (time.Time, error) {
	d := datagram{data: slices.Clone(b), ttl: -1, tos: -1}
	c.mu.Lock()
	d.n = len(c.sent) + len(c.received)
	c.sent = append(c.sent, d)
	c.mu.Unlock()
	if c.lose != nil && c.lose(d) {
		return time.Now(), nil
	}
	return c.Conn.WriteTo(b, to, tos)
}

// ReadFrom implements tstamp.Conn.
func (c *tap) ReadFrom(b []byte) (int, netip.AddrPort, tstamp.RxMeta, error) {
	for {
		n, from, meta, err := c.Conn.ReadFrom(b)
		if err != nil {
			return n, from, meta, err
		}
		d := datagram{data: slices.Clone(b[:n]), ttl: meta.TTL, tos: meta.TOS}
		c.mu.Lock()
		d.n = len(c.sent) + len(c.received)
		c.received = append(c.received, d)
		c.mu.Unlock()
		if c.lose == nil || !c.lose(d) {
			return n, from, meta, nil
		}
	}
}

// capture returns the datagrams sent and received so far.
//
//declscope:shared // see tap
func (c *tap) capture() (sent, received []datagram) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.sent), slices.Clone(c.received)
}

// matchReplies pairs each request with the reply that carries its Sequence
// Number, and fails unless every request got exactly one.
//
//declscope:shared // the tests of both directions check pair by pair
func matchReplies(t *testing.T, requests, replies []datagram, count int) map[uint32][2]datagram {
	t.Helper()
	if len(requests) != count || len(replies) != count {
		t.Fatalf("captured %d requests and %d replies, want %d of each", len(requests), len(replies), count)
	}
	pairs := map[uint32][2]datagram{}
	for i, req := range requests {
		if seq := req.senderSeq(0); seq != uint32(i) {
			t.Fatalf("request %d has Sequence Number %d", i, seq)
		}
		j := slices.IndexFunc(replies, func(d datagram) bool { return d.senderSeq(24) == uint32(i) })
		if j < 0 {
			t.Fatalf("no reply carries Sender Sequence Number %d", i)
		}
		pairs[uint32(i)] = [2]datagram{req, replies[j]}
	}
	return pairs
}
