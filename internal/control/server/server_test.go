package server_test

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Akkanbe/gotwamp/internal/control/client"
	"github.com/Akkanbe/gotwamp/internal/control/server"
	"github.com/Akkanbe/gotwamp/internal/twamp/ntptime"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// fakeSession records what the server does to a session.
type fakeSession struct {
	spec server.SessionSpec
	// hold, when set, makes Close close closing and wait until hold is
	// closed, like a session whose UDP reader is slow to stop.
	hold, closing chan struct{}

	mu       sync.Mutex
	startAt  time.Time
	stopAt   time.Time
	closed   int
	closedBy []string // the server path of each Close call, see closer
	last     time.Time
}

func (s *fakeSession) Start(at time.Time) { s.mu.Lock(); s.startAt = at; s.mu.Unlock() }
func (s *fakeSession) Stop(until time.Time) {
	s.mu.Lock()
	s.stopAt = until
	s.mu.Unlock()
}

func (s *fakeSession) Close() error {
	s.mu.Lock()
	s.closedBy = append(s.closedBy, closer())
	first := len(s.closedBy) == 1
	s.mu.Unlock()
	if s.hold != nil {
		if first {
			close(s.closing)
		}
		<-s.hold
	}
	s.mu.Lock()
	s.closed++
	s.mu.Unlock()
	return nil
}

func (s *fakeSession) Stats() server.SessionStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return server.SessionStats{Received: 3, Reflected: 2, LastReceived: s.last}
}

// touch records a test packet arriving now.
func (s *fakeSession) touch() { s.mu.Lock(); s.last = time.Now(); s.mu.Unlock() }

func (s *fakeSession) state() (start, stop time.Time, closed int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.startAt, s.stopAt, s.closed
}

// closers returns the server path of each Close call so far.
func (s *fakeSession) closers() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.closedBy)
}

// The server paths that close a session, as closer tells them apart.
const (
	byShutdown   = "shutdown"
	byDrainTimer = "drain timer"
	byOther      = "other"
)

// closer reports which server path the calling goroutine runs: the shutdown
// of Serve, or the drain timer of a closed connection.
func closer() string {
	buf := make([]byte, 64<<10)
	stack := string(buf[:runtime.Stack(buf, false)])
	switch {
	case strings.Contains(stack, "server.(*Server).shutdown("):
		return byShutdown
	case strings.Contains(stack, "server.(*conn).abandon.func"):
		return byDrainTimer
	default:
		return byOther
	}
}

// fakeHandler opens fakeSessions; inUse ports fail with EADDRINUSE.
type fakeHandler struct {
	mu       sync.Mutex
	inUse    map[uint16]bool
	err      error // returned for every port not in inUse, when set
	hold     bool  // gives every session opened its own hold, when set
	sessions []*fakeSession
	tried    []uint16
}

func (h *fakeHandler) Open(spec server.SessionSpec) (server.Session, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.tried = append(h.tried, spec.Local.Port())
	if h.inUse[spec.Local.Port()] {
		return nil, &net.OpError{Op: "listen", Err: syscall.EADDRINUSE}
	}
	if h.err != nil {
		return nil, h.err
	}
	s := &fakeSession{spec: spec}
	if h.hold {
		s.hold, s.closing = make(chan struct{}), make(chan struct{})
	}
	h.sessions = append(h.sessions, s)
	return s, nil
}

func (h *fakeHandler) session(i int) *fakeSession {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.sessions[i]
}

// testRand makes the port scan start at Low (2-octet reads are zero) and
// gives other reads, such as the random part of SIDs, a counter.
type testRand struct {
	mu sync.Mutex
	n  byte
}

func (r *testRand) Read(b []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	clear(b)
	if len(b) != 2 {
		r.n++
		b[len(b)-1] = r.n
	}
	return len(b), nil
}

type addrConn struct {
	net.Conn
	local, remote net.Addr
}

func (c addrConn) LocalAddr() net.Addr  { return c.local }
func (c addrConn) RemoteAddr() net.Addr { return c.remote }

var (
	clientAddr = netip.MustParseAddrPort("192.0.2.1:40000")
	serverAddr = netip.MustParseAddrPort("198.51.100.2:862")
)

type harness struct {
	t *testing.T
	s *server.Server
	h *fakeHandler
}

func newHarness(t *testing.T, cfg server.Config) *harness {
	t.Helper()
	if cfg.Rand == nil {
		cfg.Rand = &testRand{}
	}
	h := &fakeHandler{inUse: map[uint16]bool{}}
	s, err := server.New(cfg, h, nil)
	if err != nil {
		t.Fatal(err)
	}
	return &harness{t: t, s: s, h: h}
}

// dial connects a raw client end to ServeConn from the given address.
func (hs *harness) dial(from netip.AddrPort) (net.Conn, <-chan struct{}) {
	return hs.dialTo(from, serverAddr)
}

// dialTo connects from one address to the server listening at another.
func (hs *harness) dialTo(from, to netip.AddrPort) (net.Conn, <-chan struct{}) {
	c, s := net.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		hs.s.ServeConn(hs.t.Context(), addrConn{s, net.TCPAddrFromAddrPort(to), net.TCPAddrFromAddrPort(from)})
	}()
	return addrConn{c, net.TCPAddrFromAddrPort(from), net.TCPAddrFromAddrPort(to)}, done
}

// rawHandshakeOn completes the handshake on a connection opened by dialTo.
func (hs *harness) rawHandshakeOn(conn net.Conn) raw {
	hs.t.Helper()
	r := raw{hs.t, conn}
	r.recv(wire.ServerGreetingSize)
	r.send((&wire.SetUpResponse{Mode: wire.ModeUnauthenticated}).Append(nil))
	r.recv(wire.ServerStartSize)
	return r
}

// handshake connects with the client package.
func (hs *harness) handshake() (*client.Client, net.Conn, <-chan struct{}) {
	hs.t.Helper()
	conn, done := hs.dial(clientAddr)
	c, err := client.Handshake(hs.t.Context(), conn, client.Config{})
	if err != nil {
		hs.t.Fatal(err)
	}
	return c, conn, done
}

// raw drives the client side by hand, for messages the client package never sends.
type raw struct {
	t    *testing.T
	conn net.Conn
}

func (r raw) send(b []byte) {
	r.t.Helper()
	if _, err := r.conn.Write(b); err != nil {
		r.t.Fatalf("client write: %v", err)
	}
}

func (r raw) recv(n int) []byte {
	r.t.Helper()
	b := make([]byte, n)
	if _, err := io.ReadFull(r.conn, b); err != nil {
		r.t.Fatalf("client read: %v", err)
	}
	return b
}

// closed reports whether the server closed the connection.
func (r raw) closed() bool {
	_, err := r.conn.Read(make([]byte, 1))
	return errors.Is(err, io.EOF)
}

// closedAtOnce requires that the server closes the connection now, by itself.
// The fake time of synctest moves on as soon as every goroutine waits: a
// server that goes on reading would close too, when SERVWAIT or another timer
// runs out, so that waiting for the close alone proves nothing.
func (r raw) closedAtOnce(done <-chan struct{}) {
	r.t.Helper()
	start := time.Now()
	if !r.closed() {
		r.t.Error("the server sent more instead of closing the connection")
	}
	<-done
	if d := time.Since(start); d != 0 {
		r.t.Errorf("the server closed the connection after %v, want at once", d)
	}
}

// refusedAtOnce requires that the server refuses a connection from the given
// address: Modes 0 in the greeting, and the close.
func (hs *harness) refusedAtOnce(from string) {
	hs.t.Helper()
	conn, done := hs.dial(netip.MustParseAddrPort(from))
	r := raw{hs.t, conn}
	var g wire.ServerGreeting
	_ = g.Decode(r.recv(wire.ServerGreetingSize))
	if g.Modes != 0 {
		hs.t.Errorf("%s: modes %v, want 0", from, g.Modes)
	}
	r.closedAtOnce(done)
}

func (hs *harness) rawHandshake() (raw, <-chan struct{}) {
	hs.t.Helper()
	conn, done := hs.dial(clientAddr)
	r := raw{hs.t, conn}
	r.recv(wire.ServerGreetingSize)
	r.send((&wire.SetUpResponse{Mode: wire.ModeUnauthenticated}).Append(nil))
	var ss wire.ServerStart
	_ = ss.Decode(r.recv(wire.ServerStartSize))
	if ss.Accept != wire.AcceptOK {
		hs.t.Fatalf("server-start accept %v", ss.Accept)
	}
	return r, done
}

// request sends a Request-TW-Session and returns the Accept-Session.
func (r raw) request(req wire.RequestTWSession) wire.AcceptSession {
	r.t.Helper()
	r.send(req.Append(nil))
	var as wire.AcceptSession
	_ = as.Decode(r.recv(wire.AcceptSessionSize))
	return as
}

func validRequest() wire.RequestTWSession {
	return wire.RequestTWSession{IPVN: 4, SenderPort: 50000, ReceiverPort: 862, PaddingLength: 27, Timeout: ntptime.New(2, 0)}
}

func TestSessionLifecycle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		hs := newHarness(t, server.Config{StartTime: start.Add(-time.Hour)})
		c, _, done := hs.handshake()
		if c.ServerStartTime() != ntptime.FromTime(start.Add(-time.Hour)) {
			t.Errorf("Server-Start Start-Time = %v", c.ServerStartTime())
		}
		if g := c.Greeting(); g.Modes != wire.ModeUnauthenticated || g.Count != 2048 {
			t.Errorf("greeting = %+v", g)
		}
		ctx := t.Context()
		sess, err := c.Request(ctx, client.Request{SenderPort: 50000, ReceiverPort: 862, DSCP: 46, PaddingLength: 27, Timeout: 3 * time.Second})
		if err != nil {
			t.Fatal(err)
		}
		if sess.Reflector != netip.MustParseAddrPort("198.51.100.2:862") || sess.AlternatePort || sess.SID.IsZero() {
			t.Errorf("session = %+v", sess)
		}
		fs := hs.h.session(0)
		want := server.SessionSpec{
			SID:           sess.SID,
			Local:         netip.MustParseAddrPort("198.51.100.2:862"),
			Sender:        netip.MustParseAddrPort("192.0.2.1:50000"),
			ControlPeer:   clientAddr,
			DSCP:          46,
			PaddingLength: 27,
			Timeout:       3 * time.Second,
			Security:      wire.SecurityUnauthenticated,
		}
		if fs.spec != want {
			t.Errorf("spec = %+v\nwant  %+v", fs.spec, want)
		}
		// SID = IPv4 address | NTP timestamp | random (RFC 4656 §3.5).
		if sess.SID != wire.SID(slices.Concat([]byte{198, 51, 100, 2}, binary.BigEndian.AppendUint64(nil, uint64(ntptime.FromTime(start))), sess.SID[12:])) {
			t.Errorf("SID %v does not start with the server address and the time", sess.SID)
		}
		infos := hs.s.Sessions()
		if len(infos) != 1 || infos[0].State != server.SessionAccepted || infos[0].Reflector != want.Local ||
			infos[0].Sender != want.Sender || infos[0].Stats.Received != 3 || !infos[0].AcceptedAt.Equal(start) {
			t.Errorf("Sessions() = %+v", infos)
		}

		time.Sleep(time.Second)
		if err := c.Start(ctx); err != nil {
			t.Fatal(err)
		}
		if at, _, _ := fs.state(); !at.Equal(start.Add(time.Second)) || !time.Now().Equal(at) {
			t.Errorf("Start at %v, acknowledged at %v; want both at once", at, time.Now())
		}
		if st := hs.s.Sessions()[0].State; st != server.SessionActive {
			t.Errorf("state after start = %v", st)
		}
		time.Sleep(5 * time.Second)
		if err := c.Stop(ctx, wire.AcceptOK); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		_, stop, closed := fs.state()
		if !stop.Equal(time.Now().Add(3*time.Second)) || closed != 0 || hs.s.Sessions()[0].State != server.SessionDraining {
			t.Errorf("after stop: stop %v closed %d", stop, closed)
		}
		time.Sleep(3 * time.Second)
		synctest.Wait()
		if _, _, closed := fs.state(); closed != 1 || len(hs.s.Sessions()) != 0 {
			t.Errorf("after drain: closed %d, sessions %d", closed, len(hs.s.Sessions()))
		}
		st := hs.s.Status()
		if st.ConnectionsActive != 1 || st.ConnectionsAccepted != 1 || st.SessionsActive != 0 {
			t.Errorf("status = %+v", st)
		}
		_ = c.Close()
		<-done
		if st := hs.s.Status(); st.ConnectionsActive != 0 {
			t.Errorf("connections after close = %d", st.ConnectionsActive)
		}
	})
}

func TestPortAllocation(t *testing.T) {
	tests := []struct {
		name      string
		cfg       server.Config
		inUse     []uint16
		err       error
		requested uint16
		accept    wire.Accept
		port      uint16
	}{
		{"requested port", server.Config{}, nil, nil, 862, wire.AcceptOK, 862},
		{"requested port in use", server.Config{}, []uint16{862}, nil, 862, wire.AcceptOK, 20000},
		{"zero asks for the range", server.Config{}, nil, nil, 0, wire.AcceptOK, 20000},
		{"scan skips ports in use", server.Config{}, []uint16{862, 20000, 20001}, nil, 862, wire.AcceptOK, 20002},
		{"requested port inside the range in use", server.Config{TestPorts: server.PortRange{Low: 30000, High: 30002}}, []uint16{30000}, nil, 30000, wire.AcceptOK, 30001},
		{"honor_requested_port false", server.Config{IgnoreRequestedPort: true}, nil, nil, 862, wire.AcceptOK, 20000},
		{"range exhausted", server.Config{TestPorts: server.PortRange{Low: 30000, High: 30001}}, []uint16{862, 30000, 30001}, nil, 862, wire.AcceptTemporaryLimit, 0},
		{"address not local", server.Config{}, nil, &net.OpError{Err: syscall.EADDRNOTAVAIL}, 862, wire.AcceptNotSupported, 0},
		{"handler says not local", server.Config{}, nil, server.ErrAddressNotLocal, 862, wire.AcceptNotSupported, 0},
		{"handler cannot serve the session", server.Config{}, nil, server.ErrUnsupportedRequest, 862, wire.AcceptNotSupported, 0},
		{"internal error", server.Config{}, nil, errors.New("boom"), 862, wire.AcceptInternalError, 0},
		{"port in use sentinel", server.Config{TestPorts: server.PortRange{Low: 1, High: 1}}, nil, server.ErrPortInUse, 862, wire.AcceptTemporaryLimit, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hs := newHarness(t, tt.cfg)
				for _, p := range tt.inUse {
					hs.h.inUse[p] = true
				}
				hs.h.err = tt.err
				r, _ := hs.rawHandshake()
				req := validRequest()
				req.ReceiverPort = tt.requested
				as := r.request(req)
				if as.Accept != tt.accept || as.Port != tt.port {
					t.Errorf("Accept-Session = %+v, want accept %v port %d (tried %v)", as, tt.accept, tt.port, hs.h.tried)
				}
				if tt.accept != wire.AcceptOK && !as.SID.IsZero() {
					t.Errorf("rejected Accept-Session carries SID %v", as.SID)
				}
				// A rejected request keeps the connection usable.
				hs.h.err = nil
				clear(hs.h.inUse)
				if as := r.request(validRequest()); as.Accept != wire.AcceptOK {
					t.Errorf("next request: %+v", as)
				}
			})
		})
	}
}

func TestRequestAddresses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hs := newHarness(t, server.Config{})
		r, _ := hs.rawHandshake()
		req := validRequest()
		req.SenderAddress = [16]byte{203, 0, 113, 5}
		req.ReceiverAddress = [16]byte{198, 51, 100, 7}
		req.StartTime = ntptime.FromTime(time.Now().Add(time.Minute))
		if as := r.request(req); as.Accept != wire.AcceptOK {
			t.Fatalf("Accept-Session = %+v", as)
		}
		// An IPv6 session needs an IPv6 control connection (SPEC §5.8).
		conn6, _ := hs.dialTo(netip.MustParseAddrPort("[2001:db8::1]:40000"), netip.MustParseAddrPort("[2001:db8::2]:862"))
		r6 := hs.rawHandshakeOn(conn6)
		req6 := validRequest()
		req6.IPVN = 6
		req6.SenderAddress = netip.MustParseAddr("2001:db8::5").As16()
		req6.ReceiverAddress = netip.MustParseAddr("2001:db8::7").As16()
		if as := r6.request(req6); as.Accept != wire.AcceptOK {
			t.Fatalf("Accept-Session = %+v", as)
		}
		s4, s6 := hs.h.session(0).spec, hs.h.session(1).spec
		if s4.Sender != netip.MustParseAddrPort("203.0.113.5:50000") || s4.Local != netip.MustParseAddrPort("198.51.100.7:862") ||
			!s4.StartTime.Equal(time.Now().Add(time.Minute)) {
			t.Errorf("IPv4 spec = %+v", s4)
		}
		if s6.Sender != netip.MustParseAddrPort("[2001:db8::5]:50000") || s6.Local != netip.MustParseAddrPort("[2001:db8::7]:862") {
			t.Errorf("IPv6 spec = %+v", s6)
		}
		if [4]byte(s6.SID[:4]) != [4]byte{0, 0, 0, 7} {
			t.Errorf("IPv6 SID = %v, want the last 4 octets of the address first", s6.SID)
		}
	})
}

// TestReceiverAddressNotUnicast: the kernel binds a socket to these addresses
// although no host has them, so the server refuses them itself (SPEC §5.8). For
// a multicast one the socket would answer on every address of the host.
func TestReceiverAddressNotUnicast(t *testing.T) {
	ip := func(s string) (a [16]byte) {
		copy(a[:], netip.MustParseAddr(s).AsSlice())
		return a
	}
	for _, tt := range []struct {
		name    string
		ipvn    uint8
		address [16]byte
		want    wire.Accept
	}{
		{"multicast", wire.IPVN4, ip("224.0.0.1"), wire.AcceptNotSupported},
		{"administratively scoped multicast", wire.IPVN4, ip("239.1.2.3"), wire.AcceptNotSupported},
		{"limited broadcast", wire.IPVN4, ip("255.255.255.255"), wire.AcceptNotSupported},
		{"broadcast address of the loopback network", wire.IPVN4, ip("127.255.255.255"), wire.AcceptNotSupported},
		{"other loopback address", wire.IPVN4, ip("127.0.0.7"), wire.AcceptOK}, // local, though no interface lists it
		{"IPv6 multicast", wire.IPVN6, ip("ff02::1"), wire.AcceptNotSupported},
		{"IPv4-mapped unspecified", wire.IPVN6, ip("::ffff:0.0.0.0"), wire.AcceptNotSupported},
		{"IPv6 loopback", wire.IPVN6, ip("::1"), wire.AcceptOK},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hs := newHarness(t, server.Config{})
				from, to := clientAddr, serverAddr
				if tt.ipvn == wire.IPVN6 {
					from, to = netip.MustParseAddrPort("[2001:db8::1]:40000"), netip.MustParseAddrPort("[2001:db8::2]:862")
				}
				conn, _ := hs.dialTo(from, to)
				r := hs.rawHandshakeOn(conn)
				req := validRequest()
				req.IPVN, req.ReceiverAddress = tt.ipvn, tt.address
				if netip.AddrFrom16(tt.address).Is4In6() {
					req.SenderAddress = ip("::ffff:192.0.2.7") // of the same family
				}
				if as := r.request(req); as.Accept != tt.want || (as.Port == 0) != (tt.want != wire.AcceptOK) {
					t.Errorf("Accept-Session = %+v, want accept %d", as, tt.want)
				}
				if refused := len(hs.h.tried) == 0; refused != (tt.want != wire.AcceptOK) {
					t.Errorf("handler opened ports %v", hs.h.tried)
				}
				req.SenderAddress, req.ReceiverAddress = [16]byte{}, [16]byte{}
				if as := r.request(req); as.Accept != wire.AcceptOK {
					t.Errorf("the next request: %+v", as)
				}
			})
		})
	}
}

func TestRequestValidation(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(r *wire.RequestTWSession)
	}{
		{"conf-sender", func(r *wire.RequestTWSession) { r.ConfSender = 1 }},
		{"conf-receiver", func(r *wire.RequestTWSession) { r.ConfReceiver = 1 }},
		{"schedule slots", func(r *wire.RequestTWSession) { r.ScheduleSlots = 1 }},
		{"packets", func(r *wire.RequestTWSession) { r.Packets = 10 }},
		{"ipvn", func(r *wire.RequestTWSession) { r.IPVN = 5 }},
		{"type-p beyond dscp", func(r *wire.RequestTWSession) { r.TypeP = 0x40000000 }},
		{"padding over max", func(r *wire.RequestTWSession) { r.PaddingLength = 9001 }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hs := newHarness(t, server.Config{})
				r, _ := hs.rawHandshake()
				req := validRequest()
				tt.mutate(&req)
				if as := r.request(req); as.Accept != wire.AcceptNotSupported || as.Port != 0 {
					t.Errorf("Accept-Session = %+v, want accept 3 port 0", as)
				}
				if len(hs.h.tried) != 0 {
					t.Errorf("handler opened ports %v for an invalid request", hs.h.tried)
				}
				// A rejected request keeps the connection open.
				if as := r.request(validRequest()); as.Accept != wire.AcceptOK {
					t.Errorf("next request: %+v", as)
				}
			})
		})
	}
}

func TestSessionLimits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hs := newHarness(t, server.Config{MaxSessionsPerConnection: 2, MaxSessions: 3})
		r1, _ := hs.rawHandshake()
		for i, want := range []wire.Accept{wire.AcceptOK, wire.AcceptOK, wire.AcceptPermanentLimit} {
			if as := r1.request(validRequest()); as.Accept != want {
				t.Errorf("connection 1 request %d: accept %v, want %v", i, as.Accept, want)
			}
		}
		r2, _ := hs.rawHandshake()
		for i, want := range []wire.Accept{wire.AcceptOK, wire.AcceptTemporaryLimit} {
			if as := r2.request(validRequest()); as.Accept != want {
				t.Errorf("connection 2 request %d: accept %v, want %v", i, as.Accept, want)
			}
		}
		if st := hs.s.Status(); st.SessionsActive != 3 || st.ConnectionsActive != 2 {
			t.Errorf("status = %+v", st)
		}
	})
}

// TestConnectionRefused: above the limit, or outside the ACL, a client gets
// Modes 0 and the close at once (RFC 4656 §3.1).
func TestConnectionRefused(t *testing.T) {
	t.Run("connection limit", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			hs := newHarness(t, server.Config{MaxConnections: 1})
			c1, _, _ := hs.handshake()
			hs.refusedAtOnce("192.0.2.1:40001")
			if st := hs.s.Status(); st.ConnectionsAccepted != 1 || st.ConnectionsRejected != 1 || st.ConnectionsActive != 1 {
				t.Errorf("status = %+v", st)
			}
			_ = c1.Close()
		})
	})
	t.Run("acl", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			hs := newHarness(t, server.Config{ACL: []netip.Prefix{netip.MustParsePrefix("::ffff:192.0.2.0/120")}})
			c, _, _ := hs.handshake() // 192.0.2.1 is allowed
			hs.refusedAtOnce("203.0.113.1:1")
			_ = c.Close()
		})
	})
	t.Run("acl of a link-local address", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			hs := newHarness(t, server.Config{ACL: []netip.Prefix{netip.MustParsePrefix("fe80::2/128")}})
			// The kernel reports the zone.
			hs.refusedAtOnce("[fe80::3%eth0]:1")
			conn, done := hs.dial(netip.MustParseAddrPort("[fe80::2%eth0]:1"))
			c, err := client.Handshake(t.Context(), conn, client.Config{})
			if err != nil {
				t.Fatal(err)
			}
			_ = c.Close()
			<-done
		})
	})
}

func TestSetupModes(t *testing.T) {
	tests := []struct {
		name   string
		mode   wire.Modes
		accept wire.Accept // 255: no Server-Start at all
	}{
		{"mode 0 closes", 0, 255},
		{"only a feature bit closes", wire.ModeReflectOctets, 255},
		{"only an unassigned bit closes", 1 << 31, 255},
		{"authenticated not offered", wire.ModeAuthenticated, wire.AcceptFailure},
		{"two security modes", wire.ModeUnauthenticated | wire.ModeAuthenticated, wire.AcceptFailure},
		{"authenticated not offered, with an unassigned bit", wire.ModeAuthenticated | 1<<31, wire.AcceptFailure},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hs := newHarness(t, server.Config{})
				conn, done := hs.dial(clientAddr)
				r := raw{t, conn}
				r.recv(wire.ServerGreetingSize)
				r.send((&wire.SetUpResponse{Mode: tt.mode}).Append(nil))
				if tt.accept != 255 {
					var ss wire.ServerStart
					_ = ss.Decode(r.recv(wire.ServerStartSize))
					if ss.Accept != tt.accept {
						t.Errorf("Server-Start accept %v, want %v", ss.Accept, tt.accept)
					}
				}
				r.closedAtOnce(done)
			})
		})
	}
}

// TestSetupIgnoresOtherModes: RFC 4656 §3.1 has the server ignore the Mode
// bits that select no security mode. Beyond those of the extensions offered,
// they change nothing: the session is a plain RFC 5357 one.
func TestSetupIgnoresOtherModes(t *testing.T) {
	for _, tt := range []struct {
		name  string
		extra wire.Modes
	}{
		{"extensions not offered", server.FeatureModes},
		{"unassigned bits", 0xffff0000},
		{"every bit but the security modes", ^wire.SecurityModes},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hs := newHarness(t, server.Config{})
				conn, done := hs.dial(clientAddr)
				r := raw{t, conn}
				r.recv(wire.ServerGreetingSize)
				r.send((&wire.SetUpResponse{Mode: wire.ModeUnauthenticated | tt.extra}).Append(nil))
				var ss wire.ServerStart
				if err := ss.Decode(r.recv(wire.ServerStartSize)); err != nil || ss.Accept != wire.AcceptOK {
					t.Fatalf("Server-Start %+v, %v; want Accept 0", ss, err)
				}
				// The Reflect Octets fields are MBZ here, and ignored.
				req := validRequest()
				req.OctetsToReflect, req.PaddingToReflect = 0xbeef, 100
				if as := r.request(req); as.Accept != wire.AcceptOK || as.ReflectedOctets != 0 {
					t.Errorf("accept-session %+v, want Accept 0 without reflected octets", as)
				}
				if spec := hs.h.session(0).spec; spec.Layout != (wire.PaddingLayout{}) || spec.DSCPECNMonitoring {
					t.Errorf("session in layout %+v, want the plain one", spec.Layout)
				}
				// Nor is Individual Session Control in use.
				r.send((&wire.StartSessions{}).Append(nil))
				var ack wire.StartAck
				if err := ack.Decode(r.recv(wire.StartAckSize)); err != nil || ack.Accept != wire.AcceptOK {
					t.Errorf("start-ack %+v, %v", ack, err)
				}
				_ = conn.Close()
				<-done
			})
		})
	}
}

func TestCommandHandling(t *testing.T) {
	cmd := func(c wire.Command) []byte {
		b := make([]byte, 32)
		b[0] = byte(c)
		return b
	}
	stop := func(n uint32) []byte { return (&wire.StopSessions{Sessions: n}).Append(nil) }
	// refused reads the answer to an unexpected command (RFC 5357 §3.5).
	refused := func(r raw) {
		r.t.Helper()
		var as wire.AcceptSession
		if err := as.Decode(r.recv(wire.AcceptSessionSize)); err != nil || as.Accept != wire.AcceptNotSupported {
			r.t.Errorf("answer %+v, %v; want Accept-Session with Accept 3", as, err)
		}
	}
	active := func(r raw) {
		r.t.Helper()
		r.request(validRequest())
		r.send(cmd(wire.CommandStartSessions))
		r.recv(wire.StartAckSize)
	}
	tests := []struct {
		name   string
		run    func(r raw)
		closed bool
	}{
		{"unknown command", func(r raw) {
			r.send(cmd(wire.CommandFetchSession)[:16])
			refused(r)
		}, true},
		{"unknown command while active", func(r raw) {
			active(r)
			r.send(cmd(wire.CommandFetchSession)[:16])
			refused(r)
		}, true},
		{"individual session control command while active, not negotiated", func(r raw) {
			active(r)
			r.send(cmd(wire.CommandStopNSessions)[:16])
			refused(r)
		}, true},
		{"forbidden command", func(r raw) {
			r.send(cmd(wire.CommandForbidden)[:16])
			refused(r)
		}, true},
		{"start without sessions", func(r raw) {
			r.send(cmd(wire.CommandStartSessions))
			var ack wire.StartAck
			_ = ack.Decode(r.recv(wire.StartAckSize))
			if ack.Accept != wire.AcceptFailure {
				r.t.Errorf("Start-Ack accept %v", ack.Accept)
			}
			if as := r.request(validRequest()); as.Accept != wire.AcceptOK {
				r.t.Errorf("request after failed start: %+v", as)
			}
		}, false},
		{"stop of nothing is ignored", func(r raw) {
			r.send(stop(0))
			if as := r.request(validRequest()); as.Accept != wire.AcceptOK {
				r.t.Errorf("request after stop 0: %+v", as)
			}
		}, false},
		{"stop with sessions outside active closes", func(r raw) { r.send(stop(1)) }, true},
		{"request while active closes", func(r raw) {
			active(r)
			r.send(appendRequest(validRequest()))
			refused(r)
		}, true},
		{"start while active closes", func(r raw) {
			active(r)
			r.send(cmd(wire.CommandStartSessions))
			refused(r)
		}, true},
		{"stop count mismatch closes", func(r raw) {
			r.request(validRequest())
			r.request(validRequest())
			r.send(cmd(wire.CommandStartSessions))
			r.recv(wire.StartAckSize)
			r.send(stop(1))
		}, true},
		{"stop with a reserved accept value is a stop", func(r raw) {
			active(r)
			r.send((&wire.StopSessions{Accept: 6, Sessions: 1}).Append(nil))
			if as := r.request(validRequest()); as.Accept != wire.AcceptOK {
				r.t.Errorf("request after stop with accept 6: %+v", as)
			}
		}, false},
		{"new run after stop", func(r raw) {
			r.request(validRequest())
			r.send(cmd(wire.CommandStartSessions))
			r.recv(wire.StartAckSize)
			r.send(stop(1))
			if as := r.request(validRequest()); as.Accept != wire.AcceptOK {
				r.t.Errorf("request after stop: %+v", as)
			}
			r.send(cmd(wire.CommandStartSessions))
			var ack wire.StartAck
			_ = ack.Decode(r.recv(wire.StartAckSize))
			if ack.Accept != wire.AcceptOK {
				r.t.Errorf("second start accept %v", ack.Accept)
			}
			r.send(stop(1)) // only the new session is started
		}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hs := newHarness(t, server.Config{})
				r, done := hs.rawHandshake()
				tt.run(r)
				if tt.closed {
					r.closedAtOnce(done)
					return
				}
				synctest.Wait()
				select {
				case <-done:
					t.Error("connection closed")
				default:
				}
			})
		})
	}
}

func TestServWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hs := newHarness(t, server.Config{ServWait: 10 * time.Second})
		r, done := hs.rawHandshake()
		time.Sleep(9 * time.Second)
		r.request(validRequest()) // activity restarts SERVWAIT
		time.Sleep(9 * time.Second)
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("closed before SERVWAIT")
		default:
		}
		time.Sleep(time.Second)
		<-done
		if _, _, closed := hs.h.session(0).state(); closed != 1 {
			t.Errorf("accepted session closed %d times, want 1", closed)
		}
	})
}

func TestServWaitBeforeSetup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hs := newHarness(t, server.Config{ServWait: 5 * time.Second})
		conn, done := hs.dial(clientAddr)
		raw{t, conn}.recv(wire.ServerGreetingSize)
		start := time.Now()
		<-done
		if d := time.Since(start); d != 5*time.Second {
			t.Errorf("closed after %v", d)
		}
	})
}

func TestServWaitSuspendedWhileActive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hs := newHarness(t, server.Config{ServWait: 10 * time.Second, RefWait: 30 * time.Second})
		c, _, done := hs.handshake()
		if _, err := c.Request(t.Context(), client.Request{SenderPort: 1}); err != nil {
			t.Fatal(err)
		}
		if err := c.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		fs := hs.h.session(0)
		for range 5 {
			time.Sleep(20 * time.Second)
			fs.touch() // packets keep REFWAIT from expiring
		}
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("SERVWAIT closed an active connection")
		default:
		}
		if _, _, closed := fs.state(); closed != 0 {
			t.Fatal("REFWAIT released a session that receives packets")
		}
		if err := c.Stop(t.Context(), wire.AcceptOK); err != nil {
			t.Fatal(err)
		}
		// The Stop-Sessions resumes it.
		stopped := time.Now()
		<-done
		if idle := time.Since(stopped); idle != 10*time.Second {
			t.Errorf("connection closed %v after Stop-Sessions, want SERVWAIT", idle)
		}
		_ = c.Close()
	})
}

func TestRefWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hs := newHarness(t, server.Config{RefWait: 30 * time.Second, ServWait: time.Hour})
		r, done := hs.rawHandshake()
		r.request(validRequest())
		r.request(validRequest())
		r.send((&wire.StartSessions{}).Append(nil))
		r.recv(wire.StartAckSize)
		quiet, busy := hs.h.session(0), hs.h.session(1)
		time.Sleep(20 * time.Second)
		busy.touch()
		time.Sleep(10 * time.Second)
		synctest.Wait()
		if _, _, closed := quiet.state(); closed != 1 {
			t.Errorf("quiet session closed %d times after REFWAIT, want 1", closed)
		}
		if _, _, closed := busy.state(); closed != 0 {
			t.Error("busy session released")
		}
		time.Sleep(20 * time.Second)
		synctest.Wait()
		if _, _, closed := busy.state(); closed != 1 {
			t.Error("busy session not released after its own REFWAIT")
		}
		// Every session timed out: the connection is back to REQUEST_WAIT.
		if as := r.request(validRequest()); as.Accept != wire.AcceptOK {
			t.Errorf("request after REFWAIT: %+v", as)
		}
		select {
		case <-done:
			t.Error("connection closed")
		default:
		}
	})
}

// TestServWaitAfterRefWait: SERVWAIT, which a running session suspends, counts
// again from the moment REFWAIT ends the last session of the connection
// (RFC 5357 §3.1, RFC 5938 §3.6), with either kind of session control.
func TestServWaitAfterRefWait(t *testing.T) {
	const isc = wire.ModeIndividualSessionControl
	for _, features := range []wire.Modes{0, isc} {
		synctest.Test(t, func(t *testing.T) {
			hs := newHarness(t, server.Config{Modes: wire.ModeUnauthenticated | isc, RefWait: 30 * time.Second, ServWait: 10 * time.Second})
			conn, done := hs.dial(clientAddr)
			r := raw{t, conn}
			r.recv(wire.ServerGreetingSize)
			r.send((&wire.SetUpResponse{Mode: wire.ModeUnauthenticated | features}).Append(nil))
			r.recv(wire.ServerStartSize)
			sids := []wire.SID{r.request(validRequest()).SID, r.request(validRequest()).SID}
			if features == isc {
				r.send((&wire.SessionControl{Command: wire.CommandStartNSessions, SIDs: sids}).Append(nil))
				r.recv(wire.SessionControlSize(len(sids)))
			} else {
				r.send((&wire.StartSessions{}).Append(nil))
				r.recv(wire.StartAckSize)
			}
			start := time.Now()
			time.Sleep(20 * time.Second)
			hs.h.session(1).touch() // REFWAIT ends it 20 s after the other
			<-done
			if d := time.Since(start); d != 60*time.Second {
				t.Errorf("features %v: closed after %v, want SERVWAIT after the 50s of the last session", features, d)
			}
		})
	}
}

// TestStopAfterRefWait: a client is not told that REFWAIT ended a session, so
// it still counts it in Stop-Sessions, as RFC 5357 §3.8 asks. That count is
// accepted once, and so is one without the sessions that ended.
func TestStopAfterRefWait(t *testing.T) {
	stop := func(n uint32) []byte { return (&wire.StopSessions{Sessions: n}).Append(nil) }
	for _, tt := range []struct {
		name   string
		quiet  int      // sessions of three that REFWAIT ends
		stops  []uint32 // Stop-Sessions sent
		closed bool
	}{
		{"every session counted", 1, []uint32{3}, false},
		{"only the running ones counted", 1, []uint32{2}, false},
		{"too few", 1, []uint32{1}, true},
		{"too many", 1, []uint32{4}, true},
		{"none left, every session counted", 3, []uint32{3}, false},
		{"none left, none counted", 3, []uint32{0}, false},
		{"none left, some counted", 3, []uint32{2}, true},
		{"counted a second time", 3, []uint32{3, 3}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hs := newHarness(t, server.Config{RefWait: 30 * time.Second, ServWait: time.Hour})
				r, done := hs.rawHandshake()
				for range 3 {
					r.request(validRequest())
				}
				r.send((&wire.StartSessions{}).Append(nil))
				r.recv(wire.StartAckSize)
				time.Sleep(20 * time.Second)
				for i := tt.quiet; i < 3; i++ {
					hs.h.session(i).touch()
				}
				time.Sleep(15 * time.Second)
				synctest.Wait()
				if n := hs.s.Status().SessionsActive; n != 3-tt.quiet {
					t.Fatalf("%d sessions after REFWAIT, want %d", n, 3-tt.quiet)
				}
				for _, n := range tt.stops {
					r.send(stop(n))
				}
				synctest.Wait()
				select {
				case <-done:
					if !tt.closed {
						t.Error("connection closed")
					}
					return
				default:
				}
				if tt.closed {
					t.Fatal("connection left open")
				}
				for i := tt.quiet; i < 3; i++ {
					if _, until, _ := hs.h.session(i).state(); until.IsZero() {
						t.Errorf("session %d not stopped", i)
					}
				}
				if as := r.request(validRequest()); as.Accept != wire.AcceptOK {
					t.Errorf("request after stop: %+v", as)
				}
			})
		})
	}
}

func TestPartialMessage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hs := newHarness(t, server.Config{PartialMessageTimeout: 7 * time.Second})
		r, done := hs.rawHandshake()
		r.send(appendRequest(validRequest())[:50])
		start := time.Now()
		<-done
		if d := time.Since(start); d != 7*time.Second {
			t.Errorf("closed after %v", d)
		}
	})
}

func TestDisconnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hs := newHarness(t, server.Config{})
		r, done := hs.rawHandshake()
		req := validRequest()
		req.Timeout = ntptime.New(5, 0)
		r.request(req)
		r.send((&wire.StartSessions{}).Append(nil))
		r.recv(wire.StartAckSize)
		_ = r.conn.Close()
		<-done
		started := hs.h.session(0)
		_, stop, closed := started.state()
		if !stop.Equal(time.Now().Add(5*time.Second)) || closed != 0 {
			t.Errorf("started session: stop %v closed %d", stop, closed)
		}
		time.Sleep(5 * time.Second)
		synctest.Wait()
		if _, _, closed := started.state(); closed != 1 || len(hs.s.Sessions()) != 0 {
			t.Errorf("started session closed %d times after Timeout", closed)
		}
	})
}

func TestDisconnectReleasesAccepted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hs := newHarness(t, server.Config{})
		r, done := hs.rawHandshake()
		r.request(validRequest())
		_ = r.conn.Close()
		<-done
		if _, _, closed := hs.h.session(0).state(); closed != 1 {
			t.Errorf("accepted session closed %d times, want 1", closed)
		}
	})
}

// TestServe runs the server on a real TCP listener and shuts it down with
// sessions still draining.
func TestServe(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("cannot listen: %v", err)
	}
	hs := newHarness(t, server.Config{})
	ctx, cancel := context.WithCancel(t.Context())
	served := make(chan error)
	go func() { served <- hs.s.Serve(ctx, ln) }()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	c, err := client.Handshake(t.Context(), conn, client.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sess, err := c.Request(t.Context(), client.Request{SenderPort: 50000, Timeout: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if sess.Reflector.Addr() != netip.MustParseAddr("127.0.0.1") || hs.h.session(0).spec.Sender.Addr() != netip.MustParseAddr("127.0.0.1") {
		t.Errorf("session %+v spec %+v", sess, hs.h.session(0).spec)
	}
	if err := c.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := c.Stop(t.Context(), wire.AcceptOK); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := <-served; err != nil {
		t.Errorf("Serve: %v", err)
	}
	if _, _, closed := hs.h.session(0).state(); closed != 1 {
		t.Errorf("draining session closed %d times at shutdown, want 1", closed)
	}
	if st := hs.s.Status(); st.ConnectionsActive != 0 || st.SessionsActive != 0 {
		t.Errorf("status after shutdown = %+v", st)
	}
	_ = c.Close()
}

func TestServeListenerError(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("cannot listen: %v", err)
	}
	_ = ln.Close()
	hs := newHarness(t, server.Config{})
	if err := hs.s.Serve(t.Context(), ln); err == nil {
		t.Error("Serve on a closed listener succeeded")
	}
}

// pipeListener hands out one connection, then waits until it is closed.
type pipeListener struct {
	conn   net.Conn
	closed chan struct{}
	once   sync.Once
}

func (l *pipeListener) Accept() (net.Conn, error) {
	if c := l.conn; c != nil {
		l.conn = nil
		return c, nil
	}
	<-l.closed
	return nil, net.ErrClosed
}

func (l *pipeListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *pipeListener) Addr() net.Addr { return net.TCPAddrFromAddrPort(serverAddr) }

// drainServer runs Serve on one connection that starts a session for each
// timeout given to newDrainServer and then closes, so that every session
// drains for its Timeout. Each session's Close waits for its hold.
type drainServer struct {
	*harness
	cancel context.CancelFunc
	served chan error
}

func newDrainServer(t *testing.T, cfg server.Config, timeouts ...uint32) *drainServer {
	t.Helper()
	hs := newHarness(t, cfg)
	hs.h.hold = true
	c, s := net.Pipe()
	ln := &pipeListener{
		conn:   addrConn{s, net.TCPAddrFromAddrPort(serverAddr), net.TCPAddrFromAddrPort(clientAddr)},
		closed: make(chan struct{}),
	}
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	ds := &drainServer{harness: hs, cancel: cancel, served: make(chan error, 1)}
	go func() { ds.served <- hs.s.Serve(ctx, ln) }()

	r := hs.rawHandshakeOn(addrConn{c, net.TCPAddrFromAddrPort(clientAddr), net.TCPAddrFromAddrPort(serverAddr)})
	for _, timeout := range timeouts {
		req := validRequest()
		req.Timeout = ntptime.New(timeout, 0)
		if as := r.request(req); as.Accept != wire.AcceptOK {
			t.Fatalf("request: %+v", as)
		}
	}
	r.send((&wire.StartSessions{}).Append(nil))
	r.recv(wire.StartAckSize)
	_ = r.conn.Close()
	synctest.Wait()
	if n := len(hs.s.Sessions()); n != len(timeouts) {
		t.Fatalf("%d sessions draining, want %d", n, len(timeouts))
	}
	return ds
}

// running reports an error if Serve has returned.
func (ds *drainServer) running(t *testing.T, while string) {
	t.Helper()
	synctest.Wait()
	select {
	case err := <-ds.served:
		t.Errorf("Serve returned (%v) while %s", err, while)
		ds.served <- err
	default:
	}
}

// wait waits for Serve to return, an hour at most.
func (ds *drainServer) wait(t *testing.T) {
	t.Helper()
	select {
	case err := <-ds.served:
		if err != nil {
			t.Errorf("Serve: %v", err)
		}
	case <-time.After(time.Hour):
		t.Fatal("Serve did not return")
	}
}

// closedOnceBy checks that sess was closed once, by the given server path.
func closedOnceBy(t *testing.T, name string, sess *fakeSession, by string) {
	t.Helper()
	if got := sess.closers(); !slices.Equal(got, []string{by}) {
		t.Errorf("%s closed by %q, want once by %q", name, got, by)
	}
	if _, _, closed := sess.state(); closed != 1 {
		t.Errorf("%s: %d Close calls returned, want 1", name, closed)
	}
}

// TestServeWaitsForDrainRelease shuts the server down while the drain timer
// of a closed connection is still closing its session. The timer has taken
// the session out of the server's table already, so Serve must wait for the
// timer itself.
func TestServeWaitsForDrainRelease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ds := newDrainServer(t, server.Config{}, 5)
		time.Sleep(5 * time.Second) // the drain timer fires
		sess := ds.h.session(0)
		<-sess.closing
		if n := len(ds.s.Sessions()); n != 0 {
			t.Fatalf("%d sessions listed while the drain timer releases the last one", n)
		}

		ds.cancel()
		ds.running(t, "a released session was still closing")
		close(sess.hold)
		ds.wait(t)
		closedOnceBy(t, "session", sess, byDrainTimer)
	})
}

// TestServeStopsPendingDrainTimer shuts the server down before the drain
// timer of a closed connection fires. Shutdown stops the timer and closes the
// session itself, without waiting for the drain deadline.
func TestServeStopsPendingDrainTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ds := newDrainServer(t, server.Config{RefWait: 2 * time.Hour}, 3600)
		sess := ds.h.session(0)
		began := time.Now()
		ds.cancel()
		<-sess.closing
		ds.running(t, "shutdown was still closing a draining session")
		close(sess.hold)
		ds.wait(t)
		if d := time.Since(began); d != 0 {
			t.Errorf("Serve returned %v after cancel, want it not to wait for the drain deadline", d)
		}
		closedOnceBy(t, "session", sess, byShutdown)

		time.Sleep(2 * time.Hour) // past the drain deadline
		synctest.Wait()
		closedOnceBy(t, "session after its drain deadline", sess, byShutdown)
	})
}

// TestServeWaitsForDrainTimerAfterSnapshot lets a drain timer fire after
// shutdown has listed its session but before shutdown releases it: shutdown
// is still closing the other session. The timer closes the session; shutdown
// must neither close it again nor return before the timer is done.
func TestServeWaitsForDrainTimerAfterSnapshot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ds := newDrainServer(t, server.Config{}, 5, 10)
		a, b := ds.h.session(0), ds.h.session(1)
		ds.cancel()
		// Shutdown releases the sessions in map order: first is the one it
		// closes first, and stops the timer of.
		first, second := a, b
		select {
		case <-a.closing:
		case <-b.closing:
			first, second = b, a
		}
		time.Sleep(10 * time.Second) // the timer of the second session fires
		<-second.closing
		close(first.hold)
		ds.running(t, "a drain timer was still closing a session shutdown had listed")
		if got := second.closers(); len(got) != 1 {
			t.Errorf("second session closed by %q, want once", got)
		}
		close(second.hold)
		ds.wait(t)
		closedOnceBy(t, "first session", first, byShutdown)
		closedOnceBy(t, "second session", second, byDrainTimer)
	})
}

// TestServeDrainTimerRacesShutdown lets a drain timer fire at the instant
// shutdown, done closing the other session, goes on to release the timer's
// session. Either may release it first, and shutdown may find the timer fired
// but the session not yet released, which no test can force from outside the
// package. Whatever the order, the session is closed once and Serve returns
// only after that Close.
func TestServeDrainTimerRacesShutdown(t *testing.T) {
	var byShutdownRuns int
	const runs = 100
	for range runs {
		synctest.Test(t, func(t *testing.T) {
			ds := newDrainServer(t, server.Config{}, 5, 10)
			a, b := ds.h.session(0), ds.h.session(1)
			began := time.Now()
			ds.cancel()
			first, second, deadline := a, b, began.Add(10*time.Second)
			select {
			case <-a.closing:
			case <-b.closing:
				first, second, deadline = b, a, began.Add(5*time.Second)
			}
			time.Sleep(time.Until(deadline)) // wake with the second timer
			close(first.hold)
			<-second.closing
			ds.running(t, "the second session was still closing")
			close(second.hold)
			ds.wait(t)
			closedOnceBy(t, "first session", first, byShutdown)
			by := second.closers()
			if len(by) != 1 || by[0] == byOther {
				t.Fatalf("second session closed by %q, want once by shutdown or its drain timer", by)
			}
			if _, _, closed := second.state(); closed != 1 {
				t.Errorf("second session: %d Close calls returned, want 1", closed)
			}
			if by[0] == byShutdown {
				byShutdownRuns++
			}
		})
	}
	t.Logf("shutdown released the second session in %d of %d runs", byShutdownRuns, runs)
}

func TestConfig(t *testing.T) {
	bad := []server.Config{
		{ACL: []netip.Prefix{{}}},
		{MaxConnections: -1},
		{MaxConnectionsPerSource: -1},
		{MaxSessionsPerSource: -1},
		{IPv6SourcePrefix: 31},
		{IPv6SourcePrefix: 129},
		{SetupTimeout: -1},
		{ServWait: -1},
		{TestPorts: server.PortRange{Low: 30000, High: 20000}},
		{Count: 512},
		{Count: 1000},
		{Count: 3072},
	}
	for _, c := range bad {
		if _, err := server.New(c, &fakeHandler{}, nil); err == nil {
			t.Errorf("New(%+v) succeeded", c)
		}
	}
	if _, err := server.New(server.Config{}, nil, nil); err == nil {
		t.Error("New with a nil handler succeeded")
	}
	d := server.Config{}.WithDefaults()
	if d.MaxConnections != 64 || d.MaxSessionsPerConnection != 16 || d.MaxSessions != 1024 || d.MaxConnectionsPerSource != 0 || d.MaxSessionsPerSource != 0 || d.IPv6SourcePrefix != 64 ||
		d.SetupTimeout != 30*time.Second || d.RequirePeerSender || d.ServWait != 900*time.Second ||
		d.RefWait != 900*time.Second || d.PartialMessageTimeout != 60*time.Second || d.TestPorts != (server.PortRange{Low: 20000, High: 29999}) ||
		d.MaxPadding != 9000 || d.Count != 2048 || d.Rand == nil || d.Now == nil {
		t.Errorf("defaults = %+v", d)
	}
}

func TestSessionStateString(t *testing.T) {
	var got []string
	for _, s := range []server.SessionState{server.SessionAccepted, server.SessionActive, server.SessionDraining, 0} {
		got = append(got, s.String())
	}
	if !slices.Equal(got, []string{"accepted", "active", "draining", "unknown"}) {
		t.Errorf("names = %v", got)
	}
}

func appendRequest(r wire.RequestTWSession) []byte { return r.Append(nil) }

// TestHugeTimeoutIsCappedAtRefWait checks that a client cannot hold a
// session past REFWAIT by asking for a huge Timeout, neither by stopping it
// nor by disconnecting (xreview C1).
func TestHugeTimeoutIsCappedAtRefWait(t *testing.T) {
	for _, stop := range []bool{true, false} {
		name := "disconnect"
		if stop {
			name = "stop-sessions"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hs := newHarness(t, server.Config{RefWait: 30 * time.Second, ServWait: time.Hour})
				r, done := hs.rawHandshake()
				req := validRequest()
				req.Timeout = ntptime.FromDuration(100 * 365 * 24 * time.Hour)
				r.request(req)
				r.send((&wire.StartSessions{}).Append(nil))
				r.recv(wire.StartAckSize)
				if stop {
					r.send((&wire.StopSessions{Sessions: 1}).Append(nil))
				} else {
					_ = r.conn.Close()
					<-done
				}
				synctest.Wait()
				if _, until, _ := hs.h.session(0).state(); !until.Equal(time.Now().Add(30 * time.Second)) {
					t.Errorf("reflecting until %v, want REFWAIT from now", until)
				}
				time.Sleep(30 * time.Second)
				synctest.Wait()
				if _, _, closed := hs.h.session(0).state(); closed != 1 || hs.s.Status().SessionsActive != 0 {
					t.Errorf("session closed %d times, %d active after REFWAIT", closed, hs.s.Status().SessionsActive)
				}
			})
		})
	}
}

func TestPrivilegedRequestedPort(t *testing.T) {
	tests := []struct {
		requested, want uint16
	}{
		{123, 20000},  // privileged: an alternate port instead
		{1023, 20000}, // privileged
		{862, 862},    // TWAMP's own port is honored
		{1024, 1024},
		{50000, 50000},
	}
	for _, tt := range tests {
		synctest.Test(t, func(t *testing.T) {
			hs := newHarness(t, server.Config{})
			r, _ := hs.rawHandshake()
			req := validRequest()
			req.ReceiverPort = tt.requested
			if as := r.request(req); as.Accept != wire.AcceptOK || as.Port != tt.want {
				t.Errorf("requested %d: Accept-Session %+v, want port %d", tt.requested, as, tt.want)
			}
		})
	}
	synctest.Test(t, func(t *testing.T) {
		// A privileged port inside the configured test range is honored.
		hs := newHarness(t, server.Config{TestPorts: server.PortRange{Low: 800, High: 900}})
		r, _ := hs.rawHandshake()
		req := validRequest()
		req.ReceiverPort = 850
		if as := r.request(req); as.Port != 850 {
			t.Errorf("Accept-Session %+v, want 850", as)
		}
	})
}

// TestWellKnownReceiverPort: a Control-Client asks for the TWAMP-Test Receiver
// Port 862 for two sessions at a time (RFC 8545 §5.1). The first gets it, and
// the second an alternate port, with which it goes on.
func TestWellKnownReceiverPort(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hs := newHarness(t, server.Config{})
		c, _, done := hs.handshake()
		for i, want := range []uint16{862, 20000} {
			s, err := c.Request(t.Context(), client.Request{SenderPort: 50000 + uint16(i), ReceiverPort: 862})
			if err != nil {
				t.Fatal(err)
			}
			if s.Request.ReceiverPort != 862 || s.Reflector != netip.AddrPortFrom(serverAddr.Addr(), want) || s.AlternatePort != (want != 862) {
				t.Errorf("session %d: %+v, want port %d", i, s, want)
			}
			hs.h.inUse[862] = true
		}
		if err := c.Start(t.Context()); err != nil {
			t.Error(err)
		}
		if got := hs.s.Sessions(); len(got) != 2 || got[0].State != server.SessionActive || got[1].State != server.SessionActive {
			t.Errorf("sessions after the start: %+v", got)
		}
		_ = c.Close()
		<-done
	})
}

// TestInjectedClockDoesNotShiftDeadlines checks that SERVWAIT follows the
// real clock even when Config.Now is far from it (xreview m4).
func TestInjectedClockDoesNotShiftDeadlines(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hs := newHarness(t, server.Config{
			ServWait: 5 * time.Second,
			Now:      func() time.Time { return time.Now().Add(-100 * 24 * time.Hour) },
		})
		r, done := hs.rawHandshake()
		_ = r
		start := time.Now()
		<-done
		if d := time.Since(start); d != 5*time.Second {
			t.Errorf("SERVWAIT closed after %v, want 5s", d)
		}
	})
}

// flakyListener fails Accept with err the first n times.
type flakyListener struct {
	net.Listener
	mu  sync.Mutex
	n   int
	err error
}

func (l *flakyListener) Accept() (net.Conn, error) {
	l.mu.Lock()
	if l.n > 0 {
		l.n--
		l.mu.Unlock()
		return nil, l.err
	}
	l.mu.Unlock()
	return l.Listener.Accept()
}

// TestServeRetriesTemporaryAcceptErrors checks that a temporary Accept error
// does not end Serve, and that a permanent one on one listener leaves the
// other serving (xreview M1, m6).
func TestServeRetriesTemporaryAcceptErrors(t *testing.T) {
	listen := func() net.Listener {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Skipf("cannot listen: %v", err)
		}
		return ln
	}
	emfile := &net.OpError{Op: "accept", Net: "tcp", Err: os.NewSyscallError("accept4", syscall.EMFILE)}
	flaky := &flakyListener{Listener: listen(), n: 3, err: emfile}
	broken := &flakyListener{Listener: listen(), n: 1, err: errors.New("permanent failure")}
	hs := newHarness(t, server.Config{})
	ctx, cancel := context.WithCancel(t.Context())
	served := make(chan error, 1)
	go func() { served <- hs.s.Serve(ctx, flaky, broken) }()

	conn, err := net.Dial("tcp", flaky.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	c, err := client.Handshake(t.Context(), conn, client.Config{})
	if err != nil {
		t.Fatalf("handshake after temporary accept errors: %v", err)
	}
	if _, err := c.Request(t.Context(), client.Request{SenderPort: 50000}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-served:
		t.Fatalf("Serve ended while a listener still serves: %v", err)
	default:
	}
	cancel()
	err = <-served
	if err == nil || !strings.Contains(err.Error(), "permanent failure") {
		t.Errorf("Serve = %v, want the permanent failure of the broken listener", err)
	}
	if st := hs.s.Status(); st.SessionsActive != 0 || st.ConnectionsActive != 0 {
		t.Errorf("status after Serve = %+v", st)
	}
	_ = c.Close()
}

// TestServeConcurrentCalls checks that two Serve calls sharing a server end
// cleanly, the last one releasing the sessions (xreview m6).
func TestServeConcurrentCalls(t *testing.T) {
	ln1, err1 := net.Listen("tcp", "127.0.0.1:0")
	ln2, err2 := net.Listen("tcp", "127.0.0.1:0")
	if err1 != nil || err2 != nil {
		t.Skip("cannot listen")
	}
	hs := newHarness(t, server.Config{})
	ctx1, cancel1 := context.WithCancel(t.Context())
	ctx2, cancel2 := context.WithCancel(t.Context())
	done1, done2 := make(chan error, 1), make(chan error, 1)
	go func() { done1 <- hs.s.Serve(ctx1, ln1) }()
	go func() { done2 <- hs.s.Serve(ctx2, ln2) }()

	conn, err := net.Dial("tcp", ln2.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	c, err := client.Handshake(t.Context(), conn, client.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Request(t.Context(), client.Request{SenderPort: 50000}); err != nil {
		t.Fatal(err)
	}
	cancel1()
	if err := <-done1; err != nil {
		t.Fatal(err)
	}
	// The first call ending leaves the second call's session alone.
	if n := hs.s.Status().SessionsActive; n != 1 {
		t.Errorf("sessions after the first Serve ended = %d, want 1", n)
	}
	cancel2()
	if err := <-done2; err != nil {
		t.Fatal(err)
	}
	if st := hs.s.Status(); st.SessionsActive != 0 || st.ConnectionsActive != 0 {
		t.Errorf("status after both = %+v", st)
	}
	_ = c.Close()
}

func TestServeNeedsAListener(t *testing.T) {
	hs := newHarness(t, server.Config{})
	if err := hs.s.Serve(t.Context()); err == nil {
		t.Error("Serve without listeners succeeded")
	}
}

// TestRequestFamily checks that a session takes the address family of its
// control connection (SPEC §5.8, audit W7).
func TestRequestFamily(t *testing.T) {
	tests := []struct {
		name     string
		from, to string
		ipvn     uint8
		accept   wire.Accept
	}{
		{"IPv4 over IPv4", "192.0.2.1:40000", "198.51.100.2:862", wire.IPVN4, wire.AcceptOK},
		{"IPv6 over IPv4", "192.0.2.1:40000", "198.51.100.2:862", wire.IPVN6, wire.AcceptNotSupported},
		{"IPv4 over IPv6", "[2001:db8::1]:40000", "[2001:db8::2]:862", wire.IPVN4, wire.AcceptNotSupported},
		{"IPv6 over IPv6", "[2001:db8::1]:40000", "[2001:db8::2]:862", wire.IPVN6, wire.AcceptOK},
		{"IPv4 over IPv4-mapped", "[::ffff:192.0.2.1]:40000", "[::ffff:198.51.100.2]:862", wire.IPVN4, wire.AcceptOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hs := newHarness(t, server.Config{})
				conn, _ := hs.dialTo(netip.MustParseAddrPort(tt.from), netip.MustParseAddrPort(tt.to))
				r := hs.rawHandshakeOn(conn)
				req := validRequest()
				req.IPVN = tt.ipvn
				if as := r.request(req); as.Accept != tt.accept {
					t.Errorf("Accept-Session = %+v, want accept %v", as, tt.accept)
				}
			})
		})
	}
}

// TestRequestMappedAddress: over IPv6, an IPv4-mapped address of one end only
// makes a session between two families, whose replies could not be sent.
func TestRequestMappedAddress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hs := newHarness(t, server.Config{})
		conn, _ := hs.dialTo(netip.MustParseAddrPort("[2001:db8::1]:40000"), netip.MustParseAddrPort("[2001:db8::2]:862"))
		r := hs.rawHandshakeOn(conn)
		mapped := netip.MustParseAddr("::ffff:192.0.2.7").As16()
		receiver, sender := validRequest(), validRequest()
		receiver.IPVN, receiver.ReceiverAddress = wire.IPVN6, mapped
		sender.IPVN, sender.SenderAddress = wire.IPVN6, mapped
		for _, req := range []wire.RequestTWSession{receiver, sender} {
			if as := r.request(req); as.Accept != wire.AcceptNotSupported {
				t.Errorf("Accept-Session = %+v, want accept %v", as, wire.AcceptNotSupported)
			}
		}
		if n := len(hs.h.sessions); n != 0 {
			t.Errorf("%d sessions opened", n)
		}
	})
}

// TestIPv4MappedControlConnection runs the server on a dual-stack [::]
// listener and connects over IPv4: the control connection then has
// IPv4-mapped addresses, which must count as IPv4 for IPVN, the bind address
// and the SID (SPEC §11.3, audit W12).
func TestIPv4MappedControlConnection(t *testing.T) {
	ln, err := net.Listen("tcp", "[::]:0")
	if err != nil {
		skipWithoutIPv6(t, err)
	}
	// Without IPv6, Go takes [::] for 0.0.0.0, and no address is mapped.
	if a := ln.Addr().(*net.TCPAddr); a.IP.To4() != nil {
		_ = ln.Close()
		skipWithoutIPv6(t, fmt.Errorf("listening on %v instead of [::]", a))
	}
	hs := newHarness(t, server.Config{})
	ctx, cancel := context.WithCancel(t.Context())
	served := make(chan error)
	go func() { served <- hs.s.Serve(ctx, ln) }()
	defer func() { cancel(); <-served }()

	port := ln.Addr().(*net.TCPAddr).Port
	conn, err := net.Dial("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		skipWithoutIPv6(t, fmt.Errorf("no IPv4 to a dual-stack listener: %w", err))
	}
	c, err := client.Handshake(t.Context(), conn, client.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	sess, err := c.Request(t.Context(), client.Request{SenderPort: 50000})
	if err != nil {
		t.Fatal(err)
	}
	if sess.Request.IPVN != wire.IPVN4 {
		t.Errorf("client sent IPVN %d", sess.Request.IPVN)
	}
	spec := hs.h.session(0).spec
	lo := netip.MustParseAddr("127.0.0.1")
	if spec.Local.Addr() != lo || spec.Sender.Addr() != lo || spec.ControlPeer.Addr() != lo || [4]byte(spec.SID[:4]) != [4]byte{127, 0, 0, 1} {
		t.Errorf("session spec %+v: want plain IPv4 addresses", spec)
	}
}

// skipWithoutIPv6 skips the test on a host that lacks the IPv6 it needs, as
// err says. With GOTWAMP_REQUIRE_IPV6 set, as in CI, it fails the test
// instead: a skip is easy to miss, and would leave IPv6 untested.
func skipWithoutIPv6(t *testing.T, err error) {
	t.Helper()
	if os.Getenv("GOTWAMP_REQUIRE_IPV6") != "" {
		t.Fatalf("GOTWAMP_REQUIRE_IPV6 is set, but this host lacks the IPv6 the test needs: %v", err)
	}
	t.Skipf("this host lacks the IPv6 the test needs: %v", err)
}

// syncBuffer is a bytes.Buffer safe for a logger and a test reading it.
type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// TestConnectionCloseLogged checks that the operator sees, at the default
// level, why the server closed a control connection.
func TestConnectionCloseLogged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out syncBuffer
		hs := newHarness(t, server.Config{})
		s, err := server.New(server.Config{Rand: &testRand{}}, hs.h, slog.New(slog.NewTextHandler(&out, nil)))
		if err != nil {
			t.Fatal(err)
		}
		hs.s = s
		r, done := hs.rawHandshake()
		r.send((&wire.StopSessions{Sessions: 3}).Append(nil)) // nothing was started
		<-done
		log := out.String()
		if !strings.Contains(log, "level=INFO") || !strings.Contains(log, `msg="control server: connection closed"`) ||
			!strings.Contains(log, "protocol violation") {
			t.Errorf("log:\n%s", log)
		}
	})
}
