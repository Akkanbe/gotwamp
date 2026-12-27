//go:build linux

//declscope:namespace reflectors // tests of the control listener

package daemon

import (
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// TestControlKeepAlive: an accepted TWAMP-Control connection has TCP
// keepalive at 120 s idle, 5 s interval, 6 probes (SPEC §5.1).
func TestControlKeepAlive(t *testing.T) {
	ln, err := listenControl("tcp4", netip.MustParseAddrPort("127.0.0.1:0"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	c, err := net.Dial("tcp4", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	a, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	raw, err := a.(*net.TCPConn).SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	err = raw.Control(func(fd uintptr) {
		for name, opt := range map[string][2]int{
			"SO_KEEPALIVE":  {syscall.SOL_SOCKET, syscall.SO_KEEPALIVE},
			"TCP_KEEPIDLE":  {syscall.IPPROTO_TCP, syscall.TCP_KEEPIDLE},
			"TCP_KEEPINTVL": {syscall.IPPROTO_TCP, syscall.TCP_KEEPINTVL},
			"TCP_KEEPCNT":   {syscall.IPPROTO_TCP, syscall.TCP_KEEPCNT},
		} {
			v, err := syscall.GetsockoptInt(int(fd), opt[0], opt[1])
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
			got[name] = v
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if got["SO_KEEPALIVE"] != 1 || got["TCP_KEEPIDLE"] != 120 || got["TCP_KEEPINTVL"] != 5 || got["TCP_KEEPCNT"] != 6 {
		t.Errorf("keepalive = %v, want on, 120 s, 5 s, 6", got)
	}
}

// TestReflectorInterfaces: the listeners of both roles are bound to their
// interfaces, which the status names and the metrics put into the listener
// label; a missing interface fails the start.
func TestReflectorInterfaces(t *testing.T) {
	cfg := config.Default()
	cfg.Reflector.Control.Listen = []string{"127.0.0.1:0"}
	cfg.Reflector.Control.Interface = "lo"
	cfg.Reflector.Light.Listeners = []config.LightListener{{Listen: "127.0.0.1:0", Interface: "lo"}, {Listen: "127.0.0.1:0"}}
	log := slog.New(slog.DiscardHandler)
	r, err := startReflectors(cfg, keyStores{}, &socketOpener{log: log}, nil, log)
	if err != nil {
		t.Fatal(err)
	}
	defer r.close()

	st, err := r.GetReflectorStatus(t.Context(), &gotwampv1.GetReflectorStatusRequest{})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, l := range st.GetListeners() {
		got = append(got, l.GetInterface())
	}
	if dev := boundDevice(t, r.controlLns[0].(*net.TCPListener)); dev != "lo" {
		t.Errorf("the control listener is bound to %q, want lo", dev)
	}
	if slices.Sort(got); !slices.Equal(got, []string{"", "lo", "lo"}) {
		t.Errorf("listeners on %q", got)
	}
	labels := map[string]bool{}
	for _, l := range r.snapshot().Listeners {
		labels[l.Listener] = true
	}
	for _, l := range st.GetListeners() {
		ap := netip.MustParseAddrPort(l.GetAddress())
		if want := listenerName(ap, l.GetInterface()); !labels[want] {
			t.Errorf("no metrics of listener %s in %v", want, labels)
		}
	}

	for _, set := range []func(*config.Reflector){
		func(c *config.Reflector) { c.Control.Interface = "absent0" },
		func(c *config.Reflector) { c.Light.Listeners[0].Interface = "absent0" },
	} {
		bad := *cfg
		bad.Reflector.Light.Listeners = slices.Clone(cfg.Reflector.Light.Listeners)
		set(&bad.Reflector)
		if _, err := startReflectors(&bad, keyStores{}, &socketOpener{log: log}, nil, log); !errors.Is(err, syscall.ENODEV) {
			t.Errorf("start with a missing interface: %v, want ENODEV", err)
		}
	}
}

// boundDevice returns the interface a socket is bound to.
func boundDevice(t *testing.T, s syscall.Conn) string {
	t.Helper()
	rc, err := s.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var name string
	if cerr := rc.Control(func(fd uintptr) {
		name, err = unix.GetsockoptString(int(fd), unix.SOL_SOCKET, unix.SO_BINDTODEVICE)
	}); cerr != nil || err != nil {
		t.Fatal(cerr, err)
	}
	return name
}

func TestListenerName(t *testing.T) {
	for _, tc := range []struct{ addr, ifname, want string }{
		{"0.0.0.0:862", "", "0.0.0.0:862"},
		{"0.0.0.0:862", "vrf-a", "0.0.0.0%vrf-a:862"},
		{"[::]:862", "", "[::]:862"},
		{"[::]:862", "vrf-a", "[::]%vrf-a:862"},
	} {
		if got := listenerName(netip.MustParseAddrPort(tc.addr), tc.ifname); got != tc.want {
			t.Errorf("listenerName(%s, %q) = %s, want %s", tc.addr, tc.ifname, got, tc.want)
		}
	}
}

func TestSessionSecurity(t *testing.T) {
	for m, want := range map[wire.SecurityMode]gotwampv1.SecurityMode{
		wire.SecurityUnauthenticated: gotwampv1.SecurityMode_SECURITY_MODE_UNAUTHENTICATED,
		wire.SecurityAuthenticated:   gotwampv1.SecurityMode_SECURITY_MODE_AUTHENTICATED,
		wire.SecurityEncrypted:       gotwampv1.SecurityMode_SECURITY_MODE_ENCRYPTED,
		wire.SecurityMixed:           gotwampv1.SecurityMode_SECURITY_MODE_MIXED,
		0:                            gotwampv1.SecurityMode_SECURITY_MODE_UNSPECIFIED,
	} {
		if got := sessionSecurity(m); got != want {
			t.Errorf("sessionSecurity(%d) = %v, want %v", m, got, want)
		}
	}
}
