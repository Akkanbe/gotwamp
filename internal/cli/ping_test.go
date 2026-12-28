package cli

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

func dur(d time.Duration) *durationpb.Duration { return durationpb.New(d) }

func delays(lo, median, mean, hi time.Duration) *gotwampv1.DelayStats {
	return &gotwampv1.DelayStats{Min: dur(lo), Median: dur(median), Mean: dur(mean), Max: dur(hi), P95: dur(hi), P99: dur(hi), Stddev: dur(100 * time.Microsecond), Samples: 2}
}

// scriptedRun is a Light run of 3 packets: one reply, one forward duplicate,
// one reordered reply, one lost packet.
//
//declscope:shared // a run of a gotwampd that does not report thresholds
func scriptedRun() []*gotwampv1.TestEvent {
	ev := func(e any) *gotwampv1.TestEvent {
		t := &gotwampv1.TestEvent{RunId: "01RUN"}
		switch v := e.(type) {
		case *gotwampv1.RunStarted:
			t.Event = &gotwampv1.TestEvent_Started{Started: v}
		case *gotwampv1.PacketResult:
			t.Event = &gotwampv1.TestEvent_Packet{Packet: v}
		case *gotwampv1.PacketLost:
			t.Event = &gotwampv1.TestEvent_Lost{Lost: v}
		case *gotwampv1.RunSummary:
			t.Event = &gotwampv1.TestEvent_Summary{Summary: v}
		}
		return t
	}
	packet := func(seq uint32) *gotwampv1.PacketResult {
		return &gotwampv1.PacketResult{
			Seq: seq, Rtt: dur(8120 * time.Microsecond), FwdDelay: dur(4010 * time.Microsecond), RevDelay: dur(4100 * time.Microsecond),
			ReflectorDelay: dur(11 * time.Microsecond), OwdValid: true, SenderTtlAtReflector: 251, ReflectorTtlReceived: 251,
		}
	}
	configured := &gotwampv1.Negotiation{State: gotwampv1.NegotiationState_NEGOTIATION_STATE_CONFIGURED}
	dup := packet(0)
	dup.Duplicate, dup.DuplicateKind = true, gotwampv1.DuplicateKind_DUPLICATE_KIND_FORWARD
	reordered := packet(2)
	reordered.Reordered, reordered.OwdValid = true, false
	return []*gotwampv1.TestEvent{
		ev(&gotwampv1.RunStarted{
			Spec:  &gotwampv1.TestSpec{Target: "192.0.2.10", Mode: gotwampv1.Mode_MODE_LIGHT, Count: proto.Uint32(3), Interval: dur(100 * time.Millisecond), Padding: proto.Uint32(27), Dscp: proto.Uint32(46)},
			Local: &gotwampv1.Endpoint{Address: "192.0.2.1", Port: 50000}, Remote: &gotwampv1.Endpoint{Address: "192.0.2.10", Port: 862},
			StartedAt:   timestamppb.Now(),
			Negotiation: configured,
		}),
		ev(packet(0)),
		ev(dup),
		ev(reordered),
		ev(&gotwampv1.PacketLost{Seq: 1}),
		ev(&gotwampv1.RunSummary{
			Sent: 3, Received: 2, Lost: 1, LossRatio: 1.0 / 3, DupForward: 1, Reordered: 1,
			Rtt:            delays(8120*time.Microsecond, 8200*time.Microsecond, 8210*time.Microsecond, 8300*time.Microsecond),
			FwdDelay:       delays(4010*time.Microsecond, 4050*time.Microsecond, 4050*time.Microsecond, 4520*time.Microsecond),
			RevDelay:       delays(4100*time.Microsecond, 4220*time.Microsecond, 4220*time.Microsecond, 4610*time.Microsecond),
			ReflectorDelay: delays(9*time.Microsecond, 10*time.Microsecond, 10*time.Microsecond, 15*time.Microsecond),
			OwdValid:       true,
			Jitter:         &gotwampv1.JitterStats{IpdvRttMean: dur(40 * time.Microsecond), IpdvRttMax: dur(310 * time.Microsecond), PdvRttP95: dur(490 * time.Microsecond), JitterRfc3550: dur(50 * time.Microsecond)},
			Hops:           &gotwampv1.HopStats{Fwd: proto.Uint32(4), Rev: proto.Uint32(4)},
			Clock:          &gotwampv1.ClockInfo{ReflectorSynced: true, MaxClockError: dur(210 * time.Microsecond), TimestampingMode: gotwampv1.TimestampingMode_TIMESTAMPING_MODE_USERSPACE},
			Negotiation:    configured,
		}),
	}
}

func TestPingTable(t *testing.T) {
	h := newHarness(t)
	h.fake.events = scriptedRun()
	code, out, errs := h.run(t.Context(), "ping", "--light", "192.0.2.10", "-c", "3")
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, errs)
	}
	want := `TWAMP light 192.0.2.1:50000 -> reflector 192.0.2.10:862, 3 packets, interval 100ms, padding 27, dscp ef
seq=0   rtt=8.12ms  fwd=4.01ms  rev=4.10ms  refl=11us  ttl=251/251
seq=0   rtt=8.12ms  fwd=4.01ms  rev=4.10ms  refl=11us  ttl=251/251  DUP (forward)
seq=2   rtt=8.12ms  fwd=4.01ms  rev=4.10ms  refl=11us  ttl=251/251 (unsync)  reordered
seq=1   *LOST*
--- 192.0.2.10 TWAMP statistics ---
3 sent, 1 lost (33.333%), 1 dup (fwd 1 / rev 0), 1 reordered
rtt      min/median/mean/max = 8.12/8.20/8.21/8.30 ms, p95 8.30 ms, stddev 0.10 ms
forward  min/median/max = 4.01/4.05/4.52 ms   (clocks synchronized, max error 0.21 ms)
reverse  min/median/max = 4.10/4.22/4.61 ms
reflector processing min/max = 9/15 us
jitter   ipdv mean 0.04 ms, max 0.31 ms; pdv p95 0.49 ms; rfc3550 0.05 ms
hops     forward 4, reverse 4
features assumed of the reflector, not negotiated: none
timestamps: userspace (sender), reflector synced: yes
`
	if out != want {
		t.Errorf("output:\n%s\nwant:\n%s", out, want)
	}
	// Only the flags given are sent; the rest inherit gotwampd's defaults.
	spec := h.fake.lastSpec()
	if spec.GetMode() != gotwampv1.Mode_MODE_LIGHT || spec.GetCount() != 3 || spec.Padding != nil || spec.Dscp != nil ||
		spec.Interval != nil || spec.ReceiverPort != nil || spec.Compat != nil {
		t.Errorf("spec = %v", spec)
	}
}

func TestPingQuietAndJSON(t *testing.T) {
	h := newHarness(t)
	h.fake.events = scriptedRun()
	_, out, _ := h.run(t.Context(), "ping", "--light", "-q", "192.0.2.10")
	if strings.Contains(out, "seq=") || !strings.Contains(out, "--- 192.0.2.10 TWAMP statistics ---") {
		t.Errorf("quiet output:\n%s", out)
	}

	code, out, _ := h.run(t.Context(), "ping", "--light", "--output", "jsonl", "192.0.2.10")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if code != ExitOK || len(lines) != 6 || !strings.Contains(lines[5], `"summary"`) || !strings.Contains(lines[0], `"run_id":"01RUN"`) {
		t.Errorf("jsonl: %d\n%s", code, out)
	}

	code, out, _ = h.run(t.Context(), "ping", "--light", "--json", "-q", "192.0.2.10")
	var doc struct {
		Events []map[string]any `json:"events"`
	}
	if err := json.Unmarshal([]byte(out), &doc); code != ExitOK || err != nil || len(doc.Events) != 2 {
		t.Errorf("json -q: %d %v\n%s", code, err, out)
	}
}

func TestPingFlags(t *testing.T) {
	h := newHarness(t)
	h.fake.events = scriptedRun()
	code, _, errs := h.run(t.Context(), "ping", "--light", "-6", "-c", "10", "-i", "0.05", "-L", "500ms", "-s", "0",
		"--padding-fill", "zero", "-D", "af41", "--ttl", "64", "-r", "8620", "--sender-port", "50001", "-S", "::1", "-B", "vrf-a",
		"--reflector-sequence", "copy_sender", "--dscp-ecn", "reflector.example")
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, errs)
	}
	s := h.fake.lastSpec()
	ok := s.GetTarget() == "reflector.example" && s.GetIpv() == gotwampv1.AddressFamily_ADDRESS_FAMILY_IPV6 &&
		s.GetCount() == 10 && s.GetInterval().AsDuration() == 50*time.Millisecond && s.GetTimeout().AsDuration() == 500*time.Millisecond &&
		s.Padding != nil && s.GetPadding() == 0 && s.GetPaddingFill() == gotwampv1.PaddingFill_PADDING_FILL_ZERO &&
		s.GetDscp() == 34 && s.GetTtl() == 64 && s.GetReceiverPort() == 8620 && s.GetSenderPort() == 50001 &&
		s.GetSourceAddress() == "::1" && s.GetInterface() == "vrf-a" && s.GetDscpEcnMonitoring() &&
		s.GetCompat().GetReflectorSequence() == gotwampv1.ReflectorSequence_REFLECTOR_SEQUENCE_COPY_SENDER
	if !ok {
		t.Errorf("spec = %v", s)
	}
	if _, _, _ = h.run(t.Context(), "ping", "-Z", "--start-time", "now", "--control-timeout", "3", "x"); !h.fake.lastSpec().GetCompat().GetZeroAddresses() ||
		h.fake.lastSpec().GetCompat().GetStartTime() != gotwampv1.StartTime_START_TIME_NOW || h.fake.lastSpec().GetControlTimeout().AsDuration() != 3*time.Second {
		t.Errorf("flags of TWAMP-Control: %v", h.fake.lastSpec())
	}
	if code, _, errs := h.run(t.Context(), "ping", "--light", "-i", "0.05e", "x"); code != ExitOK ||
		h.fake.lastSpec().GetIntervalDistribution() != gotwampv1.IntervalDistribution_INTERVAL_DISTRIBUTION_EXPONENTIAL {
		t.Errorf("-i 0.05e: exit %d %s, spec %v", code, errs, h.fake.lastSpec())
	}
	// --reflect-octets is the two-octet echo value, in hex too; the length
	// of padding to reflect is --padding-to-reflect.
	if _, out, _ := h.run(t.Context(), "ping", "--help"); !strings.Contains(out, "server must echo in Accept-Session") ||
		!strings.Contains(out, "padding the reflector must return unchanged") {
		t.Errorf("ping --help on Reflect Octets:\n%s", out)
	}
	// Only a given --interface is sent: "" asks for none, whatever the default.
	if _, _, _ = h.run(t.Context(), "ping", "x"); h.fake.lastSpec().Interface != nil {
		t.Errorf("interface sent without -B: %v", h.fake.lastSpec())
	}
	if _, _, _ = h.run(t.Context(), "ping", "--interface", "", "x"); h.fake.lastSpec().Interface == nil || h.fake.lastSpec().GetInterface() != "" {
		t.Errorf("--interface \"\": %v", h.fake.lastSpec())
	}
	// The daemon picks the default padding, which depends on the mode.
	if _, out, _ := h.run(t.Context(), "ping", "--help"); !strings.Contains(out, "padding octets (default 27, or 64 with --security auth or encrypted)\n") {
		t.Errorf("ping --help on the default padding:\n%s", out)
	}
	if _, _, _ = h.run(t.Context(), "ping", "--security", "encrypted", "--key-id", "alice", "x"); h.fake.lastSpec().Padding != nil {
		t.Errorf("padding sent without -s: %v", h.fake.lastSpec())
	}
	if _, _, _ = h.run(t.Context(), "ping", "--reflect-octets", "0xbeef", "x"); h.fake.lastSpec().GetOctetsToReflect() != 0xbeef {
		t.Errorf("--reflect-octets 0xbeef: %v", h.fake.lastSpec())
	}
	if _, _, _ = h.run(t.Context(), "ping", "--isc", "--symmetrical", "--reflect-octets", "8", "--padding-to-reflect", "20", "x"); !slices.Equal(h.fake.lastSpec().GetExtensions(),
		[]gotwampv1.Extension{gotwampv1.Extension_EXTENSION_INDIVIDUAL_SESSION_CONTROL, gotwampv1.Extension_EXTENSION_SYMMETRICAL_SIZE}) ||
		h.fake.lastSpec().GetOctetsToReflect() != 8 || h.fake.lastSpec().GetPaddingToReflect() != 20 {
		t.Errorf("Full extensions: %v", h.fake.lastSpec())
	}
	if _, _, _ = h.run(t.Context(), "ping", "--light", "--stamp", "--ssid", "7", "x"); !h.fake.lastSpec().GetStamp() || h.fake.lastSpec().GetSsid() != 7 {
		t.Errorf("STAMP: %v", h.fake.lastSpec())
	}
	if _, _, _ = h.run(t.Context(), "ping", "--light", "--stamp", "--stamp-tlv", "location,class_of_service", "--stamp-tlv", "direct_measurement", "--stamp-reply-dscp", "ef", "x"); !slices.Equal(h.fake.lastSpec().GetStampTlvs(),
		[]gotwampv1.StampTlv{gotwampv1.StampTlv_STAMP_TLV_LOCATION, gotwampv1.StampTlv_STAMP_TLV_CLASS_OF_SERVICE, gotwampv1.StampTlv_STAMP_TLV_DIRECT_MEASUREMENT}) ||
		h.fake.lastSpec().GetStampReplyDscp() != 46 {
		t.Errorf("STAMP TLVs: %v", h.fake.lastSpec())
	}
	for _, args := range [][]string{{"--stamp-tlv", "hmac"}, {"--stamp-tlv", "extra_padding"}, {"--stamp-reply-dscp", "64"}, {"--full", "--stamp-tlv", "location"}} {
		if code, _, errs := h.run(t.Context(), append([]string{"ping", "x"}, args...)...); code != ExitUsage || !strings.Contains(errs, "--stamp") {
			t.Errorf("ping %q: exit %d: %s", args, code, errs)
		}
	}
	for _, mode := range [][]string{{"ping", "x"}, {"ping", "--light", "--stamp", "x"}} {
		if _, _, _ = h.run(t.Context(), append(mode, "--timestamp-format", "ptpv2")...); h.fake.lastSpec().GetTimestampFormat() != gotwampv1.TimestampFormat_TIMESTAMP_FORMAT_PTPV2 {
			t.Errorf("--timestamp-format ptpv2: %v", h.fake.lastSpec())
		}
	}
	if _, _, _ = h.run(t.Context(), "ping", "--security", "auth", "--key-id", "alice", "x"); h.fake.lastSpec().GetSecurity() != gotwampv1.SecurityMode_SECURITY_MODE_AUTHENTICATED ||
		h.fake.lastSpec().GetKeyId() != "alice" {
		t.Errorf("--security auth --key-id alice: %v", h.fake.lastSpec())
	}
	if _, _, _ = h.run(t.Context(), "ping", "--max-pbkdf2-count", "65536", "x"); h.fake.lastSpec().GetMaxPbkdf2Count() != 65536 {
		t.Errorf("--max-pbkdf2-count 65536: %v", h.fake.lastSpec())
	}
	if _, _, _ = h.run(t.Context(), "ping", "-4", "-p", "8620", "x"); h.fake.lastSpec().GetIpv() != gotwampv1.AddressFamily_ADDRESS_FAMILY_IPV4 ||
		h.fake.lastSpec().GetControlPort() != 8620 {
		t.Errorf("-4 -p 8620: %v", h.fake.lastSpec())
	}
	// Without a flag that gives it, the mode is left to gotwampd.
	for want, modes := range map[gotwampv1.Mode][][]string{
		gotwampv1.Mode_MODE_UNSPECIFIED: {nil, {"--profile", ""}, {"--full=false"}},
		gotwampv1.Mode_MODE_FULL:        {{"--full"}, {"--light=false"}, {"--full", "--light=false"}},
		gotwampv1.Mode_MODE_LIGHT:       {{"--light"}, {"--light", "--full=false"}},
	} {
		for _, args := range modes {
			if code, _, errs := h.run(t.Context(), append([]string{"ping", "x"}, args...)...); code != ExitOK || h.fake.lastSpec().GetMode() != want {
				t.Errorf("%v: exit %d %s, mode %v, want %v", args, code, errs, h.fake.lastSpec().GetMode(), want)
			}
		}
	}

	// STAMP can use the key of a test without TWAMP-Control security.
	if code, _, errs := h.run(t.Context(), "ping", "--light", "--stamp", "--stamp-authenticated", "--security", "unauthenticated", "--key-id", "alice", "x"); code != ExitOK {
		t.Errorf("--security unauthenticated with the key of STAMP: exit %d %s", code, errs)
	}
	if _, _, _ = h.run(t.Context(), "ping", "--receiver-port", "8621", "x"); h.fake.lastSpec().GetReceiverPort() != 8621 {
		t.Errorf("--receiver-port 8621: %v", h.fake.lastSpec())
	}

	// --light --key-id is not among them: whether a Light test uses the key
	// is known once it is resolved (TestSTAMPKey of internal/testrun).
	for _, args := range [][]string{
		{"ping", "-4", "-6", "x"},
		{"ping", "-D", "af99", "x"},
		{"ping", "--padding-fill", "ones", "x"},
		{"ping", "--start-time", "later", "x"},
		{"ping", "-i", "soon", "x"},
		{"ping", "-c", "-1", "x"},
		{"ping", "--light", "-p", "18620", "x"},
		{"ping", "--ttl", "0", "x"},
		{"ping", "-p", "0", "x"},
		{"ping", "--reflector-sequence", "random", "x"},
		{"ping", "--security", "tls", "x"},
		{"ping", "--light", "--security", "encrypted", "x"},
		{"ping", "--light", "--isc", "x"},
		{"ping", "--light", "--reflect-octets", "4", "x"},
		{"ping", "--light", "--full", "x"},
		{"ping", "--full", "--stamp", "x"},
		{"ping", "--full", "--ssid", "3", "x"},
		{"ping", "--light", "--stamp", "--ssid", "70000", "x"},
		{"ping", "--reflect-octets", "70000", "x"},
		{"ping", "--timestamp-format", "ptp", "x"},
		{"ping", "--max-pbkdf2-count", "0", "x"},
		{"ping", "--light", "--max-pbkdf2-count", "65536", "x"},
		{"ping", "-r", "8620", "--receiver-port", "8621", "x"},
		{"ping", "--full", "--security", "unauthenticated", "--key-id", "alice", "x"},
	} {
		if code, _, _ := h.run(t.Context(), args...); code != ExitUsage {
			t.Errorf("%v: exit %d, want %d", args, code, ExitUsage)
		}
	}
}

func TestPingFailures(t *testing.T) {
	h := newHarness(t)
	h.fake.runErr = status.Error(codes.Unimplemented, "TWAMP Full arrives in M3")
	if code, _, errs := h.run(t.Context(), "ping", "192.0.2.10"); code != ExitProtocol || !strings.Contains(errs, "M3") {
		t.Errorf("full: %d %q", code, errs)
	}
	h.fake.runErr = status.Error(codes.InvalidArgument, "cannot resolve target")
	if code, _, _ := h.run(t.Context(), "ping", "--light", "nowhere"); code != ExitUsage {
		t.Errorf("invalid: %d", code)
	}
	h.fake.runErr = status.Error(codes.FailedPrecondition, "the sender role is disabled")
	if code, _, _ := h.run(t.Context(), "ping", "--light", "x"); code != ExitFailure {
		t.Errorf("disabled: %d", code)
	}
	h.fake.runErr = nil

	// Every packet lost: the summary is printed and the exit status is 1.
	h.fake.events = []*gotwampv1.TestEvent{
		{Event: &gotwampv1.TestEvent_Lost{Lost: &gotwampv1.PacketLost{Seq: 0}}},
		{Event: &gotwampv1.TestEvent_Summary{Summary: &gotwampv1.RunSummary{Sent: 1, Lost: 1, LossRatio: 1, Rtt: &gotwampv1.DelayStats{}}}},
	}
	code, out, errs := h.run(t.Context(), "ping", "--light", "x")
	if code != ExitFailure || !strings.Contains(out, "rtt      no replies") || errs != "" {
		t.Errorf("all lost: %d %q %q", code, out, errs)
	}

	// A failure during the run, without a summary.
	h.fake.events = []*gotwampv1.TestEvent{{Event: &gotwampv1.TestEvent_Error{Error: &gotwampv1.RunError{Stage: gotwampv1.RunStage_RUN_STAGE_TEST, Message: "sendmsg: no route"}}}}
	if code, out, _ := h.run(t.Context(), "ping", "--light", "x"); code != ExitFailure || !strings.Contains(out, "error in test: sendmsg: no route") {
		t.Errorf("run error: %d %q", code, out)
	}
	h.fake.events = []*gotwampv1.TestEvent{{Event: &gotwampv1.TestEvent_Error{Error: &gotwampv1.RunError{Stage: gotwampv1.RunStage_RUN_STAGE_REQUEST, Message: "accept-session accept=5", Accept: 5}}}}
	if code, _, _ := h.run(t.Context(), "ping", "x"); code != ExitProtocol {
		t.Errorf("control error: %d", code)
	}
	// A failure inside gotwampd is no protocol error (B6, B16).
	h.fake.events = []*gotwampv1.TestEvent{{Event: &gotwampv1.TestEvent_Error{Error: &gotwampv1.RunError{Stage: gotwampv1.RunStage_RUN_STAGE_INTERNAL, Message: "panic: x"}}}}
	if code, out, _ := h.run(t.Context(), "ping", "x"); code != ExitFailure || !strings.Contains(out, "error in internal") {
		t.Errorf("internal error: %d %q", code, out)
	}
	h.fake.events = nil
	if code, _, errs := h.run(t.Context(), "ping", "--light", "x"); code != ExitFailure || !strings.Contains(errs, "without a summary") {
		t.Errorf("no summary: %d %q", code, errs)
	}
}

func TestPingInterrupted(t *testing.T) {
	h := newHarness(t)
	h.fake.events = scriptedRun()[:3]
	h.fake.block = true
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(200*time.Millisecond, cancel)
	code, out, _ := h.run(ctx, "ping", "--light", "192.0.2.10")
	if code != ExitInterrupted || !strings.Contains(out, "--- 192.0.2.10 TWAMP statistics (interrupted) ---\n2 replies, 0 lost so far") {
		t.Errorf("exit %d:\n%s", code, out)
	}
}

func TestSecondsFlag(t *testing.T) {
	for in, want := range map[string]time.Duration{
		"0.1": 100 * time.Millisecond, "2": 2 * time.Second, "250ms": 250 * time.Millisecond, "1s": time.Second,
		// Not doubles: a truncated product lacks a nanosecond.
		"1.001": 1001 * time.Millisecond, "0.0157": 15700 * time.Microsecond, "-1.001": -1001 * time.Millisecond, "0.0000000004": 0,
	} {
		var s seconds
		if err := s.Set(in); err != nil || time.Duration(s) != want {
			t.Errorf("Set(%q) = %v, %v", in, time.Duration(s), err)
		}
	}
	var s seconds
	if s.Set("x") == nil || s.Type() != "duration" {
		t.Error("bad value accepted")
	}
}

// TestPingStopOnInterrupt: the first interrupt makes gotwampd stop the run,
// whose aborted summary is shown before gotwamp exits with 130.
func TestPingStopOnInterrupt(t *testing.T) {
	h := newHarness(t)
	run := scriptedRun()
	h.fake.events = run[:2]
	aborted := proto.Clone(run[5]).(*gotwampv1.TestEvent)
	aborted.GetSummary().Aborted = true
	h.fake.stopEvents = []*gotwampv1.TestEvent{aborted}
	interrupts := make(chan struct{}, 2)
	time.AfterFunc(200*time.Millisecond, func() { interrupts <- struct{}{} })
	code, out, _ := h.runInterrupted(t.Context(), interrupts, "ping", "--light", "192.0.2.10")
	if code != ExitInterrupted || !strings.Contains(out, "--- 192.0.2.10 TWAMP statistics (aborted) ---") {
		t.Errorf("exit %d:\n%s", code, out)
	}
	if req := h.fake.last("StopTest").(*gotwampv1.StopTestRequest); req.GetRunId() != "01RUN" {
		t.Errorf("StopTest request = %v", req)
	}
}

// TestPingInterruptedFailure: an interrupted ping of which no packet could be
// sent tells the cause in every output, and its exit status stays 130.
func TestPingInterruptedFailure(t *testing.T) {
	failed := &gotwampv1.TestEvent{Event: &gotwampv1.TestEvent_Error{Error: &gotwampv1.RunError{
		Stage: gotwampv1.RunStage_RUN_STAGE_TEST, Message: "no packet could be sent: operation not permitted",
	}}}
	for _, output := range []string{"table", "json", "jsonl"} {
		h := newHarness(t)
		run := scriptedRun()
		h.fake.events = run[:1]
		aborted := proto.Clone(run[5]).(*gotwampv1.TestEvent)
		aborted.GetSummary().Aborted = true
		h.fake.stopEvents = []*gotwampv1.TestEvent{aborted, failed}
		interrupts := make(chan struct{}, 2)
		time.AfterFunc(200*time.Millisecond, func() { interrupts <- struct{}{} })
		code, out, errOut := h.runInterrupted(t.Context(), interrupts, "ping", "--light", "--output", output, "192.0.2.10")
		told := errOut
		if output == "table" {
			told = out
		}
		if code != ExitInterrupted || !strings.Contains(told, "test: no packet could be sent: operation not permitted") {
			t.Errorf("%s: exit %d, stderr %q:\n%s", output, code, errOut, out)
		}
	}
}

// TestPingSecondInterrupt: when the run does not stop, a second interrupt
// gives up on it.
func TestPingSecondInterrupt(t *testing.T) {
	h := newHarness(t)
	h.fake.events = scriptedRun()[:2]
	h.fake.ignoreStop = true
	interrupts := make(chan struct{}, 2)
	time.AfterFunc(200*time.Millisecond, func() { interrupts <- struct{}{} })
	time.AfterFunc(400*time.Millisecond, func() { interrupts <- struct{}{} })
	code, out, _ := h.runInterrupted(t.Context(), interrupts, "ping", "--light", "192.0.2.10")
	if code != ExitInterrupted || !strings.Contains(out, "(interrupted) ---\n1 replies, 0 lost so far") {
		t.Errorf("exit %d:\n%s", code, out)
	}
}

// TestInterruptOtherCommands: commands other than ping stop at once.
func TestInterruptOtherCommands(t *testing.T) {
	h := newHarness(t)
	h.fake.watch = nil
	interrupts := make(chan struct{}, 1)
	interrupts <- struct{}{}
	code, _, _ := h.runInterrupted(t.Context(), interrupts, "watch")
	if code != ExitInterrupted && code != ExitOK {
		t.Errorf("watch interrupted: exit %d", code)
	}
}

// started is a RunStarted whose resolved spec takes run to complete.
func started(count uint32, interval, timeout time.Duration) *gotwampv1.TestEvent {
	return &gotwampv1.TestEvent{RunId: "01RUN", Event: &gotwampv1.TestEvent_Started{Started: &gotwampv1.RunStarted{
		Spec: &gotwampv1.TestSpec{Target: "x", Mode: gotwampv1.Mode_MODE_LIGHT, Count: proto.Uint32(count), Interval: dur(interval), Timeout: dur(timeout)},
	}}}
}

// TestPingDeadlineFromResolvedSpec: the RPC deadline follows the spec
// gotwampd resolved, not the CLI's idea of the defaults (the count and the
// interval may come from sender.defaults).
func TestPingDeadlineFromResolvedSpec(t *testing.T) {
	h := newHarness(t)
	summary := scriptedRun()[5]
	// 2 × --timeout is 200ms; the run of 10 × 50ms + 100ms needs 600ms.
	h.fake.events = []*gotwampv1.TestEvent{started(10, 50*time.Millisecond, 100*time.Millisecond), summary}
	h.fake.pause = 400 * time.Millisecond
	if code, _, errs := h.run(t.Context(), "--rpc-timeout", "100ms", "ping", "--light", "-q", "x"); code != ExitOK {
		t.Errorf("run within its resolved length: exit %d: %s", code, errs)
	}
	// The packets of an exponential schedule take 10 × 50ms on average only.
	exponential := started(10, 50*time.Millisecond, 100*time.Millisecond)
	exponential.GetStarted().GetSpec().IntervalDistribution = gotwampv1.IntervalDistribution_INTERVAL_DISTRIBUTION_EXPONENTIAL
	h.fake.events = []*gotwampv1.TestEvent{exponential, summary}
	h.fake.pause = 900 * time.Millisecond
	if code, _, errs := h.run(t.Context(), "--rpc-timeout", "100ms", "ping", "--light", "-q", "x"); code != ExitOK {
		t.Errorf("exponential run longer than its mean length: exit %d: %s", code, errs)
	}
	// The answer to Start-Sessions may take the control timeout, after the
	// started event.
	full := started(1, time.Millisecond, time.Millisecond)
	full.GetStarted().GetSpec().Mode = gotwampv1.Mode_MODE_FULL
	full.GetStarted().GetSpec().ControlTimeout = dur(5 * time.Second)
	h.fake.events = []*gotwampv1.TestEvent{full, summary}
	h.fake.pause = 400 * time.Millisecond
	if code, _, errs := h.run(t.Context(), "--rpc-timeout", "100ms", "ping", "-q", "x"); code != ExitOK {
		t.Errorf("late Start-Ack within the control timeout: exit %d: %s", code, errs)
	}
	// A run that overstays its resolved length is cut off.
	h.fake.events = []*gotwampv1.TestEvent{started(1, time.Millisecond, time.Millisecond), summary}
	h.fake.pause = time.Second
	code, _, errs := h.run(t.Context(), "--rpc-timeout", "100ms", "ping", "--light", "-q", "x")
	if code != ExitFailure || !strings.Contains(errs, "did not finish the run in time") {
		t.Errorf("overdue run: exit %d: %s", code, errs)
	}
	// Without -c the count is left to gotwampd.
	if s := h.fake.lastSpec(); s.Count != nil {
		t.Errorf("count sent without -c: %v", s.GetCount())
	}
}

// TestPingDropped: packet lines that the reader was too slow for are missing,
// which a warning tells where there would have been lines.
func TestPingDropped(t *testing.T) {
	h := newHarness(t)
	h.fake.events = slices.Insert(scriptedRun(), 1, &gotwampv1.TestEvent{Event: &gotwampv1.TestEvent_Dropped{Dropped: &gotwampv1.EventsDropped{Count: 7}}})
	const warning = "gotwamp: warning: 7 packets are missing in the output: gotwamp was too slow to take them\n"
	for flag, want := range map[string]string{"": warning, "-M": warning, "-R": warning, "-q": "", "--json": ""} {
		code, _, errs := h.run(t.Context(), slices.DeleteFunc([]string{"ping", "--light", flag, "x"}, func(a string) bool { return a == "" })...)
		if code != ExitOK || errs != want {
			t.Errorf("%q: exit %d, %q, want %q", flag, code, errs, want)
		}
	}
}

// TestExtensionOff: --isc=false and --symmetrical=false hold, or are refused.
func TestExtensionOff(t *testing.T) {
	h := newHarness(t)
	const inherits = "a request to gotwampd cannot ask for no extension, and a TWAMP Full test then uses those of sender.defaults"
	for _, tc := range []struct{ flags, errs string }{
		{"--isc=false", "--isc=false: " + inherits},
		{"--symmetrical=false", "--symmetrical=false: " + inherits},
		{"--isc=false --symmetrical=false", "--isc=false: " + inherits},
		{"--isc=false --symmetrical", ""},
		{"--symmetrical=false --isc", ""},
		{"--isc=false --symmetrical --require-extension individual_session_control", "--isc=false excludes --require-extension individual_session_control"},
	} {
		want := ExitOK
		if tc.errs != "" {
			want = ExitUsage
		}
		for _, command := range [][]string{{"ping", "192.0.2.10"}, {"session", "add", "a", "--target", "192.0.2.10"}} {
			h.fake.events = scriptedRun()
			code, _, errs := h.run(t.Context(), append(command, strings.Fields(tc.flags)...)...)
			if code != want || !strings.Contains(errs, tc.errs) {
				t.Errorf("%s %s: exit %d, want %d: %s", command[0], tc.flags, code, want, errs)
			}
		}
	}
	if got := h.fake.lastSpec().GetExtensions(); !slices.Equal(got, []gotwampv1.Extension{gotwampv1.Extension_EXTENSION_INDIVIDUAL_SESSION_CONTROL}) {
		t.Errorf("--symmetrical=false --isc asks for %v", got)
	}
	// The built-in defaults have no extension.
	if code, _, errs := h.run(t.Context(), "ping", "--direct", "--dry-run", "--isc=false", "--symmetrical=false", "192.0.2.10"); code != ExitOK {
		t.Errorf("--direct: exit %d: %s", code, errs)
	}
}

// TestPingControlFailureAfterSummary: a Full run whose control connection
// failed after the summary exits 4 and marks the results invalid.
func TestPingControlFailureAfterSummary(t *testing.T) {
	h := newHarness(t)
	run := scriptedRun()
	invalid := proto.Clone(run[5]).(*gotwampv1.TestEvent)
	invalid.GetSummary().Invalid = true
	h.fake.events = []*gotwampv1.TestEvent{
		run[0], invalid,
		{Event: &gotwampv1.TestEvent_Error{Error: &gotwampv1.RunError{Stage: gotwampv1.RunStage_RUN_STAGE_TEST, Message: "control connection lost"}}},
	}
	code, out, _ := h.run(t.Context(), "ping", "-q", "192.0.2.10")
	if code != ExitProtocol || !strings.Contains(out, "(invalid: the control connection failed)") {
		t.Errorf("invalid summary: exit %d\n%s", code, out)
	}
	h.fake.events = []*gotwampv1.TestEvent{
		run[0], run[5],
		{Event: &gotwampv1.TestEvent_Error{Error: &gotwampv1.RunError{Stage: gotwampv1.RunStage_RUN_STAGE_STOP, Message: "stop-sessions: broken pipe"}}},
	}
	if code, _, _ := h.run(t.Context(), "ping", "-q", "--json", "192.0.2.10"); code != ExitProtocol {
		t.Errorf("stop failure after the summary: exit %d, want %d", code, ExitProtocol)
	}
}

// TestFragmentWarning: test packets over 1472 octets (IPv4) or 1452
// (IPv6) are warned of once the resolved padding is known (B20).
func TestFragmentWarning(t *testing.T) {
	started := func(addr string, padding uint32) *gotwampv1.RunStarted {
		return &gotwampv1.RunStarted{Spec: &gotwampv1.TestSpec{Padding: &padding}, Remote: &gotwampv1.Endpoint{Address: addr}}
	}
	for _, tc := range []struct {
		addr    string
		padding uint32
		warn    bool
	}{
		{"192.0.2.1", 1458, false},
		{"192.0.2.1", 1459, true},
		{"2001:db8::1", 1438, false},
		{"2001:db8::1", 1439, true},
		{"::ffff:192.0.2.1", 1458, false},
	} {
		if got := fragmentWarning(started(tc.addr, tc.padding)); (got != "") != tc.warn {
			t.Errorf("%s padding %d: %q", tc.addr, tc.padding, got)
		}
	}

	// DSCP and ECN Monitoring makes the reply longer than the test packet
	// where the octets to reflect would not fit: 44 + 1431 > 1472.
	long := started("192.0.2.1", 1458)
	long.Spec.DscpEcnMonitoring, long.Spec.PaddingToReflect = proto.Bool(true), proto.Uint32(1431)
	if fragmentWarning(long) == "" {
		t.Error("no warning for a reply of 1475 octets")
	}
	long.Spec.PaddingToReflect = proto.Uint32(1428)
	if got := fragmentWarning(long); got != "" {
		t.Errorf("reply of 1472 octets: %q", got)
	}

	// The header before the padding depends on the mode (SPEC Appendix B).
	yes := proto.Bool(true)
	symmetrical := []gotwampv1.Extension{gotwampv1.Extension_EXTENSION_SYMMETRICAL_SIZE}
	for name, tc := range map[string]struct {
		spec *gotwampv1.TestSpec
		most uint32 // the largest padding without a warning on IPv4
		size string
	}{
		"authenticated":             {&gotwampv1.TestSpec{Security: gotwampv1.SecurityMode_SECURITY_MODE_AUTHENTICATED}, 1424, "1473"},
		"encrypted":                 {&gotwampv1.TestSpec{Security: gotwampv1.SecurityMode_SECURITY_MODE_ENCRYPTED}, 1424, "1473"},
		"mixed":                     {&gotwampv1.TestSpec{Security: gotwampv1.SecurityMode_SECURITY_MODE_MIXED}, 1458, "1473"},
		"symmetrical":               {&gotwampv1.TestSpec{Extensions: symmetrical}, 1431, "up to 1473"},
		"symmetrical authenticated": {&gotwampv1.TestSpec{Extensions: symmetrical, Security: gotwampv1.SecurityMode_SECURITY_MODE_AUTHENTICATED}, 1360, "up to 1473"},
		"symmetrical with DSCP":     {&gotwampv1.TestSpec{Extensions: symmetrical, DscpEcnMonitoring: yes}, 1430, "up to 1473"},
		"DSCP":                      {&gotwampv1.TestSpec{DscpEcnMonitoring: yes}, 1458, "1473"},
		"STAMP":                     {&gotwampv1.TestSpec{Stamp: yes}, 1428, "1473"},
	} {
		s := &gotwampv1.RunStarted{Spec: tc.spec, Remote: &gotwampv1.Endpoint{Address: "192.0.2.1"}}
		tc.spec.Padding = &tc.most
		if got := fragmentWarning(s); got != "" {
			t.Errorf("%s, padding %d: %q", name, tc.most, got)
		}
		tc.spec.Padding = proto.Uint32(tc.most + 1)
		if got := fragmentWarning(s); !strings.HasPrefix(got, "test packets of "+tc.size+" octets exceed 1472") {
			t.Errorf("%s, padding %d: %q", name, tc.most+1, got)
		}
	}
}

// TestDontFragmentWarning: a test packet that dont_fragment keeps whole is said
// to be lost or not sent. A longer reply is still fragmented.
func TestDontFragmentWarning(t *testing.T) {
	spec := &gotwampv1.TestSpec{DontFragment: proto.Bool(true), Padding: proto.Uint32(1459)}
	s := &gotwampv1.RunStarted{Spec: spec, Remote: &gotwampv1.Endpoint{Address: "192.0.2.1"}}
	if got, want := fragmentWarning(s), "test packets of 1473 octets exceed 1472, the largest UDP payload on a 1500-octet path; with dont_fragment they are lost there, or not sent"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
	spec.Padding = proto.Uint32(1458)
	if got := fragmentWarning(s); got != "" {
		t.Errorf("1472 octets: %q", got)
	}
	spec.DscpEcnMonitoring, spec.PaddingToReflect = proto.Bool(true), proto.Uint32(1431)
	if got := fragmentWarning(s); !strings.Contains(got, "unfragmented") {
		t.Errorf("reply of 1475 octets: %q", got)
	}
}

// TestPingFragmentWarning: the warning reaches the standard error.
func TestPingFragmentWarning(t *testing.T) {
	h := newHarness(t)
	h.fake.events = scriptedRun()
	h.fake.events[0].GetStarted().GetSpec().Padding = proto.Uint32(2000)
	if _, _, errs := h.run(t.Context(), "ping", "x"); !strings.Contains(errs, "gotwamp: warning: test packets of 2014 octets exceed 1472") {
		t.Errorf("stderr = %q", errs)
	}
}

// TestRequireExtensionFlag: the flag takes configuration names, more than
// one, and is for Full.
func TestRequireExtensionFlag(t *testing.T) {
	h := newHarness(t)
	h.fake.events = scriptedRun()
	h.run(t.Context(), "ping", "x", "--require-extension", "reflect_octets,symmetrical_size", "--require-extension", "dscp_ecn_monitoring")
	if got := h.fake.lastSpec(); !slices.Equal(got.GetRequireExtensions(), []gotwampv1.Extension{2, 3, 4}) || len(got.GetExtensions()) != 0 {
		t.Errorf("spec = %v", got)
	}
	for _, args := range [][]string{
		{"ping", "x", "--require-extension", "stamp"},
		{"ping", "x", "--require-extension", "unspecified"},
		{"ping", "x", "--light", "--require-extension", "symmetrical_size"},
	} {
		if code, _, errs := h.run(t.Context(), args...); code != ExitUsage || !strings.Contains(errs, "--require-extension") {
			t.Errorf("%v: exit %d, %s", args, code, errs)
		}
	}
}

func TestPingFailureAfterReplies(t *testing.T) {
	h := newHarness(t)
	run := scriptedRun()
	s := run[5].GetSummary()
	s.Aborted = true
	h.fake.events = append(run, &gotwampv1.TestEvent{Event: &gotwampv1.TestEvent_Error{
		Error: &gotwampv1.RunError{Stage: gotwampv1.RunStage_RUN_STAGE_TEST, Message: "read failed"},
	}})
	if code, out, errs := h.run(t.Context(), "ping", "--light", "x"); code != ExitFailure || !strings.Contains(out, "error in test: read failed") || errs != "" {
		t.Errorf("partial results: exit %d, stdout %q, stderr %q", code, out, errs)
	}
	s.Thresholds = &gotwampv1.ThresholdVerdict{Outcome: gotwampv1.ThresholdOutcome_THRESHOLD_OUTCOME_NOT_EVALUATED}
	if code, _, errs := h.run(t.Context(), "ping", "--light", "--json", "x"); code != ExitFailure || !strings.Contains(errs, "test: read failed") {
		t.Errorf("partial results with thresholds: exit %d, stderr %q", code, errs)
	}
}
