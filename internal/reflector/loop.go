package reflector

import (
	"log/slog"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/Akkanbe/gotwamp/internal/tstamp"
)

// hostAddressAge is how long the addresses of the host are used before the
// kernel is asked for them again.
const hostAddressAge = time.Second

// ownAddresses tells whether a packet claims to come from an address and port
// that a listener of the Light reflector answers from. Answered, its reply would
// arrive at the reflector as another packet to answer, and so on without end
// (SPEC §6.6).
//
// Nearly every packet comes from a port that no listener has, which settles it.
// For the others the addresses of a listener on the wildcard are those that the
// interfaces of the host have now, not those it was once reached at: an address
// can move to another host, and what a peer sends must not make a set grow.
//
//declscope:shared // the Light reflector has one for all its listeners
type ownAddresses struct {
	//declscope:private
	listeners []*ownListener
	// read is tstamp.HostAddresses.
	read func() ([]tstamp.HostAddress, map[int]int, error)
	log  *slog.Logger

	//declscope:private
	mu sync.Mutex
	// onHost has the VRF of each interface with an address, 0 outside the
	// VRFs, and vrfs that of an interface, as they were at the time asked.
	// failed is set when that last failed.
	//
	//declscope:private
	onHost map[netip.Addr][]int
	//declscope:private
	vrfs map[int]int
	//declscope:private
	asked time.Time
	//declscope:private
	failed bool
}

// ownListener is what a listener answers from: its address and port, and the
// index of the interface or VRF it is bound to, or 0. A socket goes by the index
// too: its interface can be renamed.
//
//declscope:shared // each listener keeps its own
type ownListener struct {
	//declscope:private
	addr netip.AddrPort
	//declscope:private
	index int
}

// add records the listener on addr that is bound to the interface with the
// index, or to none.
//
//declscope:shared // ListenLight tells every listener
func (o *ownAddresses) add(addr netip.AddrPort, index int) *ownListener {
	ln := &ownListener{netip.AddrPortFrom(addr.Addr().Unmap(), addr.Port()), index}
	o.listeners = append(o.listeners, ln)
	return ln
}

// has reports whether from, the source of a packet that arrived at the address
// to of the listener at, is a listener of the reflector.
//
//declscope:shared // a listener asks before it answers
func (o *ownAddresses) has(from netip.AddrPort, to netip.Addr, at *ownListener) bool {
	for _, ln := range o.listeners {
		if ln.addr.Port() == from.Port() && o.answersFrom(ln, from.Addr().Unmap(), to, at) {
			return true
		}
	}
	return false
}

// answersFrom reports whether the listener ln answers from src, for a packet to
// the address to of the listener at. That goes by the VRF and not by the
// interface: the kernel hands a socket bound to an interface what arrives there
// for any address of the VRF, or of the host outside the VRFs. Another VRF may
// have a host of the same address.
func (o *ownAddresses) answersFrom(ln *ownListener, src, to netip.Addr, at *ownListener) bool {
	own := ln.addr.Addr()
	if own.IsUnspecified() && own.Is4() != src.Is4() || !own.IsUnspecified() && own != src {
		return false
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.refresh()
	vrf := o.vrfs[at.index]
	if o.vrfs[ln.index] != vrf {
		return false
	}
	// Loopback is local as a whole, and so may be the prefix of to, whose
	// addresses no interface has.
	return !own.IsUnspecified() || src.IsLoopback() || src.WithZone("") == to.WithZone("") ||
		slices.Contains(o.onHost[src], vrf)
}

// refresh asks the kernel for the addresses, unless it did so a moment ago. A
// link-local address has its zone, as another link may have a host of the same
// one.
func (o *ownAddresses) refresh() {
	now := time.Now()
	if !o.asked.IsZero() && now.Sub(o.asked) < hostAddressAge {
		return
	}
	o.asked = now
	list, vrfs, err := o.read()
	if err != nil && !o.failed {
		o.log.Warn("light reflector: the addresses of this host are not known: a packet from one of them and the port of a listener may be answered", "err", err)
	}
	if o.failed = err != nil; o.failed {
		return // the last ones have to do
	}
	o.onHost, o.vrfs = make(map[netip.Addr][]int, len(list)), vrfs
	for _, a := range list {
		o.onHost[a.Addr] = append(o.onHost[a.Addr], a.VRF)
	}
}
