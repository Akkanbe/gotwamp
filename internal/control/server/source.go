//declscope:namespace server

package server

import "net/netip"

// Source returns what the limits per source count the address a as: an IPv4
// address, IPv4-mapped too, as itself, and an IPv6 address as its prefix of
// ipv6Prefix bits (reflector.ipv6_source_prefix, SPEC §9.9), since one host
// commonly has a whole /64 to send from. The zone of a link-local address
// stays: fe80::/64 is another network on each link. It does not allocate.
func Source(a netip.Addr, ipv6Prefix int) netip.Addr {
	a = a.Unmap()
	if a.Is4() || ipv6Prefix >= a.BitLen() {
		return a
	}
	p, _ := a.Prefix(ipv6Prefix) // cannot fail: the length is less than that of a
	if zone := a.Zone(); zone != "" {
		return p.Addr().WithZone(zone)
	}
	return p.Addr()
}
