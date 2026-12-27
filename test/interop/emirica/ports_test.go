//go:build interop && linux

package emirica_test

import (
	"fmt"
	"net"
	"net/netip"
	"testing"

	"github.com/Akkanbe/gotwamp/internal/control/server"
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/test/interop/interoptest"
)

// The Receiver Ports gotwamp asks for. takenPort is below Linux's ephemeral
// range, apart from the ports of the other suites, and outside 20000 to 20999,
// where the peer looks for one.
const (
	wellKnownPort = 862 // RFC 8545 §5.1
	takenPort     = 28962
)

// alternatePorts is a test_port_range without the ports the client asks for.
var alternatePorts = server.PortRange{Low: 28963, High: 28969}

// RFC 8545 §5.1, gotwamp → server: the Control-Client may ask for the
// well-known port, and takes the port that the server gives it instead of one
// that is not free. The server binds the port asked for, when it can.
func TestServerReceiverPort(t *testing.T) {
	requirePeer(t)
	stop := startServer(t, "-a", "1")
	for _, c := range []struct {
		name      string
		port      uint16
		alternate bool
	}{
		{"well-known port", wellKnownPort, false},
		{"port in use", takenPort, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.alternate {
				taken, err := net.ListenPacket("udp4", fmt.Sprintf(":%d", c.port))
				if err != nil {
					t.Fatal(err)
				}
				defer taken.Close()
			}
			r, err := measure(t, 27, sender.FullConfig{ReceiverPort: c.port})
			if err != nil {
				t.Fatalf("%v\n%s", err, stop())
			}
			ports := r.control.ports(false)
			if len(ports) != 1 || ports[0].requested != c.port || (ports[0].answered != c.port) != c.alternate {
				t.Fatalf("ports %+v, want %d requested", ports, c.port)
			}
			if s := r.sum; s.Received != serverPackets || s.Lost != 0 || s.Remote != netip.AddrPortFrom(controlAddr.Addr(), ports[0].answered) {
				t.Errorf("sent %d received %d from %v, want port %d", s.Sent, s.Received, s.Remote, ports[0].answered)
			}
		})
	}
}

// RFC 8545 §5.1, client → gotwampd: the Server gives the client another port
// than the one it asked for, here because honor_requested_port is false, and
// the client sends there.
func TestClientAlternatePort(t *testing.T) {
	requirePeer(t)
	s, control := startGotwampdWith(t, controlAddr, server.Config{TestPorts: alternatePorts, IgnoreRequestedPort: true}, 0)
	r := runClient(t, "-m", fmt.Sprint(clientPackets), "-i", "10")
	r.checkAnswered(t, 1, clientPackets, clientPacket{senderTOS: noValue})
	ports := control.only(t).ports(true)
	if len(ports) != 1 || ports[0].requested < 20000 || ports[0].requested > 20999 ||
		ports[0].answered < alternatePorts.Low || ports[0].answered > alternatePorts.High || r.port != int(ports[0].answered) {
		t.Fatalf("ports %+v, and the client sent to %d", ports, r.port)
	}
	specs, taps := s.Opened(t)
	if len(specs) != 1 || specs[0].Local.Port() != ports[0].answered {
		t.Fatalf("sessions %+v, want one on port %d", specs, ports[0].answered)
	}
	replies, requests := taps[0].Capture()
	interoptest.MatchReplies(t, requests, replies, clientPackets)
}

// RFC 8545 §6: control.acl lets the clients it lists set up a session, which is
// the only way to a Receiver Port, and no other.
func TestClientAccessList(t *testing.T) {
	requirePeer(t)
	other, loopback := netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("127.0.0.0/8")
	args := []string{"-m", fmt.Sprint(clientPackets), "-i", "10"}
	t.Run("listed", func(t *testing.T) {
		startGotwampdWith(t, controlAddr, server.Config{ACL: []netip.Prefix{other, loopback}}, 0)
		runClient(t, args...).checkAnswered(t, 1, clientPackets, clientPacket{senderTOS: noValue})
	})
	t.Run("not listed", func(t *testing.T) {
		s, _ := startGotwampdWith(t, controlAddr, server.Config{ACL: []netip.Prefix{other}}, 0)
		out := runClientOutput(t, args...)
		if m := offeredModes.FindStringSubmatch(out); m == nil || m[1] != "0" || selectedMode.MatchString(out) {
			t.Errorf("the client was offered the modes %v, want 0\n%s", m, out)
		}
		if specs, _ := s.Opened(t); len(specs) != 0 {
			t.Errorf("%d sessions were opened", len(specs))
		}
	})
}
