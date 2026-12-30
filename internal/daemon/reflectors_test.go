package daemon

import (
	"context"
	"net"
	"net/netip"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/control/client"
	"github.com/Akkanbe/gotwamp/internal/reflector"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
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
	r := config.Default().Reflector
	got, err := controlConfig(r, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.SetupTimeout != 30*time.Second || got.MaxConnectionsPerSource != 0 || got.RequirePeerSender {
		t.Errorf("defaults: %+v", got)
	}
	r.Control.SetupTimeout, r.Control.MaxConnectionsPerSource, r.Control.SenderAddress = 5*time.Second, 8, "peer"
	if got, err = controlConfig(r, nil); err != nil {
		t.Fatal(err)
	}
	if got.SetupTimeout != 5*time.Second || got.MaxConnectionsPerSource != 8 || !got.RequirePeerSender {
		t.Errorf("set: %+v", got)
	}
}

// TestReflectorSourceLimits: the limits per source, and how they count IPv6,
// reach the control server and the Light reflector.
func TestReflectorSourceLimits(t *testing.T) {
	c := config.Default()
	check := func(sessions, flows, prefix int) {
		t.Helper()
		control, err := controlConfig(c.Reflector, nil)
		if err != nil {
			t.Fatal(err)
		}
		light, err := lightConfig(c, reflector.STAMPKeys{})
		if err != nil {
			t.Fatal(err)
		}
		if control.MaxSessionsPerSource != sessions || control.IPv6SourcePrefix != prefix {
			t.Errorf("control: %d sessions by /%d, want %d by /%d", control.MaxSessionsPerSource, control.IPv6SourcePrefix, sessions, prefix)
		}
		if light.MaxFlowsPerSource != flows || light.IPv6SourcePrefix != prefix {
			t.Errorf("light: %d flows by /%d, want %d by /%d", light.MaxFlowsPerSource, light.IPv6SourcePrefix, flows, prefix)
		}
	}
	check(0, 0, 64)
	c.Reflector.Control.MaxSessionsPerSource, c.Reflector.Light.MaxFlowsPerSource, c.Reflector.IPv6SourcePrefix = 7, 9, 128
	check(7, 9, 128)
}

// TestLightReflectorPolicies: the settings of the local policies of RFC 8972
// (§4.2.2, §4.4) reach the Light reflector.
func TestLightReflectorPolicies(t *testing.T) {
	c := config.Default()
	check := func(hide bool, policy reflector.DSCPPolicy, dscp uint8) {
		t.Helper()
		light, err := lightConfig(c, reflector.STAMPKeys{})
		if err != nil {
			t.Fatal(err)
		}
		if light.STAMPHideLocation != hide || light.DSCPPolicy != policy || light.DSCPFixed != dscp {
			t.Errorf("location hidden %v, DSCP policy %v %d; want %v, %v %d", light.STAMPHideLocation, light.DSCPPolicy, light.DSCPFixed, hide, policy, dscp)
		}
	}
	check(false, reflector.DSCPCopy, 0)
	l := &c.Reflector.Light
	l.STAMPLocation, l.DSCPPolicy, l.DSCPFixed = false, "fixed", 10
	check(true, reflector.DSCPFixed, 10)
}

// TestLightModes: the keys that select how the Light reflector answers reach
// it, and the defaults do.
func TestLightModes(t *testing.T) {
	c := config.Default()
	for _, tt := range []struct {
		format, sequence string
		stamp            bool
		wantFormat       reflector.TimestampFormat
		wantSequence     reflector.Sequence
	}{
		{c.Reflector.Light.TimestampFormat, c.Reflector.Light.Sequence, false, reflector.TimestampMatchSender, reflector.SequencePerFlow},
		{"ntp", "per_flow", true, reflector.TimestampNTP, reflector.SequencePerFlow},
		{"ptpv2", "copy_sender", true, reflector.TimestampPTPv2, reflector.SequenceCopySender},
	} {
		c.Reflector.Light.TimestampFormat, c.Reflector.Light.Sequence, c.Reflector.Light.STAMP = tt.format, tt.sequence, tt.stamp
		got, err := lightConfig(c, reflector.STAMPKeys{})
		if err != nil || got.TimestampFormat != tt.wantFormat || got.Sequence != tt.wantSequence || got.STAMP != tt.stamp {
			t.Errorf("%s, %s, stamp %v: %+v, %v", tt.format, tt.sequence, tt.stamp, got, err)
		}
	}
}

// floodConn is a socket that receives one packet from each of the sources and
// then nothing.
type floodConn struct {
	sources int
	next    int
	closed  chan struct{}
	once    sync.Once
}

func (c *floodConn) ReadFrom(b []byte) (int, netip.AddrPort, tstamp.RxMeta, error) {
	if c.next == c.sources {
		<-c.closed
		return 0, netip.AddrPort{}, tstamp.RxMeta{}, net.ErrClosed
	}
	from := netip.AddrPortFrom(netip.AddrFrom16([16]byte{0x20, 0x01, 0x0d, 0xb8, 13: byte(c.next >> 16), 14: byte(c.next >> 8), 15: byte(c.next)}), 50000)
	c.next++
	p := wire.SenderPacket{Timestamp: ntptime.FromTime(time.Now()), ErrorEstimate: errest.Compute(time.Millisecond, true), Padding: make([]byte, 27)}
	return copy(b, p.Append(nil)), from, tstamp.RxMeta{At: time.Now(), TTL: 255, TOS: -1}, nil
}

func (c *floodConn) WriteTo([]byte, netip.AddrPort, int) (time.Time, error) { return time.Now(), nil }

func (c *floodConn) LocalAddr() netip.AddrPort       { return netip.MustParseAddrPort("[2001:db8:1::5]:862") }
func (c *floodConn) SetReadDeadline(time.Time) error { return nil }
func (c *floodConn) Mode() tstamp.Mode               { return tstamp.ModeUserspace }

func (c *floodConn) Close() error { c.once.Do(func() { close(c.closed) }); return nil }

// TestListReflectorSessionsFullTable: a client with gRPC's default limits lists
// the default flow table after spoofed sources have filled it.
func TestListReflectorSessionsFullTable(t *testing.T) {
	slow(t, "a full flow table")
	t.Parallel()
	flows := config.Default().Reflector.Light.MaxFlows
	conn := &floodConn{sources: flows + 100, closed: make(chan struct{})}
	light, err := reflector.ListenLight(reflector.Config{Listeners: []netip.AddrPort{conn.LocalAddr()}, MaxFlows: flows}, reflector.Deps{
		Listen: func(string, netip.AddrPort, tstamp.Options) (tstamp.Conn, error) { return conn, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	wg.Go(func() { _ = light.Serve(ctx) })
	defer wg.Wait()
	defer cancel()

	ln, err := net.Listen("unix", filepath.Join(t.TempDir(), "api.sock"))
	if err != nil {
		t.Fatal(err)
	}
	srv := grpc.NewServer()
	gotwampv1.RegisterReflectorServiceServer(srv, &reflectors{light: light})
	wg.Go(func() { _ = srv.Serve(ln) })
	defer srv.Stop()
	cc, err := grpc.NewClient("unix://"+ln.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer cc.Close()
	waitFor(t, "the flow table to overflow", func() bool { return light.Status().FlowsOverflow == 100 })

	req := &gotwampv1.ListReflectorSessionsRequest{}
	seen := map[string]bool{}
	for {
		resp, err := gotwampv1.NewReflectorServiceClient(cc).ListReflectorSessions(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		if resp.GetLightFlowsTotal() != uint32(flows) {
			t.Errorf("total = %d, want %d", resp.GetLightFlowsTotal(), flows)
		}
		for _, f := range resp.GetLightFlows() {
			seen[f.GetSource().GetAddress()] = true
		}
		if req.PageToken = resp.GetNextPageToken(); req.PageToken == "" {
			break
		}
	}
	if len(seen) != flows {
		t.Errorf("%d flows listed, want %d", len(seen), flows)
	}
}
