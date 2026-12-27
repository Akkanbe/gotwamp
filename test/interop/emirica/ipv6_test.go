//go:build interop && linux

package emirica_test

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"strings"
	"testing"

	"github.com/Akkanbe/gotwamp/internal/control/server"
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
	"github.com/Akkanbe/gotwamp/test/interop/interoptest"
)

// controlAddr6 is controlAddr of IPv6, which the peer uses with its option -6.
var controlAddr6 = netip.AddrPortFrom(netip.IPv6Loopback(), controlAddr.Port())

// I-15 over IPv6, gotwamp → server: the modes of RFC 6038 as over IPv4.
//
// The server reads neither the Hop Limit nor the Traffic Class of what it
// receives, and answers with 0 for both: defects of the peer, for which gotwamp
// reports 255 hops, and a DSCP remarked to 0 with DSCP and ECN Monitoring. So
// nothing here is evidence for RFC 7750.
func TestGotwampToServerIPv6(t *testing.T) {
	requirePeer(t)
	interoptest.RequireIPv6Loopback(t, "this host has no IPv6 loopback")
	const servo = 0xcafe // Server octets
	for _, c := range []struct {
		name          string
		ask           wire.Modes
		padding, size int
		header        int // what is before the padding of a request
	}{
		{"nothing asked", 0, 27, 41, 14},
		{"symmetrical size, padding 0", symmetricalMode, 0, 41, 41},
		{"symmetrical size, largest", symmetricalMode, largest - 41, largest, 41},
		{"reflect octets, least padding", reflectMode, 29, 43, 14},
		{"reflect octets, largest", reflectMode, largest - 14, largest, 14},
		{"both", reflectMode | symmetricalMode, 3, 44, 41},
		{"all", allModes &^ wire.ModeUnauthenticated, 64, 106, 42},
	} {
		t.Run(c.name, func(t *testing.T) {
			stop := startServer(t, "-6", "-a", fmt.Sprint(uint32(allModes)), "-o", fmt.Sprint(servo))
			fc, mismatch := sender.FullConfig{Server: controlAddr6, Features: c.ask}, uint64(0)
			if c.ask.Has(reflectMode) {
				fc.OctetsToReflect, fc.PaddingToReflect, mismatch = 0xbeef, 2, serverPackets // see TestGotwampToServer
			}
			r, err := measure(t, c.padding, fc)
			if err != nil {
				t.Fatalf("%v\n%s", err, stop())
			}
			checkServerRead(t, stop(), fmt.Sprintf("with mode %d\n", uint32(c.ask|1)), serverPackets)
			if n := r.control.negotiated(t, false); n.offered != allModes || n.selected != c.ask|1 || len(n.sessions) != 1 || n.sessions[0].reflected != fc.OctetsToReflect {
				t.Errorf("negotiated %+v", n)
			}
			if s := r.sum; s.Received != serverPackets || s.Lost+s.Malformed != 0 || s.ReflectedMismatch != mismatch || s.ForwardHops.Min != 255 || s.Remote.Addr() != controlAddr6.Addr() {
				t.Errorf("summary %+v, want %d replies, %d mismatches and 255 hops", s, serverPackets, mismatch)
			}
			sent, received := r.test.Capture()
			for seq, p := range interoptest.MatchReplies(t, sent, received, serverPackets) {
				if len(p[0].Data) != c.size || len(p[1].Data) != c.size {
					t.Fatalf("packet %d of %d octets, reply of %d, want %d", seq, len(p[0].Data), len(p[1].Data), c.size)
				}
				if c.ask.Has(reflectMode) && binary.BigEndian.Uint16(p[0].Data[c.header:]) != servo {
					t.Errorf("packet %d: the padding starts with % x, want the Server octets", seq, p[0].Data[c.header:][:2])
				}
			}
			if n := r.sum.DSCPReflected; c.ask.Has(dscpECNMode) != (n.Count == serverPackets) || n.Remarked != n.Count {
				t.Errorf("DSCP reflected %+v", n)
			}
		})
	}
}

// The client opens its test sockets for IPv4 whatever it was told, so it cannot
// bind one with IPv6: a defect of the peer. It gets as far as Server-Start, and
// requests no session.
func TestClientIPv6(t *testing.T) {
	requirePeer(t)
	interoptest.RequireIPv6Loopback(t, "this host has no IPv6 loopback")
	s, control := startGotwampdWith(t, controlAddr6, server.Config{}, 0)
	out := runClientOutput(t, "-6", "-s", controlAddr6.Addr().String(), "-m", "2")
	if !strings.Contains(out, "Couldn't find a port to bind") {
		t.Errorf("the client printed\n%s", out)
	}
	if n := control.only(t).negotiated(t, true); n.selected != wire.ModeUnauthenticated || len(n.sessions) != 0 {
		t.Errorf("negotiated %+v", n)
	}
	if specs, _ := s.Opened(t); len(specs) != 0 {
		t.Errorf("%d sessions were opened", len(specs))
	}
}
