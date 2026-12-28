package otlp

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/Akkanbe/gotwamp/internal/export/prom"
	"github.com/Akkanbe/gotwamp/internal/stats"
	"github.com/Akkanbe/gotwamp/internal/store"
)

// prometheusName translates a metric name as OpenTelemetry's Prometheus
// exporters do: dots become underscores, units and _total are appended.
func prometheusName(name, unit string, counter bool) string {
	name = strings.ReplaceAll(name, ".", "_")
	switch {
	case unit == "s":
		name += "_seconds"
	case unit == "1" && !counter:
		name += "_ratio"
	}
	if counter {
		name += "_total"
	}
	return name
}

// TestPrometheusParity: behind a Collector that exports to Prometheus, every
// metric has the name, the labels and the value it has on /metrics, so that
// dashboards and alerts work on both (docs/ops/metrics.md).
func TestPrometheusParity(t *testing.T) {
	full := summaryEvent(store.EventRunSummary, alpha, t0.Add(time.Minute))
	s := full.Summary
	s.Reordered, s.InvalidRTT, s.NegativeOWD, s.TxMissing, s.TxInvalid, s.Unsupported, s.ReflectedMismatch = 1, 2, 3, 4, 5, 6, 7
	s.NotSentTooLarge, s.SendErrors = 13, 14
	s.Malformed, s.AuthFailed, s.ForeignSource = 8, 9, 10
	s.DSCPReflected = stats.DSCPReflected{Count: 97, Mode: 46, Remarked: 11, CE: 12}
	s.ForwardHops, s.ReverseHops = stats.Hops{Count: 97, Mode: 4}, stats.Hops{Count: 97, Mode: 5}
	d := stats.Distribution{Count: 90, Mean: ms(0.1), Max: ms(0.9), P95: ms(0.5), P99: ms(0.7)}
	s.Jitter.IPDVRTT, s.Jitter.PDV = d, d
	judged := &store.SessionInfo{Name: "judged", Target: "192.0.2.12", Mode: "light", Labels: alpha.Labels, Criteria: criteria(t, "loss>1%,rtt.max>1s,lost>9", 0)}
	events := []store.Event{
		summaryEvent(store.EventWindowSummary, judged, t0.Add(time.Minute)),
		full, full,
		{Kind: store.EventRunSkipped, Time: t0, Session: alpha},
		errorEvent(alpha, t0.Add(2*time.Minute), "connect"),
	}

	c := prom.New(prom.Config{})
	for _, e := range events {
		c.Publish(e)
	}
	reg := prometheus.NewRegistry()
	reg.MustRegister(c)
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]float64{}
	for _, f := range families {
		if !strings.HasPrefix(f.GetName(), "gotwamp_sender_") || f.GetType().String() == "HISTOGRAM" {
			continue // the histograms are of packets, which summaries do not have
		}
		for _, m := range f.GetMetric() {
			var labels []string
			for _, l := range m.GetLabel() { // sorted
				labels = append(labels, l.GetName()+"="+l.GetValue())
			}
			want[f.GetName()+"{"+strings.Join(labels, ",")+"}"] = m.GetCounter().GetValue() + m.GetGauge().GetValue()
		}
	}

	got := map[string]float64{}
	for _, m := range convert(false, events...).GetResourceMetrics()[0].GetScopeMetrics()[0].GetMetrics() {
		name := prometheusName(m.GetName(), m.GetUnit(), m.GetSum() != nil)
		for _, p := range append(m.GetSum().GetDataPoints(), m.GetGauge().GetDataPoints()...) {
			got[name+"{"+attrText(p.GetAttributes())+"}"] = float64(p.GetAsInt()) + p.GetAsDouble() // the latest point wins
		}
	}
	for k, v := range want {
		if g, ok := got[k]; !ok || math.Abs(g-v) > 1e-9*math.Abs(v) {
			t.Errorf("%s = %v over OTLP (exported: %v), %v on /metrics", k, g, ok, v)
		}
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			t.Errorf("%s is not on /metrics", k)
		}
	}
	if len(want) < 50 {
		t.Errorf("only %d series compared", len(want))
	}
}
