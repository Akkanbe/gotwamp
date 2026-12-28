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

// TestSummarySendErrors: every summary tells how many packets the host could
// not send, and only then.
func TestSummarySendErrors(t *testing.T) {
	some := &gotwampv1.RunSummary{Sent: 7, SendErrors: 3}
	if out, want := summaryText("x", some), "7 sent, 0 lost (0.000%), 0 dup (fwd 0 / rev 0), 0 reordered, 3 could not be sent\nrtt      no replies\n"; !strings.Contains(out, want) {
		t.Errorf("want %q:\n%s", want, out)
	}
	none := &gotwampv1.RunSummary{SendErrors: 10, Invalid: true}
	if out := summaryText("x", none); !strings.Contains(out, "(invalid: no packet could be sent)") || !strings.Contains(out, "10 could not be sent\nrtt      no packet could be sent\n") {
		t.Errorf("nothing sent:\n%s", out)
	}
	for sum, want := range map[*gotwampv1.RunSummary]string{some: "3 could not be sent", none: "10 could not be sent"} {
		if line, row := summaryLine(sum), rowNote(&gotwampv1.ComparisonRow{Summary: sum}); !strings.Contains(line, "("+want+")") || !strings.Contains(row, want) {
			t.Errorf("one line %q, comparison %q, want %q", line, row, want)
		}
	}
	good := &gotwampv1.RunSummary{Sent: 7}
	if out := summaryText("x", good) + summaryLine(good); strings.Contains(out, "be sent") {
		t.Errorf("without send errors:\n%s", out)
	}
}
