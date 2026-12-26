package daemon

import (
	"net"
	"net/netip"
	"testing"
	"time"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/control/client"
	"github.com/Akkanbe/gotwamp/internal/twamp/errest"
	"github.com/Akkanbe/gotwamp/internal/twamp/ntptime"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// TestEnforceStartTime: reflector.control.enforce_start_time reaches the Full
// reflector (CMP-26). A packet that arrives after Start-Sessions but an hour
// before the Start Time of its session is reflected by default, and dropped
// as not_started with the key.
func TestEnforceStartTime(t *testing.T) {
	for _, enforce := range []bool{false, true} {
		name := "default"
		if enforce {
			name = "enforced"
		}
		t.Run(name, func(t *testing.T) {
			c := testConfig(t)
			if c.Reflector.Control.EnforceStartTime {
				t.Fatal("enforce_start_time is on by default")
			}
			c.Reflector.Control.EnforceStartTime = enforce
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
			sess, err := ctl.Request(t.Context(), client.Request{
				SenderPort: udp.LocalAddr().(*net.UDPAddr).AddrPort().Port(), PaddingLength: 27, StartTime: time.Now().Add(time.Hour),
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := ctl.Start(t.Context()); err != nil {
				t.Fatal(err)
			}

			p := wire.SenderPacket{Timestamp: ntptime.FromTime(time.Now()), ErrorEstimate: errest.Compute(time.Millisecond, true), Padding: make([]byte, 27)}
			if _, err := udp.WriteToUDPAddrPort(p.Append(nil), sess.Reflector); err != nil {
				t.Fatal(err)
			}
			var reflected, notStarted uint64
			waitFor(t, "the packet to be handled", func() bool {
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
						if d.GetReason() == gotwampv1.DropReason_DROP_REASON_NOT_STARTED {
							notStarted = d.GetCount()
						}
					}
				}
				return reflected+notStarted > 0
			})
			if (notStarted == 1) != enforce || (reflected == 1) == enforce {
				t.Errorf("reflected %d, not_started %d", reflected, notStarted)
			}
		})
	}
}

// TestControlConfigProtection: setup_timeout, max_connections_per_source and
// sender_address reach the control server.
func TestControlConfigProtection(t *testing.T) {
	c := config.Default().Reflector.Control
	got, err := controlConfig(c, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.SetupTimeout != 30*time.Second || got.MaxConnectionsPerSource != 0 || got.RequirePeerSender {
		t.Errorf("defaults: %+v", got)
	}
	c.SetupTimeout, c.MaxConnectionsPerSource, c.SenderAddress = 5*time.Second, 8, "peer"
	if got, err = controlConfig(c, nil); err != nil {
		t.Fatal(err)
	}
	if got.SetupTimeout != 5*time.Second || got.MaxConnectionsPerSource != 8 || !got.RequirePeerSender {
		t.Errorf("set: %+v", got)
	}
}
