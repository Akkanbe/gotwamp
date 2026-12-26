package testrun

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"testing"

	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/schedule"
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
)

// TestTarget: the address family asked for, or that of the source address,
// selects the address of a host name.
func TestTarget(t *testing.T) {
	r := &Runner{Resolve: func(_ context.Context, network, host string) ([]netip.Addr, error) {
		if host != "reflector.example" {
			return nil, errors.New("no such host")
		}
		all := []netip.Addr{netip.MustParseAddr("2001:db8::10"), netip.MustParseAddr("192.0.2.10")}
		if network == "ip4" {
			return all[1:], nil
		}
		return all, nil
	}}
	for _, tc := range []struct {
		ipv    string
		source netip.Addr
		want   string
	}{
		{"", netip.Addr{}, "2001:db8::10"},
		{"4", netip.Addr{}, "192.0.2.10"},
		{"", netip.MustParseAddr("192.0.2.1"), "192.0.2.10"},
	} {
		if got, err := r.target(t.Context(), &Plan{host: "reflector.example", ipv: tc.ipv, source: tc.source}); err != nil || got.String() != tc.want {
			t.Errorf("target(ipv %q, source %v) = %v, %v; want %s", tc.ipv, tc.source, got, err, tc.want)
		}
	}
	if _, err := r.target(t.Context(), &Plan{host: "other.example"}); err == nil {
		t.Error("unresolvable target accepted")
	}
}

// TestOpenLightTxTimestamps: the socket opened for a Light run
// asks for kernel transmit timestamps (T1', SPEC §8.2) unless the run is
// in user space.
func TestOpenLightTxTimestamps(t *testing.T) {
	target := netip.MustParseAddrPort("127.0.0.1:862")
	p := &Plan{senderPorts: config.PortRange{First: 49152, Last: 57343}}
	for _, mode := range []tstamp.Mode{tstamp.ModeAuto, tstamp.ModeKernel, tstamp.ModeUserspace} {
		cfg := sender.DefaultConfig(target)
		cfg.Timestamping = mode
		c, err := (&Runner{}).openLight(p, target, cfg)
		if err != nil {
			t.Logf("%v: %v", mode, err)
			continue
		}
		tx := c.(tstamp.TxTimestamper).TxTimestamps()
		if want := c.Mode() == tstamp.ModeKernel; tx != want {
			t.Errorf("%v: in %v, TxTimestamps() = %v, want %v", mode, c.Mode(), tx, want)
		}
		if err := c.Close(); err != nil {
			t.Error(err)
		}
	}
}

// TestRecovered: a panic in an ad-hoc run becomes an internal-stage error
// (B30).
func TestRecovered(t *testing.T) {
	_, err := recovered(func() (sender.Summary, error) { panic("boom") })
	se, ok := errors.AsType[*schedule.StageError](err)
	if !ok || se.Stage != "internal" || !strings.Contains(err.Error(), "boom") {
		t.Errorf("err = %v", err)
	}
	if _, err := recovered(func() (sender.Summary, error) { return sender.Summary{}, nil }); err != nil {
		t.Errorf("err = %v", err)
	}
}
