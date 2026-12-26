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
		// The path may have died without a word: connect anew next time.
		t.client.CloseIdleConnections()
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
		if s, err := strconv.ParseUint(resp.Header.Get("Retry-After"), 10, 31); err == nil {
			e.after = time.Duration(s) * time.Second //nolint:gosec // G115: 31 bits
		}
	}
	return e
}

func (t *httpTransport) close() error {
	t.client.CloseIdleConnections()
	return nil
}
