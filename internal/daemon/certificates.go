package daemon

import (
	"bytes"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
)

// readCertificates reads the PEM file at path and returns its content and its
// certificates, which may be none. Unlike crypto/tls and x509.CertPool, which
// skip a block they cannot read, it fails then: half of a CA bundle would
// refuse the clients of the other half. Text between the blocks and blocks of
// other types, such as the key of the certificate, are allowed.
//
// A file cut exactly between two blocks is a complete one with fewer
// certificates.
//
//declscope:shared // remote.go: the certificates of the API over TCP
func readCertificates(path string) ([]byte, []*x509.Certificate, error) {
	data, err := os.ReadFile(path) //nolint:gosec // G304: the path comes from the operator's configuration
	if err != nil {
		return nil, nil, err
	}
	var (
		certs  []*x509.Certificate
		blocks int
	)
	for b, rest := pem.Decode(data); b != nil; b, rest = pem.Decode(rest) {
		blocks++
		if b.Type != "CERTIFICATE" {
			continue
		}
		c, err := x509.ParseCertificate(b.Bytes)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: PEM block %d: %w", path, blocks, err)
		}
		certs = append(certs, c)
	}
	// pem.Decode passes over what does not decode, so count the markers. The
	// file may also end in one.
	if last := data[bytes.LastIndexByte(data, '\n')+1:]; len(last) > 0 && bytes.HasPrefix([]byte("-----BEGIN"), last) {
		return nil, nil, fmt.Errorf("%s: cut off after PEM block %d, in the marker of the next one", path, blocks)
	}
	for _, marker := range []string{"-----BEGIN", "-----END"} {
		n := 0
		for line := range bytes.Lines(data) {
			if bytes.HasPrefix(bytes.TrimLeft(line, " \t"), []byte(marker)) {
				n++
			}
		}
		if n != blocks {
			return nil, nil, fmt.Errorf("%s: a PEM block is damaged or cut off: %d lines %q, %d readable blocks", path, n, marker, blocks)
		}
	}
	return data, certs, nil
}
