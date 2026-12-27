//go:build interop && linux

package emirica_test

import (
	"encoding/binary"
	"net"
	"slices"
	"sync"
	"testing"

	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// controlTap is gotwamp's end of a control connection with the octets of both
// directions recorded. The connections of these tests are unauthenticated, so
// the messages are found by the lengths RFC 5357 gives them, without gotwamp's
// decoder.
//
//declscope:shared // the tests of both directions connect or listen with one
type controlTap struct {
	net.Conn
	// serverOctets, when not 0, replaces the Server octets of the first
	// Accept-Session that gotwampd sends.
	//
	//declscope:private
	serverOctets uint16

	//declscope:private
	mu sync.Mutex
	//declscope:private
	in, out []byte
}

// The lengths of the messages, in the order they are sent.
const (
	greetingSize    = 64
	setupSize       = 164
	serverStartSize = 48
	requestSize     = 112
	acceptSize      = 48
)

// serverOctetsAt is where the first Accept-Session of the server has the
// Server octets: RFC 6038 §4.3.
const serverOctetsAt = greetingSize + serverStartSize + 22

// Read implements net.Conn.
func (c *controlTap) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.in = append(c.in, b[:n]...)
	return n, err
}

// Write implements net.Conn.
func (c *controlTap) Write(b []byte) (int, error) {
	c.mu.Lock()
	if at := serverOctetsAt - len(c.out); c.serverOctets != 0 && at >= 0 && at+2 <= len(b) {
		b = slices.Clone(b)
		binary.BigEndian.PutUint16(b[at:], c.serverOctets)
	}
	c.out = append(c.out, b...)
	c.mu.Unlock()
	return c.Conn.Write(b)
}

// negotiation is what a control connection agreed on, as the octets that
// passed it say.
//
//declscope:shared // the tests of both directions compare it
type negotiation struct {
	offered, selected wire.Modes
	sessions          []sessionRequest
}

// sessionRequest holds the fields of a Request-TW-Session and its
// Accept-Session that the extensions concern.
//
//declscope:shared // the tests of both directions compare them
type sessionRequest struct {
	padding           uint32
	octets, toReflect uint16 // RFC 6038 §4.2
	accept            byte
	reflected, server uint16 // RFC 6038 §4.3
}

// negotiated reads the messages back. gotwamp is the client of the connection
// unless server is set.
//
//declscope:shared // the tests of both directions read them when the run is over
func (c *controlTap) negotiated(t *testing.T, server bool) negotiation {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	fromClient, fromServer := c.out, c.in
	if server {
		fromClient, fromServer = c.in, c.out
	}
	if len(fromServer) < greetingSize+serverStartSize || len(fromClient) < setupSize {
		t.Fatalf("the control connection ended early: %d octets from the client, %d from the server", len(fromClient), len(fromServer))
	}
	n := negotiation{
		offered:  wire.Modes(binary.BigEndian.Uint32(fromServer[12:])),
		selected: wire.Modes(binary.BigEndian.Uint32(fromClient)),
	}
	requests, answers := fromClient[setupSize:], fromServer[greetingSize+serverStartSize:]
	for len(requests) >= requestSize && requests[0] == byte(wire.CommandRequestTWSession) && len(answers) >= acceptSize {
		n.sessions = append(n.sessions, sessionRequest{
			padding:   binary.BigEndian.Uint32(requests[64:]),
			octets:    binary.BigEndian.Uint16(requests[88:]),
			toReflect: binary.BigEndian.Uint16(requests[90:]),
			accept:    answers[0],
			reflected: binary.BigEndian.Uint16(answers[20:]),
			server:    binary.BigEndian.Uint16(answers[22:]),
		})
		requests, answers = requests[requestSize:], answers[acceptSize:]
	}
	return n
}

// tapListener taps the control connections gotwampd accepts.
//
//declscope:shared // the test of gotwampd listens with it
type tapListener struct {
	net.Listener
	serverOctets uint16 // for controlTap

	//declscope:private
	mu sync.Mutex
	//declscope:private
	taps []*controlTap
}

// Accept implements net.Listener.
func (l *tapListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	c := &controlTap{Conn: conn, serverOctets: l.serverOctets}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.taps = append(l.taps, c)
	return c, nil
}

// only returns the one connection accepted.
//
//declscope:shared // the test of gotwampd reads its messages
func (l *tapListener) only(t *testing.T) *controlTap {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.taps) != 1 {
		t.Fatalf("%d control connections, want 1", len(l.taps))
	}
	return l.taps[0]
}
