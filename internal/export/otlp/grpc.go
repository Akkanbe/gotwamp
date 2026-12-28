package otlp

import (
	"context"
	"crypto/tls"
	"fmt"
	"strings"
	"time"

	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/backoff"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/encoding/gzip"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// reconnectDelay is the longest pause between two attempts of gRPC to
// connect, shorter than the exporter's own backoff, so that the connection
// is back when the next request goes out.
const reconnectDelay = 5 * time.Second

// grpcTransport sends OTLP/gRPC.
type grpcTransport struct {
	endpoint string
	opts     []grpc.DialOption
	headers  metadata.MD
	conn     *grpc.ClientConn
}

// newGRPCTransport returns a transport that connects to cfg.Endpoint with
// tc, or in plaintext when tc is nil.
//
//declscope:shared // New
func newGRPCTransport(cfg Config, tc *tls.Config) (transport, error) {
	creds := insecure.NewCredentials()
	if tc != nil {
		creds = credentials.NewTLS(tc)
	}
	t := &grpcTransport{
		// gRPC reads a URL, where the "%" of an IPv6 zone has to be escaped.
		endpoint: strings.ReplaceAll(cfg.Endpoint, "%", "%25"),
		headers:  metadata.New(cfg.Headers),
		opts: []grpc.DialOption{
			grpc.WithTransportCredentials(creds),
			grpc.WithUserAgent(userAgent(cfg.Version)),
			grpc.WithConnectParams(grpc.ConnectParams{
				Backoff:           backoff.Config{BaseDelay: time.Second, Multiplier: 1.6, Jitter: 0.2, MaxDelay: reconnectDelay},
				MinConnectTimeout: 10 * time.Second,
			}),
			// The exporter retries by the rules of OTLP.
			grpc.WithDisableRetry(),
			grpc.WithDisableServiceConfig(),
		},
	}
	if cfg.Gzip {
		t.opts = append(t.opts, grpc.WithDefaultCallOptions(grpc.UseCompressor(gzip.Name)))
	}
	if err := t.dial(); err != nil {
		return nil, err
	}
	return t, nil
}

// dial replaces the connection by a new one, which connects when used.
func (t *grpcTransport) dial() error {
	conn, err := grpc.NewClient(t.endpoint, t.opts...)
	if err != nil {
		return fmt.Errorf("endpoint: %w", err)
	}
	if t.conn != nil {
		_ = t.conn.Close()
	}
	t.conn = conn
	return nil
}

func (t *grpcTransport) send(ctx context.Context, req *colmetricspb.ExportMetricsServiceRequest) (*colmetricspb.ExportMetricsServiceResponse, error) {
	if len(t.headers) > 0 {
		ctx = metadata.NewOutgoingContext(ctx, t.headers)
	}
	resp, err := colmetricspb.NewMetricsServiceClient(t.conn).Export(ctx, req)
	if err == nil {
		return resp, nil
	}
	st := status.Convert(err)
	if st.Code() == codes.DeadlineExceeded {
		// The path may have died without a word: a new connection finds out
		// at once, the old one only when the kernel gives it up, after many
		// minutes. An endpoint that parsed before parses again.
		_ = t.dial()
	}
	return nil, grpcError(st)
}

// grpcError classifies a failure by the OTLP specification (OTLP/gRPC
// response): which codes may be retried, and the pause of a RetryInfo.
func grpcError(st *status.Status) *sendError {
	e := &sendError{err: st.Err()}
	for _, d := range st.Details() {
		if ri, ok := d.(*errdetails.RetryInfo); ok {
			e.after = ri.GetRetryDelay().AsDuration()
			// A receiver that is only out of quota for now says until when.
			e.retry = st.Code() == codes.ResourceExhausted
		}
	}
	switch st.Code() {
	case codes.Canceled, codes.DeadlineExceeded, codes.Aborted, codes.OutOfRange, codes.Unavailable, codes.DataLoss:
		e.retry = true
	}
	return e
}

func (t *grpcTransport) close() error { return t.conn.Close() }
