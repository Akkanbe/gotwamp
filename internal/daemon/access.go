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
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	reflectionv1 "google.golang.org/grpc/reflection/grpc_reflection_v1"
	reflectionv1alpha "google.golang.org/grpc/reflection/grpc_reflection_v1alpha"
	"google.golang.org/grpc/status"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
)

// accessLevel is what a client of the API may do. The levels are ordered:
// each includes the ones before it.
//
//declscope:shared // the RPCs of ad hoc tests differ by it
type accessLevel int

const (
	// accessNone may call nothing. It is the zero value, so that a
	// connection whose level is not known has no access.
	//
	//declscope:shared // remote.go refuses the handshake of such a client
	accessNone accessLevel = iota
	// accessReadOnly may call the RPCs that change nothing and send no
	// test packet.
	//
	//declscope:shared // delegation.go shows such a client no bounds
	accessReadOnly
	// accessDelegated may also run ad hoc tests within daemon.delegation,
	// and stop its own.
	//
	//declscope:shared // sendersvc.go bounds the tests of such a client
	accessDelegated
	// accessFull may call every RPC.
	//
	//declscope:shared // delegation.go shows such a client what is delegated
	accessFull
)

// String names the level in the logs.
func (a accessLevel) String() string {
	switch a {
	case accessReadOnly:
		return "read-only"
	case accessDelegated:
		return "delegated"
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
	// to a target the caller chose. The handlers bound what a delegated
	// client does with the two (delegation.go).
	gotwampv1.SenderService_RunTest_FullMethodName:  accessDelegated,
	gotwampv1.SenderService_StopTest_FullMethodName: accessDelegated,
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
// certificate that matches several lists, by different names, gets the lowest
// of their levels. Without any list every certificate has full access; with
// lists but no allowed_names, no one has.
//
//declscope:shared // remote.go authorizes connections with it
func clientAccess(c *x509.Certificate, t config.APITCP) accessLevel {
	switch {
	case hasName(c, t.ReadOnlyNames):
		return accessReadOnly
	case hasName(c, t.DelegatedNames):
		return accessDelegated
	case hasName(c, t.AllowedNames):
		return accessFull
	case len(t.AllowedNames)+len(t.DelegatedNames)+len(t.ReadOnlyNames) == 0:
		return accessFull
	default:
		return accessNone
	}
}

// clientShare returns whose use of daemon.delegation the tests of a client
// certificate count for: the entry of delegated_names or allowed_names that
// it matches, so that a renewed certificate is the same client.
//
//declscope:shared // remote.go gives it to the connection
func clientShare(c *x509.Certificate, t config.APITCP) clientKey {
	if name, ok := matchName(c, t.DelegatedNames); ok {
		return clientKey{kind: clientListed, name: name}
	}
	if name, ok := matchName(c, t.AllowedNames); ok {
		return clientKey{kind: clientAllowed, name: name}
	}
	return clientKey{kind: clientCertificate, name: clientName(c)}
}

// hasName reports whether c has one of names.
func hasName(c *x509.Certificate, names []string) bool {
	_, ok := matchName(c, names)
	return ok
}

// matchName returns the first of names that is the Common Name or a Subject
// Alternative Name of c. DNS names compare without case.
func matchName(c *x509.Certificate, names []string) (string, bool) {
	ids := slices.Clone(c.EmailAddresses)
	if c.Subject.CommonName != "" {
		ids = append(ids, c.Subject.CommonName)
	}
	for _, ip := range c.IPAddresses {
		ids = append(ids, ip.String())
	}
	for _, u := range c.URIs {
		ids = append(ids, u.String())
	}
	i := slices.IndexFunc(names, func(name string) bool {
		return slices.Contains(ids, name) || slices.ContainsFunc(c.DNSNames, func(d string) bool { return strings.EqualFold(name, d) })
	})
	if i < 0 {
		return "", false
	}
	return names[i], true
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

// caller is the client that an RPC came from.
//
//declscope:shared // the RPCs of ad hoc tests differ by it
type caller struct {
	// level is what it may do in this RPC.
	level accessLevel
	// name is for people: the Common Name of its certificate, or the user
	// at the other end of the socket.
	name string
	// id tells the client from the others: the fingerprint of its
	// certificate, or the user.
	id string
	// share is whose use of daemon.delegation its tests count for.
	share clientKey
	// remote is the address it is connected from.
	remote string
}

// accessHeader is the request metadata with which a client asks for less
// access than it has: "read-only" or "delegated". "gotwamp mcp" does, so that
// the bounds of delegated tests hold for an agent over the socket too.
//
//declscope:shared(test) // the tests of delegated clients ask for less with it
const accessHeader = "gotwamp-access"

// callerOf returns the client that an RPC came from. An error means that it
// asked for a level that does not exist; it has no access then.
//
//declscope:shared // the RPCs of ad hoc tests differ by it
func callerOf(ctx context.Context) (caller, error) {
	var c caller
	if p, ok := peer.FromContext(ctx); ok {
		if a, ok := p.AuthInfo.(accessInfo); ok {
			c = a.caller
		}
		c.remote = p.Addr.String()
	}
	for _, v := range metadata.ValueFromIncomingContext(ctx, accessHeader) {
		switch v {
		case accessReadOnly.String():
			c.level = min(c.level, accessReadOnly)
		case accessDelegated.String():
			c.level = min(c.level, accessDelegated)
		default:
			c.level = accessNone
			return c, status.Errorf(codes.InvalidArgument, "%s: %q is neither %v nor %v", accessHeader, v, accessReadOnly, accessDelegated)
		}
	}
	return c, nil
}

// authorizeRPC refuses an RPC that needs more than the level of the client
// that ctx belongs to.
func authorizeRPC(ctx context.Context, method string, log *slog.Logger) error {
	c, err := callerOf(ctx)
	if err != nil {
		return err
	}
	need, ok := rpcAccess[method]
	if !ok {
		need = accessFull
	}
	if c.level >= need {
		return nil
	}
	log.Warn("API call refused", "remote", c.remote, "client", c.name, "method", method, "access", c.level.String())
	return status.Errorf(codes.PermissionDenied, "%s needs %v access; this client has, or asked for, %v access only (daemon.api.tcp)", method, need, c.level)
}

// accessConn is a connection with the client that authenticated on it.
//
//declscope:shared // remote.go hands them to gRPC
type accessConn struct {
	net.Conn
	client caller
}

// accessInfo carries the client of a connection to its RPCs.
//
//declscope:shared(test) // delivery_test.go calls the RPCs outside of a server
type accessInfo struct{ caller caller }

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
		return c, accessInfo{c.client}, nil
	case *net.UnixConn:
		user := peerUser(c)
		return c, accessInfo{caller{level: accessFull, name: user, id: user, share: clientKey{kind: clientUser, name: user}}}, nil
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
