//declscope:namespace server

package server_test

import (
	"net/netip"
	"testing"

	"github.com/Akkanbe/gotwamp/internal/control/server"
)

func TestSource(t *testing.T) {
	for _, tc := range []struct {
		addr   string
		prefix int
		want   string
	}{
		{"192.0.2.1", 64, "192.0.2.1"},
		{"192.0.2.1", 32, "192.0.2.1"},
		{"::ffff:192.0.2.1", 64, "192.0.2.1"},
		{"::ffff:192.0.2.1", 128, "192.0.2.1"},
		{"2001:db8:1:2:3:4:5:6", 64, "2001:db8:1:2::"},
		{"2001:db8:1:2:3:4:5:6", 32, "2001:db8::"},
		{"2001:db8:1:2:3:4:5:6", 127, "2001:db8:1:2:3:4:5:6"},
		{"2001:db8:1:2:3:4:5:7", 127, "2001:db8:1:2:3:4:5:6"},
		{"2001:db8:1:2:3:4:5:7", 128, "2001:db8:1:2:3:4:5:7"},
		{"fe80::1%eth0", 64, "fe80::%eth0"},
		{"fe80::1%eth1", 64, "fe80::%eth1"},
		{"fe80::1%eth0", 128, "fe80::1%eth0"},
	} {
		if got := server.Source(netip.MustParseAddr(tc.addr), tc.prefix); got != netip.MustParseAddr(tc.want) {
			t.Errorf("Source(%s, %d) = %v, want %s", tc.addr, tc.prefix, got, tc.want)
		}
	}
	if got := server.Source(netip.Addr{}, 64); got.IsValid() {
		t.Errorf("Source of no address = %v", got)
	}
}

// TestSourceAllocs: the Light reflector calls Source for every packet when it
// has a rate limit.
func TestSourceAllocs(t *testing.T) {
	for _, s := range []string{"192.0.2.1", "::ffff:192.0.2.1", "2001:db8::1", "fe80::1%eth0"} {
		a := netip.MustParseAddr(s)
		if n := testing.AllocsPerRun(100, func() { server.Source(a, 64) }); n != 0 {
			t.Errorf("Source(%s) allocates %v times", s, n)
		}
	}
}
