package cli

import (
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// TestSummaryClockNotes: an unsynchronized run marks both one-way delay
// lines (SPEC §10.3), and an unknown error bound is not shown as a number.
func TestSummaryClockNotes(t *testing.T) {
	s := &gotwampv1.RunSummary{
		Sent: 1, Received: 1,
		Rtt:   &gotwampv1.DelayStats{Samples: 1, Min: durationpb.New(time.Millisecond)},
		Clock: &gotwampv1.ClockInfo{MaxClockError: durationpb.New(time.Millisecond)},
	}
	out := summaryText("x", s)
	for _, line := range strings.Split(out, "\n") {
		if (strings.HasPrefix(line, "forward") || strings.HasPrefix(line, "reverse")) && !strings.HasSuffix(line, "(unsync: clocks not synchronized)") {
			t.Errorf("unsync run: %q", line)
		}
	}
	s.OwdValid, s.Clock.MaxClockErrorUnknown = true, true
	if out := summaryText("x", s); !strings.Contains(out, "(clocks synchronized, max error unknown)") || strings.Contains(out, "unsync") {
		t.Errorf("unknown error bound:\n%s", out)
	}
}

// TestSummaryNotesInvalid: a run whose control connection failed after its
// last packet has no other mark in stats.
func TestSummaryNotesInvalid(t *testing.T) {
	s := &gotwampv1.RunSummary{Sent: 5, Received: 5, Rtt: &gotwampv1.DelayStats{Samples: 5, Median: durationpb.New(time.Millisecond)}, Invalid: true}
	if got := summaryLine(s); got != "5/5 received, loss 0.000%, rtt median 1.00 ms (invalid)" {
		t.Error(got)
	}
	s.Aborted = true
	if got := summaryLine(s); !strings.HasSuffix(got, " (invalid; aborted)") {
		t.Error(got)
	}
}
