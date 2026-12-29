package otlp

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	"google.golang.org/protobuf/proto"
)

// maxResponseSize bounds how much of a response is read.
const maxResponseSize = 64 << 10

// httpTransport sends OTLP/HTTP with protobuf bodies.
type httpTransport struct {
	url    string
	header http.Header
	gzip   bool
	client *http.Client
}

// newHTTPTransport returns a transport that posts to cfg.URLPath at
// cfg.Endpoint with tc, or in plaintext when tc is nil.
//
//declscope:shared // New
func newHTTPTransport(cfg Config, tc *tls.Config) transport {
	u := url.URL{Scheme: "http", Host: cfg.Endpoint, Path: cfg.URLPath}
	if tc != nil {
		u.Scheme = "https"
	}
	t := &httpTransport{url: u.String(), header: http.Header{}, gzip: cfg.Gzip, client: &http.Client{
		Transport: &http.Transport{
			Proxy: http.ProxyFromEnvironment, TLSClientConfig: tc, ForceAttemptHTTP2: true,
			TLSHandshakeTimeout: 10 * time.Second, IdleConnTimeout: 90 * time.Second,
		},
		// A redirect could carry the headers, and so the credentials, to
		// another place: it is an error instead.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	for k, v := range cfg.Headers {
		t.header.Set(k, v)
	}
	t.header.Set("Content-Type", "application/x-protobuf")
	t.header.Set("User-Agent", userAgent(cfg.Version))
	if cfg.Gzip {
		t.header.Set("Content-Encoding", "gzip")
	}
	return t
}

func (t *httpTransport) send(ctx context.Context, msg *colmetricspb.ExportMetricsServiceRequest) (*colmetricspb.ExportMetricsServiceResponse, error) {
	body, err := t.encode(msg)
	if err != nil {
		return nil, &sendError{err: err}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.url, bytes.NewReader(body))
	if err != nil {
		return nil, &sendError{err: err}
	}
	req.Header = t.header.Clone()
	resp, err := t.client.Do(req)
	if err != nil {
		t.reconnect()
		return nil, &sendError{err: err, retry: true}
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize))
	if resp.StatusCode/100 != 2 {
		return nil, httpError(resp)
	}
	if err != nil {
		return nil, &sendError{err: fmt.Errorf("response: %w", err), retry: true}
	}
	out := &colmetricspb.ExportMetricsServiceResponse{}
	if err := proto.Unmarshal(b, out); err != nil {
		// The receiver took the request; only a partial success is lost.
		return &colmetricspb.ExportMetricsServiceResponse{}, nil //nolint:nilerr // see above
	}
	return out, nil
}

// reconnect makes the next request use a new connection: the path of the old
// one may have died without a word. A connection of HTTP/2 is not idle yet when
// its request has just failed, so closing the idle ones does not end it, and
// the old transport would use it again. The old transport closes it itself
// after IdleConnTimeout.
func (t *httpTransport) reconnect() {
	old := t.client.Transport.(*http.Transport) //nolint:forcetypeassert // newHTTPTransport made it
	t.client.Transport = old.Clone()
	old.CloseIdleConnections()
}

func (t *httpTransport) encode(msg *colmetricspb.ExportMetricsServiceRequest) ([]byte, error) {
	b, err := proto.Marshal(msg)
	if err != nil || !t.gzip {
		return b, err
	}
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write(b); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// httpError classifies a response by the OTLP specification (OTLP/HTTP
// response): which statuses may be retried, and the pause of Retry-After.
func httpError(resp *http.Response) *sendError {
	e := &sendError{err: fmt.Errorf("HTTP status %s", resp.Status)}
	switch resp.StatusCode {
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		e.retry = true
		e.after = retryAfter(resp.Header.Get("Retry-After"))
	}
	return e
}

// retryAfter returns the pause a Retry-After header asks for: a number of
// seconds, or the date to wait for (RFC 9110 §10.2.3). It is 0 for a date in
// the past, and when there is no usable value.
func retryAfter(v string) time.Duration {
	if s, err := strconv.ParseUint(v, 10, 31); err == nil {
		return time.Duration(s) * time.Second //nolint:gosec // G115: 31 bits
	}
	if at, err := http.ParseTime(v); err == nil {
		return max(time.Until(at), 0)
	}
	return 0
}

func (t *httpTransport) close() error {
	t.client.CloseIdleConnections()
	return nil
}
