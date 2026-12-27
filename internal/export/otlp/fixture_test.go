//declscope:shared // the events and the receiver of every test file

package otlp

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/grpc/metadata"

	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/stats"
	"github.com/Akkanbe/gotwamp/internal/store"
)

var (
	t0    = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	alpha = &store.SessionInfo{Name: "alpha", Target: "192.0.2.10", Mode: "light", Labels: map[string]string{"site": "tokyo", "link": "a"}}
	beta  = &store.SessionInfo{Name: "beta", Target: "192.0.2.11", Mode: "full"}
)

// alphaAttrs are the attributes of alpha, as attrText writes them.
const alphaAttrs = "link=a,mode=light,session=alpha,site=tokyo,target=192.0.2.10"

func ms(v float64) time.Duration { return time.Duration(v * float64(time.Millisecond)) }

// summaryEvent is the summary of a 10 s run or window that ended at end.
func summaryEvent(kind store.EventKind, info *store.SessionInfo, end time.Time) store.Event {
	return store.Event{Kind: kind, Time: end, Session: info, RunID: "01J", Summary: &sender.Summary{
		StartedAt: end.Add(-10 * time.Second), EndedAt: end,
		Summary: stats.Summary{
			Sent: 100, Received: 97, Lost: 3, LossRatio: 0.03, DupForward: 1, DupReverse: 2, Late: 4, Stray: 5,
			RTT:     stats.Distribution{Count: 97, Min: ms(1), Mean: ms(2), Median: ms(1.5), Max: ms(9), P95: ms(7), P99: ms(8), StdDev: ms(0.5)},
			Forward: stats.Distribution{Count: 97, Min: ms(0.5)}, Reverse: stats.Distribution{Count: 97, Min: ms(0.6)},
			OWDValid: true,
			Jitter:   stats.Jitter{RFC3550: ms(0.25), P95P50: ms(5.5)},
		},
	}}
}

// criteria are the thresholds of a session, with the fewest samples.
func criteria(t *testing.T, thresholds string, minSamples uint64) stats.Criteria {
	t.Helper()
	list, err := stats.ParseThresholds(thresholds)
	if err != nil {
		t.Fatal(err)
	}
	return stats.Criteria{Thresholds: list, MinSamples: minSamples}
}

func errorEvent(info *store.SessionInfo, at time.Time, stage string) store.Event {
	return store.Event{Kind: store.EventRunError, Time: at, Session: info, RunID: "01J", Error: &store.RunError{Stage: stage, Message: "refused"}}
}

// points flattens requests to "name{key=value,...}" → data points, in order.
func points(reqs ...*colmetricspb.ExportMetricsServiceRequest) map[string][]*metricspb.NumberDataPoint {
	out := map[string][]*metricspb.NumberDataPoint{}
	for _, r := range reqs {
		for _, rm := range r.GetResourceMetrics() {
			for _, sm := range rm.GetScopeMetrics() {
				for _, m := range sm.GetMetrics() {
					for _, p := range append(m.GetSum().GetDataPoints(), m.GetGauge().GetDataPoints()...) {
						k := m.GetName() + "{" + attrText(p.GetAttributes()) + "}"
						out[k] = append(out[k], p)
					}
				}
			}
		}
	}
	return out
}

func attrText(kvs []*commonpb.KeyValue) string {
	m := map[string]string{}
	for _, kv := range kvs {
		m[kv.GetKey()] = kv.GetValue().GetStringValue()
	}
	var parts []string
	for _, k := range slices.Sorted(maps.Keys(m)) {
		parts = append(parts, fmt.Sprintf("%s=%s", k, m[k]))
	}
	return strings.Join(parts, ",")
}

// receiver is an in-process OTLP receiver: the metrics service of an
// OpenTelemetry Collector.
type receiver struct {
	colmetricspb.UnimplementedMetricsServiceServer
	//declscope:private
	mu sync.Mutex
	//declscope:private
	reqs []*colmetricspb.ExportMetricsServiceRequest
	md   metadata.MD
	// answer, when set, decides the response.
	answer func(ctx context.Context) (*colmetricspb.ExportMetricsServiceResponse, error)
}

func (r *receiver) Export(ctx context.Context, req *colmetricspb.ExportMetricsServiceRequest) (*colmetricspb.ExportMetricsServiceResponse, error) {
	if r.answer != nil {
		if resp, err := r.answer(ctx); err != nil || resp != nil {
			return resp, err
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reqs = append(r.reqs, req)
	r.md, _ = metadata.FromIncomingContext(ctx)
	return &colmetricspb.ExportMetricsServiceResponse{}, nil
}

func (r *receiver) received() []*colmetricspb.ExportMetricsServiceRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.reqs)
}

// stop shuts x down within limit.
func stop(t *testing.T, x *Exporter, limit time.Duration) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	return x.Shutdown(ctx)
}

// waitFor polls cond until it holds or 30 s pass.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); !cond(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// size is the number of results of a request: each has one point of
// packets.sent.
func size(req *colmetricspb.ExportMetricsServiceRequest) int {
	return len(req.GetResourceMetrics()[0].GetScopeMetrics()[0].GetMetrics()[0].GetSum().GetDataPoints())
}

func publish(x *Exporter, n int) {
	for range n {
		x.Publish(summaryEvent(store.EventRunSummary, alpha, time.Now()))
	}
}

func wantStats(t *testing.T, x *Exporter, want Stats) {
	t.Helper()
	if got := x.Stats(); got != want {
		t.Errorf("Stats = %+v, want %+v", got, want)
	}
}

func newExporter(t *testing.T, cfg Config) *Exporter {
	t.Helper()
	x, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stop(t, x, 0) })
	return x
}

// convert counts events and converts them into one request.
func convert(delta bool, events ...store.Event) *colmetricspb.ExportMetricsServiceRequest {
	c := newCounts(delta, t0)
	var batch []result
	for _, e := range events {
		batch = append(batch, c.add(e))
	}
	return newRequest(newResource(map[string]string{"service.name": "gotwampd", "host.name": "h"}), "v1", delta, batch)
}
