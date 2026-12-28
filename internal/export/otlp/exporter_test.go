package otlp

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	"google.golang.org/grpc"

	"github.com/Akkanbe/gotwamp/internal/store"
)

// fakeTransport records when requests arrive; answer decides their fate.
type fakeTransport struct {
	reqs   []*colmetricspb.ExportMetricsServiceRequest
	at     []time.Time
	answer func(ctx context.Context, attempt int) error
	closed bool
}

func (f *fakeTransport) send(ctx context.Context, req *colmetricspb.ExportMetricsServiceRequest) (*colmetricspb.ExportMetricsServiceResponse, error) {
	f.at = append(f.at, time.Now())
	if f.answer != nil {
		if err := f.answer(ctx, len(f.at)); err != nil {
			return nil, err
		}
	}
	f.reqs = append(f.reqs, req)
	return &colmetricspb.ExportMetricsServiceResponse{}, nil
}

func (f *fakeTransport) close() error {
	f.closed = true
	return nil
}

var (
	errDown    = &sendError{err: errors.New("connection refused"), retry: true}
	errRefused = &sendError{err: errors.New("permission denied")}
)

func TestBatchAndFlushInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeTransport{}
		x := start(Config{BatchSize: 3, FlushInterval: 5 * time.Second}, f)
		began := time.Now()
		publish(x, 4) // a full batch goes out at once, the rest waits
		synctest.Wait()
		if len(f.reqs) != 1 || size(f.reqs[0]) != 3 {
			t.Fatalf("%d requests after a full batch", len(f.reqs))
		}
		time.Sleep(4 * time.Second)
		publish(x, 1)
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if len(f.reqs) != 2 || size(f.reqs[1]) != 2 || f.at[1].Sub(began) != 5*time.Second {
			t.Fatalf("requests at %v, want the second 5s after its first result", f.at)
		}
		publish(x, 1)
		if err := stop(t, x, time.Second); err != nil || len(f.reqs) != 3 || !f.closed {
			t.Errorf("Shutdown = %v with %d requests, closed %v", err, len(f.reqs), f.closed)
		}
		publish(x, 1) // after the shutdown
		wantStats(t, x, Stats{Sent: 6, Dropped: 1})
		if err := stop(t, x, time.Second); err != nil {
			t.Errorf("second Shutdown = %v", err)
		}
	})
}

func TestNotExported(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeTransport{}
		x := start(Config{}, f)
		x.Publish(store.Event{Kind: store.EventPacket, Session: alpha})
		x.Publish(store.Event{Kind: store.EventLost, Session: alpha})
		x.Publish(summaryEvent(store.EventRunSummary, &store.SessionInfo{Target: "192.0.2.1", Mode: "light"}, time.Now())) // ad hoc (ADR 0009)
		if err := stop(t, x, time.Second); err != nil || len(f.reqs) != 0 {
			t.Errorf("%d requests, %v", len(f.reqs), err)
		}
		wantStats(t, x, Stats{})
	})
}

// TestBackoff: a receiver that is down is retried after growing pauses, and
// the results reach it once it is back.
func TestBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var logs bytes.Buffer
		f := &fakeTransport{answer: func(_ context.Context, n int) error {
			if n <= 7 {
				return errDown
			}
			return nil
		}}
		x := start(Config{BatchSize: 1, Logger: slog.New(slog.NewTextHandler(&logs, nil))}, f)
		publish(x, 2)
		time.Sleep(3 * time.Minute)
		synctest.Wait()
		wantStats(t, x, Stats{Sent: 2})
		limit := time.Second
		for i := 1; i < 8; i++ {
			if d := f.at[i].Sub(f.at[i-1]); d > limit || d < limit/2 {
				t.Errorf("pause %d = %v, want %v-%v", i, d, limit/2, limit)
			}
			limit = min(2*limit, 30*time.Second)
		}
		if n := strings.Count(logs.String(), "OTLP export failing"); n != 1 || !strings.Contains(logs.String(), "OTLP export recovered") {
			t.Errorf("logs:\n%s", logs.String())
		}
		_ = stop(t, x, time.Second)
	})
}

// TestRetryAfter: the pause the receiver asks for is kept.
func TestRetryAfter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeTransport{answer: func(_ context.Context, n int) error {
			if n == 1 {
				return &sendError{err: errors.New("throttled"), retry: true, after: 42 * time.Second}
			}
			return nil
		}}
		x := start(Config{BatchSize: 1}, f)
		publish(x, 1)
		time.Sleep(time.Minute)
		synctest.Wait()
		if len(f.at) != 2 || f.at[1].Sub(f.at[0]) != 42*time.Second {
			t.Errorf("attempts at %v", f.at)
		}
		_ = stop(t, x, time.Second)
	})
}

// TestGiveUp: what the receiver refuses, or cannot take for five minutes, is
// counted as failed and makes way for the next batch.
func TestGiveUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeTransport{answer: func(context.Context, int) error { return errRefused }}
		x := start(Config{BatchSize: 2}, f)
		publish(x, 4)
		synctest.Wait()
		if len(f.at) != 2 {
			t.Errorf("%d attempts, want one per batch", len(f.at))
		}
		wantStats(t, x, Stats{Failed: 4})

		f.answer = func(context.Context, int) error { return errDown }
		publish(x, 2)
		time.Sleep(4 * time.Minute)
		wantStats(t, x, Stats{Failed: 4})
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		wantStats(t, x, Stats{Failed: 6})
		_ = stop(t, x, time.Second)
	})
}

// TestQueueFull: Publish drops and counts when the queue is full, and the
// totals still count what was dropped.
func TestQueueFull(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		up := make(chan struct{})
		f := &fakeTransport{answer: func(ctx context.Context, _ int) error {
			select {
			case <-up:
				return nil
			case <-ctx.Done():
				return &sendError{err: ctx.Err(), retry: true}
			}
		}}
		x := start(Config{BatchSize: 1, QueueSize: 3, Timeout: time.Hour}, f)
		publish(x, 1)
		synctest.Wait() // in flight
		publish(x, 10)
		wantStats(t, x, Stats{Dropped: 7})
		if n := x.Queued(); n != 3 {
			t.Errorf("Queued = %d, want 3", n)
		}
		close(up)
		synctest.Wait()
		wantStats(t, x, Stats{Sent: 4, Dropped: 7})
		publish(x, 1)
		synctest.Wait()
		p := points(f.reqs...)["gotwamp.sender.packets.sent{"+alphaAttrs+"}"]
		if n := len(p); n != 5 || p[n-1].GetAsInt() != 1200 {
			t.Errorf("packets.sent after 12 results = %v", p)
		}
		_ = stop(t, x, time.Second)
	})
}

// TestDroppedResultsCaughtUp: the next result delivered brings the cumulative
// counters up to date, whatever its kind and that of the results dropped, and
// a result keeps the values it was queued with (ADR 0018).
func TestDroppedResultsCaughtUp(t *testing.T) {
	stage := func(s string) string {
		return "gotwamp.sender.run_errors{link=a,mode=light,session=alpha,site=tokyo,stage=" + s + ",target=192.0.2.10}"
	}
	const sent = "gotwamp.sender.packets.sent{" + alphaAttrs + "}"
	synctest.Test(t, func(t *testing.T) {
		up := make(chan struct{})
		f := &fakeTransport{answer: func(context.Context, int) error {
			<-up
			return nil
		}}
		x := start(Config{BatchSize: 1, QueueSize: 1, Timeout: time.Hour}, f)
		x.Publish(errorEvent(alpha, time.Now(), "connect"))
		synctest.Wait()                                     // in flight
		x.Publish(errorEvent(alpha, time.Now(), "connect")) // in the queue
		x.Publish(errorEvent(alpha, time.Now(), "connect")) // dropped, like the next two
		x.Publish(errorEvent(alpha, time.Now(), "setup"))
		publish(x, 1)
		close(up)
		synctest.Wait()
		wantStats(t, x, Stats{Sent: 2, Dropped: 3})
		ps := points(f.reqs...)
		if c := ps[stage("connect")]; len(c) != 2 || c[0].GetAsInt() != 1 || c[1].GetAsInt() != 2 || ps[stage("setup")] != nil {
			t.Errorf("before the drops: connect %v, setup %v", c, ps[stage("setup")])
		}

		publish(x, 1)
		synctest.Wait()
		ps = points(f.reqs[2])
		for key, want := range map[string]int64{stage("connect"): 3, stage("setup"): 1, sent: 200} {
			if p := ps[key]; len(p) != 1 || p[0].GetAsInt() != want {
				t.Errorf("with a summary: %s = %v, want %d", key, p, want)
			}
		}
		x.Publish(errorEvent(alpha, time.Now(), "test"))
		synctest.Wait()
		ps = points(f.reqs[3])
		for key, want := range map[string]int64{stage("connect"): 3, stage("setup"): 1, stage("test"): 1, sent: 200} {
			if p := ps[key]; len(p) != 1 || p[0].GetAsInt() != want {
				t.Errorf("with a failure: %s = %v, want %d", key, p, want)
			}
		}
		_ = stop(t, x, time.Second)
	})
}

// TestShutdown: with the receiver down, the shutdown makes one last attempt
// at once; with a receiver that stalls it returns at its deadline. What is
// left is counted as dropped.
func TestShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeTransport{answer: func(context.Context, int) error { return errDown }}
		x := start(Config{BatchSize: 2}, f)
		publish(x, 7)
		time.Sleep(time.Minute) // in a long pause
		synctest.Wait()
		n, began := len(f.at), time.Now()
		if err := stop(t, x, 2*time.Second); err == nil || time.Since(began) != 0 || len(f.at) != n+1 {
			t.Errorf("down: Shutdown = %v after %v and %d more attempts", err, time.Since(began), len(f.at)-n)
		}
		wantStats(t, x, Stats{Dropped: 7})

		f = &fakeTransport{answer: func(ctx context.Context, _ int) error {
			<-ctx.Done()
			return &sendError{err: ctx.Err(), retry: true}
		}}
		x = start(Config{}, f)
		publish(x, 7)
		began = time.Now()
		if err := stop(t, x, 2*time.Second); err == nil || time.Since(began) != 2*time.Second || !f.closed {
			t.Errorf("stalled: Shutdown = %v after %v, closed %v", err, time.Since(began), f.closed)
		}
		wantStats(t, x, Stats{Dropped: 7})
	})
}

// TestLargeBatch: a request beyond what gRPC receivers accept is split.
func TestLargeBatch(t *testing.T) {
	big := *alpha
	big.Labels = map[string]string{}
	for i := range 8 {
		big.Labels[fmt.Sprintf("label%d", i)] = strings.Repeat("x", 256)
	}
	const n = 100
	run := func(f *fakeTransport) *Exporter {
		x := start(Config{BatchSize: n}, f)
		for range n {
			x.Publish(summaryEvent(store.EventRunSummary, &big, time.Now()))
		}
		return x
	}
	synctest.Test(t, func(t *testing.T) {
		f := &fakeTransport{}
		x := run(f)
		synctest.Wait()
		got := 0
		for _, r := range f.reqs {
			got += size(r)
		}
		if len(f.reqs) < 2 || got != n {
			t.Errorf("%d results in %d requests", got, len(f.reqs))
		}
		_ = stop(t, x, time.Second)
		wantStats(t, x, Stats{Sent: n})

		// A shutdown between the parts counts every result once.
		f = &fakeTransport{answer: func(_ context.Context, attempt int) error {
			if attempt > 1 {
				return errDown
			}
			return nil
		}}
		x = run(f)
		synctest.Wait()
		_ = stop(t, x, time.Second)
		if s := x.Stats(); s.Sent == 0 || s.Sent+s.Dropped != n {
			t.Errorf("after a cut short delivery: %+v", s)
		}
	})
}

// TestLastError: the failure of the latest attempt is kept with its time until
// an attempt succeeds, and neither it nor the log shows a header value that
// the receiver repeats.
func TestLastError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var logs bytes.Buffer
		reply := &sendError{err: errors.New("bad token acme-hunter2 of acme\xff" + strings.Repeat("x", 2*maxErrorText))}
		f := &fakeTransport{answer: func(_ context.Context, n int) error {
			if n <= 2 {
				return reply
			}
			return nil
		}}
		x := start(Config{
			BatchSize: 1, Logger: slog.New(slog.NewTextHandler(&logs, nil)),
			Headers: map[string]string{"authorization": "Bearer acme-hunter2", "x-tenant": "acme", "x-shard": "a"},
		}, f)
		if text, at := x.LastError(); text != "" || !at.IsZero() {
			t.Errorf("before the first attempt: %q at %v", text, at)
		}
		publish(x, 1)
		synctest.Wait()
		time.Sleep(time.Minute)
		publish(x, 1)
		synctest.Wait()
		text, at := x.LastError()
		if !strings.HasPrefix(text, "bad token *** of ***?xxx") || len(text) > maxErrorText+3 || !at.Equal(time.Now()) {
			t.Errorf("LastError = %q at %v, want the second failure", text, at)
		}
		if s := logs.String(); !strings.Contains(s, "bad token ***") || strings.Contains(s, "hunter2") {
			t.Errorf("log: %s", s)
		}
		publish(x, 1)
		synctest.Wait()
		if text, at := x.LastError(); text != "" || !at.IsZero() {
			t.Errorf("after a success: %q at %v", text, at)
		}
		_ = stop(t, x, time.Second)
	})
}

// TestCleanEscapedSecrets: a header value is blanked too when the receiver
// repeats it in quotes or in JSON.
func TestCleanEscapedSecrets(t *testing.T) {
	const token = `pa"ss\w<o>rd/+x\`
	x := &Exporter{secrets: secretPatterns(map[string]string{"authorization": "Bearer " + token, "x-shard": "a.b"})}
	inJSON, err := json.Marshal(token)
	if err != nil {
		t.Fatal(err)
	}
	for name, form := range map[string]string{
		"plain":               token,
		"%q":                  fmt.Sprintf("%q", token),
		"JSON":                string(inJSON),
		"JSON in %q":          fmt.Sprintf("%q", inJSON),
		"JSON, other escapes": `"pa\u0022ss\\w\u003Co\u003Erd\/\u002Bx\\"`,
	} {
		got := x.clean("bad token " + form + " of a.b")
		// The token ends in a backslash, so the one of a closing \" goes too.
		if want := []string{"bad token *** of a.b", `bad token "***" of a.b`, `bad token "\"***"" of a.b`}; !slices.Contains(want, got) {
			t.Errorf("%s: clean(%s) = %s", name, form, got)
		}
	}
	if got := x.clean(`path C:\words "past" \n`); got != `path C:\words "past" \n` {
		t.Errorf("another text became %s", got)
	}
}

// TestCleanLongText: only the start of a long text is searched for header
// values, and what is shown never holds a part of one.
func TestCleanLongText(t *testing.T) {
	token := strings.Repeat("a", 200) // the costly case: every octet starts a match
	x := &Exporter{secrets: secretPatterns(map[string]string{"authorization": "Bearer " + token})}

	if got := x.clean(strings.Repeat("a", 4<<20)); got != "(4194304 octets without a space, not shown)" {
		t.Errorf("text without a space: %.80s", got)
	}
	// The values blanked before the cut shorten the text, which would bring
	// a value cut in two into view.
	whole := maxCleanInput / (len(token) + 1)
	text := strings.Repeat(token+" ", whole) + token + " and more"
	if got := x.clean(text); got != strings.Repeat("*** ", whole-1)+"***..." {
		t.Errorf("value across the cut: %.80s (%d octets)", got, len(got))
	}
	if got := x.clean("refused " + token + strings.Repeat(" x", 1<<20)); !strings.HasPrefix(got, "refused *** x x") || len(got) != maxErrorText+3 {
		t.Errorf("long text: %.40s (%d octets)", got, len(got))
	}
	if got := x.clean("short " + token); got != "short ***" {
		t.Errorf("short text: %s", got)
	}
}

// TestZonedEndpoint: an endpoint can be an IPv6 address with a zone, with both
// protocols, and the certificate is verified against the address without it.
func TestZonedEndpoint(t *testing.T) {
	for _, overHTTP := range []bool{false, true} {
		x, err := New(Config{Endpoint: "[fe80::1%eth0]:4317", HTTP: overHTTP, TLS: TLS{Insecure: true}})
		if err != nil {
			t.Fatalf("HTTP %v: %v", overHTTP, err)
		}
		_ = stop(t, x, 0)
	}

	ln, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		if os.Getenv("GOTWAMP_REQUIRE_IPV6") != "" {
			t.Fatal(err)
		}
		t.Skipf("no IPv6: %v", err)
	}
	mux := http.NewServeMux()
	r := &receiver{}
	g := grpc.NewServer()
	colmetricspb.RegisterMetricsServiceServer(g, r)
	var posted atomic.Int32
	mux.HandleFunc("/v1/metrics", func(http.ResponseWriter, *http.Request) { posted.Add(1) })
	mux.Handle("/", g)
	srv := httptest.NewUnstartedServer(mux)
	_ = srv.Listener.Close()
	srv.Listener, srv.EnableHTTP2 = ln, true
	srv.StartTLS()
	defer srv.Close()
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	for _, overHTTP := range []bool{false, true} {
		x := newExporter(t, Config{Endpoint: "[::1%lo]:" + port, HTTP: overHTTP, URLPath: "/v1/metrics", TLS: TLS{CA: ca}})
		publish(x, 1)
		if err := stop(t, x, 10*time.Second); err != nil {
			t.Errorf("HTTP %v: %v", overHTTP, err)
		}
	}
	if posted.Load() != 1 || len(r.received()) != 1 {
		t.Errorf("%d requests over HTTP and %d over gRPC, want 1 each", posted.Load(), len(r.received()))
	}
}
