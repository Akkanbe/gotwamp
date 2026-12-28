package testrun

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/schedule"
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
	"github.com/Akkanbe/gotwamp/internal/twamp/errest"
	"github.com/Akkanbe/gotwamp/internal/twamp/ntptime"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// comparePath is a network in memory with a TWAMP Light reflector at its end.
// It runs inside a synctest bubble.
type comparePath struct {
	// fate tells whether a packet of a DSCP and length is lost, and its
	// round-trip time; nil answers all in 10 ms.
	fate func(dscp, length int, seq uint32) (lost bool, rtt time.Duration)
	// replyTOS is the TOS of the replies, that of the packet if negative.
	replyTOS int
	// listen is asked before the n-th socket is opened, from 1.
	listen func(n int) error
	// broken makes the sockets of a DSCP fail when they are read after a
	// while.
	broken map[int]time.Duration
	// mtu is that of the interface: a longer packet is refused when the test
	// forbids to fragment it. 0 sets no limit.
	mtu int
	// refused are the DSCPs that a packet filter lets no packet out of.
	refused []int

	mu      sync.Mutex
	sockets int
	sent    []compareSent
}

type compareSent struct {
	at           time.Time
	dscp, length int
	port         uint16
	seq          uint32
}

func (p *comparePath) runner() *Runner {
	return &Runner{
		Clock: func() (bool, time.Duration) { return true, time.Microsecond },
		Listen: func(_ string, local netip.AddrPort, o tstamp.Options, _ netip.Addr) (tstamp.Conn, error) {
			p.mu.Lock()
			p.sockets++
			n := p.sockets
			p.mu.Unlock()
			if p.listen != nil {
				if err := p.listen(n); err != nil {
					return nil, err
				}
			}
			c := &compareConn{path: p, tos: o.TOS, whole: o.DontFragment, local: local, in: make(chan compareReply, 1024), wake: make(chan struct{}, 1)}
			if d, ok := p.broken[o.TOS>>2]; ok {
				c.breaks = time.Now().Add(d)
			}
			return c, nil
		},
	}
}

type compareReply struct {
	b   []byte
	tos int
}

type compareConn struct {
	path   *comparePath
	tos    int
	whole  bool // DontFragment
	local  netip.AddrPort
	breaks time.Time
	in     chan compareReply
	wake   chan struct{}

	mu       sync.Mutex
	deadline time.Time
}

var compareReflector = netip.MustParseAddrPort("192.0.2.10:862")

func (c *compareConn) WriteTo(b []byte, _ netip.AddrPort, _ int) (time.Time, error) {
	now := time.Now()
	if c.whole && c.path.mtu > 0 && 20+8+len(b) > c.path.mtu {
		return now, syscall.EMSGSIZE
	}
	if slices.Contains(c.path.refused, c.tos>>2) {
		return now, syscall.EPERM
	}
	var pkt wire.SenderPacket
	if err := pkt.Decode(b); err != nil {
		return now, err
	}
	c.path.mu.Lock()
	c.path.sent = append(c.path.sent, compareSent{at: now, dscp: c.tos >> 2, length: len(b), port: c.local.Port(), seq: pkt.Seq})
	c.path.mu.Unlock()
	rtt := 10 * time.Millisecond
	if c.path.fate != nil {
		lost, d := c.path.fate(c.tos>>2, len(b), pkt.Seq)
		if lost {
			return now, nil
		}
		rtt = cmp.Or(d, rtt)
	}
	reply := make([]byte, max(len(b), wire.ReflectorHeaderSize))
	copy(reply, b)
	at := ntptime.FromTime(now.Add(rtt / 2))
	r := wire.ReflectorPacket{Seq: pkt.Seq, Timestamp: at, ReceiveTimestamp: at, ErrorEstimate: errest.Compute(time.Microsecond, true), SenderTTL: 250}
	n, err := r.Reflect(reply, len(b))
	if err != nil {
		return now, err
	}
	tos := c.path.replyTOS
	if tos < 0 {
		tos = c.tos
	}
	time.AfterFunc(rtt, func() { c.in <- compareReply{reply[:n], tos} })
	return now, nil
}

func (c *compareConn) ReadFrom(b []byte) (int, netip.AddrPort, tstamp.RxMeta, error) {
	for {
		c.mu.Lock()
		deadline := c.deadline
		c.mu.Unlock()
		if !c.breaks.IsZero() && !time.Now().Before(c.breaks) {
			return 0, netip.AddrPort{}, tstamp.RxMeta{}, errors.New("network is down")
		}
		if !deadline.IsZero() && time.Until(deadline) <= 0 {
			return 0, netip.AddrPort{}, tstamp.RxMeta{}, os.ErrDeadlineExceeded
		}
		wait := time.Hour
		if !deadline.IsZero() {
			wait = time.Until(deadline)
		}
		t := time.NewTimer(wait)
		select {
		case r := <-c.in:
			t.Stop()
			return copy(b, r.b), compareReflector, tstamp.RxMeta{At: time.Now(), TTL: 250, TOS: r.tos}, nil
		case <-t.C:
		case <-c.wake:
			t.Stop()
		}
	}
}

func (c *compareConn) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	c.deadline = t
	c.mu.Unlock()
	select {
	case c.wake <- struct{}{}:
	default:
	}
	return nil
}

// RefusingMTU implements tstamp.MTUReporter.
func (c *compareConn) RefusingMTU(netip.AddrPort, netip.Addr, int, int) (int, error) {
	return c.path.mtu, nil
}

func (c *compareConn) LocalAddr() netip.AddrPort { return c.local }
func (*compareConn) Mode() tstamp.Mode           { return tstamp.ModeUserspace }
func (*compareConn) Close() error                { return nil }

// compareSpec is a Light comparison of 192.0.2.10: 10 packets, 20 ms apart.
func compareSpec(dimension gotwampv1.ComparisonDimension, values ...uint32) *gotwampv1.TestSpec {
	return &gotwampv1.TestSpec{
		Target: "192.0.2.10", SourceAddress: "192.0.2.1", Mode: gotwampv1.Mode_MODE_LIGHT, Count: proto.Uint32(10),
		Interval: durationpb.New(20 * time.Millisecond), Timeout: durationpb.New(time.Second),
		Compare: &gotwampv1.TestComparison{Dimension: dimension, Values: values},
	}
}

func byDSCP(values ...uint32) *gotwampv1.TestSpec {
	return compareSpec(gotwampv1.ComparisonDimension_COMPARISON_DIMENSION_DSCP, values...)
}

// compared runs the comparison spec over p and returns its events and what
// Run returned.
func compared(ctx context.Context, t *testing.T, p *comparePath, spec *gotwampv1.TestSpec) ([]*gotwampv1.TestEvent, sender.Summary, error) {
	t.Helper()
	a, err := NewAdHoc(config.Default(), nil, spec)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range a.rows.rows {
		r.plan.Test.SpinBefore = -1 // a spinning goroutine never lets synctest time advance
	}
	r := p.runner()
	if err := a.ResolveTarget(ctx, r); err != nil {
		t.Fatal(err)
	}
	sum, runErr := a.Run(ctx, r)
	a.End(runErr)
	var evs []*gotwampv1.TestEvent
	if err := a.Deliver(func(ev *gotwampv1.TestEvent) error {
		if ev.GetRunId() != a.ID {
			t.Errorf("run ID %q, want %q", ev.GetRunId(), a.ID)
		}
		evs = append(evs, ev)
		return nil
	}, func() {}); err != nil {
		t.Fatal(err)
	}
	return evs, sum, runErr
}

// TestComparisonSchedule: the rows take turns on one schedule, that of a test
// with the count and interval of the whole, and none starts before the last
// one is ready.
func TestComparisonSchedule(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		begin := time.Now()
		p := &comparePath{replyTOS: -1, listen: func(n int) error { time.Sleep(time.Duration(n) * time.Second); return nil }}
		evs, sum, err := compared(t.Context(), t, p, byDSCP(0, 34, 46))
		if err != nil || sum.Sent != 10 || sum.Received != 10 {
			t.Fatalf("%+v, %v", sum, err)
		}
		dscps := []int{0, 34, 46}
		ports := map[uint16]bool{}
		for k, s := range p.sent {
			want := begin.Add(3*time.Second + startLead + time.Duration(k)*20*time.Millisecond)
			if s.dscp != dscps[k%3] || s.seq != uint32(k/3) || !s.at.Equal(want) {
				t.Errorf("packet %d is %d of DSCP %d at %v, want %d of %d at %v", k, s.seq, s.dscp, s.at.Sub(begin), k/3, dscps[k%3], want.Sub(begin))
			}
			ports[s.port] = true
		}
		if len(p.sent) != 10 || len(ports) != 3 {
			t.Errorf("%d packets from %d ports, want 10 from 3", len(p.sent), len(ports))
		}

		var started, packets [3]int
		for _, ev := range evs[:len(evs)-1] {
			switch {
			case ev.Row == nil:
				t.Fatalf("no row in %v", ev)
			case ev.GetStarted() != nil:
				started[ev.GetRow()]++
				s := ev.GetStarted().GetSpec()
				if s.GetDscp() != uint32(dscps[ev.GetRow()]) || s.GetInterval().AsDuration() != 60*time.Millisecond || s.Compare != nil {
					t.Errorf("row %d started as %v", ev.GetRow(), s)
				}
			case ev.GetPacket() != nil:
				packets[ev.GetRow()]++
			}
		}
		last := evs[len(evs)-1]
		c := last.GetComparison()
		if started != [3]int{1, 1, 1} || packets != [3]int{4, 3, 3} || c == nil || last.Row != nil {
			t.Fatalf("%v started, %v packets, at the end %v", started, packets, last)
		}
		if c.GetSent() != 10 || c.GetReceived() != 10 || c.GetAborted() || c.Outcome != nil || len(c.GetRows()) != 3 {
			t.Errorf("comparison %v", c)
		}
		for i, r := range c.GetRows() {
			d := r.GetDscpReceived()
			if r.GetValue() != uint32(dscps[i]) || r.GetSummary().GetReceived() != uint32(packets[i]) || r.Error != nil || r.GetSummary().Thresholds != nil ||
				d.GetMode() != r.GetValue() || d.GetCount() != uint64(packets[i]) || d.GetOther() != 0 {
				t.Errorf("row %d: %v", i, r)
			}
		}
	})
}

// TestComparisonExponential: the rows are Poisson streams with the interval
// of their share, from one start.
func TestComparisonExponential(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		spec := compareSpec(gotwampv1.ComparisonDimension_COMPARISON_DIMENSION_PADDING, 0, 1000)
		spec.IntervalDistribution = gotwampv1.IntervalDistribution_INTERVAL_DISTRIBUTION_EXPONENTIAL
		spec.Count = proto.Uint32(4001)
		begin := time.Now()
		p := &comparePath{}
		if _, sum, err := compared(t.Context(), t, p, spec); err != nil || sum.Sent != 4001 {
			t.Fatalf("%+v, %v", sum, err)
		}
		counts, ends := map[int]int{}, map[int]time.Time{}
		for _, s := range p.sent {
			counts[s.length]++
			ends[s.length] = s.at
		}
		if want := map[int]int{14: 2001, 1014: 2000}; fmt.Sprint(counts) != fmt.Sprint(want) {
			t.Errorf("packets by length: %v, want %v", counts, want)
		}
		// 2000 deviates with a mean of 40 ms: 80 s, with a standard
		// deviation of 1.8 s.
		for length, end := range ends {
			if d := end.Sub(begin); d < 70*time.Second || d > 90*time.Second {
				t.Errorf("%d octets: sent for %v", length, d)
			}
		}
	})
}

// comparisonText is the outcome of a comparison and of each condition by row.
func comparisonText(c *gotwampv1.ComparisonSummary) string {
	short := func(o fmt.Stringer) string {
		return strings.TrimPrefix(strings.TrimPrefix(o.String(), "THRESHOLD_OUTCOME_"), "QUALITY_REASON_")
	}
	text := short(c.GetOutcome())
	for _, r := range c.GetRows() {
		text += fmt.Sprintf("; %d", r.GetValue())
		for _, t := range r.GetSummary().GetThresholds().GetConditions() {
			text += " " + t.GetCondition() + ":" + short(t.GetOutcome())
			for _, q := range t.GetReasons() {
				text += "," + short(q)
			}
			if t.Value != nil {
				text += fmt.Sprintf("=%.3g", t.GetValue())
			}
			if t.Baseline != nil {
				text += fmt.Sprintf("-%.3g", t.GetBaseline())
			}
		}
	}
	return text
}

// TestComparisonVerdict: each row is judged by itself and against the first
// one. One that lacks samples is not evaluated, whatever the others do.
func TestComparisonVerdict(t *testing.T) {
	const thresholds = "loss>50%,rtt.p95>baseline+5ms"
	slow := func(slow, silent, thin int) func(int, int, uint32) (bool, time.Duration) {
		return func(dscp, _ int, seq uint32) (bool, time.Duration) {
			rtt := 10 * time.Millisecond
			if dscp == slow {
				rtt = 30 * time.Millisecond
			}
			return dscp == silent || dscp == thin && seq > 1, rtt
		}
	}
	for _, tc := range []struct {
		name string
		fate func(int, int, uint32) (bool, time.Duration)
		want string
	}{
		{"all alike", nil, "PASSED; 0 loss>50%:PASSED=0; 34 loss>50%:PASSED=0 rtt.p95>baseline+5ms:PASSED=0-0.01; 46 loss>50%:PASSED=0 rtt.p95>baseline+5ms:PASSED=0-0.01"},
		{
			"one breaches, another lacks samples", slow(34, -1, 46),
			"BREACHED; 0 loss>50%:PASSED=0; 34 loss>50%:PASSED=0 rtt.p95>baseline+5ms:BREACHED=0.02-0.01; 46 loss>50%:PASSED=0.5 rtt.p95>baseline+5ms:NOT_EVALUATED,TOO_FEW_SAMPLES-0.01",
		},
		{
			"one lacks samples", slow(-1, -1, 46),
			"NOT_EVALUATED; 0 loss>50%:PASSED=0; 34 loss>50%:PASSED=0 rtt.p95>baseline+5ms:PASSED=0-0.01; 46 loss>50%:PASSED=0.5 rtt.p95>baseline+5ms:NOT_EVALUATED,TOO_FEW_SAMPLES-0.01",
		},
		{
			"the baseline has no replies", slow(-1, 0, -1),
			"BREACHED; 0 loss>50%:BREACHED=1; 34 loss>50%:PASSED=0 rtt.p95>baseline+5ms:NOT_EVALUATED,BASELINE_UNUSABLE; 46 loss>50%:PASSED=0 rtt.p95>baseline+5ms:NOT_EVALUATED,BASELINE_UNUSABLE",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				spec := byDSCP(0, 34, 46)
				spec.Count, spec.Thresholds, spec.MinSamples = proto.Uint32(12), proto.String(thresholds), proto.Uint32(3)
				evs, _, err := compared(t.Context(), t, &comparePath{fate: tc.fate}, spec)
				if err != nil {
					t.Fatal(err)
				}
				c := evs[len(evs)-1].GetComparison()
				if got := comparisonText(c); got != tc.want {
					t.Errorf("got  %s\nwant %s", got, tc.want)
				}
				for _, r := range c.GetRows() {
					if q := r.GetSummary().GetQuality().GetRtt(); q.GetUsable() != (r.GetSummary().GetReceived() >= 3) {
						t.Errorf("DSCP %d: quality %v", r.GetValue(), q)
					}
				}
			})
		})
	}
}

// TestComparisonDontFragment: with dont_fragment, a size that the path drops
// is lost, one that the host refuses is lost and counted as not sent, and the
// sizes below are not affected. Without it nothing is refused.
func TestComparisonDontFragment(t *testing.T) {
	for _, tc := range []struct {
		dontFragment bool
		want         string
		notSent, mtu uint32
	}{
		{true, "BREACHED; 0; 1000 loss>baseline+1%:PASSED=0-0; 1400 loss>baseline+1%:BREACHED=1-0; 1459 loss>baseline+1%:BREACHED=1-0", 3, 1500},
		{false, "BREACHED; 0; 1000 loss>baseline+1%:PASSED=0-0; 1400 loss>baseline+1%:BREACHED=1-0; 1459 loss>baseline+1%:PASSED=0-0", 0, 0},
	} {
		synctest.Test(t, func(t *testing.T) {
			p := &comparePath{mtu: 1500, fate: func(_, length int, _ uint32) (bool, time.Duration) { return length == 1414, 0 }}
			spec := compareSpec(gotwampv1.ComparisonDimension_COMPARISON_DIMENSION_PADDING, 0, 1000, 1400, 1459)
			spec.Count, spec.Thresholds, spec.DontFragment = proto.Uint32(12), proto.String("loss>baseline+1%"), proto.Bool(tc.dontFragment)
			evs, sum, err := compared(t.Context(), t, p, spec)
			if err != nil || sum.Sent != 12 {
				t.Fatalf("%+v, %v", sum, err)
			}
			c := evs[len(evs)-1].GetComparison()
			if got := comparisonText(c); got != tc.want {
				t.Errorf("dont_fragment %v:\n%s\nwant\n%s", tc.dontFragment, got, tc.want)
			}
			for i, r := range c.GetRows() {
				want := [2]uint32{}
				if i == 3 {
					want = [2]uint32{tc.notSent, tc.mtu}
				}
				if s := r.GetSummary(); s.GetSent() != 3 || [2]uint32{s.GetNotSentTooLarge(), s.GetNotSentMtu()} != want {
					t.Errorf("dont_fragment %v: row %d: %v", tc.dontFragment, i, s)
				}
			}
		})
	}
}

// TestComparisonOnlyRelative: the baseline has no verdict when every condition
// is relative to it, and the comparison has one all the same.
func TestComparisonOnlyRelative(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		spec := byDSCP(0, 46)
		spec.Thresholds = proto.String("loss > baseline + 0%")
		evs, _, _ := compared(t.Context(), t, &comparePath{}, spec)
		c := evs[len(evs)-1].GetComparison()
		if got, want := comparisonText(c), "PASSED; 0; 46 loss>baseline+0%:PASSED=0-0"; got != want || c.GetRows()[0].GetSummary().Thresholds != nil {
			t.Errorf("got %s, want %s", got, want)
		}
	})
}

// TestComparisonSetupFails: when one row cannot be set up, no row sends a
// packet, and the error names the row.
func TestComparisonSetupFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		noSocket := errors.New("no socket")
		p := &comparePath{listen: func(n int) error {
			if n == 3 {
				time.Sleep(time.Second) // the others wait by then
				return noSocket
			}
			return nil
		}}
		evs, sum, err := compared(t.Context(), t, p, byDSCP(0, 34, 46))
		if !errors.Is(err, noSocket) || sum.Sent != 0 || len(p.sent) != 0 {
			t.Errorf("%+v, %v, %d packets", sum, err, len(p.sent))
		}
		last := evs[len(evs)-1]
		if e := last.GetError(); e.GetStage() != gotwampv1.RunStage_RUN_STAGE_TEST || e.GetMessage() != "no socket" || last.Row == nil {
			t.Errorf("last event %v", last)
		}
		for _, ev := range evs[:len(evs)-1] {
			if ev.GetStarted() == nil || ev.GetRow() == last.GetRow() {
				t.Errorf("event %v", ev)
			}
		}
	})
}

// TestComparisonPanics: a panic outside the rows, here while their control
// connection is set up, fails the test and not the process (SPEC §12.2).
func TestComparisonPanics(t *testing.T) {
	spec := byDSCP(0, 46)
	spec.Mode = gotwampv1.Mode_MODE_FULL
	a, err := NewAdHoc(config.Default(), nil, spec)
	if err != nil {
		t.Fatal(err)
	}
	a.rows.rows[0].plan.fc.Dial = func(context.Context, netip.Addr, netip.AddrPort) (net.Conn, error) { panic("boom") }
	r := &Runner{}
	if err := a.ResolveTarget(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	_, err = a.Run(t.Context(), r)
	if se, ok := errors.AsType[*schedule.StageError](err); !ok || se.Stage != "internal" || !strings.Contains(err.Error(), "boom") {
		t.Errorf("err = %v", err)
	}
}

// TestComparisonRowFails: a row that fails during the run leaves the others
// running, and the test fails after their results.
func TestComparisonRowFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		spec := byDSCP(0, 34, 46)
		spec.Thresholds = proto.String("loss>50%")
		evs, sum, err := compared(t.Context(), t, &comparePath{broken: map[int]time.Duration{34: 100 * time.Millisecond}}, spec)
		if err == nil || !sum.Aborted {
			t.Fatalf("%+v, %v", sum, err)
		}
		last, c := evs[len(evs)-1], evs[len(evs)-2].GetComparison()
		if last.GetError() == nil || last.GetRow() != 1 || !strings.Contains(last.GetError().GetMessage(), "network is down") || len(c.GetRows()) != 3 {
			t.Fatalf("at the end %v and %v", c, last)
		}
		for i, r := range c.GetRows() {
			if failed := i == 1; (r.Error != nil) != failed || r.GetSummary().GetAborted() != failed || !failed && r.GetSummary().GetLost() != 0 {
				t.Errorf("row %d: %v", i, r)
			}
		}
		if got, want := comparisonText(c), "NOT_EVALUATED; 0 loss>50%:PASSED=0; 34 loss>50%:NOT_EVALUATED,ABORTED_RUN; 46 loss>50%:PASSED=0"; got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	})
}

// TestComparisonCanceled: a comparison that is stopped ends every row, with
// their results so far, and one that is stopped before it starts sends
// nothing.
func TestComparisonCanceled(t *testing.T) {
	for name, tc := range map[string]struct {
		after  time.Duration
		listen func(int) error
		sent   uint32
	}{
		"during the run": {after: startLead + 90*time.Millisecond, sent: 5},
		"before it":      {after: 500 * time.Millisecond, listen: func(n int) error { time.Sleep(time.Duration(n-1) * time.Second); return nil }},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeoutCause(t.Context(), tc.after, context.Canceled)
				defer cancel()
				p := &comparePath{listen: tc.listen}
				evs, sum, err := compared(ctx, t, p, byDSCP(0, 46))
				if !errors.Is(err, context.Canceled) || len(p.sent) != int(tc.sent) || sum.Aborted != (tc.sent > 0) {
					t.Fatalf("%+v, %v, %d packets", sum, err, len(p.sent))
				}
				for _, ev := range evs {
					if ev.GetError() != nil {
						t.Errorf("event %v", ev)
					}
				}
				c := evs[len(evs)-1].GetComparison()
				if (c != nil) != (tc.sent > 0) || c.GetSent() != tc.sent || c.GetAborted() != (tc.sent > 0) {
					t.Errorf("comparison %v", c)
				}
			})
		})
	}
}

// TestComparisonStoppedNothingSent: the row whose packets the host refuses has
// the cause when the comparison is stopped, and so has the end of the test,
// whichever row it is.
func TestComparisonStoppedNothingSent(t *testing.T) {
	for i, refused := range []int{0, 46} {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithTimeoutCause(t.Context(), startLead+90*time.Millisecond, context.Canceled)
			defer cancel()
			evs, _, err := compared(ctx, t, &comparePath{refused: []int{refused}}, byDSCP(0, 46))
			if !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			last, c := evs[len(evs)-1], evs[len(evs)-2].GetComparison()
			if last.GetRow() != uint32(i) || !strings.Contains(last.GetError().GetMessage(), "operation not permitted") || !c.GetAborted() {
				t.Errorf("DSCP %d: at the end %v and %v", refused, c, last)
			}
			for j, r := range c.GetRows() {
				if (r.Error != nil) != (i == j) {
					t.Errorf("DSCP %d: row %d: %v", refused, j, r.GetError())
				}
			}
		})
	}
}

// TestStartGateBroken: a row that gave up while it waited keeps the others
// from starting, also when they are all ready later.
func TestStartGateBroken(t *testing.T) {
	g := &startGate{missing: 2, open: make(chan struct{})}
	gone := errors.New("control connection lost")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(gone)
	if _, err := g.wait(ctx); !errors.Is(err, gone) {
		t.Errorf("wait = %v, want %v", err, gone)
	}
	if _, err := g.wait(ctx); !errors.Is(err, gone) || g.passed() {
		t.Errorf("wait = %v, passed %v", err, g.passed())
	}
}

// TestComparisonRefused: what makes a comparison invalid is found before
// anything is sent.
func TestComparisonRefused(t *testing.T) {
	const padding = gotwampv1.ComparisonDimension_COMPARISON_DIMENSION_PADDING
	mod := func(s *gotwampv1.TestSpec, f func(*gotwampv1.TestSpec)) *gotwampv1.TestSpec { f(s); return s }
	for _, tc := range []struct {
		name string
		spec *gotwampv1.TestSpec
		want string
	}{
		{"no dimension", compareSpec(0, 1, 2), "dimension is required"},
		{"unknown dimension", compareSpec(9, 1, 2), "compare.dimension: unknown value 9"},
		{"one value", byDSCP(46), "1 values; a comparison has 2 to 8"},
		{"nine values", byDSCP(0, 1, 2, 3, 4, 5, 6, 7, 8), "9 values"},
		{"a value twice", byDSCP(0, 46, 0), "0 is there twice"},
		{"no DSCP", byDSCP(0, 64), "dscp 64 is out of range"},
		{"padding too long", compareSpec(padding, 0, 9001), "test.padding: 9001 is out of range"},
		{"dscp as well", mod(byDSCP(0, 46), func(s *gotwampv1.TestSpec) { s.Dscp = proto.Uint32(0) }), "take the place of dscp"},
		{"padding as well", mod(compareSpec(padding, 0, 9), func(s *gotwampv1.TestSpec) { s.Padding = proto.Uint32(27) }), "take the place of padding"},
		{"sender port", mod(byDSCP(0, 46), func(s *gotwampv1.TestSpec) { s.SenderPort = proto.Uint32(50000) }), "sender_port must be 0, not 50000"},
		{"fewer packets than rows", mod(byDSCP(0, 34, 46), func(s *gotwampv1.TestSpec) { s.Count = proto.Uint32(2) }), "2 packets are too few for 3 values"},
		{"too many packets", mod(byDSCP(0, 46), func(s *gotwampv1.TestSpec) { s.Count = proto.Uint32(100_001) }), "exceeds 100000"},
		{"interval of the whole", mod(byDSCP(0, 46), func(s *gotwampv1.TestSpec) { s.Interval = durationpb.New(900 * time.Microsecond) }), "shorter than 1ms"},
		{"samples of a row", mod(byDSCP(0, 34, 46), func(s *gotwampv1.TestSpec) {
			s.MinSamples, s.Thresholds = proto.Uint32(4), proto.String("rtt.p95>baseline+1ms")
		}), "compare: 10 packets for 3 rows leave 3 for a row, below min_samples 4: no threshold could be evaluated; it takes at least 12 packets"},
		{"thresholds", mod(byDSCP(0, 46), func(s *gotwampv1.TestSpec) { s.Thresholds = proto.String("rtt.p95>baseline") }), "is not METRIC>LIMIT"},
	} {
		if _, err := NewAdHoc(config.Default(), nil, tc.spec); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", tc.name, err, tc.want)
		}
	}
	plain := &gotwampv1.TestSpec{Target: "h", Thresholds: proto.String("rtt.p95>baseline+1ms")}
	if _, err := NewAdHoc(config.Default(), nil, plain); err == nil || !strings.Contains(err.Error(), "only a comparison has a baseline") {
		t.Errorf("a baseline without a comparison: %v", err)
	}
}

// TestComparisonLimits: what the rows have to share is refused beyond each
// limit, in terms of what was asked for, and accepted at the limit.
func TestComparisonLimits(t *testing.T) {
	eight := []uint32{0, 8, 10, 18, 26, 34, 46, 48}
	spec := func(values []uint32, interval time.Duration, count, minSamples uint32) *gotwampv1.TestSpec {
		s := byDSCP(values...)
		s.Interval, s.Count = durationpb.New(interval), proto.Uint32(count)
		if minSamples > 0 {
			s.MinSamples, s.Thresholds = proto.Uint32(minSamples), proto.String("rtt.p95>baseline+1ms")
		}
		return s
	}
	exponential := spec(eight[:2], 30*time.Minute+time.Second, 10, 0)
	exponential.IntervalDistribution = gotwampv1.IntervalDistribution_INTERVAL_DISTRIBUTION_EXPONENTIAL
	for _, tc := range []struct {
		name         string
		at, beyond   *gotwampv1.TestSpec
		beyondRefuse string
	}{
		{
			"cycle of two", spec(eight[:2], 30*time.Minute, 10, 0), spec(eight[:2], 40*time.Minute, 10, 0),
			"compare: 2 rows with an interval of 40m0s make a cycle of 1h20m0s, above the limit of 1h0m0s; the interval can be at most 30m0s",
		},
		{
			"cycle of eight", spec(eight, 7*time.Minute+30*time.Second, 10, 0), spec(eight, 7*time.Minute+31*time.Second, 10, 0),
			"compare: 8 rows with an interval of 7m31s make a cycle of 1h0m8s, above the limit of 1h0m0s; the interval can be at most 7m30s",
		},
		{
			"cycle of an exponential schedule", spec(eight[:2], 30*time.Minute, 10, 0), exponential,
			"compare: 2 rows with an interval of 30m1s make a cycle of 1h0m2s, above the limit of 1h0m0s; the interval can be at most 30m0s",
		},
		{
			"interval", spec(eight[:2], time.Millisecond, 10, 0), spec(eight[:2], 999*time.Microsecond, 10, 0),
			"test.interval: 999µs is shorter than 1ms",
		},
		{
			"packets", spec(eight, time.Millisecond, 100_000, 0), spec(eight, time.Millisecond, 100_001, 0),
			"compare: count 100001 exceeds 100000, the limit of an ad hoc test",
		},
		{
			"packets for the rows", spec(eight, time.Second, 8, 0), spec(eight, time.Second, 7, 0),
			"compare: 7 packets are too few for 8 values",
		},
		{
			"samples of a row", spec(eight[:3], time.Second, 12, 4), spec(eight[:3], time.Second, 11, 4),
			"compare: 11 packets for 3 rows leave 3 for a row, below min_samples 4: no threshold could be evaluated; it takes at least 12 packets",
		},
		{"values", spec(eight, time.Second, 10, 0), spec(append(eight, 1), time.Second, 10, 0), "compare: 9 values; a comparison has 2 to 8"},
	} {
		if _, err := NewAdHoc(config.Default(), nil, tc.at); err != nil {
			t.Errorf("%s: at the limit: %v", tc.name, err)
		}
		if _, err := NewAdHoc(config.Default(), nil, tc.beyond); err == nil || !strings.Contains(err.Error(), tc.beyondRefuse) {
			t.Errorf("%s: %v, want %q", tc.name, err, tc.beyondRefuse)
		}
	}
	// Without thresholds there is nothing to evaluate.
	few := spec(eight[:3], time.Second, 11, 4)
	few.Thresholds = nil
	if _, err := NewAdHoc(config.Default(), nil, few); err != nil {
		t.Errorf("min_samples without thresholds: %v", err)
	}
}

// TestComparisonResolved: the resolved test is that of the whole, without the
// parameter that differs, and resolves to the same again.
func TestComparisonResolved(t *testing.T) {
	cfg := config.Default()
	cfg.Sender.Defaults.Padding = 200
	spec := compareSpec(gotwampv1.ComparisonDimension_COMPARISON_DIMENSION_PADDING, 500, 1400, 0)
	r, err := Resolve(cfg, nil, spec)
	if err != nil {
		t.Fatal(err)
	}
	s := r.GetSpec()
	if s.Padding != nil || s.Dscp == nil || !proto.Equal(s.GetCompare(), spec.GetCompare()) || s.GetCount() != 10 || s.GetInterval().AsDuration() != 20*time.Millisecond {
		t.Errorf("resolved to %v", s)
	}
	for _, p := range r.GetSources() {
		if p.GetParameter() == "padding" || p.GetParameter() == "compare" && p.GetOrigin() != gotwampv1.ParameterOrigin_PARAMETER_ORIGIN_REQUEST {
			t.Errorf("source %v", p)
		}
	}
	if !slices.ContainsFunc(r.GetSources(), func(p *gotwampv1.ParameterSource) bool { return p.GetParameter() == "compare" }) {
		t.Errorf("sources %v without compare", r.GetSources())
	}
	if again, err := Resolve(cfg, nil, s); err != nil || !proto.Equal(again.GetSpec(), s) {
		t.Errorf("resolved again: %v, %v", again.GetSpec(), err)
	}

	a, err := NewAdHoc(cfg, nil, spec)
	if err != nil {
		t.Fatal(err)
	}
	// The whole: 10 × 20 ms + 1 s + 1 s.
	if a.Params.Padding != 1400 || a.Params.Count != 10 || a.Length() != 2200*time.Millisecond || a.Comparison() != "padding=500,1400,0" || a.SID() != nil {
		t.Errorf("%+v takes %v, %q", a.Params, a.Length(), a.Comparison())
	}
	spec.IntervalDistribution = gotwampv1.IntervalDistribution_INTERVAL_DISTRIBUTION_EXPONENTIAL
	if a, err = NewAdHoc(cfg, nil, spec); err != nil || a.Length() <= a.Params.RunLength() {
		t.Errorf("exponential: takes %v, %v", a.Length(), err)
	}
}

func TestComparisonDiscardedReply(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		spec := byDSCP(0, 46)
		spec.Timeout = durationpb.New(50 * time.Millisecond)
		p := &comparePath{fate: func(_ int, _ int, seq uint32) (bool, time.Duration) {
			if seq == 0 {
				return false, 100 * time.Millisecond
			}
			return false, 10 * time.Millisecond
		}}
		evs, _, err := compared(t.Context(), t, p, spec)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range evs[len(evs)-1].GetComparison().GetRows() {
			if got := row.GetDscpReceived().GetCount(); got != 4 || row.GetSummary().GetReceived() != 4 {
				t.Errorf("row %d: DSCP of %d replies for %d received, want 4", row.GetValue(), got, row.GetSummary().GetReceived())
			}
		}
	})
}

func BenchmarkComparisonSummary(b *testing.B) {
	spec := byDSCP(0, 8, 10, 18, 26, 34, 44, 46)
	spec.Thresholds = proto.String("loss>50%,rtt.p95>baseline+5ms")
	c, _, err := newComparison(config.Default(), nil, spec)
	if err != nil {
		b.Fatal(err)
	}
	var total sender.Summary
	for _, row := range c.rows {
		row.summary = &sender.Summary{}
		row.summary.Sent, row.summary.Received, row.summary.RTT.Count = 1, 1, 1
		total.Sent++
		total.Received++
	}
	b.ReportAllocs()
	for b.Loop() {
		c.summaryProto(&total, "run")
	}
}
