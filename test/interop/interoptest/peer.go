//go:build interop

package interoptest

import (
	"net"
	"net/netip"
	"testing"
	"time"
)

// RequireIPv6Loopback skips the test, for the reason given, when the host
// cannot bind ::1.
func RequireIPv6Loopback(t *testing.T, reason string) {
	t.Helper()
	conn, err := net.ListenPacket("udp6", "[::1]:0")
	if err != nil {
		t.Skipf("%s: %v", reason, err)
	}
	_ = conn.Close()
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
