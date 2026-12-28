package otlp

import (
	"maps"
	"math"
	"slices"
	"time"

	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"

	"github.com/Akkanbe/gotwamp/internal/stats"
	"github.com/Akkanbe/gotwamp/internal/store"
)

// scopeName is the instrumentation scope of the metrics.
const scopeName = "github.com/Akkanbe/gotwamp"

func strAttr(key, value string) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: key, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: value}}}
}

// newResource returns the resource with the given attributes, sorted.
//
//declscope:shared // the exporter makes it once
func newResource(attrs map[string]string) *resourcepb.Resource {
	r := &resourcepb.Resource{}
	for _, k := range slices.Sorted(maps.Keys(attrs)) {
		r.Attributes = append(r.Attributes, strAttr(k, attrs[k]))
	}
	return r
}

// newRequest converts a batch of results into one export request. The data
// points of a metric are in the order of the results.
//
//declscope:shared // the exporter sends it
func newRequest(res *resourcepb.Resource, version string, delta bool, batch []result) *colmetricspb.ExportMetricsServiceRequest {
	b := &metricsBuilder{byName: map[string]*metricspb.Metric{}, delta: delta, temporality: metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE}
	if delta {
		b.temporality = metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA
	}
	for i := range batch {
		b.add(&batch[i])
	}
	return &colmetricspb.ExportMetricsServiceRequest{ResourceMetrics: []*metricspb.ResourceMetrics{{
		Resource: res,
		ScopeMetrics: []*metricspb.ScopeMetrics{{
			Scope:   &commonpb.InstrumentationScope{Name: scopeName, Version: version},
			Metrics: b.metrics,
		}},
	}}}
}

// metricsBuilder collects data points by metric.
type metricsBuilder struct {
	delta       bool
	temporality metricspb.AggregationTemporality
	metrics     []*metricspb.Metric
	byName      map[string]*metricspb.Metric
	// base are the attributes of the session of the result being added.
	base []*commonpb.KeyValue
}

// attrs returns the session's attributes, with key=value unless key is
// empty.
func (b *metricsBuilder) attrs(key, value string) []*commonpb.KeyValue {
	if key == "" {
		return b.base
	}
	return append(slices.Clone(b.base), strAttr(key, value))
}

func unixNano(t time.Time) uint64 {
	return uint64(max(t.UnixNano(), 0)) //nolint:gosec // G115: not negative
}

// sum adds a data point to a monotonic counter.
func (b *metricsBuilder) sum(name, unit, help string, r *result, v uint64, key, value string) {
	m := b.byName[name]
	if m == nil {
		m = &metricspb.Metric{Name: name, Unit: unit, Description: help, Data: &metricspb.Metric_Sum{Sum: &metricspb.Sum{
			AggregationTemporality: b.temporality, IsMonotonic: true,
		}}}
		b.byName[name] = m
		b.metrics = append(b.metrics, m)
	}
	s := m.GetSum()
	s.DataPoints = append(s.DataPoints, &metricspb.NumberDataPoint{
		Attributes: b.attrs(key, value), StartTimeUnixNano: unixNano(r.since), TimeUnixNano: unixNano(r.end),
		Value: &metricspb.NumberDataPoint_AsInt{AsInt: int64(min(v, math.MaxInt64))}, //nolint:gosec // G115: clamped
	})
}

// gauge adds a data point to a gauge, over the time range of the result.
func (b *metricsBuilder) gauge(name, unit, help string, r *result, v float64, key, value string) {
	m := b.byName[name]
	if m == nil {
		m = &metricspb.Metric{Name: name, Unit: unit, Description: help, Data: &metricspb.Metric_Gauge{Gauge: &metricspb.Gauge{}}}
		b.byName[name] = m
		b.metrics = append(b.metrics, m)
	}
	g := m.GetGauge()
	g.DataPoints = append(g.DataPoints, &metricspb.NumberDataPoint{
		Attributes: b.attrs(key, value), StartTimeUnixNano: unixNano(r.start), TimeUnixNano: unixNano(r.end),
		Value: &metricspb.NumberDataPoint_AsDouble{AsDouble: v},
	})
}

// add converts one result: the counters, and the statistics of the run or
// window when they can be trusted (SPEC §9.6). Cumulative counters are sent
// with every result, so that each one delivered makes up for those that were
// not; of the delta counters, only those the result advanced, since the time
// ranges of the others would overlap.
func (b *metricsBuilder) add(r *result) {
	info := r.event.Session
	b.base = []*commonpb.KeyValue{strAttr("session", info.Name), strAttr("target", info.Target), strAttr("mode", info.Mode)}
	for _, k := range slices.Sorted(maps.Keys(info.Labels)) {
		b.base = append(b.base, strAttr(k, info.Labels[k]))
	}

	// A run is skipped while another one is in progress, whose summary may
	// carry an earlier time and would then come too late for the receiver: the
	// packet counters wait for it.
	if r.event.Summary != nil || !b.delta && r.event.Kind != store.EventRunSkipped {
		for i, c := range counters {
			b.sum(c.name, "{packet}", c.help, r, r.tally.packets[i], c.key, c.attr)
		}
	}
	for i, name := range runResults {
		// Nor do the runs of the other results go out with a skipped run:
		// the summary of the run in progress may still carry an earlier time.
		// For the same reason that summary goes without the skipped runs.
		if b.delta && r.tally.runs[i] == 0 || r.event.Kind == store.EventRunSkipped && i != runSkipped || i == runSkipped && r.beforeSkip {
			continue
		}
		b.sum("gotwamp.sender.runs", "{run}", "Runs and windows, by result.", r, r.tally.runs[i], "result", name)
	}
	b.thresholdResults(r)
	for _, stage := range slices.Sorted(maps.Keys(r.tally.stages)) {
		b.sum("gotwamp.sender.run_errors", "{run}", "Failed runs, by the stage that failed.", r, r.tally.stages[stage], "stage", stage)
	}
	if !r.good && r.event.Kind != store.EventRunError {
		return
	}
	b.gauge("gotwamp.sender.last_run.success", "", "1 when the run completed, 0 when it failed.", r, boolValue(r.good), "", "")
	b.gauge("gotwamp.sender.last_run.timestamp", "s", "End time of the run or window, as a Unix time.", r, float64(r.end.UnixNano())/1e9, "", "")
	if r.good {
		b.statistics(r)
		b.lastThresholds(r)
	}
}

// thresholdResults adds the counters of a session that has or had
// thresholds. Like the packet counters they come with the summaries (see add).
func (b *metricsBuilder) thresholdResults(r *result) {
	counted := r.tally.thresholds != [len(stats.Outcomes)]uint64{}
	if r.event.Kind == store.EventRunSkipped || !counted && (b.delta || len(r.event.Session.Criteria.Thresholds) == 0) {
		return
	}
	for i, o := range stats.Outcomes {
		if v := r.tally.thresholds[i]; v > 0 || !b.delta {
			b.sum("gotwamp.sender.threshold_results", "{run}", "Runs and windows compared with thresholds, by outcome.", r, v, "result", string(o))
		}
	}
}

// lastThresholds adds the gauges of a completed run or window.
func (b *metricsBuilder) lastThresholds(r *result) {
	if r.verdict.Outcome == "" {
		return
	}
	for _, o := range stats.Outcomes {
		b.gauge("gotwamp.sender.last_run.thresholds", "{condition}", "Thresholds of the run or window, by outcome.", r,
			float64(len(r.verdict.Conditions(o))), "result", string(o))
	}
}

func boolValue(v bool) float64 {
	if v {
		return 1
	}
	return 0
}

// statistics adds the gauges of a completed run or window.
func (b *metricsBuilder) statistics(r *result) {
	s := r.event.Summary
	b.gauge("gotwamp.sender.last_run.loss", "1", "Loss ratio of the run or window.", r, s.LossRatio, "", "")
	b.gauge("gotwamp.sender.last_run.owd_valid", "", "1 when the one-way delays of the run or window are valid.", r, boolValue(s.OWDValid), "", "")
	b.distribution("gotwamp.sender.last_run.rtt", "RTT statistics of the run or window.", r, s.RTT)
	if s.OWDValid {
		b.distribution("gotwamp.sender.last_run.forward_delay", "Forward delay statistics of the run or window, when valid.", r, s.Forward)
		b.distribution("gotwamp.sender.last_run.reverse_delay", "Reverse delay statistics of the run or window, when valid.", r, s.Reverse)
	}
	j := s.Jitter
	for _, x := range []struct {
		kind    string
		v       time.Duration
		defined bool
	}{
		{"ipdv_mean", j.IPDVRTT.Mean, j.IPDVRTT.Count > 0},
		{"ipdv_max", j.IPDVRTT.Max, j.IPDVRTT.Count > 0},
		{"pdv_p95", j.PDV.P95, j.PDV.Count > 0},
		{"pdv_p99", j.PDV.P99, j.PDV.Count > 0},
		{"rfc3550", j.RFC3550, s.RTT.Count > 1},
		{"p95_p50", j.P95P50, s.RTT.Count > 0},
	} {
		if x.defined {
			b.gauge("gotwamp.sender.last_run.jitter", "s", "Delay variation of the run or window.", r, x.v.Seconds(), "kind", x.kind)
		}
	}
	if s.DSCPReflected.Count > 0 {
		b.gauge("gotwamp.sender.last_run.dscp_reflected", "", "Most frequent DSCP the reflector saw (RFC 7750).", r, float64(s.DSCPReflected.Mode), "", "")
	}
	const hops, hopsHelp = "gotwamp.sender.path.hops", "Most frequent hop count of the run or window."
	if s.ForwardHops.Count > 0 {
		b.gauge(hops, "{hop}", hopsHelp, r, float64(s.ForwardHops.Mode), "direction", "forward")
	}
	if s.ReverseHops.Count > 0 {
		b.gauge(hops, "{hop}", hopsHelp, r, float64(s.ReverseHops.Mode), "direction", "reverse")
	}
}

// distribution adds the statistics of d; an empty one has none (SPEC §7.5).
func (b *metricsBuilder) distribution(name, help string, r *result, d stats.Distribution) {
	if d.Count == 0 {
		return
	}
	for _, s := range []struct {
		stat string
		v    time.Duration
	}{
		{"min", d.Min},
		{"mean", d.Mean},
		{"median", d.Median},
		{"max", d.Max},
		{"p95", d.P95},
		{"p99", d.P99},
		{"stddev", d.StdDev},
	} {
		b.gauge(name, "s", help, r, s.v.Seconds(), "stat", s.stat)
	}
}
