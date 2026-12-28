package daemon

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/export/prom"
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/stats"
	"github.com/Akkanbe/gotwamp/internal/store"
)

// loadedMetrics returns a collector with n sessions, each with the given number
// of labels, a run error and a summary with every value set.
func loadedMetrics(n, labelCount int) *prom.Collector {
	c := prom.New(prom.Config{})
	labels := map[string]string{}
	for i := range labelCount {
		labels[fmt.Sprintf("label_%d", i)] = "a value of usual length"
	}
	d := stats.Distribution{Count: 10, Min: 1, Mean: 2, Median: 2, Max: 3, P95: 3, P99: 3, StdDev: 1}
	for i := range n {
		info := &store.SessionInfo{Name: fmt.Sprintf("session-%05d", i), Target: "reflector.example.net", Mode: "full", Labels: labels}
		c.Publish(store.Event{Kind: store.EventPacket, Session: info, Packet: sender.PacketResult{Result: stats.Result{
			Kind: stats.KindAccepted, Metrics: stats.Metrics{RTT: 3, Forward: 1, Reverse: 1, ReflectorDelay: 1, DelayUsable: true, OWDValid: true},
		}}})
		c.Publish(store.Event{Kind: store.EventRunError, Session: info, Error: &store.RunError{Stage: "connect"}})
		c.Publish(store.Event{Kind: store.EventRunSummary, Time: time.Unix(1, 0), Session: info, Summary: &sender.Summary{
			Summary: stats.Summary{Sent: 10, Received: 10, RTT: d, OWDValid: true, Forward: d, Reverse: d, ReflectorDelay: d}, EndedAt: time.Unix(1, 0),
		}})
	}
	return c
}

// TestMetricsStalledClient: a client that stops reading an answer, or never
// sends the body it announced, loses its connection; one that reads gets the
// whole answer.
func TestMetricsStalledClient(t *testing.T) {
	t.Parallel()
	const limit = 500 * time.Millisecond
	closed := make(chan string, 8)
	addr := serveMetrics(t, loadedMetrics(300, 8), func(srv *http.Server) {
		if srv.ReadTimeout != 10*time.Second || srv.WriteTimeout != 5*time.Minute || srv.IdleTimeout != 2*time.Minute || srv.ReadHeaderTimeout != 5*time.Second {
			t.Errorf("timeouts: read %v, write %v, idle %v, header %v", srv.ReadTimeout, srv.WriteTimeout, srv.IdleTimeout, srv.ReadHeaderTimeout)
		}
		// A server without a limit keeps none.
		srv.ReadTimeout, srv.WriteTimeout = min(srv.ReadTimeout, limit), min(srv.WriteTimeout, limit)
		srv.ConnState = func(c net.Conn, s http.ConnState) {
			if s == http.StateClosed {
				closed <- c.RemoteAddr().String()
			}
		}
	})
	for name, request := range map[string]string{
		"stops reading":  "GET /metrics HTTP/1.1\r\nHost: x\r\n\r\n",
		"sends no body":  "POST /healthz HTTP/1.1\r\nHost: x\r\nContent-Length: 1000\r\n\r\n",
		"starts no body": "POST /metrics HTTP/1.1\r\nHost: x\r\nContent-Length: 1000\r\nExpect: 100-continue\r\n\r\n",
	} {
		conn, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		// So most of the 16 MB of the answer wait in the server.
		if err := conn.(*net.TCPConn).SetReadBuffer(4096); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(conn, request); err != nil {
			t.Fatal(err)
		}
		select {
		case got := <-closed:
			if got != conn.LocalAddr().String() {
				t.Errorf("%s: %s was disconnected, want %s", name, got, conn.LocalAddr())
			}
		case <-time.After(10 * time.Second):
			t.Errorf("%s: still connected", name)
		}
	}
}

// TestMetricsScrape: the time limits leave a scrape and a health check alone.
func TestMetricsScrape(t *testing.T) {
	t.Parallel()
	addr := serveMetrics(t, loadedMetrics(300, 8), nil)
	for path, want := range map[string]string{"/metrics": `gotwamp_sender_packets_sent_total{`, "/healthz": "ok"} {
		resp, err := http.Get("http://" + addr + path)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK || !strings.Contains(string(body), want) {
			t.Errorf("%s: %s, %d octets, %v", path, resp.Status, len(body), err)
		}
	}
}

// serveMetrics serves c on a loopback port, with the server's settings as
// change leaves them, until the test ends.
func serveMetrics(tb testing.TB, c *prom.Collector, change func(*http.Server)) string {
	tb.Helper()
	m, err := listenMetrics("127.0.0.1:0", c)
	if err != nil {
		tb.Fatal(err)
	}
	if change != nil {
		change(m.srv)
	}
	done := make(chan error, 1)
	go func() { done <- m.serve() }()
	tb.Cleanup(func() {
		_ = m.srv.Close()
		if err := <-done; err != nil {
			tb.Error(err)
		}
	})
	return m.addr().String()
}

// BenchmarkScrape is one scrape, from the request to the last octet: of a few
// sessions, of many, and of as many as daemon.limits.max_sessions allows by
// default with every label they can have; as text, and with gzip as Prometheus
// asks for it.
func BenchmarkScrape(b *testing.B) {
	for _, size := range []struct{ sessions, labels int }{{100, 2}, {1000, 2}, {10_000, 8}} {
		for _, encoding := range []string{"identity", "gzip"} {
			b.Run(fmt.Sprintf("sessions=%d/labels=%d/%s", size.sessions, size.labels, encoding), func(b *testing.B) {
				url := "http://" + serveMetrics(b, loadedMetrics(size.sessions, size.labels), nil) + "/metrics"
				client := &http.Client{Transport: &http.Transport{DisableCompression: true}}
				defer client.CloseIdleConnections()
				req, err := http.NewRequest(http.MethodGet, url, nil)
				if err != nil {
					b.Fatal(err)
				}
				req.Header.Set("Accept-Encoding", encoding)
				b.ReportAllocs()
				for b.Loop() {
					resp, err := client.Do(req)
					if err != nil {
						b.Fatal(err)
					}
					n, err := io.Copy(io.Discard, resp.Body)
					_ = resp.Body.Close()
					if err != nil {
						b.Fatal(err)
					}
					b.ReportMetric(float64(n), "octets")
				}
			})
		}
	}
}
