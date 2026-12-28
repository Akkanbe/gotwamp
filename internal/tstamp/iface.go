package tstamp

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"syscall"
)

// netInterfaces is net.Interfaces. Tests replace it.
var netInterfaces = net.Interfaces

// masterOf is linkMaster, and isVRF is IsVRF. Tests replace them.
var (
	masterOf = linkMaster
	isVRF    = IsVRF
)

// BoundTarget returns the address that a socket bound to the interface bind,
// or to none when it is empty, sends to for dst. An IPv6 link-local address is
// one of a link: without a zone it gets bind as its zone. A zone in digits
// becomes the name of its interface, because the replies carry the name.
// Another zone than bind is an error, because the kernel would let it
// override the binding, and so is any link-local address in a VRF: there the
// kernel gives the VRF for the zone of what it receives, and does not send to
// that.
func BoundTarget(dst netip.Addr, bind string) (netip.Addr, error) {
	if !dst.Is6() || !dst.IsLinkLocalUnicast() {
		return dst, nil
	}
	if name, err := zoneInterface(dst.Zone()); err == nil {
		dst = dst.WithZone(name)
	}
	if bind == "" {
		return dst, nil
	}
	if isVRF(bind) || isVRF(masterOf(bind)) {
		return dst, fmt.Errorf("tstamp: link-local address %s cannot be measured in a VRF (interface %s); use another address of the host", dst, bind)
	}
	if zone := dst.Zone(); zone != "" && zone != bind {
		return dst, fmt.Errorf("tstamp: the zone of %s is not the interface %s", dst, bind)
	}
	return dst.WithZone(bind), nil
}

// zoneInterface returns the name of the interface that an IPv6 zone means: the
// zone itself, unless it is in digits and no interface has that name. Then it
// is an index, as it is for the kernel address of a packet (zoneIndexes).
func zoneInterface(zone string) (string, error) {
	i, err := strconv.Atoi(zone)
	if err != nil {
		return zone, nil
	}
	if _, err := net.InterfaceByName(zone); err == nil {
		return zone, nil
	}
	ifi, err := net.InterfaceByIndex(i)
	if err != nil {
		return "", err
	}
	return ifi.Name, nil
}

// RouteSource returns the source address of packets to dst that leave a
// socket bound to the wildcard address and, when bind is not empty, to the
// interface bind (Options.BindInterface). It asks the routing table by
// connecting a UDP socket, which sends nothing.
func RouteSource(dst netip.Addr, bind string) (netip.Addr, error) {
	var d net.Dialer
	if bind != "" {
		d.Control = func(_, _ string, rc syscall.RawConn) error { return BindToInterface(rc, bind) }
	}
	c, err := d.DialContext(context.Background(), "udp", netip.AddrPortFrom(dst, 9).String())
	if err != nil {
		return netip.Addr{}, fmt.Errorf("tstamp: route to %s: %w", dst, err)
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).AddrPort().Addr().Unmap(), nil
}

// RouteInterface returns the name of the network interface that packets to
// dst leave through, for Options.Interface of a socket bound to the wildcard
// address. bind is the interface the socket is bound to, or empty; for a VRF
// the result is one of its members.
func RouteInterface(dst netip.Addr, bind string) (string, error) {
	src, err := RouteSource(dst, bind)
	if err != nil {
		return "", err
	}
	return interfaceOf(src, bind)
}

// interfaceOf returns the name of the interface that has addr. An IPv6
// address with a zone names the interface itself. Several interfaces may have
// addr, each in a VRF of its own: bind itself or one of its members comes
// before the others.
//
//declscope:shared // Listen finds the card to set up in hardware mode with it
func interfaceOf(addr netip.Addr, bind string) (string, error) {
	if zone := addr.Zone(); zone != "" {
		name, err := zoneInterface(zone)
		if err != nil {
			return "", fmt.Errorf("tstamp: interface of %s: %w", addr, err)
		}
		return name, nil
	}
	addr = addr.Unmap()
	ifs, err := netInterfaces()
	if err != nil {
		return "", fmt.Errorf("tstamp: list interfaces: %w", err)
	}
	found := ""
	for _, ifi := range ifs {
		addrs, err := ifi.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			if ip, ok := netip.AddrFromSlice(ipn.IP); ok && ip.Unmap() == addr {
				if bind == "" || ifi.Name == bind || masterOf(ifi.Name) == bind {
					return ifi.Name, nil
				}
				if found == "" {
					found = ifi.Name
				}
			}
		}
	}
	if found != "" {
		return found, nil
	}
	return "", fmt.Errorf("tstamp: no interface has %s", addr)
}
