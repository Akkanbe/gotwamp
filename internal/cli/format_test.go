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
		if line, row := summaryLine(sum), rowNote(&gotwampv1.ComparisonRow{Summary: sum}); !strings.Contains(line, want+")") || !strings.Contains(row, want) {
			t.Errorf("one line %q, comparison %q, want %q", line, row, want)
		}
	}
	good := &gotwampv1.RunSummary{Sent: 7}
	if out := summaryText("x", good) + summaryLine(good); strings.Contains(out, "be sent") {
		t.Errorf("without send errors:\n%s", out)
	}
}

// TestSummaryNoDelay: replies whose timestamps give no delay did arrive.
func TestSummaryNoDelay(t *testing.T) {
	for _, tc := range []struct {
		sum  *gotwampv1.RunSummary
		want string
	}{
		{&gotwampv1.RunSummary{Sent: 5, Received: 5, InvalidRtt: 3, UnsupportedTimestampFormat: 2}, "the timestamps gave no usable delay: 3 with a negative round trip, 2 with an inconsistent format"},
		{&gotwampv1.RunSummary{Sent: 3, Received: 3, UnsupportedTimestampFormat: 3}, "the timestamps gave no usable delay: 3 with an inconsistent format"},
		{&gotwampv1.RunSummary{Sent: 3, Received: 1, Lost: 2, InvalidRtt: 1, RepliesDiscarded: &gotwampv1.RepliesDiscarded{Late: 2}}, "the timestamps gave no usable delay: 1 with a negative round trip"},
		{&gotwampv1.RunSummary{Sent: 3, Lost: 3}, "no replies"},
	} {
		if out := summaryText("x", tc.sum); !strings.Contains(out, "\nrtt      "+tc.want+"\n") {
			t.Errorf("want %q:\n%s", tc.want, out)
		}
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
