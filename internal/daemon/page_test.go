package daemon

import (
	"encoding/binary"
	"net/netip"
	"time"
)

// pageEpoch is the time of the entries of a page, with nanoseconds so that
// they are encoded.
//
//declscope:shared // the tests of every page
var pageEpoch = time.Unix(1_800_000_000, 999_999_999)

// pageAddr is the i-th of a series of the longest endpoints there are: an IPv6
// address without zeros and a zone of 15 octets.
//
//declscope:shared // the tests of every page
func pageAddr(i int) netip.AddrPort {
	a := netip.MustParseAddr("fe80:1111:1111:1111:1111:1111:1111:1111").As16()
	binary.BigEndian.PutUint32(a[12:], 0x11111111+uint32(i))
	return netip.AddrPortFrom(netip.AddrFrom16(a).WithZone("interface-name0"), 65535)
}
