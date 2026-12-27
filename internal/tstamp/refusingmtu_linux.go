//go:build linux

package tstamp

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"

	"golang.org/x/sys/unix"
)

// refusingMTU returns the MTU that refuses a payload of size octets from the
// address from to to with the TOS tos, sent without fragmentation through the
// interface bind (empty for none).
//
// The kernel tells it in the error queue (IP_RECVERR) of the socket whose
// packet it refused. The test sockets do not ask for it, because ICMP errors
// would then fail their reads (SPEC §6.1). So a socket of its own sends a
// packet of the same size the same way: from the same address and with the
// same TOS, since policy routing may choose the route, and with it the MTU,
// by either. It is refused as well; only if the MTU was raised in between,
// one packet of zeros leaves the host.
//
// getsockopt(IP_MTU) would not do: it returns the MTU of the path, with what
// ICMP errors told and the mtu of the route, which PROBE does not look at.
//
//declscope:shared // udpConn.RefusingMTU
func refusingMTU(to netip.AddrPort, from netip.Addr, bind string, tos, size int) (int, error) {
	mtu, err := askRefusingMTU(to, from, bind, tos, size)
	if err != nil {
		return 0, fmt.Errorf("tstamp: MTU towards %s: %w", to.Addr(), err)
	}
	return mtu, nil
}

func askRefusingMTU(to netip.AddrPort, from netip.Addr, bind string, tos, size int) (int, error) {
	network, level, discover, probe, recvErr, class := "udp4", unix.IPPROTO_IP, unix.IP_MTU_DISCOVER, unix.IP_PMTUDISC_PROBE, unix.IP_RECVERR, unix.IP_TOS
	if to.Addr().Is6() {
		network, level, discover, probe, recvErr, class = "udp6", unix.IPPROTO_IPV6, unix.IPV6_MTU_DISCOVER, unix.IPV6_PMTUDISC_PROBE, unix.IPV6_RECVERR, unix.IPV6_TCLASS
		// A link-local source that a wildcard socket was reached at comes
		// without its zone, which is that of the destination.
		if from.IsLinkLocalUnicast() && from.Zone() == "" {
			from = from.WithZone(to.Addr().Zone())
		}
	}
	c, err := listenUDP(network, netip.AddrPortFrom(from, 0), bind)
	if err != nil {
		return 0, err
	}
	defer c.Close()
	rc, err := c.SyscallConn()
	if err != nil {
		return 0, err
	}
	var serr error
	err = rc.Control(func(fd uintptr) {
		serr = errors.Join(
			unix.SetsockoptInt(int(fd), level, discover, probe),
			unix.SetsockoptInt(int(fd), level, recvErr, 1))
		if tos > 0 { // 0 is that of a new socket
			serr = errors.Join(serr, unix.SetsockoptInt(int(fd), level, class, tos))
		}
	})
	if err := errors.Join(err, serr); err != nil {
		return 0, err
	}
	switch _, err := c.WriteToUDPAddrPort(make([]byte, size), to); {
	case err == nil:
		return 0, fmt.Errorf("a payload of %d octets was not refused", size)
	case !errors.Is(err, unix.EMSGSIZE):
		return 0, err
	}
	oob, oobn := make([]byte, 512), 0
	err = rc.Control(func(fd uintptr) {
		_, oobn, _, _, serr = unix.Recvmsg(int(fd), make([]byte, 1), oob, unix.MSG_ERRQUEUE|unix.MSG_DONTWAIT)
	})
	if err := errors.Join(err, serr); err != nil {
		return 0, err
	}
	msgs, err := unix.ParseSocketControlMessage(oob[:oobn])
	if err != nil {
		return 0, err
	}
	for _, m := range msgs {
		if int(m.Header.Level) != level || int(m.Header.Type) != recvErr {
			continue
		}
		if mtu, ok := mtuOfError(m.Data); ok {
			return mtu, nil
		}
	}
	return 0, errors.New("the kernel did not tell it")
}

// mtuOfError reads the MTU from a struct sock_extended_err: ee_errno is its
// first member, of 4 octets, and ee_info, which holds the MTU with EMSGSIZE,
// lies at offset 8 (ip(7), IP_RECVERR).
func mtuOfError(b []byte) (int, bool) {
	if len(b) < 12 || binary.NativeEndian.Uint32(b) != uint32(unix.EMSGSIZE) {
		return 0, false
	}
	mtu := binary.NativeEndian.Uint32(b[8:])
	return int(mtu), mtu > 0
}
