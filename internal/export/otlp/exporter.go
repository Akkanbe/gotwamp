// Package otlp exports the results of the monitoring sessions as OTLP
// metrics to an OpenTelemetry Collector or any other OTLP receiver
// (SPEC §9.11, ADR 0018), over gRPC or HTTP.
//
// Publish only updates counters and queues; one goroutine converts, batches,
// sends and retries, so that a slow or unreachable receiver never holds up a
// measurement (SPEC §4.4).
package otlp

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	"google.golang.org/protobuf/proto"

	"github.com/Akkanbe/gotwamp/internal/store"
)

// Defaults of SPEC Appendix A.
const (
	defaultTimeout       = 10 * time.Second
	defaultQueueSize     = 2048
	defaultBatchSize     = 64
	defaultFlushInterval = 5 * time.Second
)

// Backoff between the attempts to send one batch, and how long a batch is
// retried before it is given up for the next one. The values are those of the
// exporters of the OpenTelemetry Collector, with a shorter first pause.
const (
	firstBackoff = time.Second
	maxBackoff   = 30 * time.Second
	maxRetryTime = 5 * time.Minute
)

// maxRequestSize splits a batch whose request would be larger, below the
// 4 MiB that a gRPC receiver accepts by default.
const maxRequestSize = 3 << 20

// Config parameterizes an Exporter.
type Config struct {
	// Endpoint is the host:port of the receiver.
	Endpoint string
	// HTTP sends OTLP/HTTP with protobuf bodies instead of OTLP/gRPC.
	HTTP bool
	// URLPath is the path of the metrics service over HTTP, such as
	// /v1/metrics.
	URLPath string
	// Gzip compresses the requests.
	Gzip bool
	// TLS secures the connection.
	TLS TLS
	// Headers are sent with every request. The values may be secrets: they
	// appear in no log and no error.
	Headers map[string]string
	// Timeout bounds each attempt to send a request. Zero means 10 s.
	Timeout time.Duration
	// QueueSize is how many results may wait. Zero means 2048.
	QueueSize int
	// BatchSize is how many results go into one request at most. Zero means
	// 64.
	BatchSize int
	// FlushInterval is how long a result waits for a batch to fill up. Zero
	// means 5 s.
	FlushInterval time.Duration
	// Delta exports the counters with delta temporality instead of
	// cumulative.
	Delta bool
	// Resource are the resource attributes that identify the daemon.
	Resource map[string]string
	// Version is the version of gotwampd.
	Version string
	// Logger receives a warning when exporting starts failing and a notice
	// when it recovers. Nil discards them.
	Logger *slog.Logger
}

// Stats counts what became of the results.
type Stats struct {
	// Sent counts the results the receiver took.
	Sent uint64
	// Dropped counts the results that never got their turn: the queue was
	// full, or the shutdown deadline passed.
	Dropped uint64
	// Failed counts the results given up: refused by the receiver, or
	// retried in vain.
	Failed uint64
	// RejectedPoints counts the data points a receiver refused out of
	// requests it otherwise took (OTLP partial success).
	RejectedPoints uint64
}

// Exporter exports events over OTLP. It implements store.ResultSink.
type Exporter struct {
	cfg       Config
	resource  *resourcepb.Resource
	transport transport
	log       *slog.Logger
	// secrets match the header values that clean blanks.
	secrets []*regexp.Regexp

	mu     sync.Mutex // guards counts, closed and sending on ch
	counts *counts
	closed bool
	ch     chan result

	// closing is closed when Shutdown begins; ctx ends at its deadline.
	closing chan struct{}
	ctx     context.Context //nolint:containedctx // the exporter's lifetime
	abort   context.CancelFunc
	done    chan struct{}

	sent, dropped, failed, rejected atomic.Uint64
	// lastErr is the failure of the latest attempt, nil after a success.
	lastErr atomic.Pointer[failure]

	// failing belongs to the sending goroutine: exporting fails since the
	// last warning.
	failing bool
}

// failure is a failed attempt to send.
type failure struct {
	text string
	at   time.Time
}

// New returns a running Exporter. It fails on unusable settings, such as
// certificates that cannot be read, but not when the receiver is unreachable:
// it connects in the background.
func New(cfg Config) (*Exporter, error) {
	if cfg.Endpoint == "" {
		return nil, errors.New("otlp: endpoint is empty")
	}
	tc, err := cfg.TLS.config(cfg.Endpoint)
	if err != nil {
		return nil, fmt.Errorf("otlp: %w", err)
	}
	var t transport
	if cfg.HTTP {
		t = newHTTPTransport(cfg, tc)
	} else if t, err = newGRPCTransport(cfg, tc); err != nil {
		return nil, fmt.Errorf("otlp: %w", err)
	}
	return start(cfg, t), nil
}

// start returns an Exporter that sends through t.
func start(cfg Config, t transport) *Exporter {
	if cfg.Timeout <= 0 {
		cfg.Timeout = defaultTimeout
	}
	if cfg.QueueSize <= 0 {
		cfg.QueueSize = defaultQueueSize
	}
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = defaultBatchSize
	}
	if cfg.FlushInterval <= 0 {
		cfg.FlushInterval = defaultFlushInterval
	}
	x := &Exporter{
		cfg:       cfg,
		resource:  newResource(cfg.Resource),
		transport: t,
		log:       cfg.Logger,
		secrets:   secretPatterns(cfg.Headers),
		counts:    newCounts(cfg.Delta, time.Now()),
		ch:        make(chan result, cfg.QueueSize),
		closing:   make(chan struct{}),
		done:      make(chan struct{}),
	}
	if x.log == nil {
		x.log = slog.New(slog.DiscardHandler)
	}
	x.ctx, x.abort = context.WithCancel(context.Background())
	go x.loop()
	return x
}

// Publish queues the summaries, failures and skipped runs of the monitoring
// sessions; per-packet events and ad hoc measurements (ADR 0009) are not
// exported. It never blocks: when the queue is full, or the Exporter is shut
// down, e is dropped and counted.
func (x *Exporter) Publish(e store.Event) {
	switch e.Kind {
	case store.EventRunSummary, store.EventWindowSummary, store.EventRunError, store.EventRunSkipped:
	default:
		return
	}
	if e.Session.Name == "" {
		return
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	// The totals count a dropped result too: the next one delivered brings
	// the receiver's cumulative counters up to date.
	r := x.counts.add(e)
	if x.closed {
		x.dropped.Add(1)
		return
	}
	select {
	case x.ch <- r:
	default:
		x.dropped.Add(1)
	}
}

// Forget drops the totals of a deleted session. A later session of that name
// starts from zero.
func (x *Exporter) Forget(session string) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.counts.forget(session, time.Now())
}

// Stats returns what became of the results so far.
func (x *Exporter) Stats() Stats {
	return Stats{
		Sent: x.sent.Load(), Dropped: x.dropped.Load(), Failed: x.failed.Load(), RejectedPoints: x.rejected.Load(),
	}
}

// Queued returns how many results wait in the queue, without the batch being
// sent.
func (x *Exporter) Queued() int { return len(x.ch) }

// LastError returns why and when the latest attempt to send failed, or an
// empty text when it succeeded. The text holds no header values.
func (x *Exporter) LastError() (text string, at time.Time) {
	if f := x.lastErr.Load(); f != nil {
		return f.text, f.at
	}
	return "", time.Time{}
}

// Shutdown sends the queued results until ctx is done, or until an attempt
// fails: with the end near, a receiver that does not answer is not waited
// for. What is left is dropped and counted. It returns nil when every queued
// result was sent or refused by the receiver. Results published afterwards
// are dropped. It may be called more than once.
func (x *Exporter) Shutdown(ctx context.Context) error {
	x.mu.Lock()
	before := x.dropped.Load()
	if !x.closed {
		x.closed = true
		close(x.closing)
		close(x.ch)
	}
	x.mu.Unlock()
	select {
	case <-x.done:
	case <-ctx.Done():
		x.abort()
		<-x.done // every wait of the goroutine ends with x.ctx
	}
	if n := x.dropped.Load() - before; n > 0 {
		return fmt.Errorf("otlp: shutdown: %d results not sent", n)
	}
	return nil
}

// loop batches and sends until Shutdown closed the queue and it is empty.
func (x *Exporter) loop() {
	defer close(x.done)
	defer x.abort()
	defer func() { _ = x.transport.close() }()
	for {
		first, ok := <-x.ch
		if !ok {
			return
		}
		if !x.deliver(x.fill(first)) {
			for range x.ch {
				x.dropped.Add(1)
			}
			return
		}
	}
}

// fill collects the batch that begins with first: until it is full, the
// flush interval has passed or the queue is closed.
func (x *Exporter) fill(first result) []result {
	batch := append(make([]result, 0, x.cfg.BatchSize), first)
	t := time.NewTimer(x.cfg.FlushInterval)
	defer t.Stop()
	for len(batch) < x.cfg.BatchSize {
		select {
		case r, ok := <-x.ch:
			if !ok {
				return batch
			}
			batch = append(batch, r)
		case <-t.C:
			return batch
		}
	}
	return batch
}

// deliver sends batch, retrying as long as it may help, and counts it as
// sent or failed. It reports false, having counted it as dropped, when the
// shutdown cut it short.
func (x *Exporter) deliver(batch []result) bool {
	req := newRequest(x.resource, x.cfg.Version, x.cfg.Delta, batch)
	if len(batch) > 1 && proto.Size(req) > maxRequestSize {
		half := len(batch) / 2
		if !x.deliver(batch[:half]) {
			x.dropped.Add(uint64(len(batch) - half)) //nolint:gosec // G115: positive
			return false
		}
		return x.deliver(batch[half:])
	}
	began := time.Now()
	pause := firstBackoff
	for {
		err := x.attempt(req)
		if err == nil {
			x.recovered()
			x.sent.Add(uint64(len(batch)))
			return true
		}
		var se *sendError
		if !errors.As(err, &se) || !se.retry || time.Since(began) >= maxRetryTime {
			x.fail(err)
			x.failed.Add(uint64(len(batch)))
			return true
		}
		if x.stopping() {
			x.dropped.Add(uint64(len(batch)))
			return false
		}
		x.fail(err)
		// Up to half the pause less, so that the daemons that lost the same
		// receiver do not come back in step; never less than it asked for.
		wait := max(pause-rand.N(pause/2), min(se.after, maxRetryTime)) //nolint:gosec // G404: jitter, not a secret
		pause = min(2*pause, maxBackoff)
		t := time.NewTimer(wait)
		select {
		case <-t.C:
		case <-x.closing: // one last attempt
			t.Stop()
		}
	}
}

// attempt sends req once.
func (x *Exporter) attempt(req *colmetricspb.ExportMetricsServiceRequest) error {
	ctx, cancel := context.WithTimeout(x.ctx, x.cfg.Timeout)
	defer cancel()
	resp, err := x.transport.send(ctx, req)
	if err != nil {
		return err
	}
	if p := resp.GetPartialSuccess(); p.GetRejectedDataPoints() > 0 {
		n := uint64(p.GetRejectedDataPoints()) //nolint:gosec // G115: positive
		if x.rejected.Add(n) == n {
			x.log.Warn("OTLP receiver rejected data points; later rejections are only counted",
				"endpoint", x.cfg.Endpoint, "points", n, "reason", x.clean(p.GetErrorMessage()))
		}
	}
	return nil
}

// stopping reports whether Shutdown has begun.
func (x *Exporter) stopping() bool {
	select {
	case <-x.closing:
		return true
	default:
		return false
	}
}

// maxErrorText bounds the error texts, which may come from the receiver.
const maxErrorText = 512

// maxCleanInput bounds how much of such a text clean searches for header
// values.
const maxCleanInput = 8 << 10

// secretPatterns returns patterns that match the words of the header values,
// as they are or escaped: a receiver may repeat a value in quotes (Go's %q) or
// in JSON, where some characters follow a backslash or become \u00XX, or both
// one inside the other. Words under 4 octets are left out: they are no
// secrets, and removing them would garble the text.
func secretPatterns(headers map[string]string) []*regexp.Regexp {
	var words []string
	for _, v := range headers {
		words = append(words, strings.Fields(v)...) // "Bearer TOKEN" may come back as TOKEN alone
	}
	// The longest first: a word may be part of another one.
	slices.SortFunc(words, func(a, b string) int { return len(b) - len(a) })
	var out []*regexp.Regexp
	for _, w := range words {
		if len(w) < 4 {
			continue
		}
		var p strings.Builder
		for _, c := range w {
			fmt.Fprintf(&p, `\\*(?:%s|\\(?i:u%04x|x%02x))`, regexp.QuoteMeta(string(c)), c, c)
		}
		out = append(out, regexp.MustCompile(p.String()))
	}
	return out
}

// clean makes a text that may come from the receiver fit to show: valid
// UTF-8 of bounded length, without the header values, which a receiver may
// repeat when it refuses them.
func (x *Exporter) clean(text string) string {
	// Matching costs the length of the text times that of the header values,
	// so only the start of a long text is searched. It is cut at a space,
	// which no word of a header value holds, escaped or not: a cut inside a
	// value would leave its first octets unmatched, and blanking what comes
	// before could move them into the part that is shown.
	long := false
	if len(text) > maxCleanInput {
		cut := strings.LastIndexAny(text[:maxCleanInput], " \t\r\n")
		if cut < 0 {
			return fmt.Sprintf("(%d octets without a space, not shown)", len(text))
		}
		text, long = text[:cut], true
	}
	for _, p := range x.secrets {
		text = p.ReplaceAllLiteralString(text, "***")
	}
	switch {
	case len(text) > maxErrorText:
		text = text[:maxErrorText] + "..."
	case long:
		text += "..."
	}
	return strings.ToValidUTF8(text, "?")
}

// fail records err as the last error, and logs it when exporting was fine
// until now: an unreachable receiver fails every attempt, and one line says
// it.
func (x *Exporter) fail(err error) {
	text := x.clean(err.Error())
	x.lastErr.Store(&failure{text: text, at: time.Now()})
	if !x.failing {
		x.failing = true
		x.log.Warn("OTLP export failing; results are dropped once the queue is full",
			"endpoint", x.cfg.Endpoint, "error", text)
	}
}

// recovered clears the last error, and logs the first success after a
// failure.
func (x *Exporter) recovered() {
	x.lastErr.Store(nil)
	if x.failing {
		x.failing = false
		x.log.Info("OTLP export recovered", "endpoint", x.cfg.Endpoint,
			"dropped_total", x.dropped.Load(), "failed_total", x.failed.Load())
	}
}
