package cli

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/proto"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/testpki"
)

// remoteDaemon serves fake over TCP with mutual TLS, accepting
// client certificates ca signed, and returns its address.
func remoteDaemon(t *testing.T, ca *testpki.CA, fake *fakeDaemon) string {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	serveRemote(t, ln, ca, fake)
	return ln.Addr().String()
}

// serveRemote is remoteDaemon on ln.
func serveRemote(t *testing.T, ln net.Listener, ca *testpki.CA, fake *fakeDaemon) {
	t.Helper()
	server := ca.Server("gotwampd")
	pair, err := tls.LoadX509KeyPair(server.Cert, server.Key)
	if err != nil {
		t.Fatal(err)
	}
	pem, err := os.ReadFile(ca.Path)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(pem)
	srv := grpc.NewServer(grpc.Creds(credentials.NewTLS(&tls.Config{
		MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{pair}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pool,
	})))
	gotwampv1.RegisterDaemonServiceServer(srv, fake)
	gotwampv1.RegisterSenderServiceServer(srv, fake)
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(srv.Stop)
}

// runRemote runs gotwamp with args and the environment env, with no
// in-process dialer: --server is dialed for real.
func runRemote(t *testing.T, env map[string]string, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := Main(t.Context(), args, BuildInfo{Version: "v1"}, Env{Stdout: &out, Stderr: &errb, Getenv: func(k string) string { return env[k] }})
	return code, out.String(), errb.String()
}

// TestRemoteServer: --server reaches gotwampd over TCP with mutual TLS, the
// files coming from flags or from the environment; TCP without TLS is
// refused before dialing (ADR 0010).
func TestRemoteServer(t *testing.T) {
	ca := testpki.NewCA(t, "test")
	addr := remoteDaemon(t, ca, newFakeDaemon())
	admin := ca.Client("admin")

	code, out, errs := runRemote(t, nil, "--server", addr, "--tls-ca", ca.Path, "--tls-cert", admin.Cert, "--tls-key", admin.Key, "status")
	if code != ExitOK || !strings.Contains(out, "v0.2.0") {
		t.Errorf("status over TCP: exit %d\n%s%s", code, out, errs)
	}
	env := map[string]string{"GOTWAMP_SERVER": addr, "GOTWAMP_TLS_CA": ca.Path, "GOTWAMP_TLS_CERT": admin.Cert, "GOTWAMP_TLS_KEY": admin.Key}
	if code, out, errs := runRemote(t, env, "status"); code != ExitOK {
		t.Errorf("status from the environment: exit %d\n%s%s", code, out, errs)
	}
	// A certificate of another CA: the daemon refuses the handshake.
	rogue := testpki.NewCA(t, "rogue").Client("admin")
	if code, _, _ := runRemote(t, nil, "--server", addr, "--tls-ca", ca.Path, "--tls-cert", rogue.Cert, "--tls-key", rogue.Key, "status"); code != ExitUnavailable {
		t.Errorf("rogue client: exit %d, want %d", code, ExitUnavailable)
	}
	// A daemon whose certificate does not chain to --tls-ca.
	other := testpki.NewCA(t, "other")
	if code, _, _ := runRemote(t, nil, "--server", addr, "--tls-ca", other.Path, "--tls-cert", admin.Cert, "--tls-key", admin.Key, "status"); code != ExitUnavailable {
		t.Errorf("untrusted daemon: exit %d, want %d", code, ExitUnavailable)
	}
	for _, args := range [][]string{
		{"--server", addr, "status"},
		{"--server", addr, "--tls-ca", ca.Path, "status"},
		{"--server", "nohostport", "--tls-ca", ca.Path, "--tls-cert", admin.Cert, "--tls-key", admin.Key, "status"},
		{"--tls-ca", ca.Path, "status"},
		{"--server", addr, "--tls-ca", "/nonexistent", "--tls-cert", admin.Cert, "--tls-key", admin.Key, "status"},
	} {
		if code, _, _ := runRemote(t, nil, args...); code != ExitUsage {
			t.Errorf("%v: exit %d, want %d", args, code, ExitUsage)
		}
	}
}

// TestRemoteServerZone: --server takes the zone of a link-local address, which
// is no part of what the certificate is checked against.
func TestRemoteServerZone(t *testing.T) {
	ln, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skipf("no IPv6 loopback: %v", err)
	}
	ca := testpki.NewCA(t, "test")
	serveRemote(t, ln, ca, newFakeDaemon())
	admin := ca.Client("admin")
	server := fmt.Sprintf("[::1%%lo]:%d", ln.Addr().(*net.TCPAddr).Port)
	args := []string{"--server", server, "--tls-ca", ca.Path, "--tls-cert", admin.Cert, "--tls-key", admin.Key, "status"}
	if code, out, errs := runRemote(t, nil, args...); code != ExitOK || !strings.Contains(out, "v0.2.0") {
		t.Errorf("--server %s: exit %d: %s", server, code, errs)
	}
	// Another name in the certificate still has to be asked for, and holds.
	if code, _, errs := runRemote(t, nil, append(args, "--tls-server-name", "other.example")...); code != ExitUnavailable || !strings.Contains(errs, "other.example") {
		t.Errorf("--tls-server-name other.example: exit %d: %s", code, errs)
	}
}

// TestRemoteTarget: gRPC dials --server as it was given, with or without a
// zone, and the certificate is verified without the zone. It needs no IPv6.
func TestRemoteTarget(t *testing.T) {
	ca := testpki.NewCA(t, "test")
	daemon := remoteDaemon(t, ca, newFakeDaemon())
	pem, err := os.ReadFile(ca.Path)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(pem)
	admin := ca.Client("admin")
	pair, err := tls.LoadX509KeyPair(admin.Cert, admin.Key)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ server, serverName, verified string }{
		{"127.0.0.1:9443", "", ""},
		{"[::1]:9443", "", ""},
		{"[::1%eth0]:9443", "", "::1"},
		{"[fe80::1%eth0]:9443", "localhost", "localhost"},
	} {
		r := &remoteFlags{server: tc.server, serverName: tc.serverName}
		target, serverName := r.target()
		if serverName != tc.verified {
			t.Errorf("%s: verified as %q, want %q", tc.server, serverName, tc.verified)
		}
		var dialed string
		creds := credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS13, RootCAs: pool, Certificates: []tls.Certificate{pair}, ServerName: serverName})
		conn, err := grpc.NewClient(target, append(remoteOptions(creds), grpc.WithContextDialer(func(ctx context.Context, addr string) (net.Conn, error) {
			dialed = addr
			return (&net.Dialer{}).DialContext(ctx, "tcp", daemon)
		}))...)
		if err != nil {
			t.Errorf("%s: %v", tc.server, err)
			continue
		}
		if _, err := gotwampv1.NewDaemonServiceClient(conn).GetStatus(t.Context(), &gotwampv1.GetStatusRequest{}); err != nil || dialed != tc.server {
			t.Errorf("%s: dialed %q, %v", tc.server, dialed, err)
		}
		_ = conn.Close()
	}
}

// oneConn is a listener with one connection.
type oneConn struct {
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func (l *oneConn) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *oneConn) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *oneConn) Addr() net.Addr { return &net.UnixAddr{} }

// lostPath is a connection whose writes get lost once cut is set, without an
// error.
type lostPath struct {
	net.Conn
	cut atomic.Bool
}

func (c *lostPath) Write(b []byte) (int, error) {
	if c.cut.Load() {
		return len(b), nil
	}
	return c.Conn.Write(b)
}

// idleDaemon has no results for a watch.
type idleDaemon struct{ *fakeDaemon }

func (idleDaemon) WatchResults(_ *gotwampv1.WatchResultsRequest, stream gotwampv1.SenderService_WatchResultsServer) error {
	<-stream.Context().Done()
	return nil
}

// TestRemoteKeepalive: a watch over TCP lasts while gotwampd has nothing to
// say, whose gRPC server does not take the pings for abuse, and ends when the
// path to it is gone.
func TestRemoteKeepalive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lis := &oneConn{conns: make(chan net.Conn), closed: make(chan struct{})}
		srv := grpc.NewServer()
		gotwampv1.RegisterSenderServiceServer(srv, idleDaemon{newFakeDaemon()})
		go func() { _ = srv.Serve(lis) }()
		defer srv.Stop()

		here, there := net.Pipe()
		path := &lostPath{Conn: here}
		var errs bytes.Buffer
		ended := make(chan int, 1)
		go func() {
			ended <- Main(t.Context(), []string{"watch"}, BuildInfo{}, Env{
				Stderr: &errs, Getenv: func(string) string { return "" },
				Dial: func(string) (*grpc.ClientConn, error) {
					return grpc.NewClient("passthrough:///d", append(remoteOptions(insecure.NewCredentials()),
						grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
							select {
							case lis.conns <- there:
								return path, nil
							case <-ctx.Done():
								return nil, ctx.Err()
							}
						}))...)
				},
			})
		}()
		select {
		case code := <-ended:
			t.Fatalf("the idle watch ended: exit %d: %s", code, errs.String())
		case <-time.After(3 * time.Hour):
		}
		path.cut.Store(true)
		select {
		case code := <-ended:
			if code != ExitUnavailable {
				t.Errorf("exit %d, want %d: %s", code, ExitUnavailable, errs.String())
			}
		case <-time.After(10 * time.Minute):
			t.Error("the watch goes on without gotwampd")
		}
	})
}

// TestTLSKeyFile: the private key of the CLI is a file of secrets like the
// others. One that others may read is refused before anything connects, wherever
// its path comes from.
func TestTLSKeyFile(t *testing.T) {
	ca := testpki.NewCA(t, "test")
	addr := remoteDaemon(t, ca, newFakeDaemon())
	admin := ca.Client("admin")
	env := map[string]string{"GOTWAMP_SERVER": addr, "GOTWAMP_TLS_CA": ca.Path, "GOTWAMP_TLS_CERT": admin.Cert, "GOTWAMP_TLS_KEY": admin.Key}
	flags := []string{"--server", addr, "--tls-ca", ca.Path, "--tls-cert", admin.Cert, "--tls-key", admin.Key, "status"}
	for mode, code := range map[os.FileMode]int{0o600: ExitOK, 0o400: ExitOK, 0o644: ExitUsage, 0o640: ExitUsage, 0o601: ExitUsage} {
		if err := os.Chmod(admin.Key, mode); err != nil {
			t.Fatal(err)
		}
		want := ""
		if code != ExitOK {
			want = "gotwamp: --tls-cert / --tls-key: " + admin.Key + " has mode " + mode.String() + "; a secret must be readable by its owner only (0600 or less)\n"
		}
		if got, _, errs := runRemote(t, nil, flags...); got != code || errs != want {
			t.Errorf("--tls-key of mode %v: exit %d, want %d: %s", mode, got, code, errs)
		}
		if got, _, errs := runRemote(t, env, "status"); got != code || errs != want {
			t.Errorf("GOTWAMP_TLS_KEY of mode %v: exit %d, want %d: %s", mode, got, code, errs)
		}
	}
	// The certificate is no secret.
	if err := errors.Join(os.Chmod(admin.Key, 0o600), os.Chmod(admin.Cert, 0o644)); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := runRemote(t, env, "status"); code != ExitOK || errs != "" {
		t.Errorf("certificate of mode 0644: exit %d: %s", code, errs)
	}
	// --tls-key <(command) keeps the key off the disk.
	pem, err := os.ReadFile(admin.Key)
	if err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := w.Write(pem); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	piped := maps.Clone(env)
	piped["GOTWAMP_TLS_KEY"] = fmt.Sprintf("/dev/fd/%d", r.Fd())
	if code, _, errs := runRemote(t, piped, "status"); code != ExitOK || errs != "" {
		t.Errorf("key from a pipe: exit %d: %s", code, errs)
	}
	// A key of another user can be changed by them. It warns once, also from a
	// command that connects more than once.
	if err := os.Chown(admin.Key, os.Geteuid()+4321, -1); err != nil {
		t.Skip(err)
	}
	args := []string{"session", "add", "a", "--target", "192.0.2.10", "--dont-fragment"}
	if _, _, errs := runRemote(t, env, args...); strings.Count(errs, "gotwamp: warning: --tls-key: "+admin.Key+" is owned by uid ") != 1 {
		t.Errorf("key of another user: %s", errs)
	}
}

// TestLargeResponse: the summaries of a long time exceed the 4 MiB that gRPC
// takes by default, over the socket as over TCP.
func TestLargeResponse(t *testing.T) {
	t.Parallel()
	fake := newFakeDaemon()
	fake.summaries = 4 << 10
	resp, err := fake.GetSessionStats(t.Context(), &gotwampv1.GetSessionStatsRequest{})
	if err != nil || proto.Size(resp) <= 4<<20 {
		t.Fatalf("%d octets, %v", proto.Size(resp), err)
	}
	sock := filepath.Join(t.TempDir(), "d.sock")
	lis, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := grpc.NewServer()
	gotwampv1.RegisterSenderServiceServer(srv, fake)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	ca := testpki.NewCA(t, "test")
	admin := ca.Client("admin")
	for _, args := range [][]string{
		{"--socket", sock},
		{"--server", remoteDaemon(t, ca, fake), "--tls-ca", ca.Path, "--tls-cert", admin.Cert, "--tls-key", admin.Key},
	} {
		code, out, errs := runRemote(t, nil, append(args, "stats", "tokyo", "--since", "720h")...)
		if lines := strings.Count(out, "\n"); code != ExitOK || lines != fake.summaries+1 {
			t.Errorf("%s: exit %d, %d lines, %s", args[0], code, lines, errs)
		}
	}
}

// TestWhereGotwampdIs: a flag goes before the environment, and in the
// environment GOTWAMP_SERVER before GOTWAMP_SOCKET (SPEC §10.1).
func TestWhereGotwampdIs(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "d.sock")
	lis, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := grpc.NewServer()
	gotwampv1.RegisterDaemonServiceServer(srv, newFakeDaemon())
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	ca := testpki.NewCA(t, "test")
	addr, admin := remoteDaemon(t, ca, newFakeDaemon()), ca.Client("admin")
	files := map[string]string{"GOTWAMP_TLS_CA": ca.Path, "GOTWAMP_TLS_CERT": admin.Cert, "GOTWAMP_TLS_KEY": admin.Key}
	env := func(server, socket string) map[string]string {
		e := maps.Clone(files)
		e["GOTWAMP_SERVER"], e["GOTWAMP_SOCKET"] = server, socket
		return e
	}

	const nowhere = "127.0.0.1:1"
	for _, tc := range []struct {
		name string
		env  map[string]string
		args []string
		code int
		errs string // on stderr
	}{
		{"--socket before GOTWAMP_SERVER", env(nowhere, ""), []string{"--socket", sock}, ExitOK, ""},
		{"--socket before both variables", env(nowhere, "/none"), []string{"--socket", sock}, ExitOK, ""},
		{"--socket, incomplete GOTWAMP_SERVER", map[string]string{"GOTWAMP_SERVER": nowhere}, []string{"--socket", sock}, ExitOK, ""},
		{"a --socket without a gotwampd", env(addr, ""), []string{"--socket", "/none"}, ExitUnavailable, "at /none:"},
		{"--server before GOTWAMP_SOCKET", env("", "/none"), []string{"--server", addr}, ExitOK, ""},
		{"--server before GOTWAMP_SERVER", env(nowhere, ""), []string{"--server", addr}, ExitOK, ""},
		{"an empty --server drops GOTWAMP_SERVER", env(nowhere, sock), []string{"--server", ""}, ExitOK, ""},
		{"GOTWAMP_SERVER before GOTWAMP_SOCKET", env(addr, "/none"), nil, ExitOK, ""},
		{"GOTWAMP_SOCKET", env("", sock), nil, ExitOK, ""},
		{"both flags", files, []string{"--socket", sock, "--server", addr}, ExitUsage, "--socket and --server exclude each other"},
		{"--socket with an empty --server", files, []string{"--socket", sock, "--server", ""}, ExitOK, ""},
		{"--socket with a flag of --server", env(addr, ""), []string{"--socket", sock, "--tls-ca", ca.Path}, ExitUsage, "--tls-ca applies to --server only"},
	} {
		if code, _, errs := runRemote(t, tc.env, append(tc.args, "status")...); code != tc.code || !strings.Contains(errs, tc.errs) || tc.errs == "" && errs != "" {
			t.Errorf("%s: exit %d, want %d: %s", tc.name, code, tc.code, errs)
		}
	}
}

// TestCommandsWithoutGotwampd: an incomplete GOTWAMP_SERVER, or a private key
// that others may read, stops the commands that connect, and no others.
func TestCommandsWithoutGotwampd(t *testing.T) {
	file := filepath.Join(t.TempDir(), "gotwampd.yaml")
	if err := os.WriteFile(file, []byte("version: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"GOTWAMP_SERVER": "gotwampd.example:9443"}
	ca := testpki.NewCA(t, "test")
	admin := ca.Client("admin")
	if err := os.Chmod(admin.Key, 0o644); err != nil {
		t.Fatal(err)
	}
	openKey := map[string]string{"GOTWAMP_SERVER": "gotwampd.example:9443", "GOTWAMP_TLS_CA": ca.Path, "GOTWAMP_TLS_CERT": admin.Cert, "GOTWAMP_TLS_KEY": admin.Key}
	for _, args := range [][]string{
		{"version"},
		{"--version"},
		{"help", "status"},
		{"completion", "bash"},
		{"selftest"},
		{"doctor"},
		{"config", "validate", "-f", file},
		{"config", "resolve", "-f", file},
		{"config", "schema"},
		{"profile", "list"},
		{"profile", "show", "junos"},
		{"ping", "--direct", "--dry-run", "192.0.2.10"},
	} {
		for _, env := range []map[string]string{env, openKey} {
			if code, out, errs := runRemote(t, env, args...); code != ExitOK || out == "" || errs != "" {
				t.Errorf("%v: exit %d: %s", args, code, errs)
			}
		}
	}
	for _, args := range [][]string{
		{"status"},
		{"capabilities"},
		{"config", "reload"},
		{"ping", "192.0.2.10"},
		{"ping", "--dry-run", "192.0.2.10"},
		{"session", "list"},
		{"session", "add", "a", "--target", "192.0.2.10"},
		{"stats", "a"},
		{"watch"},
		{"reflector", "status"},
		{"mcp"},
	} {
		if code, _, errs := runRemote(t, env, args...); code != ExitUsage || !strings.Contains(errs, "--server needs --tls-ca, --tls-cert and --tls-key") {
			t.Errorf("%v: exit %d, want %d: %s", args, code, ExitUsage, errs)
		}
		if code, _, errs := runRemote(t, openKey, args...); code != ExitUsage || !strings.Contains(errs, "a secret must be readable by its owner only") {
			t.Errorf("%v with an open key: exit %d, want %d: %s", args, code, ExitUsage, errs)
		}
	}
	// Without --server the doctor connects to the socket, and checks the flags.
	if code, _, errs := runRemote(t, nil, "doctor", "--tls-ca", "x"); code != ExitUsage || !strings.Contains(errs, "--tls-ca applies to --server only") {
		t.Errorf("doctor --tls-ca: exit %d: %s", code, errs)
	}
}
