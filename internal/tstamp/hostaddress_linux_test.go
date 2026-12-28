//go:build linux

package tstamp

import (
	"encoding/binary"
	"testing"

	"golang.org/x/sys/unix"
)

// TestVRFOf: an address is in the VRF of its interface, or in the VRF device
// itself, and one on a port of a bridge is in none.
func TestVRFOf(t *testing.T) {
	links := map[int32]link{
		1: {name: "lo"},
		2: {name: "vrf-a", vrf: true},
		3: {name: "eth0", master: 2},
		4: {name: "br0"},
		5: {name: "eth1", master: 4},
	}
	for i, want := range map[int32]string{1: "", 2: "vrf-a", 3: "vrf-a", 4: "", 5: ""} {
		if got := vrfOf(links, links[i]); got != want {
			t.Errorf("%s is in the VRF %q, want %q", links[i].name, got, want)
		}
	}
}

// nativeAttr is a netlink attribute, without padding.
func nativeAttr(typ uint16, value string) []byte {
	b := binary.NativeEndian.AppendUint16(nil, uint16(4+len(value)))
	return append(binary.NativeEndian.AppendUint16(b, typ), value...)
}

// TestLinkKind reads the kind of a device from the nested attributes.
func TestLinkKind(t *testing.T) {
	attr := func(typ uint16, value string) []byte {
		b := nativeAttr(typ, value)
		for len(b)%4 != 0 {
			b = append(b, 0)
		}
		return b
	}
	for _, tc := range []struct {
		name string
		b    []byte
		want string
	}{
		{"vrf", attr(unix.IFLA_INFO_KIND, "vrf\x00"), "vrf"},
		{"after another one", append(attr(unix.IFLA_INFO_DATA, "12345"), attr(unix.IFLA_INFO_KIND, "veth\x00")...), "veth"},
		{"unpadded end", append(attr(unix.IFLA_INFO_DATA, "1234"), nativeAttr(unix.IFLA_INFO_SLAVE_KIND, "x")...), ""},
		{"none", nil, ""},
		{"cut off", attr(unix.IFLA_INFO_KIND, "vrf\x00")[:6], ""},
		{"length 0", make([]byte, 8), ""},
	} {
		if got := linkKind(tc.b); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}
