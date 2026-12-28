package cli

import (
	"crypto/tls"
	"crypto/x509"
	"net"
	"os"
	"sync"

	"github.com/spf13/pflag"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"

	"github.com/Akkanbe/gotwamp/internal/control/keystore"
)

// remoteFlags select gotwampd's API over TCP with mutual TLS instead of the
// Unix domain socket (ADR 0010).
//
//declscope:shared // the global flags hold them
type remoteFlags struct {
	server, ca, cert, key, serverName string
	// ownerOnce is for the warning of the owner of key: some commands connect
	// more than once.
	//
	//declscope:private
	ownerOnce sync.Once
}

// register adds the flags to f, with defaults from the environment.
//
//declscope:shared // the root command registers them
func (r *remoteFlags) register(f *pflag.FlagSet, getenv func(string) string) {
	f.StringVar(&r.server, "server", getenv("GOTWAMP_SERVER"),
		"gotwampd API over TCP, host:port, with mutual TLS instead of the socket (env GOTWAMP_SERVER)")
	f.StringVar(&r.ca, "tls-ca", getenv("GOTWAMP_TLS_CA"), "CA certificates (PEM) gotwampd's certificate must chain to (env GOTWAMP_TLS_CA)")
	f.StringVar(&r.cert, "tls-cert", getenv("GOTWAMP_TLS_CERT"), "client certificate (PEM) for --server (env GOTWAMP_TLS_CERT)")
	f.StringVar(&r.key, "tls-key", getenv("GOTWAMP_TLS_KEY"), "client private key (PEM, mode 0600) for --server (env GOTWAMP_TLS_KEY)")
	f.StringVar(&r.serverName, "tls-server-name", "", "name to verify gotwampd's certificate against (default: the --server host)")
}

// choose decides between the socket and --server (SPEC §10.1): a flag on the
// command line goes before the environment, which gave the flags their defaults.
//
//declscope:shared // the root command chooses before a command runs
func (r *remoteFlags) choose(changed func(string) bool) error {
	switch {
	case !changed("socket"):
		return nil
	case changed("server") && r.server != "":
		return exitf(ExitUsage, "--socket and --server exclude each other: give the one that leads to gotwampd")
	}
	r.server = "" // that of GOTWAMP_SERVER
	return nil
}

// check refuses an incomplete remote setting: TCP goes with mutual TLS only.
//
//declscope:shared // the root command checks the flags
func (r *remoteFlags) check(changed func(string) bool) error {
	if r.server == "" {
		for _, name := range []string{"tls-ca", "tls-cert", "tls-key", "tls-server-name"} {
			if changed(name) {
				return exitf(ExitUsage, "--%s applies to --server only", name)
			}
		}
		return nil
	}
	if _, _, err := net.SplitHostPort(r.server); err != nil {
		return exitf(ExitUsage, "--server %q is not host:port", r.server)
	}
	if r.ca == "" || r.cert == "" || r.key == "" {
		return exitf(ExitUsage, "--server needs --tls-ca, --tls-cert and --tls-key: gotwampd serves TCP with mutual TLS only")
	}
	return nil
}

// dial connects to gotwampd at --server. The connection is lazy, as over
// the socket: an unreachable or refusing daemon shows in the first RPC. The
// private key has to pass the checks of every file of secrets; warn gets what
// they have to say about its owner.
//
//declscope:shared // conn dials the remote API through it
func (r *remoteFlags) dial(warn func(string)) (*grpc.ClientConn, error) {
	pem, err := os.ReadFile(r.ca)
	if err != nil {
		return nil, exitf(ExitUsage, "--tls-ca: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, exitf(ExitUsage, "--tls-ca: no PEM certificate in %s", r.ca)
	}
	pair, err := keystore.LoadKeyPair(r.cert, r.key)
	if err != nil {
		return nil, exitf(ExitUsage, "--tls-cert / --tls-key: %w", err)
	}
	r.ownerOnce.Do(func() {
		// An error is about a pipe, --tls-key <(command), which has no owner to
		// warn of: LoadKeyPair has refused every other file.
		if warning, err := keystore.CheckSecretFile(r.key); err == nil && warning != "" {
			warn("--tls-key: " + warning)
		}
	})
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: pool, Certificates: []tls.Certificate{pair}, ServerName: r.serverName}
	c, err := grpc.NewClient(r.server, dialOptions(credentials.NewTLS(cfg))...)
	if err != nil {
		return nil, exitf(ExitUnavailable, "cannot connect to gotwampd at %s: %w", r.server, err)
	}
	return c, nil
}
