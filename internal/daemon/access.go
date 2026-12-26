package daemon

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	reflectionv1 "google.golang.org/grpc/reflection/grpc_reflection_v1"
	reflectionv1alpha "google.golang.org/grpc/reflection/grpc_reflection_v1alpha"
	"google.golang.org/grpc/status"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
)

// accessLevel is what a client of the API may do. The levels are ordered:
// each includes the ones before it.
type accessLevel int

const (
	// accessNone may call nothing. It is the zero value, so that a
	// connection whose level is not known has no access.
	//
	//declscope:shared // remote.go refuses the handshake of such a client
	accessNone accessLevel = iota
	// accessReadOnly may call the RPCs that change nothing and send no
	// test packet.
	accessReadOnly
	// accessFull may call every RPC.
	accessFull
)

// String names the level in the logs.
func (a accessLevel) String() string {
	switch a {
	case accessReadOnly:
		return "read-only"
	case accessFull:
		return "full"
	default:
		return "none"
	}
}

// rpcAccess is the level each RPC needs (ADR 0010). An RPC that is missing
// needs accessFull; TestEveryRPCIsClassified fails until it is added here.
var rpcAccess = map[string]accessLevel{
	gotwampv1.DaemonService_GetStatus_FullMethodName:       accessReadOnly,
	gotwampv1.DaemonService_GetCapabilities_FullMethodName: accessReadOnly,
	gotwampv1.DaemonService_ReloadConfig_FullMethodName:    accessFull,

	gotwampv1.ReflectorService_GetReflectorStatus_FullMethodName:    accessReadOnly,
	gotwampv1.ReflectorService_ListReflectorSessions_FullMethodName: accessReadOnly,

	// RunTest only streams results to its caller, but it sends test packets
	// to a target the caller chose.
	gotwampv1.SenderService_RunTest_FullMethodName:  accessFull,
	gotwampv1.SenderService_StopTest_FullMethodName: accessFull,
	// ResolveTest cannot reach the network, not even to look up a name.
	gotwampv1.SenderService_ResolveTest_FullMethodName:     accessReadOnly,
	gotwampv1.SenderService_ListSessions_FullMethodName:    accessReadOnly,
	gotwampv1.SenderService_GetSession_FullMethodName:      accessReadOnly,
	gotwampv1.SenderService_CreateSession_FullMethodName:   accessFull,
	gotwampv1.SenderService_UpdateSession_FullMethodName:   accessFull,
	gotwampv1.SenderService_DeleteSession_FullMethodName:   accessFull,
	gotwampv1.SenderService_StartSession_FullMethodName:    accessFull,
	gotwampv1.SenderService_StopSession_FullMethodName:     accessFull,
	gotwampv1.SenderService_GetSessionStats_FullMethodName: accessReadOnly,
	gotwampv1.SenderService_WatchResults_FullMethodName:    accessReadOnly,

	// Reflection answers with the definition of the API only, which is
	// public.
	reflectionv1.ServerReflection_ServerReflectionInfo_FullMethodName:      accessReadOnly,
	reflectionv1alpha.ServerReflection_ServerReflectionInfo_FullMethodName: accessReadOnly,
}

// clientAccess returns the level of a client certificate the CA signed. A
// certificate that matches both lists, by different names, is read-only.
// Without any list every certificate has full access; with only
// read_only_names, no one has.
//
//declscope:shared // remote.go authorizes connections with it
func clientAccess(c *x509.Certificate, t config.APITCP) accessLevel {
	switch {
	case hasName(c, t.ReadOnlyNames):
		return accessReadOnly
	case hasName(c, t.AllowedNames):
		return accessFull
	case len(t.AllowedNames) == 0 && len(t.ReadOnlyNames) == 0:
		return accessFull
	default:
		return accessNone
	}
}

// hasName reports whether the Common Name or a Subject Alternative Name of
// c is one of names. DNS names compare without case.
func hasName(c *x509.Certificate, names []string) bool {
	if c.Subject.CommonName != "" && slices.Contains(names, c.Subject.CommonName) {
		return true
	}
	for _, d := range c.DNSNames {
		if slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, d) }) {
			return true
		}
	}
	ids := slices.Clone(c.EmailAddresses)
	for _, ip := range c.IPAddresses {
		ids = append(ids, ip.String())
	}
	for _, u := range c.URIs {
		ids = append(ids, u.String())
	}
	return slices.ContainsFunc(ids, func(id string) bool { return slices.Contains(names, id) })
}

// accessServerOptions make the gRPC server enforce rpcAccess on unary and
// streaming RPCs alike.
//
//declscope:shared // Start serves the API with them
func accessServerOptions(log *slog.Logger) []grpc.ServerOption {
	return []grpc.ServerOption{
		grpc.Creds(accessCreds{}),
		grpc.ChainUnaryInterceptor(func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
			if err := authorizeRPC(ctx, info.FullMethod, log); err != nil {
				return nil, err
			}
			return next(ctx, req)
		}),
		grpc.ChainStreamInterceptor(func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, next grpc.StreamHandler) error {
			if err := authorizeRPC(ss.Context(), info.FullMethod, log); err != nil {
				return err
			}
			return next(srv, ss)
		}),
	}
}

// authorizeRPC refuses an RPC that needs more than the level of the
// connection ctx belongs to.
func authorizeRPC(ctx context.Context, method string, log *slog.Logger) error {
	have, remote := accessNone, ""
	if p, ok := peer.FromContext(ctx); ok {
		if a, ok := p.AuthInfo.(accessInfo); ok {
			have = a.level
		}
		remote = p.Addr.String()
	}
	need, ok := rpcAccess[method]
	if !ok {
		need = accessFull
	}
	if have >= need {
		return nil
	}
	log.Warn("API call refused", "remote", remote, "method", method, "access", have.String())
	return status.Errorf(codes.PermissionDenied, "%s needs %v access; this client certificate has %v access (daemon.api.tcp.read_only_names)", method, need, have)
}

// accessConn is a connection with the level its client authenticated for.
//
//declscope:shared // remote.go hands them to gRPC
type accessConn struct {
	net.Conn
	level accessLevel
}

// accessInfo carries the level of a connection to its RPCs.
type accessInfo struct{ level accessLevel }

// AuthType implements credentials.AuthInfo.
func (accessInfo) AuthType() string { return "gotwampd" }

// accessCreds tell gRPC the level of a connection. They run no handshake:
// the listener over TCP completed it (accessConn), and the file mode of the
// Unix domain socket admitted its clients, which have full access.
type accessCreds struct{}

// ServerHandshake implements credentials.TransportCredentials.
func (accessCreds) ServerHandshake(c net.Conn) (net.Conn, credentials.AuthInfo, error) {
	switch c := c.(type) {
	case *accessConn:
		return c, accessInfo{level: c.level}, nil
	case *net.UnixConn:
		return c, accessInfo{level: accessFull}, nil
	default:
		return nil, nil, fmt.Errorf("API connection of an unknown kind %T", c)
	}
}

// ClientHandshake implements credentials.TransportCredentials.
func (accessCreds) ClientHandshake(context.Context, string, net.Conn) (net.Conn, credentials.AuthInfo, error) {
	return nil, nil, errors.New("server side only")
}

// Info implements credentials.TransportCredentials.
func (accessCreds) Info() credentials.ProtocolInfo {
	return credentials.ProtocolInfo{SecurityProtocol: "gotwampd"}
}

// Clone implements credentials.TransportCredentials.
func (c accessCreds) Clone() credentials.TransportCredentials { return c }

// OverrideServerName implements credentials.TransportCredentials.
func (accessCreds) OverrideServerName(string) error { return nil }
