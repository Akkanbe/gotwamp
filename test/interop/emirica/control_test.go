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

// sessionPorts are the Receiver Port of a Request-TW-Session and the Port of
// its Accept-Session.
//
//declscope:shared // the tests of the ports compare them
type sessionPorts struct {
	requested, answered uint16
}

// ports returns the ports of the sessions requested so far, in their order,
// with server as for negotiated.
//
//declscope:shared // the tests of the ports read them when the run is over
func (c *controlTap) ports(server bool) []sessionPorts {
	var ports []sessionPorts
	for _, e := range c.sessionMessages(server) {
		ports = append(ports, sessionPorts{
			requested: binary.BigEndian.Uint16(e.request[14:]),
			answered:  binary.BigEndian.Uint16(e.accept[2:]),
		})
	}
	return ports
}

// negotiated reads the messages back. gotwamp is the client of the connection
// unless server is set.
//
//declscope:shared // the tests of both directions read them when the run is over
func (c *controlTap) negotiated(t *testing.T, server bool) negotiation {
	t.Helper()
	fromClient, fromServer := c.octets(server)
	if len(fromServer) < greetingSize+serverStartSize || len(fromClient) < setupSize {
		t.Fatalf("the control connection ended early: %d octets from the client, %d from the server", len(fromClient), len(fromServer))
	}
	n := negotiation{
		offered:  wire.Modes(binary.BigEndian.Uint32(fromServer[12:])),
		selected: wire.Modes(binary.BigEndian.Uint32(fromClient)),
	}
	for _, e := range c.sessionMessages(server) {
		n.sessions = append(n.sessions, sessionRequest{
			padding:   binary.BigEndian.Uint32(e.request[64:]),
			octets:    binary.BigEndian.Uint16(e.request[88:]),
			toReflect: binary.BigEndian.Uint16(e.request[90:]),
			accept:    e.accept[0],
			reflected: binary.BigEndian.Uint16(e.accept[20:]),
			server:    binary.BigEndian.Uint16(e.accept[22:]),
		})
	}
	return n
}

// sessionExchange is a Request-TW-Session with its Accept-Session.
type sessionExchange struct {
	request, accept []byte
}

// sessionMessages finds the requests that were answered before the first
// other command.
func (c *controlTap) sessionMessages(server bool) []sessionExchange {
	fromClient, fromServer := c.octets(server)
	if len(fromServer) < greetingSize+serverStartSize || len(fromClient) < setupSize {
		return nil
	}
	var all []sessionExchange
	requests, answers := fromClient[setupSize:], fromServer[greetingSize+serverStartSize:]
	for len(requests) >= requestSize && requests[0] == byte(wire.CommandRequestTWSession) && len(answers) >= acceptSize {
		all = append(all, sessionExchange{requests[:requestSize], answers[:acceptSize]})
		requests, answers = requests[requestSize:], answers[acceptSize:]
	}
	return all
}

// octets returns what each side has sent so far.
func (c *controlTap) octets(server bool) (fromClient, fromServer []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	fromClient, fromServer = slices.Clone(c.out), slices.Clone(c.in)
	if server {
		return fromServer, fromClient
	}
	return fromClient, fromServer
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
