//go:build linux

package sender_test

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
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// timestampPeer is a reflector on loopback, TWAMP Full and Light, with a
// clock that is synchronized within 1 ms and knows the TAI offset.
type timestampPeer struct {
	control, light netip.AddrPort
	full           *reflector.Full
}

func startTimestampPeer(t *testing.T, modes wire.Modes) timestampPeer {
	t.Helper()
	deps := reflector.Deps{Clock: syncedClock, TAIOffset: knownTAI}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("cannot listen: %v", err)
	}
	full, err := reflector.NewFull(reflector.FullConfig{}, deps)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := server.New(server.Config{Modes: modes}, full, nil)
	if err != nil {
		t.Fatal(err)
	}
	light, err := reflector.ListenLight(reflector.Config{Listeners: []netip.AddrPort{netip.MustParseAddrPort("127.0.0.1:0")}}, deps)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Go(func() { _ = srv.Serve(ctx, ln) })
	wg.Go(func() { _ = light.Serve(ctx) })
	t.Cleanup(func() { cancel(); wg.Wait() })
	return timestampPeer{control: ln.Addr().(*net.TCPAddr).AddrPort(), light: light.Addrs()[0], full: full}
}

func syncedClock() (bool, time.Duration) { return true, time.Millisecond }
func knownTAI() (time.Duration, bool)    { return 37 * time.Second, true }

// measure runs a test of peer with NTP or PTPv2 timestamps.
func (peer timestampPeer) measure(t *testing.T, full, ptpv2 bool) sender.Summary {
	t.Helper()
	cfg := sender.DefaultConfig(peer.light)
	cfg.Count, cfg.Interval, cfg.Timeout = 50, 2*time.Millisecond, 500*time.Millisecond
	cfg.PTPv2Timestamps = ptpv2
	opts := []sender.Option{sender.WithClock(syncedClock), sender.WithTAIOffset(knownTAI)}
	if full {
		cfg.Target = netip.AddrPort{}
		sum, err := sender.RunFull(t.Context(), cfg, sender.FullConfig{Server: peer.control}, opts...)
		if err != nil {
			t.Fatal(err)
		}
		return sum
	}
	s, err := sender.New(cfg, opts...)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	sum, err := s.Run(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return sum
}

// TestTimestampFormatsAgree: the same reflector answers a PTPv2 sender in
// PTPv2 and an NTP sender in NTP, at the same time, and the one-way delays of
// the two agree within the Error Estimates (docs/PLAN.md §6, P4). A wrong
// epoch or TAI offset would put seconds between them.
func TestTimestampFormatsAgree(t *testing.T) {
	peer := startTimestampPeer(t, wire.ModeUnauthenticated|server.FeatureModes)
	for name, full := range map[string]bool{"full": true, "light": false} {
		t.Run(name, func(t *testing.T) {
			var ntp, ptpv2 sender.Summary
			var wg sync.WaitGroup
			wg.Go(func() { ntp = peer.measure(t, full, false) })
			wg.Go(func() { ptpv2 = peer.measure(t, full, true) })
			wg.Wait()
			if t.Failed() {
				return
			}
			if want := (sender.Timestamps{Sender: sender.TimestampNTP, Reflector: sender.TimestampNTP}); ntp.Timestamps != want {
				t.Errorf("NTP sender: %+v", ntp.Timestamps)
			}
			if want := (sender.Timestamps{Sender: sender.TimestampPTPv2, Reflector: sender.TimestampPTPv2, TAIOffset: 37 * time.Second, TAIKnown: true}); ptpv2.Timestamps != want {
				t.Errorf("PTPv2 sender: %+v", ptpv2.Timestamps)
			}
			for _, s := range []sender.Summary{ntp, ptpv2} {
				if s.Received != 50 || s.Unsupported != 0 || !s.OWDValid || s.Forward.Count == 0 || s.Reverse.Count == 0 {
					t.Fatalf("summary %+v", s.Summary)
				}
			}
			bound := ntp.MaxClockError + ptpv2.MaxClockError
			if bound > 10*time.Millisecond {
				t.Fatalf("Error Estimates of %v", bound)
			}
			forward, reverse := ptpv2.Forward.Median-ntp.Forward.Median, ptpv2.Reverse.Median-ntp.Reverse.Median
			if forward.Abs() > bound || reverse.Abs() > bound {
				t.Errorf("the one-way delays differ by %v and %v, more than %v", forward, reverse, bound)
			}
			t.Logf("medians: forward ntp %v ptpv2 %v, reverse ntp %v ptpv2 %v, bound %v",
				ntp.Forward.Median, ptpv2.Forward.Median, ntp.Reverse.Median, ptpv2.Reverse.Median, bound)
		})
	}
}

// TestTimestampFormatNotOffered: without Modes bit 9 in the greeting a PTPv2
// test runs in NTP both ways (RFC 8186 §2.2) and says so; one that requires
// it fails before any test packet.
func TestTimestampFormatNotOffered(t *testing.T) {
	peer := startTimestampPeer(t, wire.ModeUnauthenticated|server.FeatureModes&^wire.ModePTPv2Timestamp)
	sum := peer.measure(t, true, true)
	if want := (sender.Timestamps{Sender: sender.TimestampNTP, Reflector: sender.TimestampNTP}); sum.Timestamps != want || sum.Received != 50 || !sum.OWDValid {
		t.Errorf("timestamps %+v, summary %+v", sum.Timestamps, sum.Summary)
	}
	if n := sum.Negotiation; n.InUse != 0 || n.Skipped != wire.ModePTPv2Timestamp {
		t.Errorf("negotiation %+v", n)
	}
	before := peer.full.Counters().Received
	cfg := sender.DefaultConfig(netip.AddrPort{})
	cfg.Count = 1
	_, err := sender.RunFull(t.Context(), cfg, sender.FullConfig{Server: peer.control, Required: wire.ModePTPv2Timestamp})
	if !errors.Is(err, client.ErrExtensionNotOffered) || peer.full.Counters().Received != before {
		t.Errorf("required: %v", err)
	}
	// Offered, the requirement alone puts it in use.
	peer = startTimestampPeer(t, wire.ModeUnauthenticated|wire.ModePTPv2Timestamp)
	sum, err = sender.RunFull(t.Context(), cfg, sender.FullConfig{Server: peer.control, Required: wire.ModePTPv2Timestamp})
	if err != nil || sum.Negotiation.InUse != wire.ModePTPv2Timestamp || sum.Timestamps.Sender != sender.TimestampPTPv2 || sum.Timestamps.Reflector != sender.TimestampPTPv2 {
		t.Errorf("required and offered: %v, %+v, %+v", err, sum.Negotiation, sum.Timestamps)
	}
}
