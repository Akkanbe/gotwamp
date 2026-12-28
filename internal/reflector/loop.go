package reflector

import (
	"net/netip"
	"slices"
	"sync"
)

// ownAddresses knows the addresses and ports that a Light reflector answers
// from. A packet that claims to come from one of them is no sender's: the
// reflector holds that port. Answered, its reply would arrive at the reflector
// as another packet to answer, and so on without end (SPEC §6.6).
//
// A listener on the wildcard learns its addresses from the packets that arrive
// at them. That is in time to end a loop between two addresses of one host at
// its second packet.
//
//declscope:shared // the Light reflector has one for all its listeners
type ownAddresses struct {
	// ports are those of the listeners.
	ports []uint16

	//declscope:private
	mu sync.RWMutex
	//declscope:private
	addrs map[ownAddress]struct{}
}

// ownAddress is an address without its zone, on the interface or VRF that the
// listener is bound to: another VRF may have a host of the same address.
type ownAddress struct {
	addr   netip.Addr
	ifname string
}

// learn records that the reflector answers from addr on the interface ifname.
//
//declscope:shared // a listener tells the address a packet arrived at
func (o *ownAddresses) learn(addr netip.Addr, ifname string) {
	own := ownAddress{addr.Unmap().WithZone(""), ifname}
	if o.known(own) {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.addrs == nil {
		o.addrs = map[ownAddress]struct{}{}
	}
	o.addrs[own] = struct{}{}
}

// has reports whether from, the source of a packet that arrived on the
// interface ifname, is the reflector itself.
//
//declscope:shared // a listener asks before it answers
func (o *ownAddresses) has(from netip.AddrPort, ifname string) bool {
	return slices.Contains(o.ports, from.Port()) && o.known(ownAddress{from.Addr().Unmap().WithZone(""), ifname})
}

func (o *ownAddresses) known(own ownAddress) bool {
	o.mu.RLock()
	defer o.mu.RUnlock()
	_, ok := o.addrs[own]
	return ok
}
