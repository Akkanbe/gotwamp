//declscope:namespace run // runs over the in-memory link of run_test.go

package sender

import (
	"context"
	"io"
	"net"
	"net/netip"
	"testing"
	"testing/synctest"

	"github.com/Akkanbe/gotwamp/internal/tstamp"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// TestServerOctets: a Server that asks for octets in Accept-Session (RFC
// 6038 §4.3) finds them at the start of the padding of every test packet,
// whatever the Length of padding to reflect. Without Reflect Octets the
// field is MBZ and ignored.
func TestServerOctets(t *testing.T) {
	const octets = 0xcafe
	for _, tt := range []struct {
		name      string
		offered   wire.Modes
		toReflect uint16
		want      bool
	}{
		{"nothing to reflect", wire.ModeReflectOctets, 0, true},
		{"one octet to reflect", wire.ModeReflectOctets, 1, true},
		{"two octets to reflect", wire.ModeReflectOctets, 2, true},
		{"eight octets to reflect", wire.ModeReflectOctets, 8, true},
		{"reflect octets not offered", 0, 0, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, b := net.Pipe()
				done := make(chan struct{})
				go func() {
					defer close(done)
					defer b.Close()
					write := func(m interface{ Append([]byte) []byte }) { _, _ = b.Write(m.Append(nil)) }
					read := func(n int) { _, _ = io.ReadFull(b, make([]byte, n)) }
					write(&wire.ServerGreeting{Modes: wire.ModeUnauthenticated | tt.offered, Count: 2048})
					read(wire.SetUpResponseSize)
					write(&wire.ServerStart{})
					read(wire.RequestTWSessionSize)
					write(&wire.AcceptSession{Port: reflectorAddr.Port(), ServerOctets: octets})
					read(wire.StartSessionsSize)
					write(&wire.StartAck{})
					read(wire.StopSessionsSize)
				}()
				l := newLink()
				cfg := testConfig(3)
				cfg.Padding, cfg.PaddingFill = 40, PaddingZero
				sum, err := RunFull(t.Context(), cfg, FullConfig{
					Server: reflectorAddr, Features: wire.ModeReflectOctets, PaddingToReflect: tt.toReflect,
					Dial: func(context.Context, netip.Addr, netip.AddrPort) (net.Conn, error) {
						return &terminalConn{Conn: a, stop: make(chan struct{})}, nil
					},
					Listen: func(string, netip.AddrPort, tstamp.Options) (tstamp.Conn, error) { return l, nil },
				})
				<-done
				if err != nil || sum.Received != 3 || sum.ReflectedMismatch != 0 {
					t.Errorf("summary %+v, %v", sum.Summary, err)
				}
				sent := l.sentPackets()
				if len(sent) != 3 {
					t.Fatalf("%d packets sent, want 3", len(sent))
				}
				for _, p := range sent {
					if got := p.pkt.Padding[0] == octets>>8 && p.pkt.Padding[1] == octets&0xff; got != tt.want {
						t.Errorf("packet %d: padding starts with %x; server octets there: %v, want %v", p.pkt.Seq, p.pkt.Padding[:2], got, tt.want)
					}
				}
			})
		})
	}
}
