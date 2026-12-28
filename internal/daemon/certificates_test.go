package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Akkanbe/gotwamp/internal/testpki"
)

// TestReadCertificates: a certificate that cannot be read is an error and not
// left out, wherever it stands; what is not a certificate is allowed.
func TestReadCertificates(t *testing.T) {
	block := func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	ca := testpki.NewCA(t, "one")
	pair := ca.Server("server")
	one, two, key := block(ca.Path), block(testpki.NewCA(t, "two").Path), block(pair.Key)
	damaged := strings.Replace(one, "\nMII", "\nM!I", 1)
	for _, tt := range []struct {
		name, body string
		want       int // certificates; -1 for an error
	}{
		{"two", one + two, 2},
		{"text between them", "# one\n" + one + "\nsubject=CN = two\n" + two + "# end\n", 2},
		{"CRLF", strings.ReplaceAll(one+two, "\n", "\r\n"), 2},
		{"with a key", key + one, 1},
		{"no line feed at the end", strings.TrimSpace(one + two), 2},
		{"empty", "", 0},
		{"no PEM", "garbage\n", 0},
		{"cut off in the second", one + two[:300], -1},
		{"cut off in the first marker of the second", one + two[:5], -1},
		{"cut off in the last marker", strings.TrimSpace(one + two)[:len(one+two)-6], -1},
		{"first damaged", damaged + two, -1},
		{"second damaged", two + damaged, -1},
		{"marker damaged", one + strings.Replace(two, "-----BEGIN", "----BEGIN", 1), -1},
		{"markers indented", one + strings.ReplaceAll(two, "-----BEGIN", "  -----BEGIN"), -1},
		{"not a certificate inside", one + strings.ReplaceAll(key, "EC PRIVATE KEY", "CERTIFICATE"), -1},
	} {
		path := filepath.Join(t.TempDir(), "certs.pem")
		writeFile(t, path, tt.body)
		data, certs, err := readCertificates(path)
		switch {
		case tt.want < 0:
			if err == nil || !strings.Contains(err.Error(), path) {
				t.Errorf("%s: %d certificates, error %v, want an error that names the file", tt.name, len(certs), err)
			}
		case err != nil || len(certs) != tt.want || string(data) != tt.body:
			t.Errorf("%s: %d certificates, error %v, want %d", tt.name, len(certs), err, tt.want)
		}
	}
}
