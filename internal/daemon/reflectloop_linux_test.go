package daemon

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/control/client"
	"github.com/Akkanbe/gotwamp/internal/control/server"
	"github.com/Akkanbe/gotwamp/internal/reflector"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
	"github.com/Akkanbe/gotwamp/internal/twamp/errest"
	"github.com/Akkanbe/gotwamp/internal/twamp/ntptime"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// The hosts of the tests: the client, on 127.0.0.1, asks reflectors that have
// addresses of their own.
var (
	loopHostA = netip.MustParseAddr("127.0.0.2")
	loopHostB = netip.MustParseAddr("127.0.0.3")
)

// gatedConn is a socket whose packets wait in the kernel until gate closes.
type gatedConn struct {
	tstamp.Conn
	gate <-chan struct{}
}

func (c gatedConn) ReadFrom(b []byte) (int, netip.AddrPort, tstamp.RxMeta, error) {
	<-c.gate
	return c.Conn.ReadFrom(b)
}

// gatedReflector is a control server and a Full reflector on loopHostA, with
// the default sender_address (any), whose sessions read nothing until open.
type gatedReflector struct {
	full *reflector.Full
	srv  *server.Server
	addr netip.AddrPort
	open func()
}

func startGatedReflector(t *testing.T) *gatedReflector {
	t.Helper()
	gate := make(chan struct{})
	r := &gatedReflector{open: sync.OnceFunc(func() { close(gate) })}
	var err error
	r.full, err = reflector.NewFull(reflector.FullConfig{}, reflector.Deps{
		Listen: func(network string, local netip.AddrPort, opts tstamp.Options) (tstamp.Conn, error) {
			c, err := tstamp.Listen(network, local, opts)
			if err != nil {
				return nil, err
			}
			return gatedConn{Conn: c, gate: gate}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if r.srv, err = server.New(server.Config{}, r.full, nil); err != nil {
		t.Fatal(err)
	}
	ln, err := net.ListenTCP("tcp4", net.TCPAddrFromAddrPort(netip.AddrPortFrom(loopHostA, 0)))
	if err != nil {
		t.Fatal(err)
	}
	r.addr = ln.Addr().(*net.TCPAddr).AddrPort()
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- r.srv.Serve(ctx, ln) }()
	t.Cleanup(func() {
		r.open() // closing a session waits for its reader
		cancel()
		if err := <-served; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})
	return r
}

// startLoopDaemon starts a daemon whose control server listens on loopHostB.
func startLoopDaemon(t *testing.T, senderAddress string) *running {
	t.Helper()
	c := testConfig(t)
	c.Reflector.Control.Listen = []string{netip.AddrPortFrom(loopHostB, 0).String()}
	c.Reflector.Control.SenderAddress = senderAddress
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	r := start(t, c, Options{})
	t.Cleanup(func() { r.stop(t) })
	return r
}

// loopClient opens a control connection from 127.0.0.1.
func loopClient(t *testing.T, to netip.AddrPort) *client.Client {
	t.Helper()
	d := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)}}
	conn, err := d.DialContext(t.Context(), "tcp4", to.String())
	if err != nil {
		t.Fatal(err)
	}
	c, err := client.Handshake(t.Context(), conn, client.Config{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// loopSocket binds a UDP port of host below the ephemeral range, so that no
// other socket is given the port between its close and its next use.
func loopSocket(t *testing.T, host netip.Addr) (*net.UDPConn, netip.AddrPort) {
	t.Helper()
	for port := uint16(30000); port < 30100; port++ {
		at := netip.AddrPortFrom(host, port)
		if c, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(at)); err == nil {
			t.Cleanup(func() { _ = c.Close() })
			return c, at
		}
	}
	t.Fatalf("no free port on %v", host)
	return nil, netip.AddrPort{}
}

// sendLoopSeed sends one Session-Sender packet.
func sendLoopSeed(t *testing.T, from *net.UDPConn, to netip.AddrPort) {
	t.Helper()
	p := wire.SenderPacket{Timestamp: ntptime.FromTime(time.Now()), ErrorEstimate: errest.Compute(time.Millisecond, true), Padding: make([]byte, 27)}
	if _, err := from.WriteToUDPAddrPort(p.Append(nil), to); err != nil {
		t.Fatal(err)
	}
}

// TestReflectLoop: with sender_address any, a client makes two Full
// reflectors, a daemon among them, name each other as the sender, and one
// packet bounces between them (SPEC §6.4.1, §12.3).
//
// An attacker would spoof the source of that packet. The test needs no such
// privilege: it sends the packet from the port of the daemon's session before
// the daemon has it, and the other reflector reads it once both sessions run.
func TestReflectLoop(t *testing.T) {
	a := startGatedReflector(t)
	b := startLoopDaemon(t, "any")
	seed, atB := loopSocket(t, loopHostB)

	ctlA := loopClient(t, a.addr)
	sessA, err := ctlA.Request(t.Context(), client.Request{
		SenderAddress: loopHostB, SenderPort: atB.Port(), PaddingLength: 27, Timeout: time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := ctlA.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	sendLoopSeed(t, seed, sessA.Reflector)
	if err := seed.Close(); err != nil {
		t.Fatal(err)
	}

	ctlB := loopClient(t, b.d.ControlAddrs()[0])
	sessB, err := ctlB.Request(t.Context(), client.Request{
		SenderAddress: loopHostA, SenderPort: sessA.Reflector.Port(), ReceiverPort: atB.Port(), PaddingLength: 27, Timeout: time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if sessB.Reflector != atB {
		t.Fatalf("the daemon reflects at %v, not at %v", sessB.Reflector, atB)
	}
	if err := ctlB.Start(t.Context()); err != nil {
		t.Fatal(err)
	}

	if n := a.full.Counters().Received; n != 0 {
		t.Fatalf("%d packets read before the gate opened", n)
	}
	a.open()
	const reflections = 1000
	waitFor(t, "the packet to loop", func() bool { return a.full.Counters().Reflected > reflections })

	// The end of one of the sessions ends the loop.
	if err := ctlA.Stop(t.Context(), wire.AcceptOK); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the session to end", func() bool { return len(a.srv.Sessions()) == 0 })
	if err := ctlB.Stop(t.Context(), wire.AcceptOK); err != nil {
		t.Fatal(err)
	}
}

// TestReflectLoopPeer: with sender_address peer, the daemon refuses the
// session that names another reflector with Accept 3, and the session the
// client may have does not answer that reflector.
func TestReflectLoopPeer(t *testing.T) {
	r := startLoopDaemon(t, "peer")
	own, ownAddr := loopSocket(t, netip.MustParseAddr("127.0.0.1"))
	other, otherAddr := loopSocket(t, loopHostA)

	ctl := loopClient(t, r.d.ControlAddrs()[0])
	sess, err := ctl.Request(t.Context(), client.Request{SenderPort: ownAddr.Port(), PaddingLength: 27, Timeout: time.Millisecond})
	if err != nil {
		t.Fatalf("a session for the client itself: %v", err)
	}
	// The client gives up a connection whose request was refused.
	_, err = loopClient(t, r.d.ControlAddrs()[0]).Request(t.Context(), client.Request{SenderAddress: loopHostA, SenderPort: otherAddr.Port(), PaddingLength: 27})
	var refused *client.Error
	if !errors.As(err, &refused) || refused.Accept != wire.AcceptNotSupported {
		t.Fatalf("a session for %v: %v, want Accept 3", loopHostA, err)
	}
	if err := ctl.Start(t.Context()); err != nil {
		t.Fatal(err)
	}

	// The session handles packets in order: number 0 for the second one
	// shows that the first one, of the other reflector, got no reply.
	sendLoopSeed(t, other, sess.Reflector)
	sendLoopSeed(t, own, sess.Reflector)
	if err := own.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 128)
	n, err := own.Read(b)
	if err != nil {
		t.Fatal(err)
	}
	var reply wire.ReflectorPacket
	if err := reply.Decode(b[:n]); err != nil {
		t.Fatal(err)
	}
	if reply.Seq != 0 {
		t.Errorf("the client's packet was number %d of the session, want 0", reply.Seq)
	}
	if err := ctl.Stop(t.Context(), wire.AcceptOK); err != nil {
		t.Fatal(err)
	}
}
