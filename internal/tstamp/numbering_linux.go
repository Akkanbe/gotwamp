//go:build linux

//declscope:namespace conn

package tstamp

import (
	"errors"
	"net"
	"sync/atomic"

	"golang.org/x/sys/unix"
)

// numberedByKernel reports whether the kernel gave a number
// (SOF_TIMESTAMPING_OPT_ID) to a packet whose sendmsg returned err. known is
// false when that cannot be told.
//
// It numbers a packet when it builds it. What fails before that, such as the
// route, takes no number. EPERM can be either: an IPsec policy that blocks the
// packet comes before, a packet filter (netfilter, a BPF program of the cgroup)
// after. A packet refused while it is built, for its size or for want of
// memory, is where kernels differ.
func numberedByKernel(err error) (numbered, known bool) {
	switch {
	case err == nil:
		return true, true
	case errors.Is(err, unix.EPERM):
		return false, false
	case errors.Is(err, unix.EMSGSIZE), errors.Is(err, unix.EAGAIN), errors.Is(err, unix.ENOBUFS):
		return numbersRefused()
	}
	return false, true
}

// The values of refusedNumbering.
const (
	refusedUnasked uint32 = iota
	refusedNumbered
	refusedNotNumbered
)

// refusedNumbering keeps the answer of askNumbersRefused.
var refusedNumbering atomic.Uint32

// numbersRefused reports whether this kernel numbers a packet that it refuses
// while it builds it: before Linux 6.8 it does, since then it takes the number
// back. Distributions move such changes between versions, so it asks the
// kernel itself, once. known is false when there is no answer.
func numbersRefused() (numbered, known bool) {
	if refusedNumbering.Load() == refusedUnasked {
		numbered, known = askNumbersRefused()
		switch {
		case !known:
			return false, false
		case numbered:
			refusedNumbering.Store(refusedNumbered)
		default:
			refusedNumbering.Store(refusedNotNumbered)
		}
	}
	return refusedNumbering.Load() == refusedNumbered, true
}

// askNumbersRefused has the kernel refuse a packet of a socket of its own, and
// looks at the number of the next one. Nothing leaves the host: the socket
// sends to itself on the loopback interface. known is false when that does not
// work, as while the interface is down.
func askNumbersRefused() (numbered, known bool) {
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil { // a kernel without IPv4
		if c, err = net.ListenUDP("udp6", &net.UDPAddr{IP: net.IPv6loopback}); err != nil {
			return false, false
		}
	}
	defer c.Close()
	rc, err := c.SyscallConn()
	if err != nil {
		return false, false
	}
	// SCHED timestamps are there when sendmsg returns, whatever queue the
	// loopback interface may have.
	const flags = unix.SOF_TIMESTAMPING_TX_SCHED | unix.SOF_TIMESTAMPING_SOFTWARE | unix.SOF_TIMESTAMPING_OPT_ID | unix.SOF_TIMESTAMPING_OPT_TSONLY
	var serr error
	err = rc.Control(func(fd uintptr) {
		serr = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_TIMESTAMPING, flags)
	})
	if err != nil || serr != nil {
		return false, false
	}
	self := c.LocalAddr().(*net.UDPAddr).AddrPort()
	// The largest payload that sendmsg looks at is too large for a datagram.
	if _, err := c.WriteToUDPAddrPort(make([]byte, 65535), self); !errors.Is(err, unix.EMSGSIZE) {
		return false, false
	}
	if _, err := c.WriteToUDPAddrPort([]byte{0}, self); err != nil {
		return false, false
	}
	oob, oobn := make([]byte, 256), 0
	err = rc.Control(func(fd uintptr) {
		_, oobn, _, _, serr = unix.Recvmsg(int(fd), nil, oob, unix.MSG_ERRQUEUE|unix.MSG_DONTWAIT)
	})
	if err != nil || serr != nil {
		return false, false
	}
	id, _, ok := parseTxStamp(oob[:oobn], unix.SCM_TSTAMP_SCHED)
	return id == 1, ok
}
