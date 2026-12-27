//go:build interop

package interoptest

import (
	"fmt"
	"net"
	"net/netip"
	"os"
	"testing"
	"time"
)

// RequireIPv6Loopback skips the test, for the reason given, when the host
// cannot bind ::1 (see SkipWithoutIPv6).
func RequireIPv6Loopback(t *testing.T, reason string) {
	t.Helper()
	conn, err := net.ListenPacket("udp6", "[::1]:0")
	if err != nil {
		SkipWithoutIPv6(t, fmt.Sprintf("%s: %v", reason, err))
	}
	_ = conn.Close()
}

// SkipUnmet skips the test for want of something its peer needs. With
// GOTWAMP_INTEROP_STRICT set, as in the nightly workflow, it fails the test
// instead.
func SkipUnmet(t *testing.T, format string, args ...any) {
	t.Helper()
	if os.Getenv("GOTWAMP_INTEROP_STRICT") != "" {
		t.Fatalf("GOTWAMP_INTEROP_STRICT is set, but "+format, args...)
	}
	t.Skipf(format, args...)
}

// SkipWithoutIPv6 skips the test on a host that lacks the IPv6 it needs. With
// GOTWAMP_REQUIRE_IPV6 set it fails the test instead. What a peer cannot do
// over IPv6 is not its subject: that is a plain skip.
func SkipWithoutIPv6(t *testing.T, reason string) {
	t.Helper()
	if os.Getenv("GOTWAMP_REQUIRE_IPV6") != "" {
		t.Fatalf("GOTWAMP_REQUIRE_IPV6 is set, but %s", reason)
	}
	t.Skip(reason)
}

// AwaitReply sends probe to addr, where the reflector called name is about to
// listen, from a socket of its own until it is answered. It gives up without
// an error when exited is closed: whoever closes it reports that the program
// ended. exited may be nil.
func AwaitReply(t *testing.T, name string, addr netip.AddrPort, probe []byte, exited <-chan struct{}) {
	t.Helper()
	conn, err := net.DialUDP("udp", nil, net.UDPAddrFromAddrPort(addr))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	buf := make([]byte, 9216)
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		select {
		case <-exited:
			return
		default:
		}
		// Until the reflector is bound, the port answers with ICMP errors.
		if _, err := conn.Write(probe); err != nil {
			continue
		}
		_ = conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		if _, err := conn.Read(buf); err == nil {
			return
		}
	}
	t.Fatalf("%s does not answer on %v", name, addr)
}
