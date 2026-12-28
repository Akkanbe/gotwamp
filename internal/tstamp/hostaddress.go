package tstamp

import "net/netip"

// HostAddress is an address that an interface of this host has.
type HostAddress struct {
	// Addr has the interface as its zone if it is an IPv6 link-local address.
	Addr netip.Addr
	// Interface is the name of the interface.
	Interface string
	// VRF is the VRF that the interface is or belongs to, or empty.
	VRF string
}
