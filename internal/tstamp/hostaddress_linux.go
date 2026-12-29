//go:build linux

package tstamp

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"syscall"

	"golang.org/x/sys/unix"
)

// HostAddresses returns the addresses of the interfaces of this host, as the
// kernel has them now, with two dumps whatever the number of interfaces. vrfs
// has the index of the VRF by that of each interface that is one or is in one.
func HostAddresses() (list []HostAddress, vrfs map[int]int, err error) {
	links, err := dumpLinks()
	if err != nil {
		return nil, nil, err
	}
	msgs, err := dump(unix.RTM_GETADDR)
	if err != nil {
		return nil, nil, err
	}
	vrfs = make(map[int]int)
	for i := range links {
		if vrf := vrfOf(links, i); vrf != 0 {
			vrfs[int(i)] = vrf
		}
	}
	for i := range msgs {
		if msgs[i].Header.Type != unix.RTM_NEWADDR || len(msgs[i].Data) < unix.SizeofIfAddrmsg {
			continue
		}
		index := int32(binary.NativeEndian.Uint32(msgs[i].Data[4:])) //nolint:gosec // G115: the kernel's positive int
		ifi, ok := links[index]
		if !ok {
			continue
		}
		attrs, err := syscall.ParseNetlinkRouteAttr(&msgs[i])
		if err != nil {
			return nil, nil, fmt.Errorf("tstamp: addresses of the host: %w", err)
		}
		if a := localAddress(attrs); a.IsValid() {
			if a.Is6() && a.IsLinkLocalUnicast() {
				a = a.WithZone(ifi.name)
			}
			list = append(list, HostAddress{Addr: a, VRF: vrfs[int(index)]})
		}
	}
	return list, vrfs, nil
}

// localAddress returns the address of the host in the attributes of a
// RTM_NEWADDR message. On a point-to-point link IFA_ADDRESS is that of the
// peer.
func localAddress(attrs []syscall.NetlinkRouteAttr) netip.Addr {
	var local, address netip.Addr
	for _, a := range attrs {
		switch a.Attr.Type {
		case unix.IFA_LOCAL:
			local, _ = netip.AddrFromSlice(a.Value)
		case unix.IFA_ADDRESS:
			address, _ = netip.AddrFromSlice(a.Value)
		}
	}
	if local.IsValid() {
		return local
	}
	return address
}

// vrfOf returns the index of the VRF that the interface with the index i is or
// belongs to, or 0.
func vrfOf(links map[int32]link, i int32) int {
	l := links[i]
	if links[l.master].vrf {
		return int(l.master)
	}
	if l.vrf {
		return int(i)
	}
	return 0
}

// linkMaster returns the name of the device that the interface ifname is
// enslaved to, such as its VRF, or "".
//
//declscope:shared // the interface lookup goes through it
func linkMaster(ifname string) string {
	links, err := dumpLinks()
	if err != nil {
		return ""
	}
	for _, l := range links {
		if l.name == ifname {
			return links[l.master].name
		}
	}
	return ""
}

// link is what RTM_GETLINK tells of an interface.
type link struct {
	name string
	// master is the index of the device it is enslaved to, or 0.
	master int32
	vrf    bool
}

// dumpLinks returns the interfaces by index. It asks the kernel over netlink:
// /sys/class/net may show another network namespace.
func dumpLinks() (map[int32]link, error) {
	msgs, err := dump(unix.RTM_GETLINK)
	if err != nil {
		return nil, err
	}
	links := make(map[int32]link, len(msgs))
	for i := range msgs {
		if msgs[i].Header.Type != unix.RTM_NEWLINK || len(msgs[i].Data) < unix.SizeofIfInfomsg {
			continue
		}
		attrs, err := syscall.ParseNetlinkRouteAttr(&msgs[i])
		if err != nil {
			return nil, fmt.Errorf("tstamp: interfaces of the host: %w", err)
		}
		var l link
		for _, a := range attrs {
			switch a.Attr.Type {
			case unix.IFLA_IFNAME:
				l.name = unix.ByteSliceToString(a.Value)
			case unix.IFLA_MASTER:
				if len(a.Value) >= 4 {
					l.master = int32(binary.NativeEndian.Uint32(a.Value)) //nolint:gosec // G115: the kernel's positive int
				}
			case unix.IFLA_LINKINFO:
				l.vrf = linkKind(a.Value) == "vrf"
			}
		}
		links[int32(binary.NativeEndian.Uint32(msgs[i].Data[4:]))] = l //nolint:gosec // G115: the kernel's positive int
	}
	return links, nil
}

// linkKind returns the kind of a device, such as "vrf", from the attributes
// nested in its IFLA_LINKINFO.
func linkKind(b []byte) string {
	for len(b) >= unix.SizeofRtAttr {
		n := int(binary.NativeEndian.Uint16(b))
		if n < unix.SizeofRtAttr || n > len(b) {
			break
		}
		if binary.NativeEndian.Uint16(b[2:]) == unix.IFLA_INFO_KIND {
			return unix.ByteSliceToString(b[unix.SizeofRtAttr:n])
		}
		b = b[min((n+3)&^3, len(b)):]
	}
	return ""
}

func dump(request int) ([]syscall.NetlinkMessage, error) {
	rib, err := syscall.NetlinkRIB(request, unix.AF_UNSPEC)
	if err != nil {
		return nil, fmt.Errorf("tstamp: netlink dump: %w", err)
	}
	msgs, err := syscall.ParseNetlinkMessage(rib)
	if err != nil {
		return nil, fmt.Errorf("tstamp: netlink dump: %w", err)
	}
	return msgs, nil
}
