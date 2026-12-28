//go:build linux

package tstamp

import (
	"errors"
	"net"
	"net/netip"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

func TestListenNoSuchInterface(t *testing.T) {
	_, err := Listen("udp4", netip.MustParseAddrPort("127.0.0.1:0"), Options{BindInterface: "absent0"})
	if !errors.Is(err, unix.ENODEV) || !strings.Contains(err.Error(), `bind to interface "absent0": no such device`) {
		t.Errorf("Listen on a missing interface: %v", err)
	}
	if _, err := RouteSource(netip.MustParseAddr("127.0.0.1"), "absent0"); !errors.Is(err, unix.ENODEV) {
		t.Errorf("RouteSource on a missing interface: %v", err)
	}
}

// TestInterfaceIndexOfLongName: an alternative name can be longer than what the
// kernel looks up here. The error must not say that there is no such interface.
func TestInterfaceIndexOfLongName(t *testing.T) {
	_, err := BoundTarget(netip.MustParseAddr("fe80::1%enp3s0f1npveryverylong0"), "")
	if err == nil || !strings.Contains(err.Error(), `interface "enp3s0f1npveryverylong0": no interface has a name of more than 15 octets`) {
		t.Errorf("a zone of 23 octets: %v", err)
	}
}

// failingConn is a socket whose descriptor is gone, or is no socket.
type failingConn struct {
	syscall.RawConn
	fd  int
	err error
}

func (c failingConn) Control(f func(uintptr)) error {
	if c.err == nil {
		f(uintptr(c.fd))
	}
	return c.err
}

func TestBindToInterfaceErrors(t *testing.T) {
	if err := BindToInterface(failingConn{err: net.ErrClosed}, "lo"); !errors.Is(err, net.ErrClosed) {
		t.Errorf("closed socket: %v", err)
	}
	if err := BindToInterface(failingConn{fd: -1}, "lo"); !errors.Is(err, unix.EBADF) {
		t.Errorf("bad descriptor: %v", err)
	}
}

func TestIsVRF(t *testing.T) {
	for _, name := range []string{"lo", "absent0"} {
		if IsVRF(name) {
			t.Errorf("%s is a VRF", name)
		}
	}
}
