//declscope:namespace light

package reflector

import (
	"net/netip"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/tstamp"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// nopConn is a tstamp.Conn that discards what is sent and never receives.
type nopConn struct{ local netip.AddrPort }

func (nopConn) WriteTo([]byte, netip.AddrPort, int) (time.Time, error) { return time.Time{}, nil }
func (nopConn) ReadFrom([]byte) (int, netip.AddrPort, tstamp.RxMeta, error) {
	select {}
}
func (c nopConn) LocalAddr() netip.AddrPort     { return c.local }
func (nopConn) SetReadDeadline(time.Time) error { return nil }
func (nopConn) Mode() tstamp.Mode               { return tstamp.ModeUserspace }
func (nopConn) Close() error                    { return nil }

// BenchmarkLightHandle measures the reflector's own work on one packet of
// the unauthenticated Light path, without the socket: ACL, flow table,
// Error Estimate, reply and T3.
func BenchmarkLightHandle(b *testing.B) {
	benchmarkHandle(b, Config{}, "127.0.0.2:50000")
}

// BenchmarkLightHandleRateLimit adds the rate limit, which finds the bucket of
// the source for every packet.
func BenchmarkLightHandleRateLimit(b *testing.B) {
	for _, tc := range []struct{ name, from string }{
		{"ipv4", "127.0.0.2:50000"},
		{"ipv6", "[2001:db8::2]:50000"},
		{"link-local", "[fe80::2%eth0]:50000"},
	} {
		b.Run(tc.name, func(b *testing.B) { benchmarkHandle(b, Config{RateLimitPPS: 100_000_000}, tc.from) })
	}
}

func benchmarkHandle(b *testing.B, cfg Config, source string) {
	local := netip.MustParseAddrPort("127.0.0.1:862")
	cfg.Listeners = []netip.AddrPort{local}
	l, err := ListenLight(cfg, Deps{
		Listen: func(string, netip.AddrPort, tstamp.Options) (tstamp.Conn, error) { return nopConn{local}, nil },
	})
	if err != nil {
		b.Fatal(err)
	}
	ln := l.listeners[0]
	est := estimator{}
	pkt := (&wire.SenderPacket{Padding: make([]byte, 27)}).Append(nil)
	buf := make([]byte, 9001)
	from := netip.MustParseAddrPort(source)
	b.ReportAllocs()
	for b.Loop() {
		n := copy(buf, pkt)
		l.handle(ln, &est, &stampKeyring{}, buf, n, from, tstamp.RxMeta{At: time.Now(), TTL: 64, TOS: 0})
	}
}
