package daemon

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/Akkanbe/gotwamp/internal/export/prom"
)

// Time limits of the metrics server, so that a client that stops sending or
// reading does not hold its connection for ever.
const (
	// metricsHeaderTimeout bounds the header of a request.
	metricsHeaderTimeout = 5 * time.Second
	// metricsReadTimeout bounds a request with its body, which no scrape has.
	metricsReadTimeout = 10 * time.Second
	// metricsWriteTimeout bounds an answer, from the end of the request header
	// to the last octet. A scrape of 10,000 sessions with 8 labels each has
	// 534 MB and took 7 to 14 s on a busy host of 4 CPUs, so that one of the
	// 100,000 sessions that daemon.limits.max_sessions can allow still fits.
	metricsWriteTimeout = 5 * time.Minute
	// metricsIdleTimeout bounds the wait for the next request on a connection.
	// Scrapes are usually less than two minutes apart.
	metricsIdleTimeout = 2 * time.Minute
)

// metricsServer serves /metrics and /healthz (SPEC §9.6).
//
//declscope:shared // Start runs it
type metricsServer struct {
	ln net.Listener
	//declscope:private
	srv *http.Server
}

// listenMetrics binds the metrics endpoint of c at addr.
//
//declscope:shared // Start runs it
func listenMetrics(addr string, c *prom.Collector) (*metricsServer, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("metrics listen %s: %w", addr, err)
	}
	return &metricsServer{ln: ln, srv: &http.Server{
		Handler:           c.Handler(),
		ReadHeaderTimeout: metricsHeaderTimeout,
		ReadTimeout:       metricsReadTimeout,
		WriteTimeout:      metricsWriteTimeout,
		IdleTimeout:       metricsIdleTimeout,
	}}, nil
}

// serve serves until shutdown.
//
//declscope:shared // Start runs it
func (m *metricsServer) serve() error {
	if err := m.srv.Serve(m.ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("metrics: %w", err)
	}
	return nil
}

// shutdown stops serving, waiting up to a second, and no longer than
// limit, for scrapes in flight.
//
//declscope:shared // the daemon stops it
func (m *metricsServer) shutdown(limit time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), min(limit, time.Second))
	defer cancel()
	if err := m.srv.Shutdown(ctx); err != nil {
		_ = m.srv.Close()
	}
}

// addr returns the bound address.
//
//declscope:shared // Daemon.MetricsAddr reports it
func (m *metricsServer) addr() net.Addr { return m.ln.Addr() }
