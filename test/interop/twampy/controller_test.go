//go:build interop

package twampy_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/control/server"
	"github.com/Akkanbe/gotwamp/internal/reflector"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
	"github.com/Akkanbe/gotwamp/test/interop/interoptest"
)

// controlPort is where twampy looks for the TWAMP-Control server. It has no
// option for another one.
//
//declscope:shared // gotwampd listens there in the test of the binaries
const controlPort = 862

// listenControl listens on the port twampy connects to. It skips the test when
// the user may not bind it.
//
//declscope:shared // the test of the binaries finds out with it whether gotwampd can
func listenControl(t *testing.T, f family) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", f.at(controlPort).String())
	if errors.Is(err, syscall.EACCES) {
		t.Skipf("twampy connects to port 862 only: run as root, or lower net.ipv4.ip_unprivileged_port_start (%v)", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	return ln
}

// fullServer is gotwampd's TWAMP-Control server with the Full reflector, and
// what the tests want to know about its sessions.
type fullServer struct {
	*server.Server
	full *reflector.Full

	mu    sync.Mutex
	log   bytes.Buffer
	specs []server.SessionSpec
	taps  []*interoptest.Tap
}

// Write takes the log of the server.
func (s *fullServer) Write(b []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.log.Write(b)
}

// Open implements server.SessionHandler.
func (s *fullServer) Open(spec server.SessionSpec) (server.Session, error) {
	sess, err := s.full.Open(spec)
	if err == nil {
		s.mu.Lock()
		s.specs = append(s.specs, spec)
		s.mu.Unlock()
	}
	return sess, err
}

// sessions returns the sessions opened so far, each with the packets that
// arrived for it.
func (s *fullServer) sessions(t *testing.T) ([]server.SessionSpec, [][]interoptest.Datagram) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.specs) != len(s.taps) {
		t.Fatalf("%d sessions on %d sockets", len(s.specs), len(s.taps))
	}
	var requests [][]interoptest.Datagram
	for _, c := range s.taps {
		_, received := c.Capture()
		requests = append(requests, received)
	}
	return slices.Clone(s.specs), requests
}

// awaitLog waits until the log of the server has text.
func (s *fullServer) awaitLog(t *testing.T, text string) {
	t.Helper()
	logged := func() string {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.log.String()
	}
	for deadline := time.Now().Add(5 * time.Second); !strings.Contains(logged(), text); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the server did not log %q:\n%s", text, logged())
		}
	}
}

// startServer runs the server on f's loopback address until the test ends.
// lose, when set, picks the packets that are lost before or after the
// reflector.
func startServer(t *testing.T, f family, cfg server.Config, fullCfg reflector.FullConfig, lose func(interoptest.Datagram) bool) *fullServer {
	t.Helper()
	ln := listenControl(t, f)
	s := &fullServer{}
	var err error
	s.full, err = reflector.NewFull(fullCfg, reflector.Deps{
		Listen: func(network string, local netip.AddrPort, opts tstamp.Options) (tstamp.Conn, error) {
			conn, err := interoptest.ListenTap(network, local, opts)
			if err != nil {
				return nil, err
			}
			conn.LoseSent, conn.LoseReceived = lose, lose
			s.mu.Lock()
			s.taps = append(s.taps, conn)
			s.mu.Unlock()
			return conn, nil
		},
	})
	if err == nil {
		s.Server, err = server.New(cfg, s, slog.New(slog.NewTextHandler(s, nil)))
	}
	if err != nil {
		_ = ln.Close()
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx, ln) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})
	return s
}

// runController runs twampy controller from its fixed port, on the wildcard
// address as by default.
//
//declscope:shared // the test of the binaries measures with it
func runController(t *testing.T, f family, args ...string) report {
	t.Helper()
	return runPeer(t, append(append([]string{"controller", "-i", "10"}, args...), f.at(fullPort).String(), ":28943")...)
}

// refused is what twampy prints for an Accept-Session with Accept 3.
const refused = "ERROR CODE 3 in <<Session Accept>>"

// checkRefused checks that s refused twampy, whose output is r, for the
// address family in the request.
func checkRefused(t *testing.T, s *fullServer, r report) {
	t.Helper()
	if !strings.Contains(r.log, refused) || len(r.sent) != 0 {
		t.Errorf("twampy sent %d test packets, want %q\n%s", len(r.sent), refused, r.log)
	}
	if specs, _ := s.sessions(t); len(specs) != 0 {
		t.Errorf("%d sessions were opened", len(specs))
	}
}

// I-14, TWAMP Full: twampy controller, a Control-Client and Session-Sender, →
// gotwampd. Its request has zero addresses, Start Time 0, DSCP 0 and Padding
// Length 0, whatever its options say.
//
// Over IPv6 it still writes 4 to the IPVN field, and gotwampd refuses that
// (SPEC §5.5): a defect of the peer, recorded here.
func TestControllerToGotwampd(t *testing.T) {
	const count = 100
	eachFamily(t, func(t *testing.T, f family) {
		t.Log(peerVersion(t))
		if f.loopback.Is6() {
			s := startServer(t, f, server.Config{}, reflector.FullConfig{}, nil)
			checkRefused(t, s, runController(t, f))
			return
		}
		for _, c := range []struct {
			name string
			args []string
		}{
			{"defaults", nil},
			{"padding 27", []string{"--padding", "27"}},
			{"padding 1000", []string{"--padding", "1000"}},
		} {
			t.Run(c.name, func(t *testing.T) {
				s := startServer(t, f, server.Config{TestPorts: alternatePorts}, reflector.FullConfig{}, nil)
				r := runController(t, f, c.args...)
				r.checkMeasured(t, count, 0)
				specs, requests := s.sessions(t)
				if len(specs) != 1 || len(requests[0]) != count {
					t.Fatalf("%d sessions, want 1 with %d packets", len(specs), count)
				}
				// The requested port, outside test_port_range, is used
				// (honor_requested_port, CMP-17).
				if p := specs[0]; p.Local != f.at(fullPort) || p.Sender != f.at(twampyPort) || p.DSCP != 0 || p.PaddingLength != 0 ||
					p.Timeout != 3*time.Second || !p.StartTime.IsZero() || p.Security != wire.SecurityUnauthenticated {
					t.Errorf("session %+v", p)
				}
				if q := requests[0][0]; q.TTL != 64 || q.TOS != defaultTOS {
					t.Errorf("request with TTL %d TOS %d, want 64 and %d", q.TTL, q.TOS, defaultTOS)
				}
				// Its Stop-Sessions names no session. RFC 5357 §3.8 has the
				// server close the connection for it. twampy is done by then.
				s.awaitLog(t, "stop-sessions for 0 sessions, 1 started")
			})
		}
	})
}

// alternatePorts is a test_port_range without the port twampy asks for.
var alternatePorts = server.PortRange{Low: 28950, High: 28959}

// twampy controller tells on which way packets were lost by gotwampd's
// Sequence Number.
func TestControllerLossDirection(t *testing.T) {
	eachFamily(t, func(t *testing.T, f family) {
		if f.loopback.Is6() {
			t.Skip("twampy controller does not work over IPv6: see TestControllerToGotwampd")
		}
		startServer(t, f, server.Config{}, reflector.FullConfig{}, loseSome(true))
		runController(t, f, "-c", "20").checkLossSplit(t)
	})
}

// twampy does not read the Port field of Accept-Session: it sends to the port
// it asked for even when the server gives it another one, and so loses every
// packet, a defect of the peer. Here honor_requested_port is false (CMP-17); a
// port in use has the same effect.
func TestControllerIgnoresAlternatePort(t *testing.T) {
	eachFamily(t, func(t *testing.T, f family) {
		if f.loopback.Is6() {
			t.Skip("twampy controller does not work over IPv6: see TestControllerToGotwampd")
		}
		s := startServer(t, f, server.Config{TestPorts: alternatePorts, IgnoreRequestedPort: true}, reflector.FullConfig{}, nil)
		r := runController(t, f, "-c", "10")
		if !r.noStats || len(r.sent) != 10 {
			t.Errorf("twampy sent %d packets and got %d replies, want none", len(r.sent), len(r.replies))
		}
		specs, requests := s.sessions(t)
		if len(specs) != 1 || len(requests[0]) != 0 || specs[0].Local.Port() < alternatePorts.Low || specs[0].Local.Port() > alternatePorts.High {
			t.Errorf("sessions %+v", specs)
		}
	})
}

// For the same reason a second run right after the first measures the wrong
// session: the first one still holds the port, as gotwampd reflects for the
// Timeout of the request, 3 s, after the end of a session (RFC 5357 §3.8), and
// goes on with its Sequence Numbers. The loss of the round trip is right.
func TestControllerBackToBack(t *testing.T) {
	const count = 10
	eachFamily(t, func(t *testing.T, f family) {
		if f.loopback.Is6() {
			t.Skip("twampy controller does not work over IPv6: see TestControllerToGotwampd")
		}
		s := startServer(t, f, server.Config{TestPorts: alternatePorts}, reflector.FullConfig{}, nil)
		for _, first := range []int{0, count} {
			runController(t, f, "-c", "10").checkMeasured(t, count, first)
		}
		specs, requests := s.sessions(t)
		if len(specs) != 2 || specs[0].Local != f.at(fullPort) || specs[1].Local == f.at(fullPort) ||
			len(requests[0]) != 2*count || len(requests[1]) != 0 {
			t.Errorf("sessions %+v", specs)
		}
	})
}

// The request of twampy controller names no Sender Address, so gotwampd takes
// that of the control connection, which twampy does not bind. With another
// local address for the test packets every one is dropped, unless
// verify_sender is none (CMP-09).
func TestControllerSourceAddress(t *testing.T) {
	eachFamily(t, func(t *testing.T, f family) {
		if f.loopback.Is6() {
			t.Skip("::1 is the only loopback address of IPv6")
		}
		local := "127.0.0.2:28943"
		for _, c := range []struct {
			name   string
			verify reflector.VerifySender
		}{{"address", reflector.VerifyAddress}, {"none", reflector.VerifyNone}} {
			t.Run(c.name, func(t *testing.T) {
				s := startServer(t, f, server.Config{}, reflector.FullConfig{VerifySender: c.verify}, nil)
				r := runPeer(t, "controller", "-i", "10", "-c", "10", f.at(fullPort).String(), local)
				if c.verify == reflector.VerifyNone {
					r.checkMeasured(t, 10, 0)
				} else if n := s.full.Counters(); !r.noStats || n.Received != 10 || n.Dropped[reflector.DropUnknownSession] != 10 {
					t.Errorf("twampy got %d replies, the reflector counted %+v", len(r.replies), n)
				}
			})
		}
	})
}

// twampy controlclient asks for a session on behalf of a sender elsewhere,
// here a twampy sender on the same host, and never stops it.
func TestControlClientToGotwampd(t *testing.T) {
	const count = 100
	eachFamily(t, func(t *testing.T, f family) {
		s := startServer(t, f, server.Config{}, reflector.FullConfig{}, nil)
		// Over IPv6 it only takes the unspecified address, which it writes
		// as zeros and with IPVN 6.
		named := f.at(twampyPort)
		if f.loopback.Is6() {
			named = netip.AddrPortFrom(netip.IPv6Unspecified(), twampyPort)
		}
		stop := startPeer(t, "controlclient", "-d", named.String(), f.at(fullPort).String())
		for deadline := time.Now().Add(30 * time.Second); s.active() == 0; time.Sleep(20 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("no session started\n%s", stop())
			}
		}
		runPeer(t, "sender", "-i", "10", f.at(fullPort).String(), f.at(twampyPort).String()).checkMeasured(t, count, 0)
		if specs, _ := s.sessions(t); len(specs) != 1 || specs[0].Sender != f.at(twampyPort) || specs[0].Local != f.at(fullPort) {
			t.Errorf("sessions %+v", specs)
		}
		stop()
		s.awaitLog(t, "reason=EOF")
	})
}

// active returns the number of sessions that reflect.
func (s *fullServer) active() int {
	n := 0
	for _, info := range s.Sessions() {
		if info.State == server.SessionActive {
			n++
		}
	}
	return n
}

// gotwampd refuses a request whose IPVN is not the address family of the
// control connection (SPEC §5.5). twampy controlclient makes one with [::] as
// the address of the sender, which is IPVN 6, and an IPv4 server.
func TestControlClientFamilyMismatch(t *testing.T) {
	eachFamily(t, func(t *testing.T, f family) {
		if f.loopback.Is6() {
			t.Skip("TestControllerToGotwampd has the mismatch over IPv6")
		}
		s := startServer(t, f, server.Config{}, reflector.FullConfig{}, nil)
		checkRefused(t, s, runPeer(t, "controlclient", "[::]:28943", f.at(fullPort).String()))
	})
}
