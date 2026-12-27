//go:build interop

package interoptest

import (
	"net/netip"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
)

// SenderConfig is a TWAMP Light run of count packets, one every 10 ms, from
// port to target, both on the same address.
func SenderConfig(target netip.AddrPort, port uint16, count uint32) sender.Config {
	cfg := sender.DefaultConfig(target)
	cfg.Source = netip.AddrPortFrom(target.Addr(), port)
	cfg.Count = count
	cfg.Interval = 10 * time.Millisecond
	cfg.Timeout = time.Second
	return cfg
}

// ListenSender opens the tapped socket of a run with cfg, which marks the
// packets with the TOS octet tos. It is closed when the test ends; the caller
// closes it before that when the next run needs the port.
func ListenSender(t *testing.T, cfg sender.Config, tos int) *Tap {
	t.Helper()
	network := "udp4"
	if cfg.Target.Addr().Is6() {
		network = "udp6"
	}
	conn, err := ListenTap(network, cfg.Source, tstamp.Options{TTL: cfg.TTL, TOS: tos})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// Measure runs gotwamp's Session-Sender with cfg on conn until its Count is
// reached, and returns the summary and the accepted replies.
func Measure(t *testing.T, cfg sender.Config, conn *Tap) (sender.Summary, []sender.PacketResult) {
	t.Helper()
	var results []sender.PacketResult
	s, err := sender.New(cfg, sender.WithConn(conn), sender.WithHooks(sender.Hooks{
		Packet: func(r sender.PacketResult) { results = append(results, r) },
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	sum, err := s.Run(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return sum, results
}
