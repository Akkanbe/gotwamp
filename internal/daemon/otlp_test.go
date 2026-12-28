package daemon

import (
	"context"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
)

// otlpCollector is an in-process OTLP receiver that keeps, per session, the
// success data points it got.
type otlpCollector struct {
	colmetricspb.UnimplementedMetricsServiceServer
	mu       sync.Mutex
	sessions map[string]int
	resource map[string]string
	header   []string
}

func otlpAttrs(kvs []*commonpb.KeyValue) map[string]string {
	m := map[string]string{}
	for _, kv := range kvs {
		m[kv.GetKey()] = kv.GetValue().GetStringValue()
	}
	return m
}

func (c *otlpCollector) Export(ctx context.Context, req *colmetricspb.ExportMetricsServiceRequest) (*colmetricspb.ExportMetricsServiceResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	md, _ := metadata.FromIncomingContext(ctx)
	c.header = md.Get("api-key")
	for _, rm := range req.GetResourceMetrics() {
		c.resource = otlpAttrs(rm.GetResource().GetAttributes())
		for _, m := range rm.GetScopeMetrics()[0].GetMetrics() {
			if m.GetName() != "gotwamp.sender.last_run.success" {
				continue
			}
			for _, p := range m.GetGauge().GetDataPoints() {
				if p.GetAsDouble() == 1 {
					c.sessions[otlpAttrs(p.GetAttributes())["session"]]++
				}
			}
		}
	}
	return &colmetricspb.ExportMetricsServiceResponse{}, nil
}

func (c *otlpCollector) got(session string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sessions[session]
}

// otlpSessions gives c a periodic and a continuous session against its own
// Light reflector.
//
//declscope:shared // the test of the JSON Lines status measures with them
func otlpSessions(t *testing.T, c *config.Config) {
	t.Helper()
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := pc.LocalAddr().(*net.UDPAddr)
	_ = pc.Close()
	c.Reflector.Light.Listeners = []config.LightListener{{Listen: addr.String()}}
	p := c.Sender.Defaults
	p.Mode, p.ReceiverPort, p.Interval, p.Count, p.Timeout, p.Padding = "light", addr.Port, 10*time.Millisecond, 5, time.Second, 27
	c.Sender.Sessions = []config.Session{
		{Name: "periodic", Target: "127.0.0.1", TestParams: p, Schedule: config.Schedule{Type: "periodic", Frequency: time.Hour}},
		{Name: "windows", Target: "127.0.0.1", TestParams: p, Schedule: config.Schedule{Type: "continuous", Window: 200 * time.Millisecond}},
	}
}

// TestOTLPExport: the run and window summaries of the configured sessions
// reach an OTLP receiver, with the headers of headers_file, and the
// exporter's counters are on /metrics and in GetStatus.
func TestOTLPExport(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	col := &otlpCollector{sessions: map[string]int{}}
	srv := grpc.NewServer()
	colmetricspb.RegisterMetricsServiceServer(srv, col)
	go func() { _ = srv.Serve(ln) }()
	defer srv.Stop()

	c := testConfig(t)
	otlpSessions(t, c)
	c.Daemon.Metrics.Listen = "127.0.0.1:0"
	o := &c.Export.OTLP
	o.Enabled, o.Endpoint, o.TLS.Insecure, o.FlushInterval = true, ln.Addr().String(), true, 50*time.Millisecond
	o.HeadersFile = filepath.Join(t.TempDir(), "headers")
	o.ResourceAttributes = map[string]string{"service.instance.id": "probe-1", "deployment.environment.name": "test"}
	writeFile(t, o.HeadersFile, "api-key: hunter2\n")
	r := start(t, c, Options{Version: "v1.2.3"})
	waitFor(t, "a run and two windows", func() bool { return col.got("periodic") == 1 && col.got("windows") >= 2 })

	if s := httpGet(t, "http://"+r.d.MetricsAddr().String()+"/metrics"); !strings.Contains(s, "\ngotwamp_otlp_results_sent_total ") || strings.Contains(s, "gotwamp_otlp_results_sent_total 0\n") ||
		!strings.Contains(s, "\ngotwamp_otlp_results_dropped_total 0\n") {
		t.Error("/metrics lacks the OTLP exporter's counters")
	}
	st := daemonStatus(t, r)
	if o := st.GetOtlp(); o.GetEndpoint() != ln.Addr().String() || o.GetProtocol() != "grpc" || o.GetResultsSent() < 3 ||
		o.GetResultsDropped() != 0 || o.GetResultsFailed() != 0 || o.GetLastError() != "" || o.GetLastErrorAt() != nil {
		t.Errorf("GetStatus otlp = %v", o)
	}
	if strings.Contains(st.String(), "hunter2") {
		t.Error("GetStatus shows a header value")
	}
	r.stop(t)

	col.mu.Lock()
	defer col.mu.Unlock()
	for k, want := range map[string]string{
		"service.name": "gotwampd", "service.version": "v1.2.3", "service.instance.id": "probe-1", "deployment.environment.name": "test",
	} {
		if col.resource[k] != want {
			t.Errorf("resource %s = %q, want %q", k, col.resource[k], want)
		}
	}
	if col.resource["host.name"] == "" {
		t.Error("no host.name")
	}
	if len(col.header) != 1 || col.header[0] != "hunter2" {
		t.Errorf("api-key = %q", col.header)
	}
	if strings.Contains(r.logs.String(), "hunter2") {
		t.Error("the logs show a header value")
	}
}

// daemonStatus returns the answer of GetStatus.
//
//declscope:shared // the tests of the JSON Lines status use it
func daemonStatus(t *testing.T, r *running) *gotwampv1.GetStatusResponse {
	t.Helper()
	st, err := gotwampv1.NewDaemonServiceClient(r.conn).GetStatus(t.Context(), &gotwampv1.GetStatusRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// TestOTLPStatusRefused: GetStatus shows why the receiver refuses the
// results.
func TestOTLPStatusRefused(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()
	c := testConfig(t)
	otlpSessions(t, c)
	o := &c.Export.OTLP
	o.Enabled, o.Protocol, o.Endpoint, o.TLS.Insecure, o.FlushInterval = true, "http", ln.Addr().String(), true, 50*time.Millisecond
	r := start(t, c, Options{})
	defer r.stop(t)
	var got *gotwampv1.OTLPStatus
	waitFor(t, "a refused result", func() bool {
		got = daemonStatus(t, r).GetOtlp()
		return got.GetResultsFailed() > 0
	})
	if got.GetProtocol() != "http" || got.GetResultsSent() != 0 || !strings.Contains(got.GetLastError(), "401") ||
		time.Since(got.GetLastErrorAt().AsTime()).Abs() > time.Minute {
		t.Errorf("GetStatus otlp = %v", got)
	}
}

// promValue returns the value of the series that begins with prefix in a
// /metrics page, 0 without one.
//
//declscope:shared // the test of the thresholds of a session needs it
func promValue(t *testing.T, page, prefix string) float64 {
	t.Helper()
	_, rest, ok := strings.Cut(page, "\n"+prefix)
	if !ok {
		return 0
	}
	line, _, _ := strings.Cut(rest, "\n")
	v, err := strconv.ParseFloat(line, 64)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// TestOTLPUnreachable: with nobody at the endpoint the sessions measure on,
// and the shutdown stays within its budget.
func TestOTLPUnreachable(t *testing.T) {
	t.Parallel()
	// A listener that never accepts: connections open, and nothing answers.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	c := testConfig(t)
	otlpSessions(t, c)
	c.Daemon.Metrics.Listen = "127.0.0.1:0"
	o := &c.Export.OTLP
	o.Enabled, o.Endpoint, o.TLS.Insecure, o.QueueSize, o.BatchSize = true, ln.Addr().String(), true, 1, 1
	r := start(t, c, Options{})
	url := "http://" + r.d.MetricsAddr().String() + "/metrics"
	const session = `{mode="light",session="windows",target="127.0.0.1"} `
	waitFor(t, "ten windows and drops", func() bool {
		m := httpGet(t, url)
		return promValue(t, m, `gotwamp_sender_runs_total{mode="light",result="success",session="windows",target="127.0.0.1"} `) >= 10 &&
			promValue(t, m, "gotwamp_otlp_results_dropped_total ") > 0
	})
	m := httpGet(t, url)
	if lost := promValue(t, m, "gotwamp_sender_packets_lost_total"+session); lost != 0 {
		t.Errorf("%v packets lost", lost)
	}
	if sent := promValue(t, m, "gotwamp_otlp_results_sent_total "); sent != 0 {
		t.Errorf("%v results sent to nobody", sent)
	}
	began := time.Now()
	r.stop(t)
	if d := time.Since(began); d > 5*time.Second {
		t.Errorf("shutdown took %v", d)
	}
	if !strings.Contains(r.logs.String(), "did not take every result at shutdown") {
		t.Error("the results lost at shutdown are not logged")
	}
}

// TestOTLPStartup: unusable settings stop the start.
func TestOTLPStartup(t *testing.T) {
	for name, edit := range map[string]func(*config.OTLP){
		"no headers file": func(o *config.OTLP) { o.HeadersFile = "/nonexistent" },
		"no CA":           func(o *config.OTLP) { o.TLS.CA = "/nonexistent" },
	} {
		c := testConfig(t)
		c.Export.OTLP.Enabled, c.Export.OTLP.Endpoint = true, "127.0.0.1:4317"
		edit(&c.Export.OTLP)
		if d, err := Start(t.Context(), c, Options{}); err == nil {
			_ = d.Wait()
			t.Errorf("%s: started", name)
		}
	}
}
