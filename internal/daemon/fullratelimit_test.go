package daemon

import (
	"net"
	"net/netip"
	"testing"
	"time"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/control/client"
	"github.com/Akkanbe/gotwamp/internal/twamp/errest"
	"github.com/Akkanbe/gotwamp/internal/twamp/ntptime"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// TestFullRateLimit: reflector.control.rate_limit_pps reaches the sessions
// that a Control-Client sets up. Of a burst, the reflector answers one second
// of the limit and what refills meanwhile, and counts the rest as rate_limit;
// without the key, which is the default, it answers everything.
func TestFullRateLimit(t *testing.T) {
	const packets, limit = 60, 5
	for name, pps := range map[string]int{"default": 0, "limited": limit} {
		t.Run(name, func(t *testing.T) {
			c := testConfig(t)
			if c.Reflector.Control.RateLimitPPS != 0 {
				t.Fatal("rate_limit_pps is on by default")
			}
			c.Reflector.Control.RateLimitPPS = pps
			r := start(t, c, Options{})
			defer r.stop(t)

			udp, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.MustParseAddrPort("127.0.0.1:0")))
			if err != nil {
				t.Fatal(err)
			}
			defer udp.Close()
			tcp, err := net.Dial("tcp4", r.d.ControlAddrs()[0].String())
			if err != nil {
				t.Fatal(err)
			}
			ctl, err := client.Handshake(t.Context(), tcp, client.Config{})
			if err != nil {
				t.Fatal(err)
			}
			defer ctl.Close()
			sess, err := ctl.Request(t.Context(), client.Request{SenderPort: udp.LocalAddr().(*net.UDPAddr).AddrPort().Port(), PaddingLength: 27})
			if err != nil {
				t.Fatal(err)
			}
			if err := ctl.Start(t.Context()); err != nil {
				t.Fatal(err)
			}

			begin := time.Now()
			for i := range uint32(packets) {
				p := wire.SenderPacket{Seq: i, Timestamp: ntptime.FromTime(time.Now()), ErrorEstimate: errest.Compute(time.Millisecond, true), Padding: make([]byte, 27)}
				if _, err := udp.WriteToUDPAddrPort(p.Append(nil), sess.Reflector); err != nil {
					t.Fatal(err)
				}
			}
			took := time.Since(begin)
			var reflected, limited uint64
			waitFor(t, "the packets to be handled", func() bool {
				st, err := gotwampv1.NewReflectorServiceClient(r.conn).GetReflectorStatus(t.Context(), &gotwampv1.GetReflectorStatusRequest{})
				if err != nil {
					t.Fatal(err)
				}
				for _, k := range st.GetCounters() {
					if k.GetKind() != gotwampv1.ReflectorKind_REFLECTOR_KIND_FULL {
						continue
					}
					reflected = k.GetPacketsReflected()
					for _, d := range k.GetDropped() {
						if d.GetReason() == gotwampv1.DropReason_DROP_REASON_RATE_LIMIT {
							limited = d.GetCount()
						}
					}
				}
				return reflected+limited == packets
			})
			if pps == 0 {
				if reflected != packets {
					t.Errorf("reflected %d of %d without a limit", reflected, packets)
				}
				return
			}
			// The bucket refills while the packets are sent, on a slow host too.
			if most := uint64(limit + limit*took.Seconds() + 1); reflected < limit || reflected > most {
				t.Errorf("reflected %d, want %d to %d; rate_limit %d", reflected, limit, most, limited)
			}
		})
	}
}
