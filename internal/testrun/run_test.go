package testrun

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/control/server"
	"github.com/Akkanbe/gotwamp/internal/reflector"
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

// TestTargetFamily: an address of the wrong family is no target, whatever
// the resolver returns.
func TestTargetFamily(t *testing.T) {
	v4, v6 := netip.MustParseAddr("192.0.2.10"), netip.MustParseAddr("2001:db8::10")
	for _, tc := range []struct {
		ipv     string
		source  netip.Addr
		answer  netip.Addr
		network string
		err     string
	}{
		{"6", netip.Addr{}, v4, "ip6", "no IPv6 address"},
		{"4", netip.Addr{}, v6, "ip4", "no IPv4 address"},
		{"", v6, v4, "ip6", "no IPv6 address"},
		{"4", v6, v4, "ip4", "no IPv4 address"}, // the source cannot reach it
		{"6", netip.Addr{}, v6, "ip6", ""},
	} {
		var asked string
		r := &Runner{Resolve: func(_ context.Context, network, _ string) ([]netip.Addr, error) {
			asked = network
			return []netip.Addr{tc.answer}, nil
		}}
		got, err := r.target(t.Context(), &Plan{host: "h", ipv: tc.ipv, source: tc.source})
		if asked != tc.network {
			t.Errorf("ipv %q, source %v: asked for %s, want %s", tc.ipv, tc.source, asked, tc.network)
		}
		switch {
		case tc.err == "" && (err != nil || got != tc.answer):
			t.Errorf("ipv %q: %v, %v; want %v", tc.ipv, got, err, tc.answer)
		case tc.err != "" && (err == nil || !strings.Contains(err.Error(), tc.err)):
			t.Errorf("ipv %q, source %v: %v, want an error with %q", tc.ipv, tc.source, err, tc.err)
		}
	}
}

// fullPlan is a Full test of three packets against port on 127.0.0.1.
func fullPlan(t *testing.T, port int) Plan {
	t.Helper()
	c := config.Default()
	p := &c.Sender.Defaults
	p.Mode, p.ControlPort, p.Count, p.Interval, p.Timeout = "full", port, 3, time.Millisecond, time.Second
	p.Resolve(*p)
	plan, err := NewPlan("127.0.0.1", "4", "127.0.0.1", *p, c.Daemon, nil)
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

// TestRunFull: a Full run reports its addresses with the SID and its control
// setup time, reports the runner's clock and opens its socket through Listen.
func TestRunFull(t *testing.T) {
	full, err := reflector.NewFull(reflector.FullConfig{}, reflector.Deps{})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := server.New(server.Config{}, full, nil)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ctx, ln) }()
	defer func() {
		cancel()
		if err := <-served; err != nil {
			t.Errorf("Serve: %v", err)
		}
	}()

	var opened netip.AddrPort
	var started Start
	var setup time.Duration
	r := &Runner{
		Clock: func() (bool, time.Duration) { return true, time.Millisecond },
		Listen: func(network string, l netip.AddrPort, opts tstamp.Options, _ netip.Addr) (tstamp.Conn, error) {
			c, err := tstamp.Listen(network, l, opts)
			if err == nil {
				opened = c.LocalAddr()
			}
			return c, err
		},
	}
	plan := fullPlan(t, ln.Addr().(*net.TCPAddr).Port)
	sum, err := r.Run(t.Context(), &plan, plan.Test, sender.Hooks{}, Observer{
		Started:      func(s Start) { started = s },
		ControlSetup: func(d time.Duration) { setup = d },
	})
	if err != nil {
		t.Fatal(err)
	}
	if sum.Sent != 3 || sum.Received != 3 || !sum.SenderSynced {
		t.Errorf("summary = %+v", sum)
	}
	local, remote, sid := started.Local, started.Remote, started.SID
	if n := started.Negotiation; n.State != sender.NegotiationNegotiated || n != sum.Negotiation {
		t.Errorf("started with %+v, the summary has %+v", n, sum.Negotiation)
	}
	if !opened.IsValid() || local != opened || remote != sum.Remote || string(sid) != string(sum.SID[:]) || len(sid) != 16 {
		t.Errorf("started from %v to %v with SID %x; the socket is %v and the summary has %v and %x", local, remote, sid, opened, sum.Remote, sum.SID)
	}
	if setup <= 0 {
		t.Errorf("control setup took %v", setup)
	}
}

// TestRunStages: a run that cannot start fails in the stage of its cause,
// which stays in the error.
func TestRunStages(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	refused := fullPlan(t, ln.Addr().(*net.TCPAddr).Port)
	_ = ln.Close()
	light := Plan{host: "h", addr: netip.MustParseAddr("127.0.0.1"), senderPorts: config.PortRange{First: 50000, Last: 50002}}
	unresolved, invalid := light, light
	unresolved.addr = netip.Addr{}
	noHost, noSocket := errors.New("no such host"), errors.New("no socket")

	for _, tc := range []struct {
		name  string
		plan  Plan
		cfg   sender.Config
		r     Runner
		stage string
		cause error // nil: any
	}{
		{"refused control connection", refused, refused.Test, Runner{}, "connect", syscall.ECONNREFUSED},
		{"unknown host", unresolved, sender.Config{}, Runner{
			Resolve: func(context.Context, string, string) ([]netip.Addr, error) { return nil, noHost },
		}, "connect", noHost},
		{"no socket", light, sender.Config{}, Runner{
			Listen: func(string, netip.AddrPort, tstamp.Options, netip.Addr) (tstamp.Conn, error) { return nil, noSocket },
		}, "test", noSocket},
		{"no such interface, Full", refused, func() sender.Config {
			c := refused.Test
			c.Interface = "absent0"
			return c
		}(), Runner{}, "connect", syscall.ENODEV},
		{"no such interface, Light", light, sender.Config{Interface: "absent0"}, Runner{}, "test", syscall.ENODEV},
		{"link-local target of another interface", Plan{host: "h", addr: netip.MustParseAddr("fe80::1%eth1")}, sender.Config{Interface: "eth0"}, Runner{}, "connect", nil},
		{"invalid test", invalid, sender.Config{Interval: -1}, Runner{}, "test", nil},
	} {
		_, err := tc.r.Run(t.Context(), &tc.plan, tc.cfg, sender.Hooks{}, Observer{})
		se, ok := errors.AsType[*schedule.StageError](err)
		if !ok || se.Stage != tc.stage || (tc.cause != nil && !errors.Is(err, tc.cause)) {
			t.Errorf("%s: %v, want stage %s with %v", tc.name, err, tc.stage, tc.cause)
		}
	}
}

// TestOpenLightPorts: a Light run tries every port of its range while they
// are taken, gives up at once on another failure, and a fixed Sender Port is
// the only one tried. All of it goes from the configured source and interface.
func TestOpenLightPorts(t *testing.T) {
	source := netip.MustParseAddr("192.0.2.1")
	target := netip.MustParseAddrPort("192.0.2.10:862")
	for _, tc := range []struct {
		fixed uint16
		err   error
		tries int
	}{
		{0, syscall.EADDRINUSE, 4},
		{0, syscall.EACCES, 4},
		{0, syscall.EADDRNOTAVAIL, 1},
		{50001, syscall.EADDRINUSE, 1},
	} {
		tried := map[uint16]bool{}
		r := &Runner{Listen: func(network string, local netip.AddrPort, o tstamp.Options, to netip.Addr) (tstamp.Conn, error) {
			if network != "udp4" || local.Addr() != source || to != target.Addr() || o.BindInterface != "vrf-a" {
				t.Errorf("opens %s %v on %q towards %v", network, local, o.BindInterface, to)
			}
			tried[local.Port()] = true
			return nil, fmt.Errorf("bind: %w", tc.err)
		}}
		p := &Plan{source: source, senderPort: tc.fixed, senderPorts: config.PortRange{First: 50000, Last: 50003}}
		cfg := sender.DefaultConfig(target)
		cfg.Interface = "vrf-a"
		if _, err := r.openLight(p, target, cfg); !errors.Is(err, tc.err) {
			t.Errorf("fixed port %d: %v, want %v", tc.fixed, err, tc.err)
		}
		if len(tried) != tc.tries || (tc.fixed != 0 && !tried[tc.fixed]) {
			t.Errorf("fixed port %d, %v: tried %v, want %d ports", tc.fixed, tc.err, tried, tc.tries)
		}
	}
}
