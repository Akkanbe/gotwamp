//go:build linux

//declscope:namespace conn

package tstamp

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"strconv"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// transmitter sends the datagrams of a Conn. It calls sendmsg itself, because
// the write methods of net.UDPConn hide that the send buffer was full: they
// wait for room and then send what they were given before the wait, with a T1
// or T3 in it that is as old as the wait was long. A transmitter waits too,
// but then returns EAGAIN, for the caller to take the time again (SPEC §6.4
// step 9).
//
// The control messages, the socket address and the callback live in the
// struct, so that sending does not allocate.
type transmitter struct {
	rc syscall.RawConn
	v6 bool
	// attempt is attemptFD.
	attempt func(fd uintptr) bool

	mu     sync.Mutex
	tosOOB []byte // one IP_TOS / IPV6_TCLASS cmsg; only the data changes
	// sourceOOB is a TOS cmsg of sourceTOSLen octets followed by a PKTINFO one.
	sourceOOB    []byte
	sourceTOSLen int
	to4          unix.SockaddrInet4
	to6          unix.SockaddrInet6
	zones        zoneIndexes

	// The send under way: what attempt sends, its result, and whether it
	// found the send buffer full.
	b, oob []byte
	to     unix.Sockaddr
	err    error
	full   bool

	// txq is the queue of the transmit timestamps, nil without them, and next
	// the number (OPT_ID) that the kernel gives the next packet it numbers.
	txq  *txQueue
	next uint32
}

func newTransmitter(rc syscall.RawConn, v6 bool) *transmitter {
	t := &transmitter{rc: rc, v6: v6, tosOOB: newTOSCmsg(v6)}
	t.sourceOOB, t.sourceTOSLen = newSourceCmsgs(v6)
	t.attempt = t.attemptFD
	return t
}

// send sends b to to, from the source address from when it is valid and with
// the TOS tos unless it is negative. It returns the time right before sendmsg
// and, with transmit timestamps, the number of the packet.
func (t *transmitter) send(b []byte, to netip.AddrPort, from netip.Addr, tos int) (at time.Time, id uint32, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.address(to); err != nil {
		return time.Time{}, 0, err
	}
	t.b, t.oob, t.full = b, t.controlMessages(from, tos), false
	at = time.Now().Round(0)
	if err = t.rc.Write(t.attempt); err == nil {
		err = t.err
	}
	t.b = nil
	id = t.next
	if t.txq != nil {
		switch numbered, known := numberedByKernel(err); {
		case !known:
			t.txq.stop()
		case numbered:
			t.next++
		}
	}
	if err != nil {
		if errors.Is(err, unix.ENODEV) || errors.Is(err, unix.ENXIO) || errors.Is(err, unix.ENETUNREACH) {
			t.zones.doubt() // the interface may be there again, with another index
		}
		return at, id, fmt.Errorf("tstamp: send to %s: %w", to, err)
	}
	return at, id, nil
}

// attemptFD is one sendmsg. When the send buffer is full it asks to be called
// again once there is room (syscall.RawConn.Write), and then does not send:
// the result stays EAGAIN.
func (t *transmitter) attemptFD(fd uintptr) bool {
	s := int(fd) //nolint:gosec // G115: a socket descriptor fits in int
	if t.full {
		// The poller also wakes writers when a transmit timestamp arrives.
		p := []unix.PollFd{{Fd: int32(s), Events: unix.POLLOUT}} //nolint:gosec // G115: a socket descriptor
		_, err := unix.Poll(p, 0)
		return err != nil || p[0].Revents&unix.POLLOUT != 0
	}
	var err error
	for {
		if _, err = unix.SendmsgN(s, t.b, t.oob, t.to, 0); !errors.Is(err, unix.EINTR) {
			break
		}
	}
	t.err = os.NewSyscallError("sendmsg", err)
	t.full = errors.Is(err, unix.EAGAIN)
	return !t.full
}

// controlMessages returns those for the source address from and the TOS tos,
// either of which may be left to the socket.
func (t *transmitter) controlMessages(from netip.Addr, tos int) []byte {
	switch {
	case from.IsValid():
		putSourceCmsg(t.sourceOOB[t.sourceTOSLen:], from)
		if tos < 0 {
			return t.sourceOOB[t.sourceTOSLen:]
		}
		putTOSCmsg(t.sourceOOB, uint8(tos)) //nolint:gosec // G115: checked by the caller
		return t.sourceOOB
	case tos < 0:
		return nil
	}
	putTOSCmsg(t.tosOOB, uint8(tos)) //nolint:gosec // G115: checked by the caller
	return t.tosOOB
}

// address sets the socket address of the send under way to to.
func (t *transmitter) address(to netip.AddrPort) error {
	addr := to.Addr()
	switch {
	case t.v6 && addr.IsValid():
		zone, ok := t.zones.index(addr.Zone())
		if !ok { // without it the kernel would take another link
			return fmt.Errorf("tstamp: send to %s: interface %q: %w", to, addr.Zone(), unix.ENODEV)
		}
		t.to6.Port, t.to6.Addr, t.to6.ZoneId = int(to.Port()), addr.As16(), zone
		t.to = &t.to6
	case !t.v6 && addr.Is4():
		t.to4.Port, t.to4.Addr = int(to.Port()), addr.As4()
		t.to = &t.to4
	default:
		return fmt.Errorf("tstamp: send to %s: the address is not of the socket's family", to)
	}
	return nil
}

// zoneIndexes caches the indexes of the interfaces that IPv6 zones name. It
// forgets them after a minute, as package net does, and after a second when one
// is missing: an interface may have been created again under its name.
type zoneIndexes struct {
	// byName has 0 for a zone that names no interface.
	byName map[string]uint32
	until  time.Time
}

// index returns the index of the zone, 0 for no zone. ok is false when there is
// no such interface.
func (z *zoneIndexes) index(zone string) (i uint32, ok bool) {
	if zone == "" {
		return 0, true
	}
	if now := time.Now(); z.byName == nil || now.After(z.until) {
		z.byName, z.until = make(map[string]uint32), now.Add(time.Minute)
	}
	i, known := z.byName[zone]
	if !known {
		if n, err := InterfaceIndex(zone); err == nil {
			i = uint32(n) //nolint:gosec // G115: the kernel's positive int
		} else if n, err := strconv.ParseUint(zone, 10, 32); err == nil {
			i = uint32(n)
		} else {
			z.doubt()
		}
		z.byName[zone] = i
	}
	return i, i != 0
}

// doubt has the indexes asked for again in a second at the latest. Not at once:
// every packet to an interface that is gone would ask.
func (z *zoneIndexes) doubt() {
	if soon := time.Now().Add(time.Second); soon.Before(z.until) {
		z.until = soon
	}
}
