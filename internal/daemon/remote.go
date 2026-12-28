package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/control/keystore"
)

// handshakeTimeout bounds the TLS handshake of an API client over TCP, so
// that a connection that never completes it holds nothing for long.
const handshakeTimeout = 10 * time.Second

// maxHandshakes bounds the TLS handshakes in progress. A connection beyond
// it is closed at once, so that a flood of connections that never complete
// their handshake holds at most this many goroutines and descriptors.
const maxHandshakes = 64

// maxAcceptDelay is the longest pause before Accept is retried after a
// failure such as running out of descriptors (EMFILE).
const maxAcceptDelay = time.Second

// listenRemote binds the API over TCP (daemon.api.tcp): mutual TLS 1.3,
// a client certificate signed by the configured CA and, when names are
// listed, one of them (ADR 0010).
//
//declscope:shared // Start serves the API on it
func listenRemote(t config.APITCP, log *slog.Logger) (*tlsListener, error) {
	cfg, err := remoteTLS(t)
	if err != nil {
		return nil, err
	}
	ap, err := config.ParseAddrPort(t.Listen)
	if err != nil {
		return nil, err
	}
	network := "tcp6"
	if ap.Addr().Is4() {
		network = "tcp4"
	}
	ln, err := net.Listen(network, ap.String())
	if err != nil {
		return nil, fmt.Errorf("api tcp listen %v: %w", ap, err)
	}
	return newTLSListener(ln, t, cfg, log), nil
}

// remoteTLS builds the server side of the API's mutual TLS.
func remoteTLS(t config.APITCP) (*tls.Config, error) {
	chain, _, err := readCertificates(t.Cert)
	if err != nil {
		return nil, fmt.Errorf("daemon.api.tcp: %w", err)
	}
	key, err := keystore.ReadSecretFile(t.Key)
	if err != nil {
		return nil, fmt.Errorf("daemon.api.tcp: %w", err)
	}
	cert, err := tls.X509KeyPair(chain, key)
	if err != nil {
		return nil, fmt.Errorf("daemon.api.tcp: %w", err)
	}
	_, cas, err := readCertificates(t.CA)
	if err != nil {
		return nil, fmt.Errorf("daemon.api.tcp.ca: %w", err)
	}
	if len(cas) == 0 {
		return nil, fmt.Errorf("daemon.api.tcp.ca: no PEM certificate in %s", t.CA)
	}
	pool := x509.NewCertPool()
	for _, ca := range cas {
		pool.AddCert(ca)
	}
	cfg := &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    pool,
		NextProtos:   []string{"h2"}, // gRPC
		// No resumption, so that nothing of a client's standing before a
		// reload carries over: every connection does the full handshake
		// against the CA in effect.
		SessionTicketsDisabled: true,
	}
	cfg.VerifyConnection = func(cs tls.ConnectionState) error {
		if len(cs.PeerCertificates) == 0 {
			return errors.New("no client certificate")
		}
		if leaf := cs.PeerCertificates[0]; clientAccess(leaf, t) == accessNone {
			return fmt.Errorf("client %q is in none of allowed_names, delegated_names and read_only_names of daemon.api.tcp", clientName(leaf))
		}
		return nil
	}
	return cfg, nil
}

// clientName names a client certificate in the logs.
//
//declscope:shared // access.go: the client, where there are no lists of names
func clientName(c *x509.Certificate) string {
	if c.Subject.CommonName != "" {
		return c.Subject.CommonName
	}
	if len(c.DNSNames) > 0 {
		return c.DNSNames[0]
	}
	return c.Subject.String()
}

// tlsListener hands gRPC the connections whose TLS handshake succeeded.
// Handshakes run apart from Accept, each within handshakeTimeout, so that
// a slow or hostile client delays no one else; refusals are logged.
type tlsListener struct {
	net.Listener
	// settings are daemon.api.tcp as of the start; a reload keeps them.
	settings config.APITCP
	// cfg holds the certificates that new handshakes use.
	cfg   atomic.Pointer[tls.Config]
	log   *slog.Logger
	conns chan net.Conn
	// slots holds a token for each handshake in progress.
	slots chan struct{}
	// failed is closed with err when the underlying Accept fails.
	failed chan struct{}
	err    error
	done   chan struct{}
	once   sync.Once
}

func newTLSListener(ln net.Listener, t config.APITCP, cfg *tls.Config, log *slog.Logger) *tlsListener {
	l := &tlsListener{
		Listener: ln, settings: t, log: log,
		conns: make(chan net.Conn), slots: make(chan struct{}, maxHandshakes),
		failed: make(chan struct{}), done: make(chan struct{}),
	}
	l.cfg.Store(cfg)
	go l.acceptLoop()
	return l
}

// acceptLoop accepts connections and starts their handshakes until the
// listener is closed. Other Accept failures, such as running out of
// descriptors, are retried after a pause, as net/http does, rather than
// end the API over TCP for good.
func (l *tlsListener) acceptLoop() {
	var (
		delay   time.Duration
		refused int       // connections over maxHandshakes not yet logged
		logged  time.Time // when such refusals were last logged
	)
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				l.err = err
				close(l.failed)
				return
			}
			delay = min(max(2*delay, 5*time.Millisecond), maxAcceptDelay)
			l.log.Warn("API accept failed; retrying", "error", err, "retry_in", delay)
			select {
			case <-time.After(delay):
				continue
			case <-l.done:
				return
			}
		}
		delay = 0
		select {
		case l.slots <- struct{}{}:
			go l.handshake(c)
		default:
			_ = c.Close()
			// One line a second at most: a flood would fill the log.
			if refused++; time.Since(logged) >= time.Second {
				l.log.Warn("API clients refused: too many TLS handshakes in progress", "refused", refused, "limit", maxHandshakes)
				refused, logged = 0, time.Now()
			}
		}
	}
}

// handshake completes the TLS handshake of c and hands it to Accept. It
// holds one of slots until the handshake ends.
func (l *tlsListener) handshake(c net.Conn) {
	tc := tls.Server(c, l.cfg.Load())
	ctx, cancel := context.WithTimeout(context.Background(), handshakeTimeout)
	err := tc.HandshakeContext(ctx)
	cancel()
	<-l.slots
	if err != nil {
		l.log.Warn("API client refused", "remote", c.RemoteAddr().String(), "error", err)
		_ = c.Close()
		return
	}
	leaf := tc.ConnectionState().PeerCertificates[0]
	ac := &accessConn{Conn: tc, client: caller{
		level: clientAccess(leaf, l.settings), name: clientName(leaf), id: fmt.Sprintf("sha256:%x", sha256.Sum256(leaf.Raw)),
		share: clientShare(leaf, l.settings),
	}}
	l.log.Info("API client connected", "remote", c.RemoteAddr().String(),
		"client", ac.client.name, "access", ac.client.level.String())
	select {
	case l.conns <- ac:
	case <-l.done:
		_ = tc.Close()
	}
}

// renewal re-reads the certificate files for a reload to next, at the time
// now. It returns the function that puts them in effect for the handshakes
// from then on (connections that exist go on), or an error when they cannot
// replace the ones in use. The function is nil when there is nothing to
// renew: the files hold what is in use, or next names other files, which a
// restart applies like every other change of daemon.api.
//
//declscope:shared // the reloader renews the certificates with it
func (l *tlsListener) renewal(next config.APITCP, now time.Time) (func(), error) {
	t := l.settings
	if next.Listen == "" || next.CA != t.CA || next.Cert != t.Cert || next.Key != t.Key {
		return nil, nil //nolint:nilnil // nothing to renew
	}
	cfg, err := remoteTLS(t)
	if err != nil {
		return nil, err
	}
	cur := l.cfg.Load()
	sameCert := slices.EqualFunc(cur.Certificates[0].Certificate, cfg.Certificates[0].Certificate, bytes.Equal)
	if sameCert && cur.ClientCAs.Equal(cfg.ClientCAs) {
		return nil, nil //nolint:nilnil // nothing to renew
	}
	// No client would accept such a certificate. One that expired while in
	// use does not stand in the way of a reload.
	leaf := cfg.Certificates[0].Leaf
	if !sameCert && (now.Before(leaf.NotBefore) || now.After(leaf.NotAfter)) {
		return nil, fmt.Errorf("daemon.api.tcp.cert: %s is valid from %s to %s only",
			t.Cert, leaf.NotBefore.Format(time.RFC3339), leaf.NotAfter.Format(time.RFC3339))
	}
	return func() {
		l.cfg.Store(cfg)
		l.log.Info("API certificates reloaded", "cert", t.Cert, "ca", t.CA,
			"serial", leaf.SerialNumber.String(), "not_after", leaf.NotAfter)
	}, nil
}

// Accept implements net.Listener.
func (l *tlsListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	case <-l.failed:
		return nil, l.err
	}
}

// Close implements net.Listener.
func (l *tlsListener) Close() error {
	l.once.Do(func() { close(l.done) })
	return l.Listener.Close()
}
