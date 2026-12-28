package daemon

import (
	"context"
	"crypto/x509"
	"crypto/x509/pkix"
	"log/slog"
	"net"
	"net/url"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/testpki"
)

// rpcs returns every RPC the proto files define, by full method name.
func rpcs() map[string]protoreflect.MethodDescriptor {
	all := map[string]protoreflect.MethodDescriptor{}
	pkg := gotwampv1.File_gotwamp_v1_daemon_proto.Package()
	protoregistry.GlobalFiles.RangeFilesByPackage(pkg, func(f protoreflect.FileDescriptor) bool {
		for i := range f.Services().Len() {
			s := f.Services().Get(i)
			for j := range s.Methods().Len() {
				m := s.Methods().Get(j)
				all["/"+string(s.FullName())+"/"+string(m.Name())] = m
			}
		}
		return true
	})
	return all
}

// TestEveryRPCIsClassified: rpcAccess names every RPC of the proto files and
// every RPC the daemon serves, and no other. A new RPC fails here until
// someone decides whether a read-only client may call it.
func TestEveryRPCIsClassified(t *testing.T) {
	defined := rpcs()
	if len(defined) == 0 {
		t.Fatal("no RPC found in the proto files")
	}
	for m := range defined {
		if a := rpcAccess[m]; a < accessReadOnly || a > accessFull {
			t.Errorf("%s is not classified in rpcAccess", m)
		}
	}
	r := start(t, testConfig(t), Options{})
	defer r.stop(t)
	served := map[string]bool{}
	for name, s := range r.d.grpc.GetServiceInfo() {
		for _, m := range s.Methods {
			full := "/" + name + "/" + m.Name
			served[full] = true
			if a := rpcAccess[full]; a < accessReadOnly || a > accessFull {
				t.Errorf("the daemon serves %s, which is not classified in rpcAccess", full)
			}
		}
	}
	for m := range rpcAccess {
		if !served[m] {
			t.Errorf("rpcAccess lists %s, which the daemon does not serve", m)
		}
	}
}

// callEmpty calls an RPC with an empty request, asking for a level of access
// unless ask is empty, and returns its status. A stream that is let through
// may stay open, so the wait ends it.
func callEmpty(t *testing.T, conn *grpc.ClientConn, method string, m protoreflect.MethodDescriptor, wait time.Duration, ask string) (codes.Code, string) {
	t.Helper()
	message := func(d protoreflect.MessageDescriptor) proto.Message {
		mt, err := protoregistry.GlobalTypes.FindMessageByName(d.FullName())
		if err != nil {
			t.Fatal(err)
		}
		return mt.New().Interface()
	}
	ctx, cancel := context.WithTimeout(t.Context(), wait)
	defer cancel()
	if ask != "" {
		ctx = metadata.AppendToOutgoingContext(ctx, accessHeader, ask)
	}
	result := func(err error) (codes.Code, string) { return status.Code(err), status.Convert(err).Message() }
	req, resp := message(m.Input()), message(m.Output())
	if !m.IsStreamingServer() {
		return result(conn.Invoke(ctx, method, req, resp))
	}
	s, err := conn.NewStream(ctx, &grpc.StreamDesc{ServerStreams: true}, method)
	if err != nil {
		return result(err)
	}
	if err := s.SendMsg(req); err != nil {
		t.Fatal(err)
	}
	if err := s.CloseSend(); err != nil {
		t.Fatal(err)
	}
	return result(s.RecvMsg(resp))
}

// TestAccessMatrix: over real TLS, a read-only client is denied exactly the
// RPCs that act, and a delegated one those but the ones of ad hoc tests; a
// client of allowed_names and the Unix domain socket are denied none. A
// client can ask for less than it has, and not for more.
func TestAccessMatrix(t *testing.T) {
	t.Parallel()
	ca := testpki.NewCA(t, "test")
	server := ca.Server("gotwampd")
	c := testConfig(t)
	c.Daemon.API.TCP = config.APITCP{
		Listen: "127.0.0.1:0", CA: ca.Path, Cert: server.Cert, Key: server.Key,
		AllowedNames: []string{"admin"}, DelegatedNames: []string{"agent"}, ReadOnlyNames: []string{"viewer", "dashboard.example"},
	}
	r := start(t, c, Options{})
	defer r.stop(t)
	addr := r.d.RemoteAddr().String()

	clients := []struct {
		name  string
		conn  *grpc.ClientConn
		level accessLevel
		ask   string // for this level of access
	}{
		{"allowed", dialRemote(t, addr, remoteClientTLS(t, ca.Path, ca.Client("admin"))), accessFull, ""},
		{"read-only (CN)", dialRemote(t, addr, remoteClientTLS(t, ca.Path, ca.Client("viewer"))), accessReadOnly, ""},
		{"read-only (DNS SAN)", dialRemote(t, addr, remoteClientTLS(t, ca.Path, ca.Client("host1", "Dashboard.Example"))), accessReadOnly, ""},
		{"both lists", dialRemote(t, addr, remoteClientTLS(t, ca.Path, ca.Client("admin", "dashboard.example"))), accessReadOnly, ""},
		{"delegated", dialRemote(t, addr, remoteClientTLS(t, ca.Path, ca.Client("agent"))), accessDelegated, ""},
		{"delegated and allowed", dialRemote(t, addr, remoteClientTLS(t, ca.Path, ca.Client("admin", "agent"))), accessDelegated, ""},
		{"delegated, asks for read-only", dialRemote(t, addr, remoteClientTLS(t, ca.Path, ca.Client("agent"))), accessReadOnly, "read-only"},
		{"read-only, asks for delegated", dialRemote(t, addr, remoteClientTLS(t, ca.Path, ca.Client("viewer"))), accessReadOnly, "delegated"},
		{"socket", r.conn, accessFull, ""},
		{"socket, asks for delegated", r.conn, accessDelegated, "delegated"},
		{"socket, asks for read-only", r.conn, accessReadOnly, "read-only"},
	}
	// The expectation is spelled out here, apart from rpcAccess.
	acts := map[string]bool{
		"ReloadConfig": true, "RunTest": true, "StopTest": true, "CreateSession": true, "UpdateSession": true,
		"DeleteSession": true, "StartSession": true, "StopSession": true,
	}
	for _, cl := range clients {
		for method, m := range rpcs() {
			name := string(m.Name())
			denied := acts[name] && cl.level == accessReadOnly ||
				acts[name] && cl.level == accessDelegated && name != "RunTest" && name != "StopTest"
			wait := 10 * time.Second
			if m.IsStreamingServer() && !denied {
				wait = 300 * time.Millisecond
			}
			code, message := callEmpty(t, cl.conn, method, m, wait, cl.ask)
			if got := strings.Contains(message, " needs "); code == codes.Unavailable || got != denied || got && code != codes.PermissionDenied {
				t.Errorf("%s: %s = %v %q, want denied: %v", cl.name, method, code, message, denied)
			}
		}
	}
	for _, w := range []string{"API call refused", "access=read-only", "access=delegated", "access=full"} {
		if !strings.Contains(r.logs.String(), w) {
			t.Errorf("log lacks %q", w)
		}
	}
	if err := remoteStatus(t, addr, ca.Path, ca.Client("intruder")); err == nil {
		t.Error("a name in no list was let in")
	}
}

// TestClientAccess: all lists match the same names of a certificate, and
// what each combination of lists means.
func TestClientAccess(t *testing.T) {
	u, err := url.Parse("spiffe://example/ops")
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{
		Subject: pkix.Name{CommonName: "ops"}, DNSNames: []string{"ops.example"}, URIs: []*url.URL{u},
		IPAddresses: []net.IP{net.IPv4(192, 0, 2, 1)}, EmailAddresses: []string{"ops@example.com"},
	}
	for _, n := range []string{"ops", "OPS.example", "192.0.2.1", "spiffe://example/ops", "ops@example.com"} {
		if got := clientAccess(cert, config.APITCP{AllowedNames: []string{"x", n}}); got != accessFull {
			t.Errorf("allowed_names %q: %v", n, got)
		}
		if got := clientAccess(cert, config.APITCP{DelegatedNames: []string{"x", n}}); got != accessDelegated {
			t.Errorf("delegated_names %q: %v", n, got)
		}
		if got := clientAccess(cert, config.APITCP{ReadOnlyNames: []string{"x", n}}); got != accessReadOnly {
			t.Errorf("read_only_names %q: %v", n, got)
		}
	}
	for _, tt := range []struct {
		name                         string
		allowed, delegated, readOnly []string
		want                         accessLevel
	}{
		{"no lists", nil, nil, nil, accessFull},
		{"not in allowed_names", []string{"x"}, nil, nil, accessNone},
		{"CN compares with case", []string{"OPS"}, nil, nil, accessNone},
		{"only read_only_names, not in it", nil, nil, []string{"x"}, accessNone},
		{"only delegated_names, not in it", nil, []string{"x"}, nil, accessNone},
		{"in two by different names", []string{"ops"}, nil, []string{"ops.example"}, accessReadOnly},
		{"delegated wins over allowed", []string{"ops"}, []string{"ops.example"}, nil, accessDelegated},
		{"read-only wins over delegated", []string{"192.0.2.1"}, []string{"ops"}, []string{"ops.example"}, accessReadOnly},
	} {
		if got := clientAccess(cert, config.APITCP{AllowedNames: tt.allowed, DelegatedNames: tt.delegated, ReadOnlyNames: tt.readOnly}); got != tt.want {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
		}
	}
	if got := clientAccess(&x509.Certificate{}, config.APITCP{ReadOnlyNames: []string{"x"}}); got != accessNone {
		t.Errorf("a certificate without names: %v", got)
	}
}

// TestAuthorizeRPCFailsClosed: an RPC that is not classified takes full
// access, and a connection of unknown origin has none.
func TestAuthorizeRPCFailsClosed(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	at := func(l accessLevel) context.Context {
		return peer.NewContext(t.Context(), &peer.Peer{Addr: &net.TCPAddr{}, AuthInfo: accessInfo{caller{level: l}}})
	}
	const unknown = "/gotwamp.v1.SenderService/Later"
	if err := authorizeRPC(at(accessReadOnly), unknown, log); status.Code(err) != codes.PermissionDenied {
		t.Errorf("read-only client, unclassified RPC: %v", err)
	}
	if err := authorizeRPC(at(accessFull), unknown, log); err != nil {
		t.Errorf("full client, unclassified RPC: %v", err)
	}
	get := gotwampv1.DaemonService_GetStatus_FullMethodName
	for name, ctx := range map[string]context.Context{
		"no peer": t.Context(), "no level": at(accessNone),
		"no auth info": peer.NewContext(t.Context(), &peer.Peer{Addr: &net.TCPAddr{}}),
	} {
		if err := authorizeRPC(ctx, get, log); status.Code(err) != codes.PermissionDenied {
			t.Errorf("%s: %v", name, err)
		}
	}
	odd := metadata.NewIncomingContext(at(accessFull), metadata.Pairs(accessHeader, "Read-Only"))
	if err := authorizeRPC(odd, get, log); status.Code(err) != codes.InvalidArgument {
		t.Errorf("a level that does not exist: %v", err)
	}
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	if _, _, err := (accessCreds{}).ServerHandshake(a); err == nil {
		t.Error("a connection of an unknown kind was served")
	}
}
