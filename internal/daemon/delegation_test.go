package daemon

import (
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/testpki"
)

// delegationSite is a daemon that delegates tests to the clients agent and
// agent2, connected over TCP with mutual TLS.
type delegationSite struct {
	*running
	// ca signs the clients.
	ca                   *testpki.CA
	agent, agent2, admin gotwampv1.SenderServiceClient
	status               gotwampv1.DaemonServiceClient // as agent
	light                netip.AddrPort
}

func startDelegationSite(t *testing.T, change func(*config.Config)) *delegationSite {
	t.Helper()
	ca := testpki.NewCA(t, "test")
	server := ca.Server("gotwampd")
	c := testConfig(t)
	c.Daemon.API.TCP = config.APITCP{
		Listen: "127.0.0.1:0", CA: ca.Path, Cert: server.Cert, Key: server.Key,
		AllowedNames: []string{"admin"}, DelegatedNames: []string{"agent", "agent2"},
	}
	d := &c.Daemon.Delegation
	d.Destinations = []string{"127.0.0.1", "2001:db8::/32"}
	d.MaxRatePPS, d.MaxPackets, d.MaxDuration, d.MaxPadding = 100, 50, 5*time.Second, 200
	// The reflector and the sinks have any free port (TestDelegationPorts has
	// the lists).
	d.ControlPorts, d.LightPorts = []string{"1-65535"}, []string{"1-65535"}
	if change != nil {
		change(c)
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	s := &delegationSite{running: start(t, c, Options{}), ca: ca}
	t.Cleanup(func() { s.stop(t) })
	agent := s.dial(t, "agent")
	s.agent, s.status = gotwampv1.NewSenderServiceClient(agent), gotwampv1.NewDaemonServiceClient(agent)
	s.agent2, s.admin = gotwampv1.NewSenderServiceClient(s.dial(t, "agent2")), gotwampv1.NewSenderServiceClient(s.dial(t, "admin"))
	s.light = s.d.LightAddrs()[0]
	return s
}

// dial connects with a new certificate for name.
func (s *delegationSite) dial(t *testing.T, name string) *grpc.ClientConn {
	t.Helper()
	return dialRemote(t, s.d.RemoteAddr().String(), remoteClientTLS(t, s.ca.Path, s.ca.Client(name)))
}

// delegation returns what the agent is told of its bounds.
func (s *delegationSite) delegation(t *testing.T) *gotwampv1.DelegationStatus {
	t.Helper()
	st, err := s.status.GetStatus(t.Context(), &gotwampv1.GetStatusRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if st.GetAccess().GetLevel() != gotwampv1.AccessLevel_ACCESS_LEVEL_DELEGATED {
		t.Fatalf("access = %v", st.GetAccess())
	}
	return st.GetAccess().GetDelegation()
}

// tryTest runs a test to its end and returns its events and status.
func tryTest(t *testing.T, client gotwampv1.SenderServiceClient, spec *gotwampv1.TestSpec) ([]*gotwampv1.TestEvent, error) {
	t.Helper()
	stream, err := client.RunTest(t.Context(), &gotwampv1.RunTestRequest{Spec: spec})
	if err != nil {
		t.Fatal(err)
	}
	var evs []*gotwampv1.TestEvent
	for {
		ev, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return evs, nil
		}
		if err != nil {
			return evs, err
		}
		evs = append(evs, ev)
	}
}

// sink takes UDP datagrams and TCP connections on one loopback port and
// answers nothing.
type sink struct {
	addr netip.AddrPort
	udp  net.PacketConn
	tcp  *net.TCPListener
}

func newSink(t *testing.T) *sink {
	t.Helper()
	for range 20 {
		udp, err := net.ListenPacket("udp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := udp.LocalAddr().(*net.UDPAddr).AddrPort()
		ln, err := net.Listen("tcp4", addr.String())
		if err != nil {
			_ = udp.Close()
			continue
		}
		t.Cleanup(func() { _ = udp.Close(); _ = ln.Close() })
		return &sink{addr: addr, udp: udp, tcp: ln.(*net.TCPListener)}
	}
	t.Fatal("no port free for both UDP and TCP")
	return nil
}

// quiet fails the test if anything reached the sink.
func (k *sink) quiet(t *testing.T) {
	t.Helper()
	until := time.Now().Add(200 * time.Millisecond)
	_ = k.udp.SetReadDeadline(until)
	_ = k.tcp.SetDeadline(until)
	if n, _, err := k.udp.ReadFrom(make([]byte, 100)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("a datagram of %d octets was sent for a refused test (%v)", n, err)
	}
	if _, err := k.tcp.Accept(); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("a connection was opened for a refused test (%v)", err)
	}
}

// TestDelegatedTest: a delegated client runs a test within the bounds, which
// leaves an audit record of its start and its end.
func TestDelegatedTest(t *testing.T) {
	s := startDelegationSite(t, nil)
	evs, err := tryTest(t, s.agent, lightSpec(s.light, 5))
	if err != nil {
		t.Fatal(err)
	}
	if sum := evs[len(evs)-1].GetSummary(); sum.GetReceived() != 5 {
		t.Errorf("summary = %v", sum)
	}
	// An IPv4 address in IPv6 form is that IPv4 address.
	mapped := lightSpec(s.light, 1)
	mapped.Target, mapped.DontFragment = "::ffff:127.0.0.1", proto.Bool(true)
	if _, err := tryTest(t, s.agent, mapped); err != nil {
		t.Errorf("IPv4-mapped address of an allowed destination: %v", err)
	}
	if d := s.delegation(t); d.GetBudgetRemaining() != 10_000-6 || d.GetRunning() != 0 {
		t.Errorf("delegation after 6 packets = %v", d)
	}
	logs := s.logs.String()
	for _, w := range []string{
		`msg="delegated test started" component=audit client=agent client_id=sha256:`, "remote=127.0.0.1:", " target=127.0.0.1 ", " address=127.0.0.1 ", " dont_fragment=false ",
		"packets=5 interval=10ms", `msg="delegated test ended"`, "outcome=completed", "sent=5 received=5 lost=0", "run_id=" + evs[0].GetRunId(), " dont_fragment=true ",
	} {
		if !strings.Contains(logs, w) {
			t.Errorf("the log lacks %q", w)
		}
	}
	// The test of a client with full access is no delegated one.
	if _, err := tryTest(t, s.admin, lightSpec(s.light, 51)); err != nil {
		t.Errorf("full access: %v", err)
	}
	if got := strings.Count(s.logs.String(), "component=audit"); got != 4 {
		t.Errorf("%d audit records, want 4", got)
	}
}

// TestDelegationBounds: a test that exceeds any bound is refused with the
// setting it exceeds, leaves an audit record, and sends nothing. ResolveTest
// says the same without a record.
func TestDelegationBounds(t *testing.T) {
	s := startDelegationSite(t, func(c *config.Config) { c.Sender.Defaults.Interface = "" })
	k := newSink(t)
	for _, tt := range []struct {
		name   string
		change func(*gotwampv1.TestSpec)
		reason string
		want   string
	}{
		{"address", func(p *gotwampv1.TestSpec) { p.Target = "127.0.0.2" }, "destination", "127.0.0.2 is not an allowed destination of delegated tests (daemon.delegation.destinations: 127.0.0.1/32, 2001:db8::/32)"},
		{"IPv4-mapped address", func(p *gotwampv1.TestSpec) { p.Target = "::ffff:127.0.0.2" }, "destination", "127.0.0.2 is not an allowed destination"},
		{"unspecified address", func(p *gotwampv1.TestSpec) { p.Target = "0.0.0.0" }, "destination", ""},
		{"Full", func(p *gotwampv1.TestSpec) {
			p.Mode, p.ReceiverPort, p.Target = gotwampv1.Mode_MODE_FULL, nil, "127.0.0.2"
			p.ControlPort = uint32(k.addr.Port())
		}, "destination", "127.0.0.2 is not"},
		{"packets", func(p *gotwampv1.TestSpec) { p.Count = proto.Uint32(51) }, "packets", "daemon.delegation.max_packets"},
		{"rate", func(p *gotwampv1.TestSpec) { p.Interval = durationpb.New(9 * time.Millisecond) }, "rate", "use at least 10ms"},
		{"duration", func(p *gotwampv1.TestSpec) { p.Interval = durationpb.New(100 * time.Millisecond) }, "duration", "can take 7s, more than the 5s"},
		{"timeout", func(p *gotwampv1.TestSpec) { p.Timeout = durationpb.New(4 * time.Second) }, "duration", "daemon.delegation.max_duration"},
		{"exponential", func(p *gotwampv1.TestSpec) {
			p.Interval, p.IntervalDistribution = durationpb.New(55*time.Millisecond), gotwampv1.IntervalDistribution_INTERVAL_DISTRIBUTION_EXPONENTIAL
		}, "duration", "daemon.delegation.max_duration"},
		{"padding", func(p *gotwampv1.TestSpec) { p.Padding = proto.Uint32(201) }, "padding", "daemon.delegation.max_padding"},
		{"source address", func(p *gotwampv1.TestSpec) { p.SourceAddress = "127.0.0.1" }, "path", "source address"},
		{"interface", func(p *gotwampv1.TestSpec) { p.Interface = proto.String("lo") }, "path", "interface"},
		{"invalid", func(p *gotwampv1.TestSpec) { p.Dscp = proto.Uint32(64) }, "invalid", "dscp"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			spec := lightSpec(k.addr, 50)
			tt.change(spec)
			code := codes.PermissionDenied
			if tt.reason == "invalid" {
				code = codes.InvalidArgument
			}
			before := len(s.logs.String())
			_, err := s.agent.ResolveTest(t.Context(), &gotwampv1.ResolveTestRequest{Spec: spec})
			if tt.want == "" { // refused as an invalid target, or as one that is not a host
				if err == nil {
					t.Fatal("ResolveTest accepted it")
				}
			} else if status.Code(err) != code || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("ResolveTest: %v, want %v with %q", err, code, tt.want)
			}
			if strings.Contains(s.logs.String()[before:], "component=audit") {
				t.Error("ResolveTest left an audit record")
			}
			evs, runErr := tryTest(t, s.agent, spec)
			if len(evs) != 0 || status.Convert(runErr).Message() != status.Convert(err).Message() {
				t.Errorf("RunTest: %d events, %v; ResolveTest: %v", len(evs), runErr, err)
			}
			record := s.logs.String()[before:]
			if !strings.Contains(record, `msg="delegated test refused" component=audit client=agent`) || tt.want != "" && !strings.Contains(record, "reason="+tt.reason+" ") ||
				strings.Contains(record, " packets=") != (tt.reason != "invalid") && tt.want != "" {
				t.Errorf("audit record: %s", record)
			}
		})
	}
	k.quiet(t)
	if d := s.delegation(t); d.GetBudgetRemaining() != 10_000 || d.GetRunning() != 0 {
		t.Errorf("the refused tests took a share: %v", d)
	}
}

// compare makes spec a comparison.
func compare(spec *gotwampv1.TestSpec, dimension gotwampv1.ComparisonDimension, values ...uint32) *gotwampv1.TestSpec {
	spec.Compare = &gotwampv1.TestComparison{Dimension: dimension, Values: values}
	return spec
}

// TestDelegatedComparison: a comparison is one test to the bounds, with the
// traffic of all its rows. It takes one place and its packets once.
func TestDelegatedComparison(t *testing.T) {
	const dscp, padding = gotwampv1.ComparisonDimension_COMPARISON_DIMENSION_DSCP, gotwampv1.ComparisonDimension_COMPARISON_DIMENSION_PADDING
	s := startDelegationSite(t, func(c *config.Config) {
		c.Daemon.Delegation.BudgetPackets, c.Daemon.Delegation.MaxConcurrent = 60, 1
		c.Daemon.Limits.MaxConcurrentTests = 1
	})
	k := newSink(t)
	for _, tt := range []struct {
		name   string
		spec   *gotwampv1.TestSpec
		change func(*gotwampv1.TestSpec)
		reason string
		want   string
	}{
		// Each row by itself would be within the bounds.
		{"packets", compare(lightSpec(k.addr, 51), dscp, 0, 34, 46), nil, "packets", "51 packets are more than"},
		{
			"rate", compare(lightSpec(k.addr, 50), dscp, 0, 34, 46),
			func(p *gotwampv1.TestSpec) { p.Interval = durationpb.New(9 * time.Millisecond) }, "rate", "use at least 10ms",
		},
		{
			"duration", compare(lightSpec(k.addr, 50), dscp, 0, 46),
			func(p *gotwampv1.TestSpec) { p.Interval = durationpb.New(100 * time.Millisecond) }, "duration", "can take 7s",
		},
		{
			"duration of a row", compare(lightSpec(k.addr, 30), dscp, 0, 8, 10, 18, 26, 34, 46, 48),
			func(p *gotwampv1.TestSpec) {
				p.Interval, p.IntervalDistribution = durationpb.New(30*time.Millisecond), gotwampv1.IntervalDistribution_INTERVAL_DISTRIBUTION_EXPONENTIAL
			}, "duration", "daemon.delegation.max_duration",
		},
		{"padding of one row", compare(lightSpec(k.addr, 50), padding, 0, 201, 100), nil, "padding", "201 octets of padding are more than"},
		{
			"address", compare(lightSpec(k.addr, 50), dscp, 0, 46),
			func(p *gotwampv1.TestSpec) { p.Target = "127.0.0.2" }, "destination", "127.0.0.2 is not an allowed destination",
		},
		{"invalid", compare(lightSpec(k.addr, 50), dscp, 46), nil, "invalid", "a comparison has 2 to 8"},
	} {
		if tt.change != nil {
			tt.change(tt.spec)
		}
		before := len(s.logs.String())
		_, err := s.agent.ResolveTest(t.Context(), &gotwampv1.ResolveTestRequest{Spec: tt.spec})
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: ResolveTest: %v, want %q", tt.name, err, tt.want)
		}
		evs, runErr := tryTest(t, s.agent, tt.spec)
		if len(evs) != 0 || status.Convert(runErr).Message() != status.Convert(err).Message() {
			t.Errorf("%s: RunTest: %d events, %v; ResolveTest: %v", tt.name, len(evs), runErr, err)
		}
		record := s.logs.String()[before:]
		if !strings.Contains(record, "reason="+tt.reason+" ") || strings.Contains(record, " compare=") != (tt.reason != "invalid") {
			t.Errorf("%s: audit record: %s", tt.name, record)
		}
	}
	// The bound of a random schedule is wider for the few packets of a row.
	whole := lightSpec(k.addr, 30)
	whole.Interval, whole.IntervalDistribution = durationpb.New(30*time.Millisecond), gotwampv1.IntervalDistribution_INTERVAL_DISTRIBUTION_EXPONENTIAL
	if _, err := s.agent.ResolveTest(t.Context(), &gotwampv1.ResolveTestRequest{Spec: whole}); err != nil {
		t.Errorf("the packets of the rows as one test: %v", err)
	}
	if d := s.delegation(t); d.GetBudgetRemaining() != 60 || d.GetRunning() != 0 {
		t.Errorf("the refused comparisons took a share: %v", d)
	}

	// One place is enough for three rows, and the budget is charged once.
	evs, err := tryTest(t, s.agent, compare(lightSpec(s.light, 41), dscp, 0, 34, 46))
	if err != nil {
		t.Fatal(err)
	}
	if c := evs[len(evs)-1].GetComparison(); c.GetSent() != 41 || c.GetReceived() != 41 || len(c.GetRows()) != 3 {
		t.Errorf("comparison = %v", c)
	}
	if d := s.delegation(t); d.GetBudgetRemaining() != 19 || d.GetRunning() != 0 {
		t.Errorf("after 41 packets: %v", d)
	}
	logs := s.logs.String()
	for _, w := range []string{"packets=41 interval=10ms", `compare="dscp=0,34,46"`, "outcome=completed", "sent=41 received=41 lost=0"} {
		if !strings.Contains(logs, w) {
			t.Errorf("the log lacks %q", w)
		}
	}

	// It is refused as a whole when only some rows fit into the rest.
	if _, err := tryTest(t, s.agent, compare(lightSpec(k.addr, 20), dscp, 0, 46)); status.Code(err) != codes.ResourceExhausted ||
		!strings.Contains(err.Error(), "20 packets are more than is left of the budget") {
		t.Errorf("more than the rest of the budget: %v", err)
	}
	long := compare(lightSpec(s.light, 1000), dscp, 0, 46)
	stream, err := s.admin.RunTest(t.Context(), &gotwampv1.RunTestRequest{Spec: long})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Recv(); err != nil {
		t.Fatal(err)
	}
	if _, err := tryTest(t, s.agent, compare(lightSpec(k.addr, 2), dscp, 0, 46)); status.Code(err) != codes.ResourceExhausted {
		t.Errorf("beyond daemon.limits.max_concurrent_tests: %v", err)
	}
	k.quiet(t)

	// A client that may only read resolves one and cannot run it.
	ctx := metadata.AppendToOutgoingContext(t.Context(), accessHeader, "read-only")
	readOnly := gotwampv1.NewSenderServiceClient(s.conn)
	if _, err := readOnly.ResolveTest(ctx, &gotwampv1.ResolveTestRequest{Spec: long}); err != nil {
		t.Errorf("a read-only client resolves it: %v", err)
	}
	stream, err = readOnly.RunTest(ctx, &gotwampv1.RunTestRequest{Spec: long})
	if err == nil {
		_, err = stream.Recv()
	}
	if status.Code(err) != codes.PermissionDenied {
		t.Errorf("a read-only client: %v", err)
	}
}

// TestDelegationName: the address a name resolves to counts. localhost comes
// from the hosts file.
func TestDelegationName(t *testing.T) {
	k := newSink(t)
	spec := lightSpec(k.addr, 1)
	spec.Target, spec.Ipv = "localhost", gotwampv1.AddressFamily_ADDRESS_FAMILY_IPV4
	refusing := startDelegationSite(t, func(c *config.Config) { c.Daemon.Delegation.Destinations = []string{"127.0.0.2/31"} })
	if _, err := refusing.agent.ResolveTest(t.Context(), &gotwampv1.ResolveTestRequest{Spec: spec}); err != nil {
		t.Errorf("ResolveTest looked the name up: %v", err)
	}
	_, err := tryTest(t, refusing.agent, spec)
	if status.Code(err) != codes.PermissionDenied || !strings.Contains(err.Error(), "localhost resolves to 127.0.0.1, which is not an allowed destination") {
		t.Errorf("err = %v", err)
	}
	k.quiet(t)
	if d := refusing.delegation(t); d.GetBudgetRemaining() != 10_000 || d.GetRunning() != 0 {
		t.Errorf("the refused test took a share: %v", d)
	}
	allowing := startDelegationSite(t, nil)
	spec.ReceiverPort = proto.Uint32(uint32(allowing.light.Port()))
	if _, err := tryTest(t, allowing.agent, spec); err != nil {
		t.Errorf("a name of an allowed address: %v", err)
	}
}

// TestDelegationShared: the budget and the number of concurrent tests hold
// for the clients together, and a client stops its own tests only.
func TestDelegationShared(t *testing.T) {
	s := startDelegationSite(t, func(c *config.Config) {
		c.Daemon.Delegation.BudgetPackets, c.Daemon.Delegation.MaxConcurrent = 60, 1
	})
	k := newSink(t)
	long := lightSpec(s.light, 40)
	long.Interval, long.Timeout = durationpb.New(50*time.Millisecond), durationpb.New(500*time.Millisecond)
	stream, err := s.agent.RunTest(t.Context(), &gotwampv1.RunTestRequest{Spec: long})
	if err != nil {
		t.Fatal(err)
	}
	first, err := stream.Recv()
	if err != nil {
		t.Fatal(err)
	}
	if d := s.delegation(t); d.GetRunning() != 1 || d.GetBudgetRemaining() != 20 {
		t.Errorf("while a test runs: %v", d)
	}
	if _, err := tryTest(t, s.agent2, lightSpec(k.addr, 1)); status.Code(err) != codes.ResourceExhausted || !strings.Contains(err.Error(), "daemon.delegation.max_concurrent") {
		t.Errorf("a second test at once: %v", err)
	}
	id := &gotwampv1.StopTestRequest{RunId: first.GetRunId()}
	if _, err := s.agent2.StopTest(t.Context(), id); status.Code(err) != codes.NotFound {
		t.Errorf("the test of another client: %v", err)
	}
	if _, err := s.agent.StopTest(t.Context(), id); err != nil {
		t.Errorf("its own test: %v", err)
	}
	evs := collect(t, stream)
	if sum := evs[len(evs)-1].GetSummary(); !sum.GetAborted() {
		t.Errorf("last event of the stopped test = %v", evs[len(evs)-1])
	}
	// A stopped test has used what it asked for.
	_, err = tryTest(t, s.agent2, lightSpec(k.addr, 21))
	if status.Code(err) != codes.ResourceExhausted || !strings.Contains(err.Error(), "20 of 60 in 1h0m0s for all clients together (daemon.delegation.budget_packets); there is room for it in 1h0m") {
		t.Errorf("more than the rest of the budget: %v", err)
	}
	k.quiet(t)
	if _, err := tryTest(t, s.agent2, lightSpec(s.light, 20)); err != nil {
		t.Errorf("the rest of the budget: %v", err)
	}
	for _, w := range []string{"outcome=stopped", "reason=concurrency", "reason=budget", "client=agent2"} {
		if !strings.Contains(s.logs.String(), w) {
			t.Errorf("the log lacks %q", w)
		}
	}

	// A test of a client with full access is out of reach.
	stream, err = s.admin.RunTest(t.Context(), &gotwampv1.RunTestRequest{Spec: long})
	if err != nil {
		t.Fatal(err)
	}
	if first, err = stream.Recv(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.agent.StopTest(t.Context(), &gotwampv1.StopTestRequest{RunId: first.GetRunId()}); status.Code(err) != codes.NotFound {
		t.Errorf("the test of a client with full access: %v", err)
	}
}

// TestDelegationGeneralLimit: a test refused by daemon.limits gives back what
// it took of the bounds.
func TestDelegationGeneralLimit(t *testing.T) {
	s := startDelegationSite(t, func(c *config.Config) { c.Daemon.Limits.MaxConcurrentTests = 1 })
	k := newSink(t)
	stream, err := s.admin.RunTest(t.Context(), &gotwampv1.RunTestRequest{Spec: lightSpec(s.light, 1000)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Recv(); err != nil {
		t.Fatal(err)
	}
	if _, err := tryTest(t, s.agent, lightSpec(k.addr, 5)); status.Code(err) != codes.ResourceExhausted {
		t.Errorf("err = %v", err)
	}
	k.quiet(t)
	if d := s.delegation(t); d.GetBudgetRemaining() != 10_000 || d.GetRunning() != 0 {
		t.Errorf("delegation = %v", d)
	}
}

// TestDelegationTimeLimit: a test that takes longer than its parameters say,
// here for a server that never answers, ends at max_duration.
func TestDelegationTimeLimit(t *testing.T) {
	t.Parallel()
	s := startDelegationSite(t, func(c *config.Config) { c.Daemon.Delegation.MaxDuration = 2500 * time.Millisecond })
	k := newSink(t)
	begin := time.Now()
	_, err := tryTest(t, s.agent, &gotwampv1.TestSpec{
		Target: "127.0.0.1", Mode: gotwampv1.Mode_MODE_FULL, ControlPort: uint32(k.addr.Port()),
		Count: proto.Uint32(1), Interval: durationpb.New(10 * time.Millisecond), Timeout: durationpb.New(100 * time.Millisecond),
		ControlTimeout: durationpb.New(30 * time.Second),
	})
	if status.Code(err) != codes.ResourceExhausted || !strings.Contains(err.Error(), "stopped after 2.5s") {
		t.Errorf("err = %v", err)
	}
	if d := time.Since(begin); d < 2400*time.Millisecond || d > 10*time.Second {
		t.Errorf("it took %v", d)
	}
	if !strings.Contains(s.logs.String(), "outcome=time_limit") {
		t.Error("no audit record of the time limit")
	}
}

// TestDelegationOff: without destinations a delegated client may only read,
// and is told so.
func TestDelegationOff(t *testing.T) {
	s := startDelegationSite(t, func(c *config.Config) { c.Daemon.Delegation = config.Default().Daemon.Delegation })
	k := newSink(t)
	if _, err := tryTest(t, s.agent, lightSpec(k.addr, 1)); status.Code(err) != codes.PermissionDenied || !strings.Contains(err.Error(), "delegates no tests") {
		t.Errorf("err = %v", err)
	}
	k.quiet(t)
	if d := s.delegation(t); d != nil {
		t.Errorf("delegation = %v", d)
	}
	if !strings.Contains(s.logs.String(), "reason=disabled") {
		t.Error("no audit record")
	}
}

// TestClientAccessReported: GetStatus and GetCapabilities tell what the
// caller may do, after what it asked for.
func TestClientAccessReported(t *testing.T) {
	s := startDelegationSite(t, nil)
	socket := gotwampv1.NewDaemonServiceClient(s.conn)
	for _, tt := range []struct {
		ask     string
		want    gotwampv1.AccessLevel
		bounded bool
	}{
		{"", gotwampv1.AccessLevel_ACCESS_LEVEL_FULL, true},
		{"delegated", gotwampv1.AccessLevel_ACCESS_LEVEL_DELEGATED, true},
		{"read-only", gotwampv1.AccessLevel_ACCESS_LEVEL_READ_ONLY, false},
	} {
		ctx := t.Context()
		if tt.ask != "" {
			ctx = metadata.AppendToOutgoingContext(ctx, accessHeader, tt.ask)
		}
		st, err := socket.GetStatus(ctx, &gotwampv1.GetStatusRequest{})
		if err != nil {
			t.Fatal(err)
		}
		caps, err := socket.GetCapabilities(ctx, &gotwampv1.GetCapabilitiesRequest{})
		if err != nil {
			t.Fatal(err)
		}
		a := st.GetAccess()
		if a.GetLevel() != tt.want || (a.GetDelegation() != nil) != tt.bounded {
			t.Errorf("%q: access = %v", tt.ask, a)
		}
		if !proto.Equal(a, caps.GetCapabilities().GetAccess()) {
			t.Errorf("%q: GetCapabilities says %v", tt.ask, caps.GetCapabilities().GetAccess())
		}
	}
	want := `destinations:"127.0.0.1/32" destinations:"2001:db8::/32" control_ports:"1-65535" light_ports:"1-65535" sender_ports:"1024-65535" max_rate_pps:100 max_packets:50 max_duration:{seconds:5} max_padding:200 ` +
		`max_concurrent:2 budget_packets:10000 budget_period:{seconds:3600} budget_remaining:10000 ` +
		`client:{name:"agent" max_concurrent:2 budget_packets:10000 budget_remaining:10000}`
	if got := strings.Join(strings.Fields(s.delegation(t).String()), " "); got != want {
		t.Errorf("delegation = %s\nwant %s", got, want)
	}
}
