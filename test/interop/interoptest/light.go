//go:build interop

package interoptest

import (
	"net/netip"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/reflector"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
)

// StartLight runs gotwampd's Light reflector with cfg on a tapped socket at
// addr until the test ends. lose, when set, picks the packets that are lost
// before or after it.
func StartLight(t *testing.T, addr netip.AddrPort, cfg reflector.Config, lose func(Datagram) bool) (*reflector.Light, *Tap) {
	t.Helper()
	cfg.Listeners = []netip.AddrPort{addr}
	var conn *Tap
	l, err := reflector.ListenLight(cfg, reflector.Deps{
		Listen: func(network string, local netip.AddrPort, opts tstamp.Options) (tstamp.Conn, error) {
			var err error
			conn, err = ListenTap(network, local, opts)
			if err == nil {
				conn.LoseSent, conn.LoseReceived = lose, lose
			}
			return conn, err
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- l.Serve(t.Context()) }()
	t.Cleanup(func() {
		_ = l.Close()
		if err := <-done; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})
	return l, conn
}

// CheckReflected checks that l received count packets and answered each of
// them. It counts a reply after sending it, so the peer may have it first.
func CheckReflected(t *testing.T, l *reflector.Light, count uint64) {
	t.Helper()
	n := l.Status().Counters
	for deadline := time.Now().Add(2 * time.Second); n.Reflected < count && time.Now().Before(deadline); n = l.Status().Counters {
		time.Sleep(10 * time.Millisecond)
	}
	if n.Received != count || n.Reflected != count {
		t.Errorf("gotwampd counted %+v, want %d packets answered", n, count)
	}
}
