package daemon

import (
	"context"
	"fmt"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/status"
)

// maxStatusText is the most octets that the text of a status takes in the
// headers that end an RPC, where gRPC writes every octet that is not printable
// ASCII as three. The text quotes the request, which can have 4 MiB, but a
// client that gets longer headers than it takes closes the connection, with
// every RPC on it. The usual limit is 8 KiB.
const maxStatusText = 4096

// statusText cuts s to what the text of a status may have.
//
//declscope:shared // the audit record of a refused test (delegation.go) has the text of its status
func statusText(s string) string {
	const room = 48 // for the note
	size, end := 0, 0
	for i := range len(s) {
		if c := s[i]; c < ' ' || c > '~' || c == '%' {
			size += 2
		}
		if size++; size <= maxStatusText-room {
			end = i + 1
		}
	}
	if size <= maxStatusText {
		return s
	}
	return fmt.Sprintf("%s ... (cut: %d octets in all)", strings.ToValidUTF8(s[:end], ""), len(s))
}

// statusServerOptions cut the text of the status of every RPC. They come
// first: the options that follow refuse RPCs too.
//
//declscope:shared // Start serves the API with them
func statusServerOptions() []grpc.ServerOption {
	cut := func(err error) error {
		st := status.Convert(err)
		text := statusText(st.Message())
		if text == st.Message() {
			return err
		}
		return status.Error(st.Code(), text)
	}
	return []grpc.ServerOption{
		grpc.ChainUnaryInterceptor(func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
			resp, err := next(ctx, req)
			return resp, cut(err)
		}),
		grpc.ChainStreamInterceptor(func(srv any, ss grpc.ServerStream, _ *grpc.StreamServerInfo, next grpc.StreamHandler) error {
			return cut(next(srv, ss))
		}),
	}
}
