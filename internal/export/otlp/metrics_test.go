package otlp

import (
	"math"
	"strings"
	"testing"
	"time"

	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"

	"github.com/Akkanbe/gotwamp/internal/store"
)

func intPoint(t *testing.T, ps map[string][]*metricspb.NumberDataPoint, key string, i int, want int64, start, end time.Time) {
	t.Helper()
	if len(ps[key]) <= i {
		t.Errorf("%s: %d points, want point %d", key, len(ps[key]), i)
		return
	}
	p := ps[key][i]
	if p.GetAsInt() != want || p.GetStartTimeUnixNano() != uint64(start.UnixNano()) || p.GetTimeUnixNano() != uint64(end.UnixNano()) {
		t.Errorf("%s[%d] = %d in [%v, %v], want %d in [%v, %v]", key, i, p.GetAsInt(),
			time.Unix(0, int64(p.GetStartTimeUnixNano())).UTC(), time.Unix(0, int64(p.GetTimeUnixNano())).UTC(), want, start, end)
	}
}

func TestRequestEnvelope(t *testing.T) {
	req := convert(false, summaryEvent(store.EventRunSummary, alpha, t0.Add(time.Minute)))
	rm := req.GetResourceMetrics()
	if len(rm) != 1 || attrText(rm[0].GetResource().GetAttributes()) != "host.name=h,service.name=gotwampd" {
		t.Fatalf("resource = %v", rm)
	}
	sm := rm[0].GetScopeMetrics()
	if len(sm) != 1 || sm[0].GetScope().GetName() != scopeName || sm[0].GetScope().GetVersion() != "v1" {
		t.Fatalf("scope = %v", sm)
	}
	seen := map[string]bool{}
	for _, m := range sm[0].GetMetrics() {
		if seen[m.GetName()] {
			t.Errorf("metric %s appears twice", m.GetName())
		}
		seen[m.GetName()] = true
		if s := m.GetSum(); s != nil && (!s.GetIsMonotonic() || s.GetAggregationTemporality() != metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE) {
			t.Errorf("%s: %v, monotonic %v", m.GetName(), s.GetAggregationTemporality(), s.GetIsMonotonic())
		}
	}
	s := convert(true, summaryEvent(store.EventRunSummary, alpha, t0)).GetResourceMetrics()[0].GetScopeMetrics()[0].GetMetrics()[0].GetSum()
	if s.GetAggregationTemporality() != metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA {
		t.Errorf("delta temporality = %v", s.GetAggregationTemporality())
	}
}

func TestSummaryGauges(t *testing.T) {
	end := t0.Add(time.Minute)
	ps := points(convert(false, summaryEvent(store.EventWindowSummary, alpha, end)))
	for key, want := range map[string]float64{
		"gotwamp.sender.last_run.rtt{" + "link=a,mode=light,session=alpha,site=tokyo,stat=min,target=192.0.2.10}":           0.001,
		"gotwamp.sender.last_run.rtt{" + "link=a,mode=light,session=alpha,site=tokyo,stat=mean,target=192.0.2.10}":          0.002,
		"gotwamp.sender.last_run.rtt{" + "link=a,mode=light,session=alpha,site=tokyo,stat=p99,target=192.0.2.10}":           0.008,
		"gotwamp.sender.last_run.reverse_delay{" + "link=a,mode=light,session=alpha,site=tokyo,stat=min,target=192.0.2.10}": 0.0006,
		"gotwamp.sender.last_run.jitter{" + "kind=rfc3550,link=a,mode=light,session=alpha,site=tokyo,target=192.0.2.10}":    0.00025,
		"gotwamp.sender.last_run.loss{" + alphaAttrs + "}":                                                                  0.03,
		"gotwamp.sender.last_run.success{" + alphaAttrs + "}":                                                               1,
		"gotwamp.sender.last_run.owd_valid{" + alphaAttrs + "}":                                                             1,
		"gotwamp.sender.last_run.timestamp{" + alphaAttrs + "}":                                                             float64(end.Unix()),
	} {
		p := ps[key]
		if len(p) != 1 || math.Abs(p[0].GetAsDouble()-want) > 1e-12 {
			t.Errorf("%s = %v, want %v", key, p, want)
			continue
		}
		if p[0].GetStartTimeUnixNano() != uint64(end.Add(-10*time.Second).UnixNano()) || p[0].GetTimeUnixNano() != uint64(end.UnixNano()) {
			t.Errorf("%s: time range %d-%d is not that of the window", key, p[0].GetStartTimeUnixNano(), p[0].GetTimeUnixNano())
		}
	}
	// No samples, no statistics: the IPDV and the hops are undefined here.
	for key := range ps {
		if key == "gotwamp.sender.last_run.jitter{kind=ipdv_mean,"+alphaAttrs+"}" || len(key) > 24 && key[:24] == "gotwamp.sender.path.hops" {
			t.Errorf("undefined statistic %s exported", key)
		}
	}
}

func TestCumulativeCounters(t *testing.T) {
	e1, e2 := t0.Add(time.Minute), t0.Add(2*time.Minute)
	ps := points(convert(false,
		summaryEvent(store.EventRunSummary, alpha, e1),
		summaryEvent(store.EventRunSummary, alpha, e2),
		errorEvent(alpha, e2.Add(time.Minute), "connect"),
		store.Event{Kind: store.EventRunSkipped, Time: e2.Add(2 * time.Minute), Session: alpha},
	))
	sent := "gotwamp.sender.packets.sent{" + alphaAttrs + "}"
	intPoint(t, ps, sent, 0, 100, t0, e1)
	intPoint(t, ps, sent, 1, 200, t0, e2)
	intPoint(t, ps, sent, 2, 200, t0, e2.Add(time.Minute)) // with the failure
	if len(ps[sent]) != 3 {
		t.Errorf("%d points of packets.sent, want none with the skipped run", len(ps[sent]))
	}
	intPoint(t, ps, "gotwamp.sender.packets.duplicate{direction=reverse,"+alphaAttrs+"}", 1, 4, t0, e2)
	intPoint(t, ps, "gotwamp.sender.replies.discarded{link=a,mode=light,reason=late,session=alpha,site=tokyo,target=192.0.2.10}", 1, 8, t0, e2)
	runs := func(result string) string {
		return "gotwamp.sender.runs{link=a,mode=light,result=" + result + ",session=alpha,site=tokyo,target=192.0.2.10}"
	}
	// A skipped run advances its own series only: the summary of the run in
	// progress may still come with an earlier time.
	intPoint(t, ps, runs("success"), 2, 2, t0, e2.Add(time.Minute))
	if len(ps[runs("success")]) != 3 || len(ps[runs("error")]) != 3 {
		t.Errorf("%d points of success and %d of error, want none with the skipped run", len(ps[runs("success")]), len(ps[runs("error")]))
	}
	intPoint(t, ps, runs("error"), 1, 0, t0, e2)
	intPoint(t, ps, runs("error"), 2, 1, t0, e2.Add(time.Minute))
	intPoint(t, ps, runs("skipped"), 3, 1, t0, e2.Add(2*time.Minute))
	intPoint(t, ps, "gotwamp.sender.run_errors{link=a,mode=light,session=alpha,site=tokyo,stage=connect,target=192.0.2.10}", 0, 1, t0, e2.Add(time.Minute))
	if s := ps["gotwamp.sender.last_run.success{"+alphaAttrs+"}"]; len(s) != 3 || s[2].GetAsDouble() != 0 {
		t.Errorf("last_run.success = %v, want 1, 1, 0 (a skipped run is no run)", s)
	}
}

// TestCumulativeSkippedRun: a run skipped during another one is sent before
// the summary of that one, whose time is earlier. No sum goes back in time.
func TestCumulativeSkippedRun(t *testing.T) {
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	ps := points(convert(false,
		store.Event{Kind: store.EventRunSkipped, Time: at(20), Session: alpha},
		summaryEvent(store.EventRunSummary, alpha, at(18)), // began at 8 s
		summaryEvent(store.EventRunSummary, alpha, at(30)),
	))
	for key, p := range ps {
		for i := 1; i < len(p); i++ {
			if p[i].GetTimeUnixNano() < p[i-1].GetTimeUnixNano() {
				t.Errorf("%s[%d] goes back in time", key, i)
			}
		}
	}
	runs := func(result string) string {
		return "gotwamp.sender.runs{link=a,mode=light,result=" + result + ",session=alpha,site=tokyo,target=192.0.2.10}"
	}
	intPoint(t, ps, runs("skipped"), 0, 1, t0, at(20))
	intPoint(t, ps, runs("skipped"), 1, 1, t0, at(30)) // the next result has it again
	intPoint(t, ps, runs("success"), 0, 1, t0, at(18))
	intPoint(t, ps, runs("error"), 0, 0, t0, at(18))
}

// TestDeltaCounters: windows overlap by the time of their last replies; the
// time ranges of the delta points do not.
func TestDeltaCounters(t *testing.T) {
	e1, e2 := t0.Add(10*time.Second), t0.Add(19*time.Second)
	at := e2.Add(time.Second)
	ps := points(convert(true,
		summaryEvent(store.EventWindowSummary, alpha, e1),
		summaryEvent(store.EventWindowSummary, alpha, e2),
		errorEvent(alpha, at, "test"),
	))
	sent := "gotwamp.sender.packets.sent{" + alphaAttrs + "}"
	intPoint(t, ps, sent, 0, 100, t0, e1)
	intPoint(t, ps, sent, 1, 100, e1, e2)
	intPoint(t, ps, "gotwamp.sender.runs{link=a,mode=light,result=error,session=alpha,site=tokyo,target=192.0.2.10}", 0, 1, at.Add(-1), at)
}

// TestThresholdMetrics: with delta temporality a result has a point for its
// own outcome only, and one without a verdict none.
func TestThresholdMetrics(t *testing.T) {
	info := &store.SessionInfo{Name: "a", Target: "192.0.2.10", Mode: "light", Criteria: criteria(t, "loss>1%,rtt.max>1s", 98)}
	e1, e2, e3 := t0.Add(10*time.Second), t0.Add(20*time.Second), t0.Add(30*time.Second)
	aborted := summaryEvent(store.EventRunSummary, info, e2)
	aborted.Summary.Aborted = true
	few := summaryEvent(store.EventRunSummary, info, e3)
	few.Summary.Lost = 0
	ps := points(convert(true, summaryEvent(store.EventRunSummary, info, e1), aborted, few))
	series := func(name, result string) string {
		return "gotwamp.sender." + name + "{mode=light,result=" + result + ",session=a,target=192.0.2.10}"
	}
	for key, want := range map[string]int{
		series("threshold_results", "breached"): 1, series("threshold_results", "not_evaluated"): 1, series("threshold_results", "passed"): 0,
		series("last_run.thresholds", "breached"): 2, series("last_run.thresholds", "not_evaluated"): 2, series("last_run.thresholds", "passed"): 2,
	} {
		if len(ps[key]) != want {
			t.Errorf("%s: %d points, want %d", key, len(ps[key]), want)
		}
	}
	intPoint(t, ps, series("threshold_results", "breached"), 0, 1, t0, e1)
}

// TestDeltaRangesDoNotOverlap: a run that fails or is skipped during or
// between the time ranges of others has points in its own series only.
func TestDeltaRangesDoNotOverlap(t *testing.T) {
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	skipped := store.Event{Kind: store.EventRunSkipped, Time: at(15), Session: alpha}
	aborted := summaryEvent(store.EventRunSummary, alpha, at(29))
	aborted.Summary.Aborted = true
	ps := points(convert(true,
		errorEvent(alpha, at(12), "connect"),
		skipped, // while the run of 10-20 s is in progress
		summaryEvent(store.EventRunSummary, alpha, at(20)),
		aborted, // began at 19 s
		errorEvent(alpha, at(30), "test"),
		summaryEvent(store.EventRunSummary, alpha, at(38)), // began at 28 s
	))
	totals := map[string]int64{}
	for key, p := range ps {
		if strings.HasPrefix(key, "gotwamp.sender.last_run.") {
			continue
		}
		for i := range p {
			totals[key] += p[i].GetAsInt()
			if p[i].GetStartTimeUnixNano() >= p[i].GetTimeUnixNano() {
				t.Errorf("%s[%d]: empty time range", key, i)
			}
			if i > 0 && p[i].GetStartTimeUnixNano() < p[i-1].GetTimeUnixNano() {
				t.Errorf("%s[%d] starts %d ns before the end of the point before it", key, i, p[i-1].GetTimeUnixNano()-p[i].GetStartTimeUnixNano())
			}
		}
	}
	for key, want := range map[string]int64{
		"gotwamp.sender.packets.sent{" + alphaAttrs + "}":                                                       300,
		"gotwamp.sender.runs{link=a,mode=light,result=success,session=alpha,site=tokyo,target=192.0.2.10}":      2,
		"gotwamp.sender.runs{link=a,mode=light,result=error,session=alpha,site=tokyo,target=192.0.2.10}":        2,
		"gotwamp.sender.runs{link=a,mode=light,result=skipped,session=alpha,site=tokyo,target=192.0.2.10}":      1,
		"gotwamp.sender.run_errors{link=a,mode=light,session=alpha,site=tokyo,stage=connect,target=192.0.2.10}": 1,
		"gotwamp.sender.run_errors{link=a,mode=light,session=alpha,site=tokyo,stage=test,target=192.0.2.10}":    1,
	} {
		if totals[key] != want {
			t.Errorf("%s adds up to %d, want %d", key, totals[key], want)
		}
	}
}

// TestUntrustedSummary: the counters of an aborted or invalid run count, its
// statistics are not exported, and it is no success (SPEC §9.6).
func TestUntrustedSummary(t *testing.T) {
	aborted := summaryEvent(store.EventRunSummary, beta, t0)
	aborted.Summary.Aborted = true
	invalid := summaryEvent(store.EventRunSummary, beta, t0.Add(time.Minute))
	invalid.Summary.Invalid = true
	ps := points(convert(false, aborted, invalid))
	const attrs = "mode=full,session=beta,target=192.0.2.11}"
	if p := ps["gotwamp.sender.packets.sent{"+attrs]; len(p) != 2 || p[1].GetAsInt() != 200 {
		t.Errorf("packets.sent = %v", p)
	}
	if p := ps["gotwamp.sender.runs{mode=full,result=success,session=beta,target=192.0.2.11}"]; len(p) != 2 || p[1].GetAsInt() != 0 {
		t.Errorf("runs success = %v", p)
	}
	if p := ps["gotwamp.sender.last_run.success{"+attrs]; p != nil {
		t.Errorf("last_run.success = %v", p)
	}
}
