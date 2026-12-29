//go:build linux

package tstamp

import (
	"net"
	"net/netip"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

func TestRouteInterface(t *testing.T) {
	name, err := RouteInterface(netip.MustParseAddr("127.0.0.1"), "")
	if err != nil || name != "lo" {
		t.Fatalf("RouteInterface(127.0.0.1) = %q, %v; want lo", name, err)
	}
	if name, err := RouteInterface(netip.MustParseAddr("127.0.0.1"), "lo"); err != nil || name != "lo" {
		t.Errorf("RouteInterface(127.0.0.1) on lo = %q, %v; want lo", name, err)
	}
	if _, err := RouteInterface(netip.MustParseAddr("127.0.0.1"), "absent0"); err == nil {
		t.Error("RouteInterface succeeded on a missing interface")
	}
}

func TestInterfaceOf(t *testing.T) {
	lo, err := net.InterfaceByName("lo")
	if err != nil {
		t.Skip(err)
	}
	cases := []struct {
		addr string
		want string
		ok   bool
	}{
		{"127.0.0.1", "lo", true},
		{"::ffff:127.0.0.1", "lo", true},
		{"fe80::1%" + strconv.Itoa(lo.Index), "lo", true},
		{"fe80::1%lo", "lo", true},
		{"fe80::1%absent0", "", false},
		{"fe80::1%999999", "", false},
		{"192.0.2.250", "", false},
	}
	for _, tc := range cases {
		got, err := interfaceOf(netip.MustParseAddr(tc.addr), "")
		if got != tc.want || (err == nil) != tc.ok {
			t.Errorf("interfaceOf(%s) = %q, %v", tc.addr, got, err)
		}
	}
}

func TestInterfaceOfListError(t *testing.T) {
	orig := netInterfaces
	netInterfaces = func() ([]net.Interface, error) { return nil, syscall.EACCES }
	t.Cleanup(func() { netInterfaces = orig })
	if _, err := interfaceOf(netip.MustParseAddr("127.0.0.1"), ""); err == nil {
		t.Error("interfaceOf succeeded without the interface list")
	}
}

// TestInterfaceOfBound: of the interfaces with one address, that a socket is
// bound to comes first, or a member of the VRF it is bound to.
func TestInterfaceOfBound(t *testing.T) {
	origList, origMaster := netInterfaces, masterOf
	lo, err := net.InterfaceByName("lo")
	if err != nil {
		t.Skip(err)
	}
	// Three names for the index of lo, which has 127.0.0.1.
	netInterfaces = func() ([]net.Interface, error) {
		return []net.Interface{{Index: lo.Index, Name: "va"}, {Index: lo.Index, Name: "vb"}, {Index: lo.Index, Name: "vc"}}, nil
	}
	masterOf = func(ifname string) string { return map[string]string{"va": "vrf-a", "vb": "vrf-b"}[ifname] }
	t.Cleanup(func() { netInterfaces, masterOf = origList, origMaster })

	for bind, want := range map[string]string{"": "va", "vrf-a": "va", "vrf-b": "vb", "vc": "vc", "other": "va"} {
		if got, err := interfaceOf(netip.MustParseAddr("127.0.0.1"), bind); err != nil || got != want {
			t.Errorf("bound to %q: %q, %v; want %q", bind, got, err, want)
		}
	}
	if got := origMaster("lo"); got != "" {
		t.Errorf("lo has the master %q", got)
	}
}

// TestBoundTarget: the target is in the form that the replies carry, and on the
// link that the test names. A link-local one without a zone is on the interface
// of the socket, and one with a zone has to be: the kernel would send through
// the zone whatever the socket is bound to. In a VRF there is none.
func TestBoundTarget(t *testing.T) {
	lo, err := net.InterfaceByName("lo")
	if err != nil {
		t.Skip(err)
	}
	origMaster, origVRF, origName := masterOf, isVRF, nameOf
	masterOf = func(ifname string) string { return map[string]string{"eth1": "vrf-a", "eth2": "br0"}[ifname] }
	isVRF = func(ifname string) bool { return ifname == "vrf-a" }
	nameOf = func(name string) (string, error) {
		switch name {
		case "eth0", "eth1", "eth2", "eth3", "vrf-a", "lo":
			return name, nil
		case "ens0": // an alternative name
			return "eth0", nil
		}
		return "", syscall.ENODEV
	}
	t.Cleanup(func() { masterOf, isVRF, nameOf = origMaster, origVRF, origName })
	for _, tc := range []struct{ dst, bind, want, err string }{
		{"fe80::1", "eth0", "fe80::1%eth0", ""},
		{"fe80::1", "ens0", "fe80::1%eth0", ""},
		{"fe80::1", "", "", "tstamp: link-local address fe80::1 needs the interface it is on: write it as a zone, as in fe80::1%eth0, or name it with interface"},
		{"fe80::1%eth0", "", "fe80::1%eth0", ""},
		{"fe80::1%ens0", "", "fe80::1%eth0", ""},
		{"fe80::1%eth0", "eth0", "fe80::1%eth0", ""},
		{"fe80::1%eth0", "ens0", "fe80::1%eth0", ""},
		{"fe80::1%ens0", "eth0", "fe80::1%eth0", ""},
		{"fe80::1", "eth2", "fe80::1%eth2", ""},
		{"fe80::1%eth3", "eth0", "", "the zone of fe80::1%eth3 is not the interface eth0"},
		{"fe80::1%absent0", "", "", "tstamp: link-local address fe80::1%absent0: no such device"},
		{"fe80::1%absent0", "eth0", "", "no such device"},
		{"fe80::1", "absent0", "fe80::1%absent0", ""}, // the binding fails
		{"fe80::1", "vrf-a", "", "in a VRF"},
		{"fe80::1%eth1", "vrf-a", "", "in a VRF"},
		{"fe80::1", "eth1", "", "in a VRF"},
		{"fe80::1%" + strconv.Itoa(lo.Index), "lo", "fe80::1%lo", ""},
		{"fe80::1%" + strconv.Itoa(lo.Index), "", "fe80::1%lo", ""},
		{"fe80::1%4000000", "", "", "no such device"},
		{"2001:db8::1", "vrf-a", "2001:db8::1", ""},
		{"2001:db8::1", "eth0", "2001:db8::1", ""},
		{"2001:db8::1%eth0", "", "2001:db8::1", ""},
		{"fd00::1%absent0", "eth0", "fd00::1", ""},
		{"ff02::1%eth0", "", "ff02::1%eth0", ""},
		{"169.254.0.1", "eth0", "169.254.0.1", ""},
		{"::ffff:169.254.0.1", "", "::ffff:169.254.0.1", ""},
	} {
		got, err := BoundTarget(netip.MustParseAddr(tc.dst), tc.bind)
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("BoundTarget(%s, %q) = %v, %v; want the error %q", tc.dst, tc.bind, got, err, tc.err)
			}
			continue
		}
		if err != nil || got != netip.MustParseAddr(tc.want) {
			t.Errorf("BoundTarget(%s, %q) = %v, %v; want %s", tc.dst, tc.bind, got, err, tc.want)
		}
	}
}
