package otlp

import (
	"compress/gzip"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	"google.golang.org/protobuf/proto"
)

// TestHTTPDelivery: OTLP/HTTP posts a protobuf request to the URL path, over
// TLS, compressed or not.
func TestHTTPDelivery(t *testing.T) {
	for _, zip := range []bool{true, false} {
		var got colmetricspb.ExportMetricsServiceRequest
		var header http.Header
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			header = r.Header
			var body io.Reader = r.Body
			if r.Header.Get("Content-Encoding") == "gzip" {
				zr, err := gzip.NewReader(body)
				if err != nil {
					t.Error(err)
					return
				}
				body = zr
			}
			b, _ := io.ReadAll(body)
			if r.Method != http.MethodPost || r.URL.Path != "/otlp/v1/metrics" || proto.Unmarshal(b, &got) != nil {
				t.Errorf("%s %s with %d octets", r.Method, r.URL.Path, len(b))
			}
			b, _ = proto.Marshal(&colmetricspb.ExportMetricsServiceResponse{PartialSuccess: &colmetricspb.ExportMetricsPartialSuccess{RejectedDataPoints: 1}})
			_, _ = w.Write(b)
		}))
		ca := filepath.Join(t.TempDir(), "ca.pem")
		if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600); err != nil {
			t.Fatal(err)
		}
		x := newExporter(t, Config{
			Endpoint: srv.Listener.Addr().String(), HTTP: true, URLPath: "/otlp/v1/metrics", Gzip: zip, TLS: TLS{CA: ca},
			Headers: map[string]string{"authorization": "Basic Zm9v"}, Version: "v1",
		})
		publish(x, 2)
		if err := stop(t, x, 10*time.Second); err != nil {
			t.Error(err)
		}
		wantStats(t, x, Stats{Sent: 2, RejectedPoints: 1})
		if n := size(&got); n != 2 || header.Get("Authorization") != "Basic Zm9v" ||
			header.Get("Content-Type") != "application/x-protobuf" || header.Get("User-Agent") != "gotwampd/v1" {
			t.Errorf("gzip %v: %d results, headers %v", zip, n, header)
		}
		srv.Close()
	}
}

// TestHTTPErrors: what may be retried, and no redirect is followed.
func TestHTTPErrors(t *testing.T) {
	var code int
	var hits []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits = append(hits, r.URL.Path)
		w.Header().Set("Retry-After", "9")
		w.Header().Set("Location", "/elsewhere")
		w.WriteHeader(code)
	}))
	defer srv.Close()
	tr := newHTTPTransport(Config{Endpoint: srv.Listener.Addr().String(), URLPath: "/v1/metrics"}, nil)
	defer func() { _ = tr.close() }()
	for _, tc := range []struct {
		code  int
		retry bool
	}{{429, true}, {502, true}, {503, true}, {504, true}, {400, false}, {401, false}, {404, false}, {500, false}, {307, false}} {
		code = tc.code
		_, err := tr.send(t.Context(), &colmetricspb.ExportMetricsServiceRequest{})
		se, ok := err.(*sendError) //nolint:errorlint // send documents the type
		if !ok || se.retry != tc.retry || (se.after == 9*time.Second) != tc.retry {
			t.Errorf("%d: %#v", tc.code, err)
		}
	}
	for _, p := range hits {
		if strings.Contains(p, "elsewhere") {
			t.Error("a redirect was followed")
		}
	}

	srv.Close()
	if _, err := tr.send(t.Context(), &colmetricspb.ExportMetricsServiceRequest{}); err == nil || !err.(*sendError).retry { //nolint:errorlint // as above
		t.Errorf("connection refused: %v", err)
	}
}

// TestHTTPReconnect: after a request without an answer the next one uses a new
// connection, with HTTP/1.1 and with HTTP/2, whose connection outlives a failed
// request. The old one may be dead: a firewall that lost its state answers
// nothing.
func TestHTTPReconnect(t *testing.T) {
	for _, h2 := range []bool{false, true} {
		var mu sync.Mutex
		var dead string // the peer that gets no more answers
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			if (r.ProtoMajor == 2) != h2 {
				t.Errorf("%s, want HTTP/2: %v", r.Proto, h2)
			}
			mu.Lock()
			if dead == "" {
				dead = r.RemoteAddr
				mu.Unlock()
				return // the first request is answered
			}
			silent := r.RemoteAddr == dead
			mu.Unlock()
			if silent {
				<-r.Context().Done()
			}
		}))
		srv.EnableHTTP2 = h2
		srv.StartTLS()
		pool := x509.NewCertPool()
		pool.AddCert(srv.Certificate())
		tr := newHTTPTransport(Config{Endpoint: srv.Listener.Addr().String(), URLPath: "/"}, &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool})
		send := func(timeout time.Duration) error {
			ctx, cancel := context.WithTimeout(t.Context(), timeout)
			defer cancel()
			_, err := tr.send(ctx, &colmetricspb.ExportMetricsServiceRequest{})
			return err
		}
		if err := send(10 * time.Second); err != nil {
			t.Fatalf("HTTP/2 %v: first request: %v", h2, err)
		}
		if err := send(50 * time.Millisecond); err == nil {
			t.Errorf("HTTP/2 %v: a request without an answer succeeded", h2)
		}
		if err := send(10 * time.Second); err != nil {
			t.Errorf("HTTP/2 %v: the request after a failed one: %v", h2, err)
		}
		_ = tr.close()
		srv.Close()
	}
}

// TestRetryAfterForms: Retry-After is a number of seconds or a date.
func TestRetryAfterForms(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		in := func(d time.Duration, layout string) string { return time.Now().UTC().Add(d).Format(layout) }
		for _, tc := range []struct {
			value string
			want  time.Duration
		}{
			{"120", 2 * time.Minute},
			{in(90*time.Second, http.TimeFormat), 90 * time.Second},
			{in(90*time.Second, time.ANSIC), 90 * time.Second},
			{in(-time.Hour, http.TimeFormat), 0},
			{"-5", 0},
			{"soon", 0},
			{"", 0},
		} {
			e := httpError(&http.Response{StatusCode: http.StatusServiceUnavailable, Header: http.Header{"Retry-After": {tc.value}}})
			if !e.retry || e.after != tc.want {
				t.Errorf("Retry-After %q: retry %v after %v, want %v", tc.value, e.retry, e.after, tc.want)
			}
		}
	})
}
