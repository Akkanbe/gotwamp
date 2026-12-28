package otlp

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"

	"github.com/Akkanbe/gotwamp/internal/control/keystore"
)

// TLS secures the connection to the receiver. The zero value verifies the
// receiver against the CAs of the system.
type TLS struct {
	// Insecure sends in plaintext; the other fields are then unused.
	Insecure bool
	// CA is the PEM bundle that signs the receiver's certificate. Empty
	// means the CAs of the system.
	CA string
	// Cert and Key are the PEM client certificate and key for mutual TLS;
	// both or neither.
	Cert, Key string
	// ServerName overrides the host name of the endpoint in the
	// verification.
	ServerName string
}

// config returns the client configuration for endpoint, or nil for plaintext.
//
//declscope:shared // New
func (t TLS) config(endpoint string) (*tls.Config, error) {
	if t.Insecure {
		return nil, nil //nolint:nilnil // nil means plaintext
	}
	c := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: t.ServerName}
	if host, _, err := net.SplitHostPort(endpoint); err == nil && c.ServerName == "" {
		if address, _, zoned := strings.Cut(host, "%"); zoned {
			c.ServerName = address // no certificate names a zone
		}
	}
	if t.CA != "" {
		pem, err := os.ReadFile(t.CA)
		if err != nil {
			return nil, fmt.Errorf("tls.ca: %w", err)
		}
		c.RootCAs = x509.NewCertPool()
		if !c.RootCAs.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("tls.ca: no PEM certificate in %s", t.CA)
		}
	}
	if (t.Cert == "") != (t.Key == "") {
		return nil, errors.New("tls: cert and key go together")
	}
	if t.Cert != "" {
		cert, err := keystore.LoadKeyPair(t.Cert, t.Key)
		if err != nil {
			return nil, fmt.Errorf("tls.cert: %w", err)
		}
		c.Certificates = []tls.Certificate{cert}
	}
	return c, nil
}
