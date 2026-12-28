package daemon

import (
	"context"
	"errors"
	"io"
	"slices"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	reflectionpb "google.golang.org/grpc/reflection/grpc_reflection_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/testpki"
)

// reflectionClient is a client that knows of the API what the reflection
// service tells it.
type reflectionClient struct {
	conn   *grpc.ClientConn
	stream grpc.ClientStream
}

// newReflectionClient opens the reflection stream. The messages of v1 and
// v1alpha are the same on the wire, so that one client serves both.
func newReflectionClient(t *testing.T, conn *grpc.ClientConn, version string) *reflectionClient {
	t.Helper()
	s, err := conn.NewStream(t.Context(), &grpc.StreamDesc{ServerStreams: true, ClientStreams: true},
		"/grpc.reflection."+version+".ServerReflection/ServerReflectionInfo")
	if err != nil {
		t.Fatal(err)
	}
	return &reflectionClient{conn: conn, stream: s}
}

func (c *reflectionClient) ask(t *testing.T, req *reflectionpb.ServerReflectionRequest) *reflectionpb.ServerReflectionResponse {
	t.Helper()
	resp := &reflectionpb.ServerReflectionResponse{}
	if err := c.stream.SendMsg(req); err != nil {
		t.Fatal(err)
	}
	if err := c.stream.RecvMsg(resp); err != nil {
		t.Fatal(err)
	}
	if e := resp.GetErrorResponse(); e != nil {
		t.Fatalf("reflection: %v", e)
	}
	return resp
}

// services lists the services by name.
func (c *reflectionClient) services(t *testing.T) []string {
	t.Helper()
	resp := c.ask(t, &reflectionpb.ServerReflectionRequest{MessageRequest: &reflectionpb.ServerReflectionRequest_ListServices{}})
	var names []string
	for _, s := range resp.GetListServicesResponse().GetService() {
		names = append(names, s.GetName())
	}
	return names
}

// method resolves a method by its full name, from the files the server sends
// and from nothing that is linked into the test. It is for the first question
// of a stream: later answers leave out the files sent before.
func (c *reflectionClient) method(t *testing.T, name protoreflect.FullName) protoreflect.MethodDescriptor {
	t.Helper()
	resp := c.ask(t, &reflectionpb.ServerReflectionRequest{
		MessageRequest: &reflectionpb.ServerReflectionRequest_FileContainingSymbol{FileContainingSymbol: string(name)},
	})
	set := &descriptorpb.FileDescriptorSet{}
	for _, b := range resp.GetFileDescriptorResponse().GetFileDescriptorProto() {
		f := &descriptorpb.FileDescriptorProto{}
		if err := proto.Unmarshal(b, f); err != nil {
			t.Fatal(err)
		}
		set.File = append(set.File, f)
	}
	files, err := protodesc.NewFiles(set)
	if err != nil {
		t.Fatal(err)
	}
	d, err := files.FindDescriptorByName(name)
	if err != nil {
		t.Fatal(err)
	}
	return d.(protoreflect.MethodDescriptor)
}

// TestReflection: a client without the proto files lists the services, finds
// the request type of a method and calls one, over the Unix domain socket
// and over TCP with a certificate that may only read.
func TestReflection(t *testing.T) {
	ca := testpki.NewCA(t, "test")
	server := ca.Server("gotwampd")
	c := testConfig(t)
	c.Daemon.API.TCP = config.APITCP{
		Listen: "127.0.0.1:0", CA: ca.Path, Cert: server.Cert, Key: server.Key, ReadOnlyNames: []string{"viewer"},
	}
	r := start(t, c, Options{})
	defer r.stop(t)
	viewer := dialRemote(t, r.d.RemoteAddr().String(), remoteClientTLS(t, ca.Path, ca.Client("viewer")))

	for name, conn := range map[string]*grpc.ClientConn{"socket": r.conn, "read-only over TCP": viewer} {
		for _, version := range []string{"v1", "v1alpha"} {
			t.Run(name+" "+version, func(t *testing.T) {
				client := newReflectionClient(t, conn, version)
				services := client.services(t)
				for _, want := range []string{"gotwamp.v1.DaemonService", "gotwamp.v1.SenderService", "gotwamp.v1.ReflectorService"} {
					if !slices.Contains(services, want) {
						t.Errorf("services %v lack %s", services, want)
					}
				}

				run := client.method(t, "gotwamp.v1.SenderService.RunTest")
				spec := run.Input().Fields().ByName("spec")
				if run.Input().FullName() != "gotwamp.v1.RunTestRequest" || !run.IsStreamingServer() || spec == nil ||
					spec.Message().Fields().ByName("target").Kind() != protoreflect.StringKind {
					t.Errorf("RunTest takes %v with spec %v", run.Input().FullName(), spec)
				}
				get := newReflectionClient(t, conn, version).method(t, "gotwamp.v1.DaemonService.GetStatus")
				resp := dynamicpb.NewMessage(get.Output())
				if err := conn.Invoke(t.Context(), "/gotwamp.v1.DaemonService/GetStatus", dynamicpb.NewMessage(get.Input()), resp); err != nil {
					t.Fatal(err)
				}
				if v := resp.Get(get.Output().Fields().ByName("version")).String(); v != "v0.0.0-test" {
					t.Errorf("version = %q", v)
				}

				// To know a method is not to be allowed to call it.
				err := conn.Invoke(t.Context(), "/gotwamp.v1.DaemonService/ReloadConfig", dynamicpb.NewMessage(get.Input()), resp)
				if denied := status.Code(err) == codes.PermissionDenied; denied != (conn == viewer) {
					t.Errorf("ReloadConfig = %v, want it denied: %v", err, conn == viewer)
				}
			})
		}
	}
}

// TestReflectionStreamEndsWithDaemon: a client that leaves its reflection
// stream open does not hold up the shutdown.
func TestReflectionStreamEndsWithDaemon(t *testing.T) {
	r := start(t, testConfig(t), Options{})
	client := newReflectionClient(t, r.conn, "v1")
	client.services(t)
	begin := time.Now()
	r.stop(t)
	if d := time.Since(begin); d > 2*time.Second {
		t.Errorf("shutdown took %v", d)
	}
	if err := client.stream.RecvMsg(&reflectionpb.ServerReflectionResponse{}); status.Code(err) != codes.Unavailable {
		t.Errorf("the stream ended with %v, want Unavailable", err)
	}
}

// TestReflectionStreamLimit: clients leave no more than maxReflectionStreams
// streams open, on however many connections, and the end of one makes room.
func TestReflectionStreamLimit(t *testing.T) {
	r := start(t, testConfig(t), Options{})
	defer r.stop(t)
	var last *reflectionClient
	for range maxReflectionStreams {
		last = newReflectionClient(t, r.conn, "v1")
		last.services(t)
	}
	next := func() error {
		c := newReflectionClient(t, r.conn, "v1alpha")
		if err := c.stream.CloseSend(); err != nil {
			return err
		}
		return c.stream.RecvMsg(&reflectionpb.ServerReflectionResponse{})
	}
	if err := next(); status.Code(err) != codes.ResourceExhausted {
		t.Errorf("stream %d ended with %v, want ResourceExhausted", maxReflectionStreams+1, err)
	}
	if err := last.stream.CloseSend(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "room for a stream", func() bool { return errors.Is(next(), io.EOF) })
}

// TestConnectionStreamLimit: one connection has no more RPCs in progress than
// maxStreams, also of those that never send their request.
func TestConnectionStreamLimit(t *testing.T) {
	c := testConfig(t)
	c.Daemon.Limits.MaxConcurrentTests, c.Daemon.Limits.MaxWatchers = 1, 1
	r := start(t, c, Options{})
	defer r.stop(t)
	if _, err := gotwampv1.NewDaemonServiceClient(r.conn).GetStatus(t.Context(), &gotwampv1.GetStatusRequest{}); err != nil {
		t.Fatal(err)
	}
	open := func(ctx context.Context) error {
		_, err := r.conn.NewStream(ctx, &grpc.StreamDesc{ClientStreams: true}, gotwampv1.DaemonService_GetStatus_FullMethodName)
		return err
	}
	limit := maxStreams(c.Daemon.Limits)
	for i := range limit {
		if err := open(t.Context()); err != nil {
			t.Fatalf("RPC %d: %v", i+1, err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	if err := open(ctx); status.Code(err) != codes.DeadlineExceeded {
		t.Errorf("RPC %d on one connection: %v, want it to wait", limit+1, err)
	}
}
