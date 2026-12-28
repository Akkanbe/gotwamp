package daemon

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"math"
	"math/rand/v2"
	"net"
	"net/netip"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/schedule"
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/store"
	"github.com/Akkanbe/gotwamp/internal/store/sqlite"
)

// lightSpec is a Light test of count packets to target.
//
//declscope:shared // the RunTest tests of several files build their requests with it
func lightSpec(target netip.AddrPort, count uint32) *gotwampv1.TestSpec {
	return &gotwampv1.TestSpec{
		Target:       target.Addr().String(),
		Mode:         gotwampv1.Mode_MODE_LIGHT,
		ReceiverPort: proto.Uint32(uint32(target.Port())),
		Count:        proto.Uint32(count),
		Interval:     durationpb.New(10 * time.Millisecond),
		Timeout:      durationpb.New(time.Second),
	}
}

// collect reads a RunTest stream to its end.
//
//declscope:shared // the RunTest tests of several files read their streams with it
func collect(t *testing.T, stream gotwampv1.SenderService_RunTestClient) []*gotwampv1.TestEvent {
	t.Helper()
	var evs []*gotwampv1.TestEvent
	for {
		ev, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return evs
		}
		if err != nil {
			t.Fatalf("Recv: %v", err)
		}
		evs = append(evs, ev)
	}
}

// TestRunTestLight measures the daemon's own Light reflector over the
// loopback: the M2 end-to-end path.
func TestRunTestLight(t *testing.T) {
	c := testConfig(t)
	r := start(t, c, Options{})
	defer r.stop(t)
	target := r.d.LightAddrs()[0]

	spec := lightSpec(target, 5)
	spec.Dscp = proto.Uint32(46)
	stream, err := gotwampv1.NewSenderServiceClient(r.conn).RunTest(t.Context(), &gotwampv1.RunTestRequest{Spec: spec})
	if err != nil {
		t.Fatal(err)
	}
	evs := collect(t, stream)
	if len(evs) != 7 {
		t.Fatalf("%d events, want started + 5 packets + summary: %v", len(evs), evs)
	}
	runID := evs[0].GetRunId()
	if len(runID) != 26 {
		t.Errorf("run id %q", runID)
	}
	started := evs[0].GetStarted()
	// The wildcard-bound socket is shown with the route's source address.
	if started == nil || started.GetRemote().GetPort() != uint32(target.Port()) || started.GetLocal().GetAddress() != "127.0.0.1" ||
		started.GetLocal().GetPort() < 49152 || started.GetLocal().GetPort() > 57343 || started.GetSid() != nil {
		t.Errorf("started = %v", started)
	}
	rs := started.GetSpec()
	if rs.GetPadding() != 27 || rs.GetTtl() != 255 || rs.GetIpv() != gotwampv1.AddressFamily_ADDRESS_FAMILY_AUTO ||
		rs.GetPaddingFill() != gotwampv1.PaddingFill_PADDING_FILL_AUTO || rs.GetDscp() != 46 || rs.GetMode() != gotwampv1.Mode_MODE_LIGHT {
		t.Errorf("resolved spec = %v", rs)
	}
	var fromKernel int
	for i, ev := range evs[1:6] {
		p := ev.GetPacket()
		if ev.GetRunId() != runID || p == nil || p.GetSeq() != uint32(i) || p.GetReflectorSeq() != uint32(i) {
			t.Fatalf("event %d = %v", i+1, ev)
		}
		if p.GetRtt().AsDuration() <= 0 || p.GetSenderTtlAtReflector() != 255 || p.GetDscpReceived() != 46 ||
			!p.GetOwdValid() || p.GetReflectorErrest().GetError() == nil {
			t.Errorf("packet %d = %v", i, p)
		}
		if p.GetT1FromKernel() {
			fromKernel++
		}
	}
	sum := evs[6].GetSummary()
	// The daemon's socket asks for T1' (Codex M2): in kernel mode, some
	// packet carries a kernel transmit time.
	if sum.GetClock().GetTimestampingMode() == gotwampv1.TimestampingMode_TIMESTAMPING_MODE_KERNEL && fromKernel == 0 {
		t.Error("kernel timestamping, but no packet has T1 from the kernel")
	}
	if sum == nil || sum.GetRunId() != runID || sum.GetSent() != 5 || sum.GetReceived() != 5 || sum.GetLost() != 0 ||
		sum.GetRtt().GetSamples() != 5 || sum.GetRtt().GetMedian() == nil || !sum.GetLossSplitValid() ||
		sum.GetHops().GetFwd() != 0 || sum.GetClock().GetTimestampingMode() == gotwampv1.TimestampingMode_TIMESTAMPING_MODE_UNSPECIFIED ||
		sum.GetKind() != gotwampv1.SummaryKind_SUMMARY_KIND_RUN || sum.GetSpec().GetCount() != 5 {
		t.Errorf("summary = %v", sum)
	}
}

// TestRunTestFull measures the daemon's own TWAMP-Control server and Full
// reflector over the loopback.
func TestRunTestFull(t *testing.T) {
	c := testConfig(t)
	r := start(t, c, Options{})
	defer r.stop(t)
	ctrl := r.d.ControlAddrs()[0]
	spec := &gotwampv1.TestSpec{
		Target: "127.0.0.1", Mode: gotwampv1.Mode_MODE_FULL, ControlPort: uint32(ctrl.Port()),
		Count: proto.Uint32(4), Interval: durationpb.New(10 * time.Millisecond), Timeout: durationpb.New(time.Second),
		IntervalDistribution: gotwampv1.IntervalDistribution_INTERVAL_DISTRIBUTION_EXPONENTIAL,
		Dscp:                 proto.Uint32(46),
	}
	stream, err := gotwampv1.NewSenderServiceClient(r.conn).RunTest(t.Context(), &gotwampv1.RunTestRequest{Spec: spec})
	if err != nil {
		t.Fatal(err)
	}
	evs := collect(t, stream)
	if len(evs) != 6 {
		t.Fatalf("%d events, want started + 4 packets + summary: %v", len(evs), evs)
	}
	started := evs[0].GetStarted()
	if started == nil || len(started.GetSid()) != 16 || started.GetLocal().GetAddress() != "127.0.0.1" ||
		started.GetRemote().GetPort() == 0 || started.GetSpec().GetMode() != gotwampv1.Mode_MODE_FULL {
		t.Errorf("started = %v", started)
	}
	for i, ev := range evs[1:5] {
		if p := ev.GetPacket(); p == nil || p.GetSeq() != uint32(i) || p.GetDscpReceived() != 46 {
			t.Errorf("event %d = %v", i+1, ev)
		}
	}
	sum := evs[5].GetSummary()
	if sum.GetSpec().GetIntervalDistribution() != gotwampv1.IntervalDistribution_INTERVAL_DISTRIBUTION_EXPONENTIAL {
		t.Errorf("the summary does not tell the distribution: %v", sum.GetSpec())
	}
	if sum.GetReceived() != 4 || string(sum.GetSid()) != string(started.GetSid()) || sum.GetRemote().GetPort() != started.GetRemote().GetPort() {
		t.Errorf("summary = %v", sum)
	}
	// The session was released after Stop-Sessions and its Timeout.
	client := gotwampv1.NewReflectorServiceClient(r.conn)
	waitFor(t, "the Full session to be released", func() bool {
		l, err := client.ListReflectorSessions(t.Context(), &gotwampv1.ListReflectorSessionsRequest{Kind: gotwampv1.ReflectorKind_REFLECTOR_KIND_FULL})
		return err == nil && len(l.GetFullSessions()) == 0
	})
}

// TestRunTestComparison: the rows of a comparison are runs of their own, in
// Full with an SID each on one control connection, also when the server allows
// only one from a client. StopTest ends them all.
func TestRunTestComparison(t *testing.T) {
	c := testConfig(t)
	c.Reflector.Control.MaxConnectionsPerSource = 1
	r := start(t, c, Options{})
	defer r.stop(t)
	client := gotwampv1.NewSenderServiceClient(r.conn)
	full := &gotwampv1.TestSpec{
		Target: "127.0.0.1", ControlPort: uint32(r.d.ControlAddrs()[0].Port()), Count: proto.Uint32(7), DscpEcnMonitoring: proto.Bool(true),
		Interval: durationpb.New(10 * time.Millisecond), Timeout: durationpb.New(time.Second),
		Compare: &gotwampv1.TestComparison{Dimension: gotwampv1.ComparisonDimension_COMPARISON_DIMENSION_DSCP, Values: []uint32{0, 46}},
	}
	stream, err := client.RunTest(t.Context(), &gotwampv1.RunTestRequest{Spec: full})
	if err != nil {
		t.Fatal(err)
	}
	evs := collect(t, stream)
	sids := map[string]bool{}
	for _, ev := range evs {
		if st := ev.GetStarted(); st != nil {
			sids[string(st.GetSid())] = true
		}
	}
	sum := evs[len(evs)-1].GetComparison()
	if len(sids) != 2 || sum.GetControlConnections() != 1 || len(sum.GetRows()) != 2 || sum.GetSent() != 7 || sum.GetReceived() != 7 {
		t.Fatalf("%d SIDs; %v", len(sids), sum)
	}
	if _, accepted := controlConnections(t, r); accepted != 1 {
		t.Errorf("the server accepted %d control connections, want 1", accepted)
	}
	for i, row := range sum.GetRows() {
		d := row.GetSummary().GetDscpReflected()
		if row.GetSummary().GetReceived() != uint32(4-i) || !sids[string(row.GetSummary().GetSid())] || d.GetMode() != row.GetValue() {
			t.Errorf("row %d = %v", i, row)
		}
	}

	long := lightSpec(r.d.LightAddrs()[0], 100_000)
	long.Compare = &gotwampv1.TestComparison{Dimension: gotwampv1.ComparisonDimension_COMPARISON_DIMENSION_PADDING, Values: []uint32{0, 1000}}
	if stream, err = client.RunTest(t.Context(), &gotwampv1.RunTestRequest{Spec: long}); err != nil {
		t.Fatal(err)
	}
	first, err := stream.Recv()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.StopTest(t.Context(), &gotwampv1.StopTestRequest{RunId: first.GetRunId()}); err != nil {
		t.Fatal(err)
	}
	for _, ev := range collect(t, stream) {
		if ev.GetError() != nil || ev.GetComparison() != nil && !ev.GetComparison().GetAborted() {
			t.Errorf("after StopTest: %v", ev)
		}
	}
	if got := strings.Count(r.logs.String(), `msg="ad-hoc test ended"`); got != 2 {
		t.Errorf("%d tests ended, want 2", got)
	}
}

func TestRunTestFullRejected(t *testing.T) {
	c := testConfig(t)
	c.Reflector.Control.MaxPadding = 10
	r := start(t, c, Options{})
	defer r.stop(t)
	spec := &gotwampv1.TestSpec{Target: "127.0.0.1", Mode: gotwampv1.Mode_MODE_FULL, ControlPort: uint32(r.d.ControlAddrs()[0].Port()), Count: proto.Uint32(1)}
	stream, err := gotwampv1.NewSenderServiceClient(r.conn).RunTest(t.Context(), &gotwampv1.RunTestRequest{Spec: spec})
	if err != nil {
		t.Fatal(err)
	}
	evs := collect(t, stream)
	if len(evs) != 1 || evs[0].GetError().GetStage() != gotwampv1.RunStage_RUN_STAGE_REQUEST || evs[0].GetError().GetAccept() != 3 {
		t.Errorf("events = %v; want a request error with Accept 3 (padding over max_padding)", evs)
	}
	// Nothing listens on the discard port: the connect stage fails.
	spec.ControlPort = 9
	stream, err = gotwampv1.NewSenderServiceClient(r.conn).RunTest(t.Context(), &gotwampv1.RunTestRequest{Spec: spec})
	if err != nil {
		t.Fatal(err)
	}
	if evs := collect(t, stream); len(evs) != 1 || evs[0].GetError().GetStage() != gotwampv1.RunStage_RUN_STAGE_CONNECT {
		t.Errorf("events = %v; want a connect error", evs)
	}
}

func TestStopTest(t *testing.T) {
	for _, mode := range []gotwampv1.Mode{gotwampv1.Mode_MODE_LIGHT, gotwampv1.Mode_MODE_FULL} {
		t.Run(mode.String(), func(t *testing.T) {
			c := testConfig(t)
			r := start(t, c, Options{})
			defer r.stop(t)
			client := gotwampv1.NewSenderServiceClient(r.conn)
			spec := lightSpec(r.d.LightAddrs()[0], 100_000)
			if mode == gotwampv1.Mode_MODE_FULL {
				spec.Mode, spec.ReceiverPort, spec.ControlPort = mode, nil, uint32(r.d.ControlAddrs()[0].Port())
			}
			stream, err := client.RunTest(t.Context(), &gotwampv1.RunTestRequest{Spec: spec})
			if err != nil {
				t.Fatal(err)
			}
			first, err := stream.Recv()
			if err != nil || first.GetStarted() == nil {
				t.Fatalf("first event = %v, %v", first, err)
			}
			if _, err := stream.Recv(); err != nil { // one packet
				t.Fatal(err)
			}
			if _, err := client.StopTest(t.Context(), &gotwampv1.StopTestRequest{RunId: first.GetRunId()}); err != nil {
				t.Fatalf("StopTest: %v", err)
			}
			evs := collect(t, stream)
			last := evs[len(evs)-1].GetSummary()
			if last == nil || !last.GetAborted() || last.GetSent() == 0 {
				t.Errorf("last event = %v; want the aborted summary", evs[len(evs)-1])
			}
			for _, ev := range evs {
				if ev.GetError() != nil {
					t.Errorf("unexpected error event %v", ev)
				}
			}
			if _, err := client.StopTest(t.Context(), &gotwampv1.StopTestRequest{RunId: first.GetRunId()}); status.Code(err) != codes.NotFound {
				t.Errorf("StopTest after the end = %v, want NotFound", err)
			}
		})
	}
}

func TestRunTestLost(t *testing.T) {
	c := testConfig(t)
	r := start(t, c, Options{})
	defer r.stop(t)
	// Nothing listens on the discard port of the loopback.
	spec := lightSpec(netip.MustParseAddrPort("127.0.0.1:9"), 2)
	spec.Timeout = durationpb.New(50 * time.Millisecond)
	stream, err := gotwampv1.NewSenderServiceClient(r.conn).RunTest(t.Context(), &gotwampv1.RunTestRequest{Spec: spec})
	if err != nil {
		t.Fatal(err)
	}
	evs := collect(t, stream)
	var lost int
	for _, ev := range evs {
		if ev.GetLost() != nil {
			lost++
		}
	}
	if sum := evs[len(evs)-1].GetSummary(); lost != 2 || sum.GetLost() != 2 || sum.GetRtt().GetMedian() != nil {
		t.Errorf("lost events %d, summary %v", lost, sum)
	}
}

func TestRunTestCanceledByShutdown(t *testing.T) {
	c := testConfig(t)
	r := start(t, c, Options{})
	target := r.d.LightAddrs()[0]
	stream, err := gotwampv1.NewSenderServiceClient(r.conn).RunTest(t.Context(), &gotwampv1.RunTestRequest{Spec: lightSpec(target, 100_000)})
	if err != nil {
		t.Fatal(err)
	}
	if ev, err := stream.Recv(); err != nil || ev.GetStarted() == nil {
		t.Fatalf("first event = %v, %v", ev, err)
	}
	begin := time.Now()
	r.stop(t)
	if d := time.Since(begin); d > 5*time.Second {
		t.Errorf("shutdown during a run took %v", d)
	}
	var sawAbort, sawError bool
	for {
		ev, err := stream.Recv()
		if err != nil {
			break
		}
		if s := ev.GetSummary(); s != nil && s.GetAborted() {
			sawAbort = true
		}
		if e := ev.GetError(); e != nil && strings.Contains(e.GetMessage(), "shutting down") {
			sawError = true
		}
	}
	if !sawAbort || !sawError {
		t.Errorf("aborted summary %v, shutdown error %v", sawAbort, sawError)
	}
}

func TestRunTestClientCancel(t *testing.T) {
	c := testConfig(t)
	r := start(t, c, Options{})
	defer r.stop(t)
	ctx, cancel := context.WithCancel(t.Context())
	stream, err := gotwampv1.NewSenderServiceClient(r.conn).RunTest(ctx, &gotwampv1.RunTestRequest{Spec: lightSpec(r.d.LightAddrs()[0], 100_000)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Recv(); err != nil {
		t.Fatal(err)
	}
	cancel()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(r.logs.String(), "ad-hoc test ended") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(r.logs.String(), "aborted=true") {
		t.Errorf("the run did not stop when the client canceled:\n%s", r.logs.String())
	}
}

func TestRunTestRejects(t *testing.T) {
	c := testConfig(t)
	r := start(t, c, Options{})
	defer r.stop(t)
	client := gotwampv1.NewSenderServiceClient(r.conn)
	target := netip.MustParseAddrPort("127.0.0.1:862")
	mod := func(f func(*gotwampv1.TestSpec)) *gotwampv1.TestSpec {
		s := lightSpec(target, 3)
		f(s)
		return s
	}
	cases := []struct {
		name string
		spec *gotwampv1.TestSpec
		code codes.Code
	}{
		{"no spec", nil, codes.InvalidArgument},
		{"count 0", mod(func(s *gotwampv1.TestSpec) { s.Count = proto.Uint32(0) }), codes.InvalidArgument},
		{"count too large", mod(func(s *gotwampv1.TestSpec) { s.Count = proto.Uint32(100_001) }), codes.InvalidArgument},
		{"interval", mod(func(s *gotwampv1.TestSpec) { s.Interval = durationpb.New(time.Microsecond) }), codes.InvalidArgument},
		{"timeout", mod(func(s *gotwampv1.TestSpec) { s.Timeout = durationpb.New(0) }), codes.InvalidArgument},
		{"padding", mod(func(s *gotwampv1.TestSpec) { s.Padding = proto.Uint32(9001) }), codes.InvalidArgument},
		{"dscp", mod(func(s *gotwampv1.TestSpec) { s.Dscp = proto.Uint32(64) }), codes.InvalidArgument},
		{"ttl", mod(func(s *gotwampv1.TestSpec) { s.Ttl = 256 }), codes.InvalidArgument},
		{"padding fill", mod(func(s *gotwampv1.TestSpec) { s.PaddingFill = 9 }), codes.InvalidArgument},
		{"receiver port", mod(func(s *gotwampv1.TestSpec) { s.ReceiverPort = proto.Uint32(70000) }), codes.InvalidArgument},
		{"sender port", mod(func(s *gotwampv1.TestSpec) { s.SenderPort = proto.Uint32(70000) }), codes.InvalidArgument},
		{"port range", mod(func(s *gotwampv1.TestSpec) {
			s.Compat = &gotwampv1.CompatOptions{SenderPortRange: &gotwampv1.PortRange{First: 9, Last: 1}}
		}), codes.InvalidArgument},
		// The daemon has no sender.keys_file here.
		{"security without keys", mod(func(s *gotwampv1.TestSpec) {
			s.Security, s.KeyId = gotwampv1.SecurityMode_SECURITY_MODE_ENCRYPTED, "k"
		}), codes.InvalidArgument},
		{"light with security", mod(func(s *gotwampv1.TestSpec) {
			s.Mode, s.Security = gotwampv1.Mode_MODE_LIGHT, gotwampv1.SecurityMode_SECURITY_MODE_AUTHENTICATED
		}), codes.InvalidArgument},
		{"key id", mod(func(s *gotwampv1.TestSpec) { s.KeyId = strings.Repeat("k", 81) }), codes.InvalidArgument},
		{"no target", mod(func(s *gotwampv1.TestSpec) { s.Target = "" }), codes.InvalidArgument},
		{"bad source", mod(func(s *gotwampv1.TestSpec) { s.SourceAddress = "nope" }), codes.InvalidArgument},
		{"family mismatch", mod(func(s *gotwampv1.TestSpec) { s.SourceAddress = "::1" }), codes.InvalidArgument},
		{"ipv6 only for an ipv4 literal", mod(func(s *gotwampv1.TestSpec) { s.Ipv = gotwampv1.AddressFamily_ADDRESS_FAMILY_IPV6 }), codes.InvalidArgument},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stream, err := client.RunTest(t.Context(), &gotwampv1.RunTestRequest{Spec: tc.spec})
			if err == nil {
				_, err = stream.Recv()
			}
			if status.Code(err) != tc.code {
				t.Errorf("RunTest = %v, want %v", err, tc.code)
			}
		})
	}
}

func TestRunTestSenderDisabled(t *testing.T) {
	c := testConfig(t)
	c.Sender.Enabled = false
	r := start(t, c, Options{})
	defer r.stop(t)
	stream, err := gotwampv1.NewSenderServiceClient(r.conn).RunTest(t.Context(), &gotwampv1.RunTestRequest{Spec: lightSpec(netip.MustParseAddrPort("127.0.0.1:862"), 1)})
	if err == nil {
		_, err = stream.Recv()
	}
	if status.Code(err) != codes.FailedPrecondition {
		t.Errorf("RunTest = %v, want FailedPrecondition", err)
	}
}

// TestStopTestWithStalledClient: a client that stops reading cannot keep
// StopTest from ending the run: the run never waits for the stream.
func TestStopTestWithStalledClient(t *testing.T) {
	t.Parallel()
	c := testConfig(t)
	r := start(t, c, Options{})
	defer r.stop(t)
	client := gotwampv1.NewSenderServiceClient(r.conn)
	spec := lightSpec(r.d.LightAddrs()[0], 100_000)
	spec.Interval = durationpb.New(time.Millisecond)
	stream, err := client.RunTest(t.Context(), &gotwampv1.RunTestRequest{Spec: spec})
	if err != nil {
		t.Fatal(err)
	}
	first, err := stream.Recv()
	if err != nil {
		t.Fatal(err)
	}
	// Read nothing more for a while: the stream's flow control fills up.
	time.Sleep(1500 * time.Millisecond)
	if _, err := client.StopTest(t.Context(), &gotwampv1.StopTestRequest{RunId: first.GetRunId()}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the run to end without the client reading", func() bool {
		return strings.Contains(r.logs.String(), "ad-hoc test ended")
	})
	// Reading again delivers the aborted summary. (Whether per-packet
	// events were dropped depends on the stream's flow-control window;
	// testrun.TestEventQueue covers the dropping.)
	var aborted bool
	for {
		ev, err := stream.Recv()
		if err != nil {
			break
		}
		aborted = aborted || ev.GetSummary().GetAborted()
	}
	if !aborted {
		t.Error("no aborted summary")
	}
}

// TestRunTestDSCPECN: with RFC 7750 on at both ends, the packets and the
// summary report the DSCP the reflector received.
func TestRunTestDSCPECN(t *testing.T) {
	c := testConfig(t)
	c.Reflector.Light.DSCPECNMonitoring = true
	r := start(t, c, Options{})
	defer r.stop(t)
	spec := lightSpec(r.d.LightAddrs()[0], 3)
	spec.Dscp = proto.Uint32(46)
	spec.DscpEcnMonitoring = proto.Bool(true)
	evs := collect(t, mustRunTest(t, gotwampv1.NewSenderServiceClient(r.conn), spec))
	var packets int
	var sum *gotwampv1.RunSummary
	for _, ev := range evs {
		if p := ev.GetPacket(); p != nil {
			packets++
			if p.DscpReflected == nil || p.GetDscpReflected() != 46 || p.EcnReflected == nil || p.GetClockOffsetHint() == nil {
				t.Errorf("packet = %v", p)
			}
		}
		if s := ev.GetSummary(); s != nil {
			sum = s
		}
	}
	d := sum.GetDscpReflected()
	if packets != 3 || d.GetCount() != 3 || d.GetMode() != 46 || d.GetRemarked() != 0 || !sum.GetSpec().GetDscpEcnMonitoring() {
		t.Errorf("%d packets, summary %v", packets, sum)
	}
}

// TestSchedErrorShuttingDown: a daemon shutting down answers Aborted, which
// the CLI does not take for an unreachable daemon (B5).
func TestSchedErrorShuttingDown(t *testing.T) {
	if c := status.Code(schedError("x", schedule.ErrClosed)); c != codes.Aborted {
		t.Errorf("code = %v, want Aborted", c)
	}
}

// TestRunTestShuttingDown: a daemon that shuts down answers Aborted to a
// RunTest, at once also where it still looks the target up, and does not
// charge the client for it (SPEC §9.1).
func TestRunTestShuttingDown(t *testing.T) {
	s, _ := testService(t)
	d, err := newDelegation(config.Delegation{
		Destinations: []string{"192.0.2.0/24"}, LightPorts: []string{"862"}, SenderPorts: []string{"1024-65535"},
		MaxRatePPS: 1000, MaxPackets: 10, MaxDuration: time.Minute, MaxPadding: 100, MaxConcurrent: 1, BudgetPackets: 100, BudgetPeriod: time.Hour,
	}, nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	s.delegation = d
	var stop context.CancelFunc
	s.runCtx, stop = context.WithCancel(t.Context())
	defer stop()
	looking := make(chan struct{}, 1)
	s.runner.tests.Resolve = func(ctx context.Context, _, _ string) ([]netip.Addr, error) {
		looking <- struct{}{}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	spec := lightSpec(netip.MustParseAddrPort("192.0.2.1:862"), 1)
	run := func(ctx context.Context) <-chan error {
		done := make(chan error, 1)
		go func() { done <- s.RunTest(&gotwampv1.RunTestRequest{Spec: spec}, &eventStream{ctx: ctx}) }()
		return done
	}
	want := func(what string, done <-chan error) {
		t.Helper()
		select {
		case err := <-done:
			if status.Code(err) != codes.Aborted {
				t.Errorf("%s: %v, want Aborted", what, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: RunTest waits on", what)
		}
	}
	delegated := metadata.NewIncomingContext(fullAccess(t), metadata.Pairs(accessHeader, "delegated"))

	spec.Target = "slow.example"
	during := run(delegated)
	<-looking
	stop()
	want("a lookup under way", during)
	s.runner.tests.Resolve = nil
	spec.Target = "192.0.2.1"
	want("delegated", run(delegated))
	want("full access", run(fullAccess(t)))
	if got := d.metrics()(); got.Running != 0 || got.BudgetRemaining != 100 || got.Refused["invalid"] != 2 {
		t.Errorf("stats = %+v", got)
	}
}

// TestRecent: the results that GetSession and GetSessionStats take from the
// history are those of the whole of it, however many run errors are between
// the summaries.
func TestRecent(t *testing.T) {
	s, _ := testService(t)
	rnd := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // G404: a test
	for _, errorShare := range []int{0, 50, 99, 100} {
		memory := store.NewMemory(300, 1)
		s.store = memory
		for i := range 500 {
			e := store.Event{Kind: store.EventRunSummary, Session: &store.SessionInfo{Name: "s"}, RunID: strconv.Itoa(i), Summary: &sender.Summary{}}
			if rnd.IntN(100) < errorShare {
				e.Kind, e.Summary, e.Error = store.EventRunError, nil, &store.RunError{}
			}
			memory.Publish(e)
			if i%50 != 7 {
				continue
			}
			summaries := func(events []store.Event) (ids []string) {
				for _, e := range events {
					if e.Kind == store.EventRunSummary {
						ids = append(ids, e.RunID)
					}
				}
				return ids
			}
			all := memory.Recent("s", 0)
			for _, n := range []int{0, 1, 2, 10, 299, 300, 1000, math.MaxInt32} {
				got, want := s.recent("s", n), summaries(all)
				if n > 0 {
					want = want[max(len(want)-n, 0):]
				}
				ids := summaries(got)
				if n > 0 {
					ids = ids[max(len(ids)-n, 0):]
				}
				if !slices.Equal(ids, want) {
					t.Fatalf("%d%% errors, result %d, last %d: summaries %v, want %v", errorShare, i, n, ids, want)
				}
				if len(got) == 0 || got[len(got)-1].RunID != e.RunID {
					t.Fatalf("%d%% errors, last %d: does not end with the latest result", errorShare, n)
				}
			}
		}
	}
	if got := s.recent("unknown", 1); len(got) != 0 {
		t.Errorf("a session without results has %d", len(got))
	}
}

// TestStatsDefaultClient: a client with the default limits of gRPC reads a
// long history in pages, and gets a reason for the refusal without them.
func TestStatsDefaultClient(t *testing.T) {
	slow(t, "the statistics exceed 4 MiB")
	t.Parallel()
	const results = 2400 // of 2.5 KB each, 6 MB
	db, err := sqlite.Open(sqlite.Config{Path: filepath.Join(t.TempDir(), "results.db"), Retention: -1, History: 1, Buffer: results})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	sched := schedule.New(schedule.Config{})
	defer sched.Close()
	for name, s := range map[string]store.Store{"memory": store.NewMemory(results, 1), "sqlite": db} {
		for i := range results {
			e := statsEvent(i)
			e.SID = make([]byte, 2000)
			s.Publish(e)
		}
		ln, err := net.Listen("unix", filepath.Join(t.TempDir(), "api.sock"))
		if err != nil {
			t.Fatal(err)
		}
		srv := grpc.NewServer()
		gotwampv1.RegisterSenderServiceServer(srv, &senderService{store: s, sched: sched})
		go func() { _ = srv.Serve(ln) }()
		defer srv.Stop()
		conn, err := grpc.NewClient("unix://"+ln.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		client := gotwampv1.NewSenderServiceClient(conn)

		req := &gotwampv1.GetSessionStatsRequest{Name: "s", Since: timestamppb.New(statsStart)}
		if _, err := client.GetSessionStats(t.Context(), req); status.Code(err) != codes.ResourceExhausted || !strings.Contains(err.Error(), "page_size") {
			t.Errorf("%s: in one message: %v, want the refusal of gotwampd", name, err)
		}
		req.PageSize = 1000
		read := uint32(0)
		for more := true; more; {
			resp, err := client.GetSessionStats(t.Context(), req)
			if err != nil {
				t.Fatal(err)
			}
			for _, sum := range resp.GetSummaries() {
				if sum.GetSent() != read {
					t.Fatalf("%s: summary %d has sent %d", name, read, sum.GetSent())
				}
				read++
			}
			req.PageToken = resp.GetNextPageToken()
			more = req.PageToken != ""
		}
		if read != results {
			t.Errorf("%s: %d summaries in pages, want %d", name, read, results)
		}
	}
}

// BenchmarkSessionView: the view of a session whose latest run failed, with a
// full history, as ListSessions builds it for each one.
func BenchmarkSessionView(b *testing.B) {
	memory := store.NewMemory(1440, 1)
	for i := range 1440 {
		e := store.Event{Kind: store.EventRunSummary, Session: &store.SessionInfo{Name: "s"}, Summary: &sender.Summary{}}
		if i >= 1430 {
			e.Kind, e.Summary, e.Error = store.EventRunError, nil, &store.RunError{Stage: "connect"}
		}
		memory.Publish(e)
	}
	s := &senderService{store: memory}
	b.ReportAllocs()
	for b.Loop() {
		if v := s.sessionView(schedule.Status{Spec: schedule.SessionSpec{Name: "s"}}); v.GetLastSummary() == nil || v.GetLastError() == nil {
			b.Fatal("no last summary or error")
		}
	}
}

// BenchmarkSessionStats: the last 10 summaries of a full history.
func BenchmarkSessionStats(b *testing.B) {
	memory := store.NewMemory(1440, 1)
	for range 1440 {
		memory.Publish(store.Event{Kind: store.EventRunSummary, Session: &store.SessionInfo{Name: "s"}, Summary: &sender.Summary{}})
	}
	sched := schedule.New(schedule.Config{})
	defer sched.Close()
	s := &senderService{store: memory, sched: sched}
	b.ReportAllocs()
	for b.Loop() {
		resp, err := s.GetSessionStats(b.Context(), &gotwampv1.GetSessionStatsRequest{Name: "s", Last: 10})
		if err != nil || len(resp.GetSummaries()) != 10 {
			b.Fatal(resp, err)
		}
	}
}

// TestLightSocketFailureStage: a Light run whose socket cannot be opened
// fails in the test stage, a local failure, not a protocol error (B6).
func TestLightSocketFailureStage(t *testing.T) {
	busy, err := net.ListenUDP("udp4", &net.UDPAddr{})
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	r := start(t, testConfig(t), Options{})
	defer r.stop(t)
	spec := lightSpec(r.d.LightAddrs()[0], 1)
	spec.SenderPort = proto.Uint32(uint32(busy.LocalAddr().(*net.UDPAddr).Port))
	evs := collect(t, mustRunTest(t, gotwampv1.NewSenderServiceClient(r.conn), spec))
	if len(evs) != 1 || evs[0].GetError().GetStage() != gotwampv1.RunStage_RUN_STAGE_TEST {
		t.Errorf("events = %v, want one error in the test stage", evs)
	}
}
