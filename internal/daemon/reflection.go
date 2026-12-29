package daemon

import (
	"context"
	"sync/atomic"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/reflection"
	"google.golang.org/grpc/status"

	"github.com/Akkanbe/gotwamp/internal/config"
)

// maxReflectionStreams is the most reflection streams of all clients together.
// A client needs one for all it asks.
const maxReflectionStreams = 32

// maxStreams is the most RPCs that one connection has in progress. The next
// ones wait in the client, so it is above what daemon.limits allow, which
// refuse an RPC with a reason: the watches, the tests, and as many that ended
// and wait for their client. 100 are left for the short RPCs.
//
//declscope:shared // Start serves the API with it
func maxStreams(l config.Limits) uint32 {
	return uint32(l.MaxWatchers + 2*l.MaxConcurrentTests + maxReflectionStreams + 100) //nolint:gosec // G115: validated
}

// registerReflection serves the descriptors of the API, so that a client can
// call it without the proto files (SPEC §9.5). It comes in the versions v1
// and v1alpha: the reflection client of gRPC for Python and older tools know
// the latter only.
//
//declscope:shared // Start registers it with the other services
func registerReflection(s *grpc.Server) {
	reflection.Register(s)
}

// reflectionServerOptions end the streams on which the client decides when
// it has asked enough, which are those of the reflection service, with
// lifetime. Without them, one that a client leaves open would hold up the
// shutdown until RPCs are closed by force. They also limit how many of these
// streams are open, since a client can leave any number of them so.
//
//declscope:shared // Start serves the API with them
func reflectionServerOptions(lifetime context.Context) []grpc.ServerOption {
	var open atomic.Int64
	return []grpc.ServerOption{
		grpc.ChainStreamInterceptor(func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, next grpc.StreamHandler) error {
			if info.IsClientStream {
				defer open.Add(-1)
				if open.Add(1) > maxReflectionStreams {
					return status.Errorf(codes.ResourceExhausted, "%d reflection streams are open, the limit for all clients together", maxReflectionStreams)
				}
				ss = &boundedStream{ServerStream: ss, lifetime: lifetime}
			}
			return next(srv, ss)
		}),
	}
}

// boundedStream is a stream that stops waiting for its client when lifetime
// ends.
type boundedStream struct {
	grpc.ServerStream
	lifetime context.Context //nolint:containedctx // of the daemon, not of the stream
}

// RecvMsg implements grpc.ServerStream. A receive that is given up ends when
// the handler returns, which ends the stream; nothing reads its m.
func (s *boundedStream) RecvMsg(m any) error {
	received := make(chan error, 1)
	go func() { received <- s.ServerStream.RecvMsg(m) }()
	select {
	case err := <-received:
		return err
	case <-s.lifetime.Done():
		return status.Error(codes.Unavailable, "gotwampd is shutting down")
	}
}
