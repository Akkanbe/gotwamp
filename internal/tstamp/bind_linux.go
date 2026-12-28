//go:build linux

package tstamp

import (
	"errors"
	"fmt"
	"syscall"

	"golang.org/x/sys/unix"
)

// BindToInterface binds a socket to the network interface ifname
// (SO_BINDTODEVICE, SPEC §6.1.1), a VRF by the name of its device: the socket
// receives only what arrives there, and the interface decides the route of
// what it sends. Call it before bind and connect, as net.Dialer.Control and
// net.ListenConfig.Control do.
//
// It needs no privilege since Linux 5.7, and CAP_NET_RAW before.
func BindToInterface(rc syscall.RawConn, ifname string) error {
	var serr error
	err := rc.Control(func(fd uintptr) {
		serr = unix.BindToDevice(int(fd), ifname) //nolint:gosec // G115: a socket descriptor fits in int
	})
	if err == nil {
		err = serr
	}
	switch {
	case err == nil:
		return nil
	case errors.Is(err, unix.EPERM):
		return fmt.Errorf("bind to interface %q needs CAP_NET_RAW before Linux 5.7: %w", ifname, err)
	default:
		return fmt.Errorf("bind to interface %q: %w", ifname, err)
	}
}

// IsVRF reports whether ifname is a VRF device, which stands for its member
// interfaces and has no card of its own.
func IsVRF(ifname string) bool {
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return false
	}
	defer unix.Close(fd)
	info, err := unix.IoctlGetEthtoolDrvinfo(fd, ifname)
	return err == nil && unix.ByteSliceToString(info.Driver[:]) == "vrf"
}

// interfaceIndex returns the index of the interface that name, its own or an
// alternative one (ip-link(8), altname), stands for. SO_BINDTODEVICE takes both
// too, and package net the first only.
//
//declscope:shared // the zones of the addresses to send to and InterfaceName go by it
func interfaceIndex(name string) (int, error) {
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return 0, fmt.Errorf("socket: %w", err)
	}
	defer unix.Close(fd)
	ifr, err := unix.NewIfreq(name)
	if err != nil {
		return 0, unix.ENODEV // too long for the name of an interface
	}
	if err := unix.IoctlIfreq(fd, unix.SIOCGIFINDEX, ifr); err != nil {
		return 0, err
	}
	return int(ifr.Uint32()), nil
}
