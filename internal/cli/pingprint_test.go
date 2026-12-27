package cli

import (
	"io"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

func TestStartLineAndDSCPNames(t *testing.T) {
	full := &gotwampv1.RunStarted{
		Spec:   &gotwampv1.TestSpec{Target: "2001:db8::10", Mode: gotwampv1.Mode_MODE_FULL, ControlPort: 862, Count: proto.Uint32(100), Interval: durationpb.New(100 * time.Millisecond), Padding: proto.Uint32(27), Dscp: proto.Uint32(34)},
		Local:  &gotwampv1.Endpoint{Address: "2001:db8::1", Port: 50000},
		Remote: &gotwampv1.Endpoint{Address: "2001:db8::10", Port: 51234},
	}
	if got, want := startLine(full), "TWAMP full [2001:db8::10]:862 -> reflector [2001:db8::10]:51234, 100 packets, interval 100ms, padding 27, dscp af41"; got != want {
		t.Errorf("startLine = %q\nwant %q", got, want)
	}
	for v, want := range map[uint32]string{0: "0", 8: "cs1", 46: "ef", 44: "va", 10: "af11", 38: "af43", 56: "cs7", 1: "1", 63: "63", 40: "cs5"} {
		if got := dscpName(v); got != want {
			t.Errorf("dscpName(%d) = %q, want %q", v, got, want)
		}
	}
}

func BenchmarkComparisonPacketLine(b *testing.B) {
	c := &gotwampv1.TestComparison{
		Dimension: gotwampv1.ComparisonDimension_COMPARISON_DIMENSION_DSCP,
		Values:    []uint32{0, 8, 10, 18, 26, 34, 44, 46},
	}
	p := newPingPrinter(io.Discard, "table", false, &gotwampv1.TestSpec{Compare: c}, nil)
	ev := scriptedRun()[1]
	ev.Row = proto.Uint32(3)
	b.ReportAllocs()
	for b.Loop() {
		if err := p.event(ev); err != nil {
			b.Fatal(err)
		}
	}
}

func TestComparisonPrefixes(t *testing.T) {
	c := &gotwampv1.TestComparison{
		Dimension: gotwampv1.ComparisonDimension_COMPARISON_DIMENSION_DSCP,
		Values:    []uint32{0, 34, 46},
	}
	p := newPingPrinter(io.Discard, "table", false, &gotwampv1.TestSpec{Compare: c}, nil)
	for i, want := range []string{"be    ", "af41  ", "ef    "} {
		ev := &gotwampv1.TestEvent{Row: proto.Uint32(uint32(i))}
		if got := p.rowPrefix(ev, true); got != want {
			t.Errorf("row %d: %q, want %q", i, got, want)
		}
	}
	if got := p.rowPrefix(&gotwampv1.TestEvent{Row: proto.Uint32(0)}, false); got != "be: " {
		t.Errorf("error prefix = %q", got)
	}
}

func TestIncompleteComparison(t *testing.T) {
	c := &gotwampv1.TestComparison{Dimension: gotwampv1.ComparisonDimension_COMPARISON_DIMENSION_DSCP, Values: []uint32{0, 46}}
	for _, format := range []string{"table", "json", "jsonl"} {
		p := newPingPrinter(io.Discard, format, false, &gotwampv1.TestSpec{Compare: c}, nil)
		s := &gotwampv1.ComparisonSummary{Spec: &gotwampv1.TestSpec{Compare: c}}
		ev := &gotwampv1.TestEvent{Event: &gotwampv1.TestEvent_Comparison{Comparison: s}}
		if err := p.event(ev); exitCode(err) != ExitProtocol {
			t.Errorf("%s: incomplete results: %v", format, err)
		}
	}
}
