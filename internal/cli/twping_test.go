package cli

import (
	"encoding/hex"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// twpingRun is the run that test/golden/twping.py describes.
func twpingRun(t *testing.T) []*gotwampv1.TestEvent {
	t.Helper()
	const (
		unit        = time.Second / 512
		count, lost = 20, 7
	)
	start := time.Unix(1700000000, 0)
	at := func(units int) *timestamppb.Timestamp {
		return timestamppb.New(start.Add(time.Duration(units) * unit))
	}
	delay := func(units int) *durationpb.Duration { return durationpb.New(time.Duration(units) * unit) }
	var evs []*gotwampv1.TestEvent
	packet := func(seq, rseq, fwd, proc, bck int, kind gotwampv1.DuplicateKind) {
		t1 := seq * 64
		p := &gotwampv1.PacketResult{
			Seq: uint32(seq), ReflectorSeq: uint32(rseq),
			T1: at(t1), T2: at(t1 + fwd), T3: at(t1 + fwd + proc), T4: at(t1 + fwd + proc + bck),
			Rtt: delay(fwd + bck), FwdDelay: delay(fwd), RevDelay: delay(bck), ReflectorDelay: delay(proc),
			SenderTtlAtReflector: uint32(250 + seq%2), ReflectorTtlReceived: 251,
			Duplicate: kind != 0, DuplicateKind: kind,
			SenderErrest:    &gotwampv1.ErrorEstimate{Synchronized: true, Scale: 16, Multiplier: 100},
			ReflectorErrest: &gotwampv1.ErrorEstimate{Synchronized: true, Scale: 20, Multiplier: 1},
		}
		if seq == 4 {
			p.ReflectorTtlReceived = 0 // unknown
		}
		evs = append(evs, &gotwampv1.TestEvent{Event: &gotwampv1.TestEvent_Packet{Packet: p}})
	}
	spec := &gotwampv1.TestSpec{
		Target: "192.0.2.10", Mode: gotwampv1.Mode_MODE_FULL, Count: proto.Uint32(count), Interval: delay(64),
		Timeout: durationpb.New(2 * time.Second), Padding: proto.Uint32(27), Dscp: proto.Uint32(46),
	}
	sid, err := hex.DecodeString("00112233445566778899aabbccddeeff")
	if err != nil {
		t.Fatal(err)
	}
	local, remote := &gotwampv1.Endpoint{Address: "192.0.2.1", Port: 50000}, &gotwampv1.Endpoint{Address: "192.0.2.10", Port: 18760}
	evs = append(evs, &gotwampv1.TestEvent{Event: &gotwampv1.TestEvent_Started{Started: &gotwampv1.RunStarted{Spec: spec, Local: local, Remote: remote, Sid: sid}}})
	for seq := range count {
		switch {
		case seq < lost:
			packet(seq, seq, 2+seq%3, 1, 3+seq%2, 0)
		case seq == 11:
			packet(seq, seq-1, 4, 1, -1, 0)
		case seq > lost:
			packet(seq, seq-1, 2+seq%3, 1, 3+seq%2, 0)
		}
	}
	packet(3, 19, 9, 2, 9, gotwampv1.DuplicateKind_DUPLICATE_KIND_FORWARD)
	packet(5, 5, 4, 1, 8, gotwampv1.DuplicateKind_DUPLICATE_KIND_REVERSE)
	return append(evs,
		&gotwampv1.TestEvent{Event: &gotwampv1.TestEvent_Lost{Lost: &gotwampv1.PacketLost{Seq: lost, T1: at(lost * 64)}}},
		&gotwampv1.TestEvent{Event: &gotwampv1.TestEvent_Summary{Summary: &gotwampv1.RunSummary{
			Spec: spec, Local: local, Remote: remote, Sid: sid, StartedAt: at(0),
			Sent: count, Received: count - 1, Lost: 1, DupForward: 1, DupReverse: 1,
		}}})
}

func golden(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("../../test/golden/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// twpingKeys returns the keys of -M output in their order, the tags of the
// histograms included.
func twpingKeys(out string) []string {
	var keys []string
	for line := range strings.Lines(out) {
		if key, _, _ := strings.Cut(strings.TrimSuffix(line, "\n"), "\t"); key != "" {
			keys = append(keys, key)
		}
	}
	return keys
}

// The output of -M and -R is that of twping for the same run, by the format
// strings of its source (test/golden/README.md).
func TestTwpingGolden(t *testing.T) {
	for _, c := range []struct{ golden, flag string }{
		{"twping-machine.txt", "-M"},
		{"twping-machine.txt", "--machine"},
		{"twping-raw.txt", "-R"},
		{"twping-raw.txt", "--raw"},
	} {
		h := newHarness(t)
		h.fake.events = twpingRun(t)
		code, out, errs := h.run(t.Context(), "ping", c.flag, "192.0.2.10")
		if code != ExitOK || errs != "" {
			t.Fatalf("%s: exit %d, stderr %q", c.flag, code, errs)
		}
		want := golden(t, c.golden)
		if got, want := twpingKeys(out), twpingKeys(want); c.flag == "-M" && !slices.Equal(got, want) {
			t.Errorf("keys\n%q, want\n%q", got, want)
		}
		if out != want {
			t.Errorf("%s printed\n%s\nwant\n%s", c.flag, out, want)
		}
	}
}

// A negative round-trip time, after a clock step, counts in the TTLs, in
// MAXERR and in SYNC, but in no delay.
func TestTwpingNegativeRTT(t *testing.T) {
	summary := func(events []*gotwampv1.TestEvent) (delays, ttls string) {
		h := newHarness(t)
		h.fake.events = events
		code, out, errs := h.run(t.Context(), "ping", "-M", "192.0.2.10")
		delays, ttls, ok := strings.Cut(out, "MINTTL_FWD")
		if code != ExitOK || !ok {
			t.Fatalf("exit %d: %s%s", code, out, errs)
		}
		return delays, ttls
	}
	events := twpingRun(t)
	want, ttls := summary(events)
	packet := proto.CloneOf(events[1].GetPacket())
	packet.Rtt, packet.ReflectorDelay = durationpb.New(-5*time.Second), durationpb.New(5*time.Second)
	got, more := summary(slices.Insert(events, 2, &gotwampv1.TestEvent{Event: &gotwampv1.TestEvent_Packet{Packet: packet}}))
	if got != want {
		t.Errorf("with a negative round-trip time\n%s\nwithout\n%s", got, want)
	}
	if more == ttls {
		t.Errorf("its TTLs do not count:\n%s", more)
	}
}

// Go's %.6g is C's %g.
func TestTwpingNumbers(t *testing.T) {
	for v, want := range map[float64]string{
		0: "0", 1: "1", 1.5: "1.5", 100000: "100000", 1e6: "1e+06", 1234567: "1.23457e+06",
		0.0001: "0.0001", 0.00012345678: "0.000123457", 0.00001: "1e-05", 0.0000123456789: "1.23457e-05",
		-0.0000005: "-5e-07", 0.1 + 0.2: "0.3", lostError: "2.32831e-10", 1e100: "1e+100",
	} {
		if got := fmt.Sprintf("%.6g", v); got != want {
			t.Errorf("%v prints %s, want %s", v, got, want)
		}
	}
}

func TestTwpingBuckets(t *testing.T) {
	for d, want := range map[time.Duration]int64{
		0: 0, 1: 1, 100 * time.Microsecond: 1, 100*time.Microsecond + 1: 2,
		-1: -1, -100 * time.Microsecond: -1, -100*time.Microsecond - 1: -2,
	} {
		if got := twpingBucketOf(d); got != want {
			t.Errorf("bucket of %v = %d, want %d", d, got, want)
		}
	}
}

// What the packets do not give is left out, as in twping.
func TestTwpingMachineLeftOut(t *testing.T) {
	run := func(t *testing.T, evs []*gotwampv1.TestEvent) (int, string, string) {
		h := newHarness(t)
		h.fake.events = evs
		return h.run(t.Context(), "ping", "-M", "192.0.2.10")
	}
	summaryOf := func(evs []*gotwampv1.TestEvent) *gotwampv1.RunSummary { return evs[len(evs)-1].GetSummary() }
	has := func(out, line string) bool { return strings.Contains("\n"+out, "\n"+line) }

	t.Run("all lost", func(t *testing.T) {
		all := twpingRun(t)
		evs := []*gotwampv1.TestEvent{all[0], all[len(all)-2], all[len(all)-1]}
		s := summaryOf(evs)
		s.Received, s.Lost, s.DupForward, s.DupReverse = 0, s.GetSent(), 0, 0
		code, out, _ := run(t, evs)
		if code != ExitFailure {
			t.Errorf("exit %d", code)
		}
		for _, key := range []string{"MIN\t", "MEDIAN\t", "MAX\t", "PDV\t", "<BUCKETS>", "<TTLBUCKETS>"} {
			if has(out, key) {
				t.Errorf("%q in\n%s", key, out)
			}
		}
		for _, line := range []string{"SYNC\t0\n", "LOST\t20\n", "MAXERR\t0\n", "MINTTL_FWD\t255\n", "MAXTTL_BCK\t0\n"} {
			if !has(out, line) {
				t.Errorf("no %q in\n%s", line, out)
			}
		}
	})
	t.Run("percentile among the lost", func(t *testing.T) {
		evs := twpingRun(t)
		summaryOf(evs).Sent = 21 // two lost of 21: no 95th percentile
		_, out, _ := run(t, evs)
		if !has(out, "MEDIAN\t") || has(out, "PDV") {
			t.Errorf("want a median and no PDV:\n%s", out)
		}
	})
	t.Run("light, aborted, unsynchronized", func(t *testing.T) {
		evs := twpingRun(t)
		s := summaryOf(evs)
		s.Sid, s.Aborted = nil, true
		evs[3].GetPacket().GetReflectorErrest().Synchronized = false
		_, out, _ := run(t, evs)
		if has(out, "SID") || !has(out, "SESSION_FINISHED\t0\n") || !has(out, "SYNC\t0\n") {
			t.Errorf("printed\n%s", out)
		}
	})
	t.Run("timestamps without a delay", func(t *testing.T) {
		evs := twpingRun(t)
		p := evs[1].GetPacket()
		p.Rtt, p.FwdDelay, p.RevDelay, p.ReflectorDelay = nil, nil, nil, nil
		_, out, _ := run(t, evs)
		if !has(out, "MIN\t0.00585938\n") || !has(out, "\t251\t9\t18\n") {
			t.Errorf("printed\n%s", out)
		}
	})
}

func TestTwpingDropped(t *testing.T) {
	for _, flag := range []string{"-M", "-R"} {
		h := newHarness(t)
		evs := twpingRun(t)
		h.fake.events = slices.Insert(evs, 1, &gotwampv1.TestEvent{Event: &gotwampv1.TestEvent_Dropped{Dropped: &gotwampv1.EventsDropped{Count: 4}}})
		code, _, errs := h.run(t.Context(), "ping", flag, "192.0.2.10")
		if code != ExitOK || !strings.Contains(errs, "4 packets are missing") {
			t.Errorf("%s: exit %d, stderr %q", flag, code, errs)
		}
	}
}

func TestTwpingFlagConflicts(t *testing.T) {
	for _, args := range [][]string{
		{"-M", "-R"},
		{"-M", "--json"},
		{"-R", "--output", "jsonl"},
		{"-R", "-q"},
		{"-M", "--compare", "dscp=0,46"},
		{"-R", "--compare", "dscp=0,46"},
	} {
		h := newHarness(t)
		h.fake.events = twpingRun(t)
		if code, out, errs := h.run(t.Context(), append([]string{"ping", "192.0.2.10"}, args...)...); code != ExitUsage || out != "" || errs == "" {
			t.Errorf("%v: exit %d, stdout %q, stderr %q", args, code, out, errs)
		}
	}
	h := newHarness(t)
	h.fake.events = twpingRun(t)
	if code, out, _ := h.run(t.Context(), "ping", "-M", "-q", "192.0.2.10"); code != ExitOK || out != golden(t, "twping-machine.txt") {
		t.Errorf("-M -q: exit %d\n%s", code, out)
	}
}

// BenchmarkTwpingMachine measures rendering a summary with many distinct
// delay buckets, including the percentile and PDV calculations.
func BenchmarkTwpingMachine(b *testing.B) {
	const count = 4096
	s := newTwpingSummary(nil, nil)
	for i := range int64(count) {
		s.buckets[i] = &[twpingHistograms]uint32{1, 1, 1}
	}
	sum := &gotwampv1.RunSummary{Sent: count, Received: count}
	b.ReportAllocs()
	for b.Loop() {
		_ = s.text(sum)
	}
}
