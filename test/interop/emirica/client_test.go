//go:build interop && linux

package emirica_test

import (
	"encoding/binary"
	"fmt"
	"net"
	"net/netip"
	"reflect"
	"slices"
	"testing"

	"github.com/Akkanbe/gotwamp/internal/control/server"
	"github.com/Akkanbe/gotwamp/internal/reflector"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
	"github.com/Akkanbe/gotwamp/test/interop/interoptest"
)

// startGotwampd runs gotwampd's TWAMP-Control server on the port the client
// connects to until the test ends. serverOctets is for controlTap.
func startGotwampd(t *testing.T, offered wire.Modes, serverOctets uint16) (*interoptest.FullServer, *tapListener) {
	t.Helper()
	return startGotwampdWith(t, controlAddr, server.Config{Modes: offered}, serverOctets)
}

// startGotwampdWith is startGotwampd at addr with cfg. That the port cannot be
// bound is a failure: without it nothing here would run.
//
//declscope:shared // the tests of the ports, the modes and IPv6 configure it
func startGotwampdWith(t *testing.T, addr netip.AddrPort, cfg server.Config, serverOctets uint16) (*interoptest.FullServer, *tapListener) {
	t.Helper()
	ln, err := net.Listen("tcp", addr.String())
	if err != nil {
		t.Fatalf("the client of the peer connects to port 862 only: run as root, or lower net.ipv4.ip_unprivileged_port_start: %v", err)
	}
	tap := &tapListener{Listener: ln, serverOctets: serverOctets}
	return interoptest.StartFull(t, tap, cfg, reflector.FullConfig{}, nil), tap
}

// clientPackets is the number of test packets of each session here.
//
//declscope:shared // the tests of the ports send as many
const clientPackets = 10

// I-15, client → gotwampd: each mode of the peer and their combinations, with
// the test packets at the bounds, 41 and 1472 octets.
//
// The client asks for 2 octets of padding to be reflected, the Server octets,
// and sends zeros as the rest. gotwampd never asks for octets to be returned:
// its Server octets are 0. To have the client send something that can be told
// from zeros, controlTap replaces them on the way in most cases with Reflect
// Octets. Where they then are in the packet is the peer's reading of RFC 6038
// §5.1.2 and §5.1.5.
func TestClientToGotwampd(t *testing.T) {
	requirePeer(t)
	const octets, replaced = 0xbeef, 0xcafe
	everything := wire.ModeUnauthenticated | server.FeatureModes
	for _, c := range []struct {
		name          string
		offered       wire.Modes
		ask           wire.Modes
		size          int
		server        uint16     // octets controlTap puts into Accept-Session
		selected      wire.Modes // besides unauthenticated
		header, reply int        // of a request, and the size of the replies
	}{
		{"nothing asked", everything, 0, 41, 0, 0, 14, 41},
		{"nothing offered", 1, allModes, 41, 0, 0, 14, 41},
		{"symmetrical size, padding 0", everything, symmetricalMode, 41, 0, symmetricalMode, 41, 41},
		{"symmetrical size, padding 1", everything, symmetricalMode, 42, 0, symmetricalMode, 41, 42},
		{"symmetrical size, padding 27", everything, symmetricalMode, 68, 0, symmetricalMode, 41, 68},
		{"symmetrical size, largest", everything, symmetricalMode, largest, 0, symmetricalMode, 41, largest},
		{"symmetrical size only offered", 1 | symmetricalMode, allModes, 41, 0, symmetricalMode, 41, 41},
		{"reflect octets, least padding, server octets 0", everything, reflectMode, 43, 0, reflectMode, 14, 43},
		{"reflect octets, least padding", everything, reflectMode, 43, replaced, reflectMode, 14, 43},
		{"reflect octets, padding 146", everything, reflectMode, 160, replaced, reflectMode, 14, 160},
		{"reflect octets, largest", everything, reflectMode, largest, replaced, reflectMode, 14, largest},
		{"reflect octets only offered", 1 | reflectMode, allModes, 50, replaced, reflectMode, 14, 50},
		{"both, least padding", everything, reflectMode | symmetricalMode, 44, replaced, reflectMode | symmetricalMode, 41, 44},
		{"both, largest", everything, reflectMode | symmetricalMode, largest, replaced, reflectMode | symmetricalMode, 41, largest},
		// The header of the reply has 44 octets, and the octets to be reflected
		// follow it: SPEC §5.5 on why it may be longer than the request.
		{"dscp ecn monitoring, padding 27", everything, dscpECNMode, 41, 0, dscpECNMode, 14, 44},
		{"dscp ecn monitoring, padding 30", everything, dscpECNMode, 44, 0, dscpECNMode, 14, 44},
		{"dscp ecn monitoring, reflect octets, padding 29", everything, dscpECNMode | reflectMode, 43, replaced, dscpECNMode | reflectMode, 14, 46},
		{"dscp ecn monitoring, reflect octets, padding 32", everything, dscpECNMode | reflectMode, 46, replaced, dscpECNMode | reflectMode, 14, 46},
		{"dscp ecn monitoring, symmetrical size, padding 0", everything, dscpECNMode | symmetricalMode, 42, 0, dscpECNMode | symmetricalMode, 42, 44},
		{"dscp ecn monitoring, symmetrical size, padding 2", everything, dscpECNMode | symmetricalMode, 44, 0, dscpECNMode | symmetricalMode, 42, 44},
		{"all, least padding", everything, allModes, 46, replaced, allModes, 42, 46},
		{"all, largest", everything, allModes, largest, replaced, allModes, 42, largest},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, control := startGotwampd(t, c.offered, c.server)
			c.selected |= wire.ModeUnauthenticated
			// DSCP 46 and ECT(1), which only DSCP and ECN Monitoring reports.
			const tos = 46<<2 | 1
			args := []string{
				"-a", fmt.Sprint(uint32(c.ask | 1)), "-m", fmt.Sprint(clientPackets), "-i", "10",
				"-l", fmt.Sprint(c.size), "-t", fmt.Sprint(tos),
			}
			if c.ask.Has(reflectMode) {
				args = append(args, "-o", fmt.Sprint(octets))
			}
			r := runClient(t, args...)
			// The DSCP of the replies is that of the request, and their ECN
			// is Not-ECT.
			want := clientPacket{tos: tos, senderTOS: noValue, replyTOS: 46 << 2}
			if c.selected.Has(dscpECNMode) {
				want.senderTOS = tos
			}
			r.checkAnswered(t, 1, clientPackets, want)

			request := sessionRequest{padding: uint32(c.size - c.header)}
			var reported [][3]int
			if c.selected.Has(reflectMode) {
				request.octets, request.toReflect, request.reflected, request.server = octets, 2, octets, c.server
				reported = [][3]int{{octets, octets, int(c.server)}}
			}
			wantNegotiated := negotiation{offered: c.offered, selected: c.selected, sessions: []sessionRequest{request}}
			if got := control.only(t).negotiated(t, true); !reflect.DeepEqual(got, wantNegotiated) {
				t.Errorf("negotiated %+v, want %+v", got, wantNegotiated)
			}
			if r.offered != int(c.offered) || r.selected != int(c.selected) || !slices.Equal(r.octets, reported) {
				t.Errorf("the client reported modes %d and %d, octets %v, want %d, %d and %v",
					r.offered, r.selected, r.octets, uint32(c.offered), uint32(c.selected), reported)
			}

			specs, taps := s.Opened(t)
			if len(specs) != 1 {
				t.Fatalf("%d sessions, want 1", len(specs))
			}
			replyHeader := 41
			if c.selected.Has(dscpECNMode) {
				replyHeader = 44
			}
			replies, requests := taps[0].Capture()
			for seq, p := range interoptest.MatchReplies(t, requests, replies, clientPackets) {
				req, reply := p[0].Data, p[1].Data
				if len(req) != c.size || len(reply) != c.reply {
					t.Fatalf("packet %d of %d octets, reply of %d, want %d and %d", seq, len(req), len(reply), c.size, c.reply)
				}
				// The client does not choose PTPv2 Timestamp, which it does
				// not know, so the reply has NTP timestamps (RFC 8186 §2.2).
				if z := reply[12] & 0x40; z != 0 {
					t.Fatalf("reply %d: Error Estimate % x, want Z = 0", seq, reply[12:14])
				}
				if c.server == 0 {
					continue
				}
				if sent := binary.BigEndian.Uint16(req[c.header:]); sent != c.server {
					t.Fatalf("packet %d: the client put %x at the start of the padding, want %x", seq, sent, c.server)
				}
				if got := binary.BigEndian.Uint16(reply[replyHeader:]); got != c.server {
					t.Errorf("reply %d: the padding starts with %x, want %x", seq, got, c.server)
				}
			}
		})
	}
}

// A padding too short for the octets to be reflected is refused with Accept 3
// (RFC 6038 §4.3), one octet below the least of TestClientToGotwampd.
func TestClientPaddingRefused(t *testing.T) {
	requirePeer(t)
	for _, c := range []struct {
		name string
		ask  wire.Modes
		size int
	}{
		{"reflect octets", reflectMode, 42},
		{"both", reflectMode | symmetricalMode, 43},
		{"all", allModes, 45},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, control := startGotwampd(t, wire.ModeUnauthenticated|server.FeatureModes, 0)
			r := runClient(t, "-a", fmt.Sprint(uint32(c.ask|1)), "-l", fmt.Sprint(c.size))
			got := control.only(t).negotiated(t, true).sessions
			if len(got) != 1 || got[0].accept != byte(wire.AcceptNotSupported) || len(r.packets) != 0 {
				t.Errorf("sessions %+v, the client sent %d packets", got, len(r.packets))
			}
			// RFC 8545 §5.1. The client does not read the port of a refusal.
			if ports := control.only(t).ports(true); len(ports) != 1 || ports[0].answered != 0 {
				t.Errorf("ports %+v, want 0 in the answer", ports)
			}
			if specs, _ := s.Opened(t); len(specs) != 0 {
				t.Errorf("%d sessions were opened", len(specs))
			}
		})
	}
}

// Two sessions of one control connection, which the client runs one after the
// other and stops with one Stop-Sessions.
func TestClientTwoSessions(t *testing.T) {
	requirePeer(t)
	s, control := startGotwampd(t, allModes, 0)
	r := runClient(t, "-a", fmt.Sprint(uint32(allModes)), "-o", "7", "-n", "2", "-m", fmt.Sprint(clientPackets), "-i", "10")
	r.checkAnswered(t, 2, clientPackets, clientPacket{})
	if n := control.only(t).negotiated(t, true); len(n.sessions) != 2 || n.sessions[0] != n.sessions[1] || n.sessions[0].reflected != 7 {
		t.Errorf("negotiated %+v", n)
	}
	specs, taps := s.Opened(t)
	if len(specs) != 2 {
		t.Fatalf("%d sessions, want 2", len(specs))
	}
	for _, tap := range taps {
		replies, requests := tap.Capture()
		interoptest.MatchReplies(t, requests, replies, clientPackets)
	}
}

// The client selects Individual Session Control (RFC 5938) when told to, but
// then starts its sessions with Start-Sessions, which the RFC forbids. gotwampd
// ends the connection, and nothing is reflected. Nothing here is evidence for
// RFC 5938.
func TestClientStartSessionsUnderIndividualControl(t *testing.T) {
	requirePeer(t)
	s, _ := startGotwampd(t, wire.ModeUnauthenticated|server.FeatureModes, 0)
	r := runClient(t, "-a", "17")
	if r.selected != 17 || len(r.packets) != 1 || r.packets[0].reflectorSeq != noValue {
		t.Errorf("the client selected mode %d, packets %+v", r.selected, r.packets)
	}
	s.AwaitLog(t, "Start-Sessions under individual session control")
}
