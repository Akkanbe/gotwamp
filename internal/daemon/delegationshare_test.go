//declscope:namespace delegation // the clients of the same site, one against another

package daemon

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
)

// share returns what a client is told of its own use.
func share(t *testing.T, c gotwampv1.DaemonServiceClient, ask string) *gotwampv1.DelegationShare {
	t.Helper()
	ctx := t.Context()
	if ask != "" {
		ctx = metadata.AppendToOutgoingContext(ctx, accessHeader, ask)
	}
	st, err := c.GetStatus(ctx, &gotwampv1.GetStatusRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return st.GetAccess().GetDelegation().GetClient()
}

// begin starts a test and returns its stream once it runs.
func begin(ctx context.Context, t *testing.T, client gotwampv1.SenderServiceClient, spec *gotwampv1.TestSpec) (gotwampv1.SenderService_RunTestClient, string) {
	t.Helper()
	stream, err := client.RunTest(ctx, &gotwampv1.RunTestRequest{Spec: spec})
	if err != nil {
		t.Fatal(err)
	}
	first, err := stream.Recv()
	if err != nil {
		t.Fatal(err)
	}
	return stream, first.GetRunId()
}

// TestDelegationPerClient: over TCP with mutual TLS, a client that uses up
// its share does not keep another from measuring. Each sees its own use, and
// a refusal tells the limit of the client from that of all.
func TestDelegationPerClient(t *testing.T) {
	s := startDelegationSite(t, func(c *config.Config) {
		d := &c.Daemon.Delegation
		d.MaxConcurrent, d.MaxConcurrentPerClient, d.BudgetPackets, d.BudgetPacketsPerClient = 2, 1, 90, 45
	})
	k := newSink(t)
	status2 := gotwampv1.NewDaemonServiceClient(s.dial(t, "agent2"))
	long := lightSpec(s.light, 40)
	long.Interval = durationpb.New(50 * time.Millisecond)
	stream, id := begin(t.Context(), t, s.agent, long)

	refused := func(client gotwampv1.SenderServiceClient, count uint32, want, not string) {
		t.Helper()
		_, err := tryTest(t, client, lightSpec(k.addr, count))
		if status.Code(err) != codes.ResourceExhausted || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), not) {
			t.Errorf("err = %v, want %q and not %q", err, want, not)
		}
	}
	refused(s.agent, 1, "1 delegated tests of this client are running, its limit (daemon.delegation.max_concurrent_per_client)", "all clients")
	// Another certificate with the same name is the same client.
	renewed := s.dial(t, "agent")
	refused(gotwampv1.NewSenderServiceClient(renewed), 1, "max_concurrent_per_client", "all clients")
	if _, err := tryTest(t, s.agent2, lightSpec(s.light, 45)); err != nil {
		t.Errorf("another client: %v", err)
	}
	if got := share(t, gotwampv1.NewDaemonServiceClient(renewed), ""); got.GetName() != "agent" || got.GetMaxConcurrent() != 1 || got.GetRunning() != 1 || got.GetBudgetPackets() != 45 || got.GetBudgetRemaining() != 5 {
		t.Errorf("the share of agent = %v", got)
	}
	if got := share(t, status2, ""); got.GetName() != "agent2" || got.GetRunning() != 0 || got.GetBudgetRemaining() != 0 {
		t.Errorf("the share of agent2 = %v", got)
	}
	if d := s.delegation(t); d.GetRunning() != 1 || d.GetBudgetRemaining() != 5 {
		t.Errorf("all clients: %v", d)
	}
	refused(s.agent2, 1, "0 of 45 in 1h0m0s for this client (daemon.delegation.budget_packets_per_client); there is room for it in 1h0m", "all clients")
	if _, err := s.agent.StopTest(t.Context(), &gotwampv1.StopTestRequest{RunId: id}); err != nil {
		t.Error(err)
	}
	collect(t, stream)
	refused(s.agent, 46, "it is larger than the whole budget, so waiting does not help: ask for fewer packets", "there is room")

	// The socket is another client, whose user has a share, and the total
	// is what stops it. It is not told who used that; the log is.
	socket := gotwampv1.NewDaemonServiceClient(s.conn)
	user := share(t, socket, "delegated")
	if !strings.HasPrefix(user.GetName(), "uid:") || user.GetBudgetRemaining() != 45 {
		t.Errorf("the share of the user = %v", user)
	}
	ctx := metadata.AppendToOutgoingContext(t.Context(), accessHeader, "delegated")
	last, err := gotwampv1.NewSenderServiceClient(s.conn).RunTest(ctx, &gotwampv1.RunTestRequest{Spec: lightSpec(k.addr, 6)})
	if err == nil {
		_, err = last.Recv()
	}
	if status.Code(err) != codes.ResourceExhausted || !strings.Contains(err.Error(), "5 of 90 in 1h0m0s for all clients together (daemon.delegation.budget_packets); there is room") || strings.Contains(err.Error(), "agent") {
		t.Errorf("beyond the total: %v", err)
	}
	logs := s.logs.String()
	for _, w := range []string{
		"client=agent client_id=sha256:", " share=agent ", " share=" + user.GetName() + " ", "reason=client_concurrency ", "reason=client_budget ",
		`used_by="agent2: 45, agent: 40"`, "budget_remaining=5 client_budget_remaining=0",
	} {
		if !strings.Contains(logs, w) {
			t.Errorf("the log lacks %q", w)
		}
	}
	k.quiet(t)
}

// TestDelegationConcurrentClients: of the tests that two clients start at
// once, as many run as the budget of each has room for.
func TestDelegationConcurrentClients(t *testing.T) {
	s := startDelegationSite(t, func(c *config.Config) {
		d := &c.Daemon.Delegation
		d.MaxConcurrent, d.BudgetPackets, d.BudgetPacketsPerClient = 64, 100, 40
		c.Daemon.Limits.MaxConcurrentTests = 64
	})
	var mu sync.Mutex
	ran := map[string]int{}
	var wg sync.WaitGroup
	for name, client := range map[string]gotwampv1.SenderServiceClient{"agent": s.agent, "agent2": s.agent2} {
		for range 15 {
			wg.Go(func() {
				_, err := tryTest(t, client, lightSpec(s.light, 5))
				mu.Lock()
				defer mu.Unlock()
				if err == nil {
					ran[name]++
				} else if !strings.Contains(err.Error(), "budget_packets_per_client") {
					t.Errorf("%s: %v", name, err)
				}
			})
		}
	}
	wg.Wait()
	if ran["agent"] != 8 || ran["agent2"] != 8 {
		t.Errorf("tests that ran: %v, want 8 of 5 packets each", ran)
	}
	if d := s.delegation(t); d.GetRunning() != 0 || d.GetBudgetRemaining() != 20 || d.GetClient().GetBudgetRemaining() != 0 {
		t.Errorf("delegation = %v", d)
	}
}

// TestDelegationPlaceIsFreed: however a test ends, its client has its place
// back.
func TestDelegationPlaceIsFreed(t *testing.T) {
	s := startDelegationSite(t, func(c *config.Config) {
		d := &c.Daemon.Delegation
		d.MaxConcurrent, d.MaxConcurrentPerClient, d.MaxDuration = 2, 1, 1500*time.Millisecond
	})
	k := newSink(t)
	long := lightSpec(s.light, 40)
	long.Interval, long.Timeout = durationpb.New(10*time.Millisecond), durationpb.New(50*time.Millisecond)
	free := func(outcome string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !strings.Contains(s.logs.String(), "outcome="+outcome) && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		if !strings.Contains(s.logs.String(), "outcome="+outcome) {
			t.Errorf("no test ended as %s", outcome)
		}
		if d := s.delegation(t); d.GetRunning() != 0 || d.GetClient().GetRunning() != 0 {
			t.Errorf("after %s: %v", outcome, d)
		}
	}
	stream, _ := begin(t.Context(), t, s.agent, long)
	collect(t, stream)
	free("completed")

	// The client goes away.
	ctx, cancel := context.WithCancel(t.Context())
	begin(ctx, t, s.agent, long)
	cancel()
	free("stopped")

	full := func(port uint16) *gotwampv1.TestSpec {
		return &gotwampv1.TestSpec{
			Target: "127.0.0.1", Mode: gotwampv1.Mode_MODE_FULL, ControlPort: uint32(port), Count: proto.Uint32(1),
			Interval: durationpb.New(10 * time.Millisecond), Timeout: durationpb.New(50 * time.Millisecond), ControlTimeout: durationpb.New(30 * time.Second),
		}
	}
	if _, err := tryTest(t, s.agent, full(k.addr.Port())); err == nil {
		t.Error("a server that never answers has no time limit")
	}
	free("time_limit")
	_ = k.tcp.Close()
	if _, err := tryTest(t, s.agent, full(k.addr.Port())); err != nil {
		t.Errorf("a server that is not there: %v", err)
	}
	free("failed")

	// gotwampd stops.
	before := strings.Count(s.logs.String(), "outcome=stopped")
	begin(t.Context(), t, s.agent, long)
	s.cancel()
	_ = s.d.Wait()
	if got := strings.Count(s.logs.String(), "outcome=stopped"); got != before+1 {
		t.Errorf("%d tests stopped with gotwampd, want 1", got-before)
	}
}

// TestDelegationPorts: a test uses the ports of the lists only, and one that
// does not leaves the network alone. In Full the server chooses the port of
// the test packets.
func TestDelegationPorts(t *testing.T) {
	var light, control uint32
	k := newSink(t)
	s := startDelegationSite(t, func(c *config.Config) {
		c.Daemon.Delegation.MaxPadding = 1400
		c.Daemon.Delegation.ControlPorts, c.Daemon.Delegation.LightPorts = []string{"862", "8620-8629"}, nil
	})
	full := func(p *gotwampv1.TestSpec) {
		p.Mode, p.ReceiverPort, p.ControlPort = gotwampv1.Mode_MODE_FULL, nil, control
	}
	stamp := func(p *gotwampv1.TestSpec) { p.Stamp = proto.Bool(true) }
	try := func(s *delegationSite, name string, change func(*gotwampv1.TestSpec), want string) {
		t.Helper()
		spec := lightSpec(k.addr, 1)
		if light != 0 {
			spec.ReceiverPort = proto.Uint32(light)
		}
		change(spec)
		before := len(s.logs.String())
		_, err := s.agent.ResolveTest(t.Context(), &gotwampv1.ResolveTestRequest{Spec: spec})
		_, runErr := tryTest(t, s.agent, spec)
		if want == "" {
			if err != nil || runErr != nil {
				t.Errorf("%s: %v; RunTest: %v", name, err, runErr)
			}
			return
		}
		if status.Code(err) != codes.PermissionDenied || !strings.Contains(err.Error(), want) || status.Convert(runErr).Message() != status.Convert(err).Message() {
			t.Errorf("%s: %v; RunTest: %v; want %q", name, err, runErr, want)
		}
		if !strings.Contains(s.logs.String()[before:], "reason=port ") {
			t.Errorf("%s: no audit record", name)
		}
	}
	sinkPort := uint32(k.addr.Port())
	control = sinkPort
	try(s, "Full", full, fmt.Sprintf("TCP port %d is not one that a delegated TWAMP Full test may connect to (daemon.delegation.control_ports: 862, 8620-8629)", sinkPort))
	try(s, "Light", func(*gotwampv1.TestSpec) {}, fmt.Sprintf("UDP port %d is not one that a delegated TWAMP Light or STAMP test may send to (daemon.delegation.light_ports: none)", sinkPort))
	try(s, "Light on the default port", func(p *gotwampv1.TestSpec) { p.ReceiverPort = nil }, "UDP port 862")
	try(s, "STAMP", stamp, "daemon.delegation.light_ports")

	// The lists have the reflector, and not the sink.
	var ctl, udp uint16
	s = startDelegationSite(t, func(c *config.Config) {
		ctl, udp = freeTCPPort(t), newSink(t).addr.Port()
		c.Reflector.Control.Listen = []string{fmt.Sprintf("127.0.0.1:%d", ctl)}
		c.Daemon.Delegation.ControlPorts, c.Daemon.Delegation.LightPorts = []string{fmt.Sprint(ctl)}, []string{fmt.Sprint(udp)}
		c.Daemon.Delegation.SenderPorts = []string{"20000-29999", "30000-60000"}
	})
	control, light = uint32(ctl), uint32(udp)
	ports := func(first, last uint32) func(*gotwampv1.TestSpec) {
		return func(p *gotwampv1.TestSpec) {
			p.Compat = &gotwampv1.CompatOptions{SenderPortRange: &gotwampv1.PortRange{First: first, Last: last}}
		}
	}
	try(s, "Full", full, "")
	// The port asked of the server is no port that anything is sent to yet.
	try(s, "Full with a receiver port", func(p *gotwampv1.TestSpec) { full(p); p.ReceiverPort = proto.Uint32(sinkPort) }, "")
	try(s, "Light", func(*gotwampv1.TestSpec) {}, "")
	try(s, "STAMP", stamp, "")
	try(s, "other Light port", func(p *gotwampv1.TestSpec) { p.ReceiverPort = proto.Uint32(sinkPort) }, "daemon.delegation.light_ports")
	try(s, "range over two entries", ports(29990, 30010), "")
	try(s, "privileged sender port", func(p *gotwampv1.TestSpec) { p.SenderPort = proto.Uint32(53) }, "the sender port 53 is not one that a delegated test may send from (daemon.delegation.sender_ports: 20000-29999, 30000-60000)")
	try(s, "Full from a privileged port", func(p *gotwampv1.TestSpec) { full(p); p.SenderPort = proto.Uint32(53) }, "daemon.delegation.sender_ports")
	try(s, "range partly outside", ports(59000, 60001), "the sender port 59000-60001")
	k.quiet(t)
}

// freeTCPPort returns a port that was free a moment ago.
func freeTCPPort(t *testing.T) uint16 {
	t.Helper()
	k := newSink(t)
	_, _ = k.udp.Close(), k.tcp.Close()
	return k.addr.Port()
}

// TestDelegationPacketSize: what a test has before its padding counts, so
// that no packet is sent as two unless max_padding allows it.
func TestDelegationPacketSize(t *testing.T) {
	tlvs := func(p *gotwampv1.TestSpec) {
		p.Stamp = proto.Bool(true)
		p.StampTlvs = []gotwampv1.StampTlv{gotwampv1.StampTlv_STAMP_TLV_LOCATION, gotwampv1.StampTlv_STAMP_TLV_TIMESTAMP_INFORMATION}
	}
	symmetrical := func(p *gotwampv1.TestSpec) {
		p.Mode, p.ReceiverPort, p.ControlPort = gotwampv1.Mode_MODE_FULL, nil, 862
		p.Extensions = []gotwampv1.Extension{gotwampv1.Extension_EXTENSION_SYMMETRICAL_SIZE}
	}
	for _, tt := range []struct {
		name       string
		maxPadding int
		padding    uint32
		change     func(*gotwampv1.TestSpec)
		want       string
	}{
		{"Light", 1400, 1400, func(*gotwampv1.TestSpec) {}, ""},
		{"STAMP", 1400, 1400, func(p *gotwampv1.TestSpec) { p.Stamp = proto.Bool(true) }, ""},
		{"STAMP with TLVs", 1400, 1400, tlvs, "octets with its header, more than the 1452 of a delegated test (daemon.delegation.max_padding is 1400)"},
		{"STAMP with TLVs and less padding", 1400, 1300, tlvs, ""},
		{"Symmetrical Size", 1400, 1400, symmetrical, ""},
		{"small max_padding", 10, 10, tlvs, ""},
		{"fragments allowed", 9000, 9000, tlvs, "more than the 9052"},
		{"fragments within", 9000, 8900, tlvs, ""},
	} {
		s := startDelegationSite(t, func(c *config.Config) { c.Daemon.Delegation.MaxPadding = tt.maxPadding })
		spec := lightSpec(s.light, 1)
		spec.Padding = &tt.padding
		tt.change(spec)
		_, err := s.agent.ResolveTest(t.Context(), &gotwampv1.ResolveTestRequest{Spec: spec})
		if tt.want == "" && err != nil || tt.want != "" && (status.Code(err) != codes.PermissionDenied || !strings.Contains(err.Error(), tt.want)) {
			t.Errorf("%s: %v, want %q", tt.name, err, tt.want)
		}
	}
}
