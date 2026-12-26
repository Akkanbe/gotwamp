package cli

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
)

// watchedConn tells which sockets are open.
type watchedConn struct {
	tstamp.Conn
	open *int
}

func (c watchedConn) Close() error {
	*c.open--
	return c.Conn.Close()
}

// The interfaces of the socket that the checks look for.
func (c watchedConn) TxTimestamps() bool { return c.Conn.(tstamp.TxTimestamper).TxTimestamps() }
func (c watchedConn) ReadBuffer() int    { return c.Conn.(tstamp.ReadBufferReporter).ReadBuffer() }

func (c watchedConn) WriteToID(b []byte, to netip.AddrPort, tos int) (time.Time, uint32, error) {
	return c.Conn.(tstamp.TxTimestamper).WriteToID(b, to, tos)
}

func (c watchedConn) ReadTxTimestamps(fn func(uint32, time.Time)) (int, error) {
	return c.Conn.(tstamp.TxTimestamper).ReadTxTimestamps(fn)
}

// TestLocalChecksStayLocal: the checks bind loopback addresses only, send
// nothing elsewhere, and close what they open.
func TestLocalChecksStayLocal(t *testing.T) {
	before := openSockets(t)
	h := thisHost()
	opened, open := 0, 0
	listen := h.listen
	h.listen = func(network string, local netip.AddrPort, opts tstamp.Options) (tstamp.Conn, error) {
		// A socket bound to a loopback address sends to loopback only.
		if !local.Addr().IsLoopback() {
			t.Errorf("a socket on %v", local)
		}
		conn, err := listen(network, local, opts)
		if err != nil {
			return nil, err
		}
		opened++
		open++
		return watchedConn{conn, &open}, nil
	}
	checks := h.checks(t.Context())
	if opened < 4 || open != 0 {
		t.Errorf("%d sockets opened, %d left open", opened, open)
	}
	if left := slices.DeleteFunc(openSockets(t), func(s string) bool { return slices.Contains(before, s) }); len(left) > 0 {
		t.Errorf("sockets left: %v", left)
	}
	var ids []string
	for _, c := range checks {
		ids = append(ids, c.ID)
		if c.Detail == "" || c.Result == checkFailed || len(c.ID) >= checkIDWidth {
			t.Errorf("%+v", c)
		}
	}
	// The identifiers are part of the output (SPEC §10.7).
	if want := []string{
		"clock.sync", "clock.max_error", "timestamps.userspace", "timestamps.kernel_receive", "timestamps.kernel_transmit",
		"timestamps.hardware", "ports.privileged", "buffers.receive", "network.ipv4", "network.ipv6", "daemon.api",
	}; !slices.Equal(ids, want) {
		t.Errorf("checks %v, want %v", ids, want)
	}
}

// TestLocalCheckResults: what each check says about hosts unlike this one.
func TestLocalCheckResults(t *testing.T) {
	onPort := func(port uint16, fail error) func(string, netip.AddrPort, tstamp.Options) (tstamp.Conn, error) {
		return func(network string, local netip.AddrPort, opts tstamp.Options) (tstamp.Conn, error) {
			if port == 0 || local.Port() == port {
				return nil, fmt.Errorf("listen: %w", fail)
			}
			return tstamp.Listen(network, local, opts)
		}
	}
	wants := func(id string, r checkResult, text string) string { return fmt.Sprintf("%s %s %s", id, r, text) }
	for _, tc := range []struct {
		name string
		edit func(*localHost)
		want []string
	}{
		{"synchronized", func(h *localHost) {
			h.clock = func() (bool, time.Duration, error) { return true, 3 * time.Millisecond, nil }
		}, []string{
			wants("clock.sync", checkOK, "synchronized"), wants("clock.max_error", checkOK, "at most 3ms"),
		}},
		{"unbounded", func(h *localHost) {
			h.clock = func() (bool, time.Duration, error) { return true, 16 * time.Second, nil }
		}, []string{
			wants("clock.sync", checkOK, ""), wants("clock.max_error", checkWarning, "16s"),
		}},
		{"free running", func(h *localHost) {
			h.clock = func() (bool, time.Duration, error) { return false, 16 * time.Second, nil }
		}, []string{
			wants("clock.sync", checkWarning, "the kernel does not report"), wants("clock.max_error", checkSkipped, ""),
		}},
		{"no clock", func(h *localHost) {
			h.clock = func() (bool, time.Duration, error) { return false, 0, errors.New("adjtimex: no") }
		}, []string{
			wants("clock.sync", checkSkipped, "adjtimex: no"), wants("clock.max_error", checkSkipped, ""),
		}},
		{"no sockets", func(h *localHost) { h.listen = onPort(0, syscall.EPERM) }, []string{
			wants("timestamps.userspace", checkFailed, "listen: "), wants("timestamps.kernel_receive", checkSkipped, ""),
			wants("timestamps.kernel_transmit", checkSkipped, ""), wants("ports.privileged", checkSkipped, "listen: "),
			wants("buffers.receive", checkSkipped, "listen: "), wants("network.ipv4", checkWarning, "listen: "),
		}},
		{"no kernel timestamps", func(h *localHost) {
			h.listen = func(network string, local netip.AddrPort, opts tstamp.Options) (tstamp.Conn, error) {
				if opts.Mode == tstamp.ModeKernel {
					return nil, syscall.ENOPROTOOPT
				}
				return tstamp.Listen(network, local, opts)
			}
		}, []string{
			wants("timestamps.userspace", checkOK, ""), wants("timestamps.kernel_receive", checkWarning, ""), wants("timestamps.kernel_transmit", checkSkipped, ""),
		}},
		{"timestamps do not come", func(h *localHost) {
			h.listen = func(network string, local netip.AddrPort, opts tstamp.Options) (tstamp.Conn, error) {
				opts.Mode, opts.TxTimestamps = tstamp.ModeUserspace, false
				return tstamp.Listen(network, local, opts)
			}
		}, []string{
			wants("timestamps.kernel_receive", checkWarning, "the kernel took the setting"), wants("timestamps.kernel_transmit", checkWarning, "the kernel gave no timestamp"),
		}},
		{"card", func(h *localHost) {
			h.interfaces = func() ([]localInterface, error) {
				return []localInterface{{name: "lo", loopback: true}, {name: "eth0"}, {name: "eth1"}, {name: "eth2"}}, nil
			}
			h.hardware = func(name string) (tstamp.HardwareCapability, error) {
				switch name {
				case "eth0":
					return tstamp.HardwareCapability{Receive: true, Transmit: true, PHC: 1}, nil
				case "eth1":
					return tstamp.HardwareCapability{Transmit: true, PHC: -1}, nil
				}
				return tstamp.HardwareCapability{PHC: -1}, syscall.EOPNOTSUPP
			}
		}, []string{wants("timestamps.hardware", checkOK, "eth0 reports receive and transmit timestamps (/dev/ptp1); not tried"), wants("network.ipv4", checkWarning, "works on loopback, but")}},
		{"no interface list", func(h *localHost) {
			h.interfaces = func() ([]localInterface, error) { return nil, errors.New("no list") }
		}, []string{wants("timestamps.hardware", checkSkipped, "cannot list the interfaces: no list"), wants("network.ipv4", checkOK, "works on loopback; cannot list")}},
		{"addresses", func(h *localHost) {
			h.interfaces = func() ([]localInterface, error) {
				return []localInterface{{name: "eth0", addrs: []netip.Addr{netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("fe80::1")}}}, nil
			}
		}, []string{wants("network.ipv4", checkOK, "addresses on eth0"), wants("network.ipv6", checkWarning, "")}},
		{"unprivileged", func(h *localHost) { h.listen = onPort(862, os.NewSyscallError("bind", syscall.EACCES)) }, []string{
			wants("ports.privileged", checkWarning, "this user may not bind UDP port 862"),
		}},
		{"port in use", func(h *localHost) { h.listen = onPort(862, os.NewSyscallError("bind", syscall.EADDRINUSE)) }, []string{
			wants("ports.privileged", checkOK, "this user may bind UDP port 862, which is in use"),
		}},
		{"buffer", func(h *localHost) { h.readBuffer, h.readBufferKey = 512<<20, "sender.read_buffer" }, []string{
			wants("buffers.receive", checkWarning, "the kernel grants "),
		}},
		{"remote API", func(h *localHost) { h.status = nil }, []string{wants("daemon.api", checkSkipped, "--server names")}},
		{"API", func(h *localHost) {
			h.status = func(context.Context) (*gotwampv1.GetStatusResponse, error) {
				return &gotwampv1.GetStatusResponse{Version: "1.2.3", ReflectorEnabled: true}, nil
			}
		}, []string{wants("daemon.api", checkOK, "gotwampd 1.2.3 answers at /x, roles: reflector")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := thisHost()
			h.socket, h.status = "/x", func(context.Context) (*gotwampv1.GetStatusResponse, error) { return nil, errors.New("no") }
			tc.edit(h)
			var got strings.Builder
			for _, c := range h.checks(t.Context()) {
				fmt.Fprintf(&got, "\n%s %s %s", c.ID, c.Result, c.Detail)
			}
			for _, want := range tc.want {
				if !strings.Contains(got.String(), "\n"+want) {
					t.Errorf("no %q in%s", want, got.String())
				}
			}
		})
	}
}

// TestAPICheckTimeLimit: a gotwampd that does not answer holds up the doctor
// for a bounded time.
func TestAPICheckTimeLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := &localHost{socket: "/x", status: func(ctx context.Context) (*gotwampv1.GetStatusResponse, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}}
		begin := time.Now()
		c := h.apiCheck(t.Context())
		if took := time.Since(begin); took != apiWait || c.Result != checkWarning || c.Detail != "gotwampd did not answer at /x within 2s" {
			t.Errorf("after %v: %+v", took, c)
		}
	})
}
