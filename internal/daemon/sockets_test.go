package daemon

import (
	"log/slog"
	"net/netip"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/clock"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
)

// TestHardwareRejections: every timestamp a socket reports as rejected is
// counted, and logged at once and then at most once a minute with how many
// were left out.
func TestHardwareRejections(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var logs syncBuffer
		open := &socketOpener{log: slog.New(slog.NewTextHandler(&logs, nil))}
		opts := open.hardwareOptions(netip.MustParseAddrPort("192.0.2.1:862"), tstamp.Options{Mode: tstamp.ModeHardware}, netip.Addr{})
		other := open.hardwareOptions(netip.MustParseAddrPort("192.0.2.2:862"), tstamp.Options{Mode: tstamp.ModeHardware}, netip.Addr{})
		for range 60 {
			opts.OnHardwareRejected("eth0")
			other.OnHardwareRejected("eth0")
			time.Sleep(time.Second)
		}
		if n := strings.Count(logs.String(), "level=WARN"); n != 1 || !strings.Contains(logs.String(), "interface=eth0 suppressed=0") {
			t.Errorf("%d warnings in the first minute, want 1:\n%s", n, logs.String())
		}
		opts.OnHardwareRejected("eth0")
		if n := strings.Count(logs.String(), "level=WARN"); n != 2 || !strings.Contains(logs.String(), "suppressed=119") {
			t.Errorf("%d warnings after a minute, want 2, the second with 119 suppressed:\n%s", n, logs.String())
		}
		if n := open.rejected.count(); n != 121 {
			t.Errorf("count = %d, want 121", n)
		}
	})
}

// TestHardwareCard: a wildcard socket that is bound to an interface takes the
// timestamps of that card and not of daemon.hardware_interface; one that is
// not follows the setting and then the route. A socket with an address of its
// own is left to tstamp.
func TestHardwareCard(t *testing.T) {
	any4, own := netip.MustParseAddrPort("0.0.0.0:862"), netip.MustParseAddrPort("127.0.0.1:862")
	target := netip.MustParseAddr("127.0.0.1")
	for _, tc := range []struct {
		name        string
		setting     string
		local       netip.AddrPort
		bind        string
		target      netip.Addr
		card, bound string
	}{
		{"bound", "eth1", any4, "eth0", target, "eth0", "eth0"},
		{"setting", "eth1", any4, "", target, "eth1", ""},
		{"listener without a setting", "", any4, "", netip.Addr{}, "", ""},
		{"own address", "eth1", own, "eth0", target, "", "eth0"},
	} {
		open := &socketOpener{iface: tc.setting, log: slog.New(slog.DiscardHandler)}
		got := open.hardwareOptions(tc.local, tstamp.Options{Mode: tstamp.ModeHardware, BindInterface: tc.bind}, tc.target)
		if got.Interface != tc.card || got.BindInterface != tc.bound {
			t.Errorf("%s: card %q, bound to %q; want %q, %q", tc.name, got.Interface, got.BindInterface, tc.card, tc.bound)
		}
	}
}

// TestStatusHardwareRejected: GetStatus reports the hardware timestamps the
// daemon's sockets rejected.
func TestStatusHardwareRejected(t *testing.T) {
	c := testConfig(t)
	live := &liveConfig{}
	live.p.Store(c)
	results, err := openStore(c, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	open := &socketOpener{log: slog.New(slog.DiscardHandler)}
	open.rejected.add(open.log, "eth0")
	svc := newDaemonService(live, Options{}, time.Now(), clock.NewMonitor(clock.Config{}), tstamp.ModeHardware, nil, nil, results, open, nil, nil, &delegation{})
	st, err := svc.GetStatus(t.Context(), &gotwampv1.GetStatusRequest{})
	if err != nil || st.GetHardwareTimestampsRejected() != 1 {
		t.Errorf("GetStatus = %v, %v; want 1 timestamp rejected", st, err)
	}
}
