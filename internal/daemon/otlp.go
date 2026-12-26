package daemon

import (
	"context"
	"log/slog"
	"maps"
	"os"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/export/otlp"
	"github.com/Akkanbe/gotwamp/internal/export/prom"
)

// otlpShutdown bounds the final flush of the OTLP exporter. It runs beside
// the other steps of the shutdown, so that a receiver that does not answer
// takes nothing from their share.
const otlpShutdown = 2 * time.Second

// openOTLP starts the OTLP exporter of cfg, or returns nil when it is off.
// It does not wait for the receiver.
//
//declscope:shared // Start opens the exporter with it
func openOTLP(cfg *config.Config, version string, log *slog.Logger) (*otlp.Exporter, error) {
	o := cfg.Export.OTLP
	if !otlpExporter.enabled(cfg) {
		return nil, nil //nolint:nilnil // nil means off
	}
	headers, err := o.AllHeaders()
	if err != nil {
		return nil, err
	}
	x, err := otlp.New(otlp.Config{
		Endpoint: o.Endpoint, HTTP: o.Protocol == "http", URLPath: o.URLPath, Gzip: o.Compression == "gzip",
		TLS: otlp.TLS{
			Insecure: o.TLS.Insecure, CA: o.TLS.CA, Cert: o.TLS.Cert, Key: o.TLS.Key, ServerName: o.TLS.ServerName,
		},
		Headers: headers, Timeout: o.Timeout, QueueSize: o.QueueSize, BatchSize: o.BatchSize, FlushInterval: o.FlushInterval,
		Delta: o.Temporality == "delta", Resource: otlpResource(o, version, log), Version: version, Logger: log,
	})
	if err != nil {
		return nil, err
	}
	log.Info("OTLP export started", "endpoint", o.Endpoint, "protocol", o.Protocol, "tls", !o.TLS.Insecure)
	return x, nil
}

// otlpResource returns the resource attributes that identify this gotwampd.
// The host name also stands for the instance, which tells the series of
// several daemons apart; export.otlp.resource_attributes overrides both.
func otlpResource(o config.OTLP, version string, log *slog.Logger) map[string]string {
	attrs := map[string]string{"service.name": "gotwampd"}
	if version != "" {
		attrs["service.version"] = version
	}
	if host, err := os.Hostname(); err != nil {
		log.Warn("no host name for the OTLP resource attributes", "error", err)
	} else {
		attrs["host.name"], attrs["service.instance.id"] = host, host
	}
	maps.Copy(attrs, o.ResourceAttributes)
	return attrs
}

// otlpStats reports the exporter's counters to the Prometheus exporter; nil
// without one.
//
//declscope:shared // newCollector exports them
func otlpStats(x *otlp.Exporter) func() prom.OTLPStats {
	if x == nil {
		return nil
	}
	return func() prom.OTLPStats {
		s := x.Stats()
		return prom.OTLPStats{Sent: s.Sent, Dropped: s.Dropped, Failed: s.Failed, RejectedPoints: s.RejectedPoints}
	}
}

// otlpStatus reports the exporter of the settings o in GetStatus; nil without
// one.
//
//declscope:shared // GetStatus reports it
func otlpStatus(x *otlp.Exporter, o config.OTLP) *gotwampv1.OTLPStatus {
	if x == nil {
		return nil
	}
	s := x.Stats()
	st := &gotwampv1.OTLPStatus{
		// host:port by the validation of the configuration; anything before
		// an @ would be credentials.
		Endpoint:    o.Endpoint[strings.LastIndexByte(o.Endpoint, '@')+1:],
		Protocol:    o.Protocol,
		ResultsSent: s.Sent, ResultsDropped: s.Dropped, ResultsFailed: s.Failed, PointsRejected: s.RejectedPoints,
		QueueLength: count32(x.Queued()),
	}
	if text, at := x.LastError(); text != "" {
		st.LastError, st.LastErrorAt = text, timestamppb.New(at)
	}
	return st
}

// stopOTLP begins the final flush of x, which may be nil, and returns a
// function that waits for its end, at most until deadline.
//
//declscope:shared // shutdown flushes the exporter with it
func stopOTLP(x *otlp.Exporter, deadline time.Time, log *slog.Logger) (wait func()) {
	if x == nil {
		return func() {}
	}
	if d := time.Now().Add(otlpShutdown); d.Before(deadline) {
		deadline = d
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		ctx, cancel := context.WithDeadline(context.Background(), deadline)
		defer cancel()
		if err := x.Shutdown(ctx); err != nil {
			log.Warn("OTLP receiver did not take every result at shutdown; dropped the rest", "error", err)
		}
	}()
	return func() { <-done }
}
