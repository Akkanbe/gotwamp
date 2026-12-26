//declscope:shared // what the exporter and the two transports share

package otlp

import (
	"context"
	"time"

	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
)

// transport sends requests to the receiver, one at a time.
type transport interface {
	// send makes one attempt, within ctx. Its errors are *sendError.
	send(ctx context.Context, req *colmetricspb.ExportMetricsServiceRequest) (*colmetricspb.ExportMetricsServiceResponse, error)
	// close releases the connection.
	close() error
}

// sendError is a failed attempt to send a request.
type sendError struct {
	err error
	// retry reports that the same request may succeed later.
	retry bool
	// after is the pause the receiver asked for, or 0.
	after time.Duration
}

func (e *sendError) Error() string { return e.err.Error() }

func (e *sendError) Unwrap() error { return e.err }

// userAgent identifies the exporter to the receiver.
func userAgent(version string) string {
	if version == "" {
		return "gotwampd"
	}
	return "gotwampd/" + version
}
