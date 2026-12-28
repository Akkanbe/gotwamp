package cli

import (
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// TestSummaryClockNotes: one-way delays that are not valid have the reason on
// both lines (SPEC §10.3), and an error bound that is not known is not shown as
// a number.
func TestSummaryClockNotes(t *testing.T) {
	const (
		ntp   = gotwampv1.TimestampFormat_TIMESTAMP_FORMAT_NTP
		ptpv2 = gotwampv1.TimestampFormat_TIMESTAMP_FORMAT_PTPV2
	)
	synced := func(c *gotwampv1.ClockInfo) *gotwampv1.ClockInfo {
		c.SenderSynced, c.ReflectorSynced = true, true
		return c
	}
	for _, tc := range []struct {
		sum      *gotwampv1.RunSummary
		fwd, rev string
	}{
		{&gotwampv1.RunSummary{OwdValid: true, Clock: synced(&gotwampv1.ClockInfo{MaxClockError: durationpb.New(time.Millisecond)})}, "(clocks synchronized, max error 1.00 ms)", ""},
		// A reply without usable timestamps told no error, the others did.
		{&gotwampv1.RunSummary{OwdValid: true, Clock: synced(&gotwampv1.ClockInfo{MaxClockErrorUnknown: true})}, "(clocks synchronized, max error unknown)", ""},
		{&gotwampv1.RunSummary{Clock: &gotwampv1.ClockInfo{SenderSynced: true, MaxClockErrorUnknown: true}}, "(unsync: clocks not synchronized)", "same"},
		{&gotwampv1.RunSummary{Clock: &gotwampv1.ClockInfo{ReflectorSynced: true}}, "(unsync: clocks not synchronized)", "same"},
		{&gotwampv1.RunSummary{Clock: synced(&gotwampv1.ClockInfo{MaxClockErrorUnknown: true})}, "(not valid: clocks synchronized, max error unknown)", "same"},
		{&gotwampv1.RunSummary{NegativeOwd: 1, Clock: synced(&gotwampv1.ClockInfo{})}, "(not valid: clocks synchronized, but a delay is negative)", "same"},
		// Without the TAI offset of the sender, T2 and T3 in TAI are 37 s ahead,
		// and a sender that writes PTPv2 clears its S bit.
		{&gotwampv1.RunSummary{NegativeOwd: 1, Clock: synced(&gotwampv1.ClockInfo{}), Timestamps: &gotwampv1.TimestampInfo{Sender: ntp, Reflector: ptpv2}}, "(not valid: TAI offset unknown)", "same"},
		{&gotwampv1.RunSummary{NegativeOwd: 1, Clock: &gotwampv1.ClockInfo{ReflectorSynced: true}, Timestamps: &gotwampv1.TimestampInfo{Sender: ptpv2, Reflector: ptpv2}}, "(not valid: TAI offset unknown)", "same"},
		{&gotwampv1.RunSummary{NegativeOwd: 1, Clock: synced(&gotwampv1.ClockInfo{}), Timestamps: &gotwampv1.TimestampInfo{Sender: ntp, Reflector: ptpv2, TaiOffset: durationpb.New(0)}}, "(not valid: clocks synchronized, but a delay is negative)", "same"},
		{&gotwampv1.RunSummary{Clock: &gotwampv1.ClockInfo{}, Timestamps: &gotwampv1.TimestampInfo{Sender: ntp, Reflector: ntp}}, "(unsync: clocks not synchronized)", "same"},
	} {
		if tc.rev == "same" {
			tc.rev = tc.fwd
		}
		tc.sum.Rtt = &gotwampv1.DelayStats{Samples: 1, Min: durationpb.New(time.Millisecond)}
		for _, line := range strings.Split(summaryText("x", tc.sum), "\n") {
			for start, want := range map[string]string{"forward": tc.fwd, "reverse": tc.rev} {
				if got, ok := strings.CutPrefix(line, start+"  min/median/max = -/-/- ms"); strings.HasPrefix(line, start) && (!ok || strings.TrimSpace(got) != want) {
					t.Errorf("%q, want %q", line, want)
				}
			}
		}
	}
}

// TestSummaryHops: a hop count that is not known is not 0.
func TestSummaryHops(t *testing.T) {
	for want, hops := range map[string]*gotwampv1.HopStats{
		"forward unknown, reverse 0":       {Rev: new(uint32(0))},
		"forward 3, reverse unknown":       {Fwd: new(uint32(3))},
		"forward unknown, reverse unknown": nil,
	} {
		s := &gotwampv1.RunSummary{Hops: hops, Rtt: &gotwampv1.DelayStats{Samples: 1}}
		if out := summaryText("x", s); !strings.Contains(out, "\nhops     "+want+"\n") {
			t.Errorf("want %q:\n%s", want, out)
		}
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
