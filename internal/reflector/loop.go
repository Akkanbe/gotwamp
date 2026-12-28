package reflector

import (
	"log/slog"
	"net/netip"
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
	// read lists the addresses of the host.
	read func() ([]tstamp.HostAddress, error)
	log  *slog.Logger

	//declscope:private
	mu sync.Mutex
	// onHost are the addresses as they were at the time asked, and failed is
	// set when that last failed.
	//
	//declscope:private
	onHost map[netip.Addr][]tstamp.HostAddress
	//declscope:private
	asked time.Time
	//declscope:private
	failed bool
}

// ownListener is what a listener answers from: its address and port, and the
// interface or VRF it is bound to.
//
//declscope:shared // each listener keeps its own
type ownListener struct {
	//declscope:private
	addr netip.AddrPort
	//declscope:private
	ifname string
}

// add records the listener on addr that is bound to the interface ifname, or to
// none.
//
//declscope:shared // ListenLight tells every listener
func (o *ownAddresses) add(addr netip.AddrPort, ifname string) *ownListener {
	if ifname != "" {
		if name, err := tstamp.InterfaceName(ifname); err == nil {
			ifname = name // of an alternative one: the addresses come with this
		}
	}
	ln := &ownListener{netip.AddrPortFrom(addr.Addr().Unmap(), addr.Port()), ifname}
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

// answersFrom reports whether the listener ln answers from src, as seen by the
// listener at: another VRF may have a host of the same address.
func (o *ownAddresses) answersFrom(ln *ownListener, src, to netip.Addr, at *ownListener) bool {
	if own := ln.addr.Addr(); !own.IsUnspecified() {
		if own != src {
			return false
		}
		if ln.ifname == at.ifname {
			return true
		}
	} else {
		if own.Is4() != src.Is4() {
			return false
		}
		if ln.ifname == at.ifname && src.WithZone("") == to.WithZone("") {
			return true // also one of a prefix that is local as a whole, which no interface has
		}
	}
	if src.IsLoopback() {
		lo := tstamp.HostAddress{Interface: "lo"}
		if ln.reachedAt(lo) && at.reachedAt(lo) {
			return true // 127.0.0.0/8 is local as a whole
		}
	}
	for _, a := range o.hostAddress(src) {
		if ln.reachedAt(a) && at.reachedAt(a) {
			return true
		}
	}
	return false
}

// reachedAt reports whether packets to a arrive at a wildcard listener bound
// like ln: any address outside the VRFs without an interface, else those of the
// interface or VRF.
func (ln *ownListener) reachedAt(a tstamp.HostAddress) bool {
	if ln.ifname == "" {
		return a.VRF == ""
	}
	return ln.ifname == a.Interface || ln.ifname == a.VRF
}

// hostAddress returns the interfaces that have addr. A link-local address is
// looked up with its zone, as another link may have a host of the same one.
func (o *ownAddresses) hostAddress(addr netip.Addr) []tstamp.HostAddress {
	o.mu.Lock()
	defer o.mu.Unlock()
	if now := time.Now(); o.asked.IsZero() || now.Sub(o.asked) >= hostAddressAge {
		o.asked = now
		list, err := o.read()
		if err != nil && !o.failed {
			o.log.Warn("light reflector: the addresses of this host are not known: a packet from one of them and the port of a listener may be answered", "err", err)
		}
		if o.failed = err != nil; !o.failed { // else the last ones have to do
			o.onHost = make(map[netip.Addr][]tstamp.HostAddress, len(list))
			for _, a := range list {
				o.onHost[a.Addr] = append(o.onHost[a.Addr], a)
			}
		}
	}
	return o.onHost[addr]
}
