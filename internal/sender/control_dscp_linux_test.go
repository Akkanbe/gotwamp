//go:build linux

//declscope:namespace sender // tests FullConfig.dial of full.go

package sender

import (
	"net"
	"net/netip"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// TestControlDSCP: every packet of the control connection carries the DSCP
// of ControlDSCP, the SYN included (RFC 5357 §3.1). The listener keeps the IP
// header of the SYN; the socket's own TOS is that of the packets after it.
func TestControlDSCP(t *testing.T) {
	var lc net.ListenConfig
	lc.Control = func(_, _ string, rc syscall.RawConn) error {
		var serr error
		if err := rc.Control(func(fd uintptr) {
			serr = unix.SetsockoptInt(int(fd), unix.IPPROTO_TCP, unix.TCP_SAVE_SYN, 1)
		}); err != nil {
			return err
		}
		return serr
	}
	ln, err := lc.Listen(t.Context(), "tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	for _, dscp := range []int{0, 34, 63} {
		fc := FullConfig{Server: ln.Addr().(*net.TCPAddr).AddrPort(), ControlDSCP: dscp}.withDefaults()
		conn, err := fc.dial(t.Context(), netip.Addr{}, "")
		if err != nil {
			t.Fatal(err)
		}
		peer, err := ln.Accept()
		if err != nil {
			t.Fatal(err)
		}
		// The string ends at the first zero octet, which is after the TOS,
		// the second octet of the header, unless that is 0 itself.
		var syn string
		socketOption(t, peer, func(fd int) (err error) {
			syn, err = unix.GetsockoptString(fd, unix.IPPROTO_TCP, unix.TCP_SAVED_SYN)
			return err
		})
		if len(syn) == 0 || syn[0]>>4 != 4 {
			t.Fatalf("dscp %d: saved SYN %x is no IPv4 packet", dscp, syn)
		}
		var synTOS byte
		if len(syn) > 1 {
			synTOS = syn[1]
		}
		var tos int
		socketOption(t, conn, func(fd int) (err error) {
			tos, err = unix.GetsockoptInt(fd, unix.IPPROTO_IP, unix.IP_TOS)
			return err
		})
		if want := dscp << 2; int(synTOS) != want || tos != want {
			t.Errorf("dscp %d: TOS %#x in the SYN, %#x on the socket; want %#x", dscp, synTOS, tos, want)
		}
		_ = conn.Close()
		_ = peer.Close()
	}
}

// socketOption runs get on the descriptor of a TCP connection.
func socketOption(t *testing.T, c net.Conn, get func(fd int) error) {
	t.Helper()
	rc, err := c.(*net.TCPConn).SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var gerr error
	if err := rc.Control(func(fd uintptr) { gerr = get(int(fd)) }); err != nil || gerr != nil {
		t.Fatalf("socket option: %v, %v", err, gerr)
	}
}
