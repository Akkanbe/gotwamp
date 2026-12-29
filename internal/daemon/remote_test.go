package daemon

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/testpki"
)

// remoteClientTLS is the TLS side of an API client that trusts ca and shows
// client (no certificate when its files are empty).
//
//declscope:shared // access_test.go connects its clients with it
func remoteClientTLS(t *testing.T, ca string, client testpki.Pair) *tls.Config {
	t.Helper()
	pem, err := os.ReadFile(ca)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(pem)
	cfg := &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS13}
	if client.Cert != "" {
		pair, err := tls.LoadX509KeyPair(client.Cert, client.Key)
		if err != nil {
			t.Fatal(err)
		}
		cfg.Certificates = []tls.Certificate{pair}
	}
	return cfg
}

// dialRemote returns a client of the API over TCP at addr.
//
//declscope:shared // access_test.go connects its clients with it
func dialRemote(t *testing.T, addr string, cfg *tls.Config) *grpc.ClientConn {
	t.Helper()
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(credentials.NewTLS(cfg)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// connStatus calls GetStatus on conn.
func connStatus(t *testing.T, conn *grpc.ClientConn) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	_, err := gotwampv1.NewDaemonServiceClient(conn).GetStatus(ctx, &gotwampv1.GetStatusRequest{})
	return err
}

// remoteStatus calls GetStatus on a new connection to addr, trusting ca and
// showing client.
//
//declscope:shared // access_test.go tries a client with it
func remoteStatus(t *testing.T, addr, ca string, client testpki.Pair) error {
	t.Helper()
	conn := dialRemote(t, addr, remoteClientTLS(t, ca, client))
	defer conn.Close()
	return connStatus(t, conn)
}

// TestRemoteAPI: the API over TCP answers a client whose certificate the CA
// signed and whose name is allowed, and refuses a client without a
// certificate, with a name not allowed, or signed by another CA (ADR 0010).
func TestRemoteAPI(t *testing.T) {
	ca := testpki.NewCA(t, "test")
	server := ca.Server("gotwampd")
	c := testConfig(t)
	c.Daemon.API.TCP = config.APITCP{Listen: "127.0.0.1:0", CA: ca.Path, Cert: server.Cert, Key: server.Key, AllowedNames: []string{"admin", "ops.example"}}
	r := start(t, c, Options{})
	defer r.stop(t)
	addr := r.d.RemoteAddr().String()

	if err := remoteStatus(t, addr, ca.Path, ca.Client("admin")); err != nil {
		t.Errorf("allowed client (CN): %v", err)
	}
	if err := remoteStatus(t, addr, ca.Path, ca.Client("robot", "ops.example")); err != nil {
		t.Errorf("allowed client (DNS SAN): %v", err)
	}
	for name, client := range map[string]testpki.Pair{
		"no certificate":   {},
		"name not allowed": ca.Client("intruder"),
		"another CA":       testpki.NewCA(t, "rogue").Client("admin"),
	} {
		if err := remoteStatus(t, addr, ca.Path, client); err == nil {
			t.Errorf("%s: GetStatus succeeded", name)
		}
	}
	waitFor(t, "the refusals in the log", func() bool { return strings.Count(r.logs.String(), "API client refused") >= 3 })
	// The Unix domain socket still answers.
	if _, err := gotwampv1.NewDaemonServiceClient(r.conn).GetStatus(t.Context(), &gotwampv1.GetStatusRequest{}); err != nil {
		t.Errorf("GetStatus over the socket: %v", err)
	}
}

// TestRemoteAPIStartup: unreadable TLS material stops the start (exit 2).
func TestRemoteAPIStartup(t *testing.T) {
	ca := testpki.NewCA(t, "test")
	c := testConfig(t)
	c.Daemon.API.TCP = config.APITCP{Listen: "127.0.0.1:0", CA: ca.Path, Cert: ca.Path, Key: ca.Path}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	d, err := Start(ctx, c, Options{})
	if err == nil {
		cancel()
		_ = d.Wait()
		t.Fatal("started with a CA certificate for its key")
	}
	if !errors.Is(err, ErrStartup) {
		t.Errorf("err = %v, want ErrStartup", err)
	}
}

// flakyListener fails its first Accept as a process out of descriptors does.
type flakyListener struct {
	net.Listener
	failed atomic.Bool
}

func (f *flakyListener) Accept() (net.Conn, error) {
	if f.failed.CompareAndSwap(false, true) {
		return nil, &net.OpError{Op: "accept", Net: "tcp", Err: os.NewSyscallError("accept4", syscall.EMFILE)}
	}
	return f.Listener.Accept()
}

// remoteListener returns a TLS listener of the API over TCP on loopback,
// with its log, and a client configuration it accepts.
func remoteListener(t *testing.T, wrap func(net.Listener) net.Listener) (*tlsListener, *syncBuffer, *tls.Config) {
	t.Helper()
	ca := testpki.NewCA(t, "test")
	server, client := ca.Server("gotwampd"), ca.Client("admin")
	settings := config.APITCP{CA: ca.Path, Cert: server.Cert, Key: server.Key}
	cfg, err := remoteTLS(settings)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var logs syncBuffer
	l := newTLSListener(wrap(ln), settings, cfg, slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { _ = l.Close() })
	ccfg := remoteClientTLS(t, ca.Path, client)
	ccfg.ServerName = "localhost"
	return l, &logs, ccfg
}

// TestRemoteAcceptRetry: a failed Accept (EMFILE) is retried; it does not
// end the API over TCP.
func TestRemoteAcceptRetry(t *testing.T) {
	l, logs, ccfg := remoteListener(t, func(ln net.Listener) net.Listener { return &flakyListener{Listener: ln} })
	go func() {
		c, err := tls.Dial("tcp", l.Addr().String(), ccfg)
		if err == nil {
			_ = c.Handshake()
			_ = c.Close()
		}
	}()
	// Fail rather than hang when no connection comes.
	defer time.AfterFunc(10*time.Second, func() { _ = l.Close() }).Stop()
	c, err := l.Accept()
	if err != nil {
		t.Fatalf("Accept after a failed accept: %v\n%s", err, logs.String())
	}
	_ = c.Close()
	if !strings.Contains(logs.String(), "API accept failed; retrying") {
		t.Errorf("log lacks the retry:\n%s", logs.String())
	}
	_ = l.Close()
	if _, err := l.Accept(); !errors.Is(err, net.ErrClosed) {
		t.Errorf("Accept after Close = %v, want net.ErrClosed", err)
	}
}

// TestRemoteHandshakeLimit: connections beyond maxHandshakes that have not
// completed their handshake are closed at once.
func TestRemoteHandshakeLimit(t *testing.T) {
	l, logs, _ := remoteListener(t, func(ln net.Listener) net.Listener { return ln })
	var conns []net.Conn
	defer func() {
		for _, c := range conns {
			_ = c.Close()
		}
	}()
	for range maxHandshakes + 1 {
		c, err := net.Dial("tcp4", l.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		conns = append(conns, c)
	}
	// The connections hold their slots in the order they were accepted;
	// the last finds none and is closed.
	readErr := func(c net.Conn, wait time.Duration) error {
		_ = c.SetReadDeadline(time.Now().Add(wait))
		_, err := c.Read(make([]byte, 1))
		return err
	}
	if err := readErr(conns[maxHandshakes], 5*time.Second); !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
		t.Errorf("connection over the limit: read %v, want it closed", err)
	}
	if err := readErr(conns[0], 100*time.Millisecond); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("connection within the limit: read %v, want it kept waiting for its handshake", err)
	}
	waitFor(t, "the refusal in the log", func() bool { return strings.Contains(logs.String(), "too many TLS handshakes") })
}

// copyFile replaces the contents of dst with those of src, as a renewal does.
func copyFile(t *testing.T, dst, src string) {
	t.Helper()
	writeFile(t, dst, readFile(t, src))
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// serverSerial returns the serial number of the certificate a new
// connection to addr gets.
func serverSerial(t *testing.T, addr string, cfg *tls.Config) string {
	t.Helper()
	c, err := tls.Dial("tcp", addr, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	return c.ConnectionState().PeerCertificates[0].SerialNumber.String()
}

// TestRemoteKeyMode: the key is checked where it is read, whatever the
// validation saw.
func TestRemoteKeyMode(t *testing.T) {
	ca := testpki.NewCA(t, "test")
	pair := ca.Server("server")
	settings := config.APITCP{CA: ca.Path, Cert: pair.Cert, Key: pair.Key}
	if _, err := remoteTLS(settings); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(pair.Key, 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := remoteTLS(settings); err == nil || !strings.Contains(err.Error(), "has mode -rw-r-----") {
		t.Errorf("key readable by the group: %v", err)
	}
}

// TestRemoteReload: a reload serves renewed certificate files to new
// connections; files that cannot be used fail it as a whole and leave the
// API on the ones it has; a CA that is replaced shuts out the clients of
// the old one. Open connections go on throughout.
func TestRemoteReload(t *testing.T) {
	ca, ca2 := testpki.NewCA(t, "test"), testpki.NewCA(t, "next")
	dir := t.TempDir()
	tcp := config.APITCP{
		Listen: "127.0.0.1:0", CA: filepath.Join(dir, "ca.pem"), Cert: filepath.Join(dir, "cert.pem"), Key: filepath.Join(dir, "key.pem"),
		AllowedNames: []string{"admin"},
	}
	install := func(p testpki.Pair) {
		copyFile(t, tcp.Cert, p.Cert)
		copyFile(t, tcp.Key, p.Key)
	}
	first := ca.Server("first")
	install(first)
	copyFile(t, tcp.CA, ca.Path)
	c := testConfig(t)
	c.Daemon.API.TCP = tcp
	conf := filepath.Join(dir, "gotwampd.yaml")
	writeConf := func(cert, extra string) {
		writeFile(t, conf, fmt.Sprintf("daemon: {api: {tcp: {listen: %q, ca: %q, cert: %q, key: %q, allowed_names: [admin]}}}\n%s",
			tcp.Listen, tcp.CA, cert, tcp.Key, extra))
	}
	writeConf(tcp.Cert, "")
	r := start(t, c, Options{ConfigPath: conf})
	defer r.stop(t)
	addr := r.d.RemoteAddr().String()
	reload := func() (*gotwampv1.ReloadConfigResponse, error) {
		return gotwampv1.NewDaemonServiceClient(r.conn).ReloadConfig(t.Context(), &gotwampv1.ReloadConfigRequest{})
	}

	// The session cache would let a client resume with its old standing.
	admin := remoteClientTLS(t, ca.Path, ca.Client("admin"))
	admin.ClientSessionCache = tls.NewLRUClientSessionCache(0)
	open := dialRemote(t, addr, admin)
	if err := connStatus(t, open); err != nil {
		t.Fatal(err)
	}
	was := serverSerial(t, addr, admin)

	// Nothing renewed: the reload says nothing of certificates.
	if _, err := reload(); err != nil || strings.Contains(r.logs.String(), "API certificates reloaded") {
		t.Fatalf("reload without a renewal: %v\n%s", err, r.logs.String())
	}

	second := ca.Server("second")
	for _, tt := range []struct {
		name   string
		breakf func()
		want   string
	}{
		{"cert not PEM", func() { writeFile(t, tcp.Cert, "garbage") }, "daemon.api.tcp: "},
		{"cert without its key", func() { copyFile(t, tcp.Cert, second.Cert) }, "private key does not match"},
		{"CA not PEM", func() { writeFile(t, tcp.CA, "") }, "daemon.api.tcp.ca: no PEM certificate"},
		{"CA cut off while it was copied", func() {
			writeFile(t, tcp.CA, readFile(t, ca2.Path)+readFile(t, ca.Path)[:300])
		}, "daemon.api.tcp.ca: "},
		{"chain cut off while it was copied", func() {
			writeFile(t, tcp.Cert, readFile(t, first.Cert)+readFile(t, ca.Path)[:300])
		}, "daemon.api.tcp: "},
		{"CA missing", func() {
			if err := os.Remove(tcp.CA); err != nil {
				t.Fatal(err)
			}
		}, "daemon.api.tcp.ca: "},
	} {
		tt.breakf()
		// The rest of the file is not applied either.
		writeConf(tcp.Cert, "sender: {defaults: {padding: 77}}\n")
		_, err := reload()
		if status.Code(err) != codes.InvalidArgument || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: reload = %v, want InvalidArgument with %q", tt.name, err, tt.want)
		}
		if n := strings.Count(r.logs.String(), "configuration reloaded"); n != 1 {
			t.Errorf("%s: %d reloads applied, want the first one only", tt.name, n)
		}
		if got := serverSerial(t, addr, admin); got != was {
			t.Errorf("%s: the server certificate changed", tt.name)
		}
		if err := remoteStatus(t, addr, ca.Path, ca.Client("admin")); err != nil {
			t.Errorf("%s: new connection: %v", tt.name, err)
		}
		install(first)
		copyFile(t, tcp.CA, ca.Path)
	}

	// A renewed server certificate, read on SIGHUP as on ReloadConfig.
	install(second)
	writeConf(tcp.Cert, "")
	if err := syscall.Kill(os.Getpid(), syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the renewal", func() bool { return strings.Contains(r.logs.String(), "API certificates reloaded") })
	if got := serverSerial(t, addr, admin); got == was {
		t.Error("the renewed server certificate is not served")
	}

	// A new client CA.
	copyFile(t, tcp.CA, ca2.Path)
	if _, err := reload(); err != nil {
		t.Fatal(err)
	}
	if err := connStatus(t, dialRemote(t, addr, admin)); err == nil {
		t.Error("a client of the old CA was let in")
	}
	if err := remoteStatus(t, addr, ca.Path, ca2.Client("admin")); err != nil {
		t.Errorf("client of the new CA: %v", err)
	}
	if err := connStatus(t, open); err != nil {
		t.Errorf("a connection open since before the reloads: %v", err)
	}

	// Other files are a change of daemon.api, which takes a restart.
	was = serverSerial(t, addr, remoteClientTLS(t, ca.Path, ca2.Client("admin")))
	install(first)
	writeConf(second.Cert, "")
	resp, err := reload()
	if err != nil || !strings.Contains(strings.Join(resp.GetWarnings(), "\n"), "restart gotwampd to apply changes of daemon.api") {
		t.Errorf("reload with another cert path: %v, %v", resp, err)
	}
	if got := serverSerial(t, addr, remoteClientTLS(t, ca.Path, ca2.Client("admin"))); got != was {
		t.Error("a changed path was applied without a restart")
	}
}

// TestRemoteRenewalValidity: a new server certificate outside its validity
// is refused; the one in use may expire without failing reloads.
func TestRemoteRenewalValidity(t *testing.T) {
	ca := testpki.NewCA(t, "test")
	server, renewed := ca.Server("gotwampd"), ca.Server("renewed")
	settings := config.APITCP{Listen: "127.0.0.1:0", CA: ca.Path, Cert: server.Cert, Key: server.Key}
	l, err := listenRemote(settings, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	now, later := time.Now(), time.Now().Add(48*time.Hour)
	if apply, err := l.renewal(settings, later); apply != nil || err != nil {
		t.Errorf("unchanged, expired: %v, %v; want nothing to renew", apply != nil, err)
	}
	copyFile(t, server.Cert, renewed.Cert)
	copyFile(t, server.Key, renewed.Key)
	for name, at := range map[string]time.Time{"expired": later, "not valid yet": now.Add(-48 * time.Hour)} {
		if _, err := l.renewal(settings, at); err == nil || !strings.Contains(err.Error(), "daemon.api.tcp.cert") {
			t.Errorf("%s: %v, want it refused", name, err)
		}
	}
	if apply, err := l.renewal(settings, now); apply == nil || err != nil {
		t.Errorf("valid: %v, %v", apply != nil, err)
	}
	if apply, err := l.renewal(config.APITCP{}, now); apply != nil || err != nil {
		t.Errorf("listener removed from the file: %v, %v; want nothing until the restart", apply != nil, err)
	}
}
