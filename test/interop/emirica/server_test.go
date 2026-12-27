//go:build interop && linux

package emirica_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/control/client"
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
	"github.com/Akkanbe/gotwamp/test/interop/interoptest"
)

// The modes the peer implements besides unauthenticated.
//
//declscope:shared // the tests of both directions negotiate them
const (
	reflectMode     = wire.ModeReflectOctets
	symmetricalMode = wire.ModeSymmetricalSize
	dscpECNMode     = wire.ModeDSCPECNMonitoring
	allModes        = wire.ModeUnauthenticated | reflectMode | symmetricalMode | dscpECNMode
)

// largest is the most the peer sends or receives in a test packet.
//
//declscope:shared // the tests of both directions go up to it
const largest = 1472

// serverRun is one run of gotwamp's Control-Client and Session-Sender against
// the server of the peer.
//
//declscope:shared // the tests that measure read it
type serverRun struct {
	control *controlTap
	test    *interoptest.Tap
	sum     sender.Summary
	results []sender.PacketResult //declscope:private
}

// measure runs gotwamp with padding and DSCP 46 against the server, at
// controlAddr unless fc says where.
//
//declscope:shared // the tests of the ports, the modes and IPv6 measure with it too
func measure(t *testing.T, padding int, fc sender.FullConfig) (serverRun, error) {
	t.Helper()
	cfg := sender.DefaultConfig(netip.AddrPort{})
	cfg.Count, cfg.Interval, cfg.Timeout = serverPackets, 10*time.Millisecond, 500*time.Millisecond
	cfg.Padding, cfg.DSCP = padding, 46
	var r serverRun
	if !fc.Server.IsValid() {
		fc.Server = controlAddr
	}
	fc.Dial = func(ctx context.Context, _ netip.Addr, server netip.AddrPort) (net.Conn, error) {
		conn, err := new(net.Dialer).DialContext(ctx, "tcp", server.String())
		if err != nil {
			return nil, err
		}
		r.control = &controlTap{Conn: conn}
		return r.control, nil
	}
	fc.Listen = func(network string, local netip.AddrPort, opts tstamp.Options) (tstamp.Conn, error) {
		conn, err := interoptest.ListenTap(network, local, opts)
		if err != nil {
			return nil, err
		}
		r.test = conn
		return conn, nil
	}
	var err error
	r.sum, err = sender.RunFull(t.Context(), cfg, fc, sender.WithHooks(sender.Hooks{
		Packet: func(p sender.PacketResult) { r.results = append(r.results, p) },
	}))
	return r, err
}

// serverPackets is the number of test packets of a run of measure.
//
//declscope:shared // the tests that measure count them
const serverPackets = 20

// I-15, gotwamp → server: each mode of the peer and their combinations, with
// the Padding Length at the bounds, 41 and 1472 octets.
//
// The server answers with as many octets as it received, but at least 41, and
// all of its padding is zero. So with Reflect Octets it does not return the
// padding asked to be reflected, although RFC 6038 §5.2.1 requires it: a defect
// of the peer, which gotwamp reports as ReflectedMismatch.
func TestGotwampToServer(t *testing.T) {
	requirePeer(t)
	const servo = 0xcafe // Server octets
	offers := func(m wire.Modes) []string { return []string{"-a", fmt.Sprint(uint32(m))} }
	withOctets := append(offers(allModes), "-o", fmt.Sprint(servo))
	for _, c := range []struct {
		name              string
		server            []string
		ask               wire.Modes
		padding           int
		octets, toReflect uint16
		selected          wire.Modes // besides unauthenticated
		header, size      int        // of a request: what is before the padding, and all of it
	}{
		{"nothing asked", offers(allModes), 0, 27, 0, 0, 0, 14, 41},
		{"nothing offered", offers(1), allModes, 27, 0, 0, 0, 14, 41},
		{"symmetrical size, padding 0", offers(allModes), symmetricalMode, 0, 0, 0, symmetricalMode, 41, 41},
		{"symmetrical size, padding 1", offers(allModes), symmetricalMode, 1, 0, 0, symmetricalMode, 41, 42},
		{"symmetrical size, padding 27", offers(allModes), symmetricalMode, 27, 0, 0, symmetricalMode, 41, 68},
		{"symmetrical size, largest", offers(allModes), symmetricalMode, largest - 41, 0, 0, symmetricalMode, 41, largest},
		{"symmetrical size only offered", offers(1 | symmetricalMode), allModes, 0, 0, 0, symmetricalMode, 41, 41},
		{"reflect octets, least padding", withOctets, reflectMode, 27 + 2, 0xbeef, 2, reflectMode, 14, 43},
		{"reflect octets, padding 64", withOctets, reflectMode, 64, 0xbeef, 8, reflectMode, 14, 78},
		{"reflect octets, largest", withOctets, reflectMode, largest - 14, 0xbeef, largest - 14 - 27, reflectMode, 14, largest},
		{"reflect octets, nothing to reflect", offers(allModes), reflectMode, 28, 0, 0, reflectMode, 14, 42},
		{"reflect octets only offered", offers(1 | reflectMode), allModes, 35, 1, 8, reflectMode, 14, 49},
		{"both, least padding", withOctets, reflectMode | symmetricalMode, 3, 0xbeef, 2, reflectMode | symmetricalMode, 41, 44},
		{"both, largest", withOctets, reflectMode | symmetricalMode, largest - 41, 1, 1000, reflectMode | symmetricalMode, 41, largest},
		{"dscp ecn monitoring", offers(allModes), dscpECNMode, 30, 0, 0, dscpECNMode, 14, 44},
		{"dscp ecn monitoring, symmetrical size", offers(allModes), dscpECNMode | symmetricalMode, 2, 0, 0, dscpECNMode | symmetricalMode, 42, 44},
		{"all, least padding", withOctets, allModes, 4, 0xbeef, 2, allModes, 42, 46},
		{"all, largest", withOctets, allModes, largest - 42, 0xbeef, 8, allModes, 42, largest},
	} {
		t.Run(c.name, func(t *testing.T) {
			stop := startServer(t, c.server...)
			r, err := measure(t, c.padding, sender.FullConfig{
				Features: c.ask &^ 1, OctetsToReflect: c.octets, PaddingToReflect: c.toReflect,
			})
			if err != nil {
				t.Fatalf("%v\n%s", err, stop())
			}
			c.selected |= wire.ModeUnauthenticated
			if log := stop(); !strings.Contains(log, fmt.Sprintf("with mode %d\n", uint32(c.selected))) {
				t.Errorf("the server did not read mode %d\n%s", uint32(c.selected), log)
			}

			got := r.control.negotiated(t, false)
			reflects := c.selected.Has(reflectMode)
			want := negotiation{selected: c.selected, sessions: []sessionRequest{{padding: uint32(c.padding)}}}
			_, _ = fmt.Sscan(c.server[1], (*uint32)(&want.offered))
			serverOctets := uint16(0)
			if reflects {
				if len(c.server) > 2 {
					serverOctets = servo
				}
				want.sessions[0] = sessionRequest{
					padding: uint32(c.padding), octets: c.octets, toReflect: c.toReflect, reflected: c.octets, server: serverOctets,
				}
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("negotiated %+v, want %+v", got, want)
			}

			mismatch := uint64(0)
			if c.toReflect > 0 {
				mismatch = serverPackets
			}
			if s := r.sum; s.Received != serverPackets || s.Lost != 0 || s.Malformed != 0 || s.ReflectedMismatch != mismatch {
				t.Errorf("summary %+v, want %d replies and %d mismatches", s, serverPackets, mismatch)
			}
			sent, received := r.test.Capture()
			for seq, p := range interoptest.MatchReplies(t, sent, received, serverPackets) {
				req, reply := p[0].Data, p[1].Data
				if len(req) != c.size || len(reply) != c.size {
					t.Fatalf("packet %d of %d octets, reply of %d, want %d", seq, len(req), len(reply), c.size)
				}
				if mbz := req[14:c.header]; !bytes.Equal(mbz, make([]byte, len(mbz))) {
					t.Errorf("packet %d: MBZ octets % x", seq, mbz)
				}
				if serverOctets != 0 && binary.BigEndian.Uint16(req[c.header:]) != serverOctets {
					t.Errorf("packet %d: the padding starts with % x, want the Server octets %x", seq, req[c.header:][:2], serverOctets)
				}
				// The server returns no padding: see above.
				replyHeader := 41
				if c.selected.Has(dscpECNMode) {
					replyHeader = 42
					if reply[41] != 46<<2 {
						t.Errorf("reply %d: S-DSCP-ECN %#x, want DSCP 46", seq, reply[41])
					}
				}
				if padding := reply[replyHeader:]; !bytes.Equal(padding, make([]byte, len(padding))) {
					t.Errorf("reply %d: padding % x, want zeros", seq, padding)
				}
			}
			for i, p := range r.results {
				if p.Record.HasDSCPECN != c.selected.Has(dscpECNMode) || p.Record.HasDSCPECN && p.Record.DSCPECN != 46<<2 {
					t.Errorf("reply %d: gotwamp read S-DSCP-ECN %v %#x", i, p.Record.HasDSCPECN, p.Record.DSCPECN)
				}
			}
		})
	}
}

// With DSCP and ECN Monitoring the header of a reply has 44 octets: S-DSCP-ECN
// and two MBZ octets follow the Sender TTL (RFC 7750 §2.2.1). The server makes
// no reply longer than the request but for the 41 octets of RFC 5357, so its
// replies to shorter packets lack the end of the header: a defect of the peer.
// gotwamp discards them as malformed and reports 100% loss.
func TestServerShortDSCPECNReplies(t *testing.T) {
	requirePeer(t)
	stop := startServer(t, "-a", fmt.Sprint(uint32(allModes)))
	for _, c := range []struct {
		name            string
		ask             wire.Modes
		padding, answer int
	}{
		{"padding 0", dscpECNMode, 0, 41},
		{"padding 27", dscpECNMode, 27, 41},
		{"padding 29", dscpECNMode, 29, 43},
		{"symmetrical size, padding 0", dscpECNMode | symmetricalMode, 0, 42},
		{"symmetrical size, padding 1", dscpECNMode | symmetricalMode, 1, 43},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, err := measure(t, c.padding, sender.FullConfig{Features: c.ask})
			if err != nil {
				t.Fatalf("%v\n%s", err, stop())
			}
			if s := r.sum; s.Lost != serverPackets || s.Malformed != serverPackets {
				t.Errorf("summary %+v, want every reply malformed", s)
			}
			_, received := r.test.Capture()
			for i, d := range received {
				if len(d.Data) != c.answer {
					t.Errorf("reply %d has %d octets, want %d", i, len(d.Data), c.answer)
				}
			}
		})
	}
}

// An extension the run cannot do without ends it before any session when the
// server does not offer the mode.
func TestServerWithoutRequiredExtension(t *testing.T) {
	requirePeer(t)
	stop := startServer(t, "-a", "1")
	for _, m := range []wire.Modes{wire.ModeIndividualSessionControl, reflectMode, symmetricalMode, dscpECNMode} {
		t.Run(m.String(), func(t *testing.T) {
			r, err := measure(t, 64, sender.FullConfig{Required: m})
			if !errors.Is(err, client.ErrExtensionNotOffered) {
				t.Errorf("RunFull = %v, want %v\n%s", err, client.ErrExtensionNotOffered, stop())
			}
			if r.test != nil {
				if sent, _ := r.test.Capture(); len(sent) != 0 {
					t.Errorf("%d test packets were sent", len(sent))
				}
			}
		})
	}
}

// The peer has a constant for Individual Session Control (RFC 5938) and offers
// the mode when told to, but knows none of its commands: it ignores
// Start-N-Sessions, and gotwamp gives up waiting for the Start-N-Ack. Nothing
// here is evidence for RFC 5938.
func TestServerIgnoresStartNSessions(t *testing.T) {
	requirePeer(t)
	stop := startServer(t, "-a", "17")
	r, err := measure(t, 27, sender.FullConfig{Features: wire.ModeIndividualSessionControl, ControlTimeout: time.Second})
	var failed *client.Error
	if !errors.As(err, &failed) || !errors.Is(err, client.ErrTimeout) || failed.Stage != client.StageStart {
		t.Errorf("RunFull = %v, want a timeout in the start stage\n%s", err, stop())
	}
	if n := r.control.negotiated(t, false); n.selected != 1|wire.ModeIndividualSessionControl || len(n.sessions) != 1 {
		t.Errorf("negotiated %+v", n)
	}
	if sent, _ := r.test.Capture(); len(sent) != 0 {
		t.Errorf("%d test packets were sent", len(sent))
	}
}
