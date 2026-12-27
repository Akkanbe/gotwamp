package keystore_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Akkanbe/gotwamp/internal/control/keystore"
)

// load writes content to a pfs file and loads it.
func load(t *testing.T, content string) (keystore.Map, string, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "twamp-server.pfs")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := keystore.LoadPFS(path)
	return m, path, err
}

func TestLoadPFS(t *testing.T) {
	// alice's line is what perfSONAR writes for "secretpass".
	m, _, err := load(t, "# shared with perfSONAR\n\nalice 73656372657470617373\n  bob\t0102ff  # comment\ndave 9c0a0de1\n")
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := m.Passphrase("alice"); !ok || string(p) != "secretpass" {
		t.Errorf("alice = %q, %v", p, ok)
	}
	if p, ok := m.Passphrase("bob"); !ok || string(p) != "\x01\x02\xff" {
		t.Errorf("bob = %x, %v", p, ok)
	}
	// A random key is no text: a CR or LF among its octets is accepted.
	if p, ok := m.Passphrase("dave"); !ok || string(p) != "\x9c\x0a\x0d\xe1" {
		t.Errorf("dave = %x, %v", p, ok)
	}
	if _, ok := m.Passphrase("carol"); ok {
		t.Error("unknown identity found")
	}
	if _, err := keystore.LoadPFS(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Error("missing file loaded")
	}
	// The file is checked where it is read, whatever was checked before.
	_, path, _ := load(t, "alice 00\n")
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := keystore.LoadPFS(path); err == nil || !strings.Contains(err.Error(), "has mode -rw-r-----") {
		t.Errorf("file readable by the group: %v", err)
	}
}

func TestLoadPFSErrors(t *testing.T) {
	long := strings.Repeat("x", 81)
	for _, c := range []struct{ name, in, want string }{
		{"one field", "alice\n", "line 1: want an identity"},
		{"three fields", "alice 00 11\n", "line 1: want an identity"},
		{"not hex", "alice zz\n", "line 1: the passphrase (second column) is not hexadecimal"},
		{"odd hex", "alice 123\n", "not hexadecimal"},
		{"duplicate", "alice 01\nalice 02\n", "line 2: the identity (first column) appears on an earlier line too"},
		{"long identity", long + " 01\n", "line 1: identity"},
		// RFC 5357 §3.1: no CR or LF. The first is "echo secretpass | xxd -p".
		{"newline at the end", "alice 736563726574706173730a\n", "line 1: the passphrase (second column) holds a newline"},
		{"cr lf at the end", "alice 736563726574706173730d0a\n", "holds a newline"},
		{"newline inside", "bob 01\nalice 7365630a726574\n", "line 2: the passphrase (second column) holds a newline"},
		{"only a newline", "alice 0a\n", "holds a newline"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, path, err := load(t, c.in)
			if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), path) {
				t.Errorf("err = %v, want %q and the path", err, c.want)
			}
		})
	}
}

// TestLoadPFSErrorsHideSecrets: no column shows in an error, whichever one
// holds the passphrase.
func TestLoadPFSErrorsHideSecrets(t *testing.T) {
	const secret = "73656372657470617373"
	for name, in := range map[string]string{
		"not hex":              "alice " + secret + "z\n",
		"swapped columns":      secret + " alice\n",
		"swapped, both hex":    secret + " 01\n" + secret + " 02\n",
		"swapped, too long":    strings.Repeat(secret, 5) + " alice\n",
		"one field":            secret + "\n",
		"three fields":         "alice " + secret + " x\n",
		"newline":              "alice " + secret + "0a\n",
		"swapped, second line": "alice 01\n" + secret + " alice\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := load(t, in)
			if err == nil || !strings.Contains(err.Error(), "line ") {
				t.Fatalf("err = %v, want one with the line number", err)
			}
			// The path holds the test name, never a column.
			if msg := err.Error(); strings.Contains(msg, secret) || strings.Contains(msg, "alice") {
				t.Errorf("a column shows in %q", msg)
			}
		})
	}
}
