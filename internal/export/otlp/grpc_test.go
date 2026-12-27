package otlp

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"log/slog"
	"net"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/Akkanbe/gotwamp/internal/store"
	"github.com/Akkanbe/gotwamp/internal/testpki"
)

// serveGRPC serves r at addr until the test ends or the function returned
// is called, and returns the address bound.
func serveGRPC(t *testing.T, r *receiver, addr string, opts ...grpc.ServerOption) (string, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	s := grpc.NewServer(opts...)
	colmetricspb.RegisterMetricsServiceServer(s, r)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = s.Serve(ln)
	}()
	end := func() {
		s.Stop()
		<-done
	}
	t.Cleanup(end)
	return ln.Addr().String(), end
}

var plaintext = TLS{Insecure: true}

// TestGRPCDelivery: run and window summaries reach an OTLP receiver with
// their names, attributes, resource, headers and time ranges.
func TestGRPCDelivery(t *testing.T) {
	r := &receiver{}
	addr, _ := serveGRPC(t, r, "127.0.0.1:0")
	x := newExporter(t, Config{
		Endpoint: addr, TLS: plaintext, Gzip: true, Version: "v1.2.3", FlushInterval: 10 * time.Millisecond,
		Headers: map[string]string{"X-Scope-OrgID": "tenant"}, Resource: map[string]string{"service.name": "gotwampd"},
	})
	end := time.Now()
	x.Publish(summaryEvent(store.EventRunSummary, beta, end))
	x.Publish(summaryEvent(store.EventWindowSummary, alpha, end))
	waitFor(t, "both summaries", func() bool { return x.Stats().Sent == 2 })

	reqs := r.received()
	if got := attrText(reqs[0].GetResourceMetrics()[0].GetResource().GetAttributes()); got != "service.name=gotwampd" {
		t.Errorf("resource = %s", got)
	}
	ps := points(reqs...)
	for _, attrs := range []string{alphaAttrs, "mode=full,session=beta,target=192.0.2.11"} {
		p := ps["gotwamp.sender.last_run.loss{"+attrs+"}"]
		if len(p) != 1 || p[0].GetAsDouble() != 0.03 || p[0].GetTimeUnixNano() != uint64(end.UnixNano()) ||
			p[0].GetStartTimeUnixNano() != uint64(end.Add(-10*time.Second).UnixNano()) {
			t.Errorf("last_run.loss{%s} = %v", attrs, p)
		}
	}
	if got := r.md.Get("x-scope-orgid"); len(got) != 1 || got[0] != "tenant" {
		t.Errorf("header = %v", got)
	}
	if got := r.md.Get("user-agent"); len(got) != 1 || !strings.HasPrefix(got[0], "gotwampd/v1.2.3") {
		t.Errorf("user agent = %v", got)
	}
}

// TestGRPCMutualTLS: the receiver is verified, and gets a client
// certificate; a receiver of another CA gets nothing.
func TestGRPCMutualTLS(t *testing.T) {
	ca, other := testpki.NewCA(t, "ca"), testpki.NewCA(t, "other")
	srv, client := ca.Server("collector"), ca.Client("probe")
	cert, err := tls.LoadX509KeyPair(srv.Cert, srv.Key)
	if err != nil {
		t.Fatal(err)
	}
	pem, err := os.ReadFile(ca.Path)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(pem)
	r := &receiver{}
	addr, _ := serveGRPC(t, r, "127.0.0.1:0", grpc.Creds(credentials.NewTLS(&tls.Config{
		MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}, ClientCAs: pool, ClientAuth: tls.RequireAndVerifyClientCert,
	})))

	x := newExporter(t, Config{Endpoint: addr, TLS: TLS{CA: ca.Path, Cert: client.Cert, Key: client.Key}})
	publish(x, 1)
	if err := stop(t, x, 10*time.Second); err != nil || len(r.received()) != 1 {
		t.Errorf("mutual TLS: %v, %d requests", err, len(r.received()))
	}

	var logs bytes.Buffer
	x = newExporter(t, Config{
		Endpoint: addr, TLS: TLS{CA: other.Path, Cert: client.Cert, Key: client.Key},
		Headers: map[string]string{"authorization": "Bearer hunter2"}, FlushInterval: time.Millisecond,
		Logger: slog.New(slog.NewTextHandler(&logs, nil)),
	})
	publish(x, 1)
	time.Sleep(200 * time.Millisecond)
	if err := stop(t, x, 2*time.Second); err == nil || len(r.received()) != 1 {
		t.Errorf("untrusted receiver: %v, %d requests", err, len(r.received()))
	}
	if l := logs.String(); !strings.Contains(l, "OTLP export failing") || strings.Contains(l, "hunter2") {
		t.Errorf("logs: %s", l)
	}

	for name, bad := range map[string]TLS{
		"no CA file":     {CA: "/nonexistent"},
		"CA without PEM": {CA: client.Key},
		"cert alone":     {Cert: client.Cert},
		"swapped":        {Cert: client.Key, Key: client.Cert},
	} {
		if _, err := New(Config{Endpoint: addr, TLS: bad}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := New(Config{}); err == nil {
		t.Error("an empty endpoint was accepted")
	}
}

// slowest publishes n results and returns how long the slowest call took.
func slowest(x *Exporter, n int) time.Duration {
	e := summaryEvent(store.EventRunSummary, alpha, time.Now())
	var worst time.Duration
	for range n {
		began := time.Now()
		x.Publish(e)
		worst = max(worst, time.Since(began))
	}
	return worst
}

// publishLimit is far above what Publish takes, for a loaded test machine,
// and far below any network wait.
const publishLimit = 100 * time.Millisecond

// TestGRPCReceiverDown: Publish never waits for a receiver that is down,
// drops are counted, and the queued results arrive once it is up.
func TestGRPCReceiverDown(t *testing.T) {
	r := &receiver{}
	addr, end := serveGRPC(t, r, "127.0.0.1:0")
	end() // the port is free again, and refuses connections
	x := newExporter(t, Config{Endpoint: addr, TLS: plaintext, QueueSize: 10, BatchSize: 5, FlushInterval: time.Millisecond})
	if d := slowest(x, 5000); d > publishLimit {
		t.Errorf("Publish took %v with the receiver down", d)
	}
	if s := x.Stats(); s.Dropped < 4980 || s.Sent != 0 {
		t.Errorf("Stats = %+v, want most results dropped", s)
	}

	serveGRPC(t, r, addr)
	waitFor(t, "the queue to drain", func() bool { s := x.Stats(); return s.Sent+s.Dropped == 5000 })
	s := x.Stats()
	if s.Sent < 10 || s.Failed != 0 {
		t.Errorf("Stats = %+v, want the queue sent", s)
	}
	// The next result carries the counts of those that were dropped.
	publish(x, 1)
	waitFor(t, "one more", func() bool { return x.Stats().Sent == s.Sent+1 })
	p := points(r.received()...)["gotwamp.sender.packets.sent{"+alphaAttrs+"}"]
	if got := p[len(p)-1].GetAsInt(); got != 5001*100 {
		t.Errorf("packets.sent = %d, want %d", got, 5001*100)
	}
}

// TestGRPCReceiverStalls: Publish never waits for a receiver that takes
// requests and does not answer, and the shutdown keeps its deadline.
func TestGRPCReceiverStalls(t *testing.T) {
	called := make(chan struct{}, 100)
	r := &receiver{answer: func(ctx context.Context) (*colmetricspb.ExportMetricsServiceResponse, error) {
		called <- struct{}{}
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	addr, _ := serveGRPC(t, r, "127.0.0.1:0")
	x := newExporter(t, Config{Endpoint: addr, TLS: plaintext, QueueSize: 10, BatchSize: 1})
	publish(x, 1)
	<-called
	if d := slowest(x, 5000); d > publishLimit {
		t.Errorf("Publish took %v with the receiver stalling", d)
	}
	if s := x.Stats(); s.Dropped != 4990 {
		t.Errorf("Stats = %+v, want 4990 dropped", s)
	}
	began := time.Now()
	if err := stop(t, x, 300*time.Millisecond); err == nil || time.Since(began) > 2*time.Second {
		t.Errorf("Shutdown = %v after %v", err, time.Since(began))
	}
	if s := x.Stats(); s.Dropped != 5001 || s.Sent != 0 {
		t.Errorf("Stats = %+v, want every result dropped", s)
	}
}

// TestGRPCTimeout: an attempt ends at the timeout, and the next one goes out
// on a new connection.
func TestGRPCTimeout(t *testing.T) {
	var calls atomic.Int32 // the handler of the retry can run beside that of the first attempt
	r := &receiver{answer: func(ctx context.Context) (*colmetricspb.ExportMetricsServiceResponse, error) {
		if calls.Add(1) == 1 {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return nil, nil //nolint:nilnil // go on
	}}
	addr, _ := serveGRPC(t, r, "127.0.0.1:0")
	x := newExporter(t, Config{Endpoint: addr, TLS: plaintext, BatchSize: 1, Timeout: 50 * time.Millisecond})
	publish(x, 1)
	waitFor(t, "the second attempt", func() bool { return x.Stats().Sent == 1 })
}

// TestPartialSuccess: rejected data points are counted and reported once.
func TestPartialSuccess(t *testing.T) {
	r := &receiver{answer: func(context.Context) (*colmetricspb.ExportMetricsServiceResponse, error) {
		return &colmetricspb.ExportMetricsServiceResponse{PartialSuccess: &colmetricspb.ExportMetricsPartialSuccess{
			RejectedDataPoints: 3, ErrorMessage: "too old",
		}}, nil
	}}
	addr, _ := serveGRPC(t, r, "127.0.0.1:0")
	var logs bytes.Buffer
	x := newExporter(t, Config{Endpoint: addr, TLS: plaintext, BatchSize: 1, Logger: slog.New(slog.NewTextHandler(&logs, nil))})
	publish(x, 2)
	if err := stop(t, x, 10*time.Second); err != nil {
		t.Error(err)
	}
	wantStats(t, x, Stats{Sent: 2, RejectedPoints: 6})
	if strings.Count(logs.String(), "too old") != 1 {
		t.Errorf("logs: %s", logs.String())
	}
}

func TestGRPCErrors(t *testing.T) {
	throttled, err := status.New(codes.ResourceExhausted, "").WithDetails(&errdetails.RetryInfo{RetryDelay: durationpb.New(7 * time.Second)})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		st    *status.Status
		retry bool
		after time.Duration
	}{
		{status.New(codes.Unavailable, ""), true, 0},
		{status.New(codes.DeadlineExceeded, ""), true, 0},
		{status.New(codes.Aborted, ""), true, 0},
		{status.New(codes.ResourceExhausted, ""), false, 0},
		{throttled, true, 7 * time.Second},
		{status.New(codes.Unauthenticated, ""), false, 0},
		{status.New(codes.InvalidArgument, ""), false, 0},
		{status.New(codes.Unimplemented, ""), false, 0},
	} {
		e := grpcError(tc.st)
		if e.retry != tc.retry || e.after != tc.after || status.Code(errors.Unwrap(e)) != tc.st.Code() {
			t.Errorf("%v: %+v", tc.st.Code(), e)
		}
	}
}
