package keystore

import (
	"bytes"
	"crypto/tls"
	"errors"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Akkanbe/gotwamp/internal/testpki"
)

// writeSecret writes a file with exactly the given mode.
func writeSecret(t *testing.T, path string, content []byte, mode fs.FileMode) string {
	t.Helper()
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil { // past the umask
		t.Fatal(err)
	}
	return path
}

// TestSecretFileRules: each rule, on the file itself and through a symbolic
// link, before the use (CheckSecretFile) and at it (ReadSecretFile).
func TestSecretFileRules(t *testing.T) {
	dir := t.TempDir()
	file := func(name string, size int, mode fs.FileMode) string {
		return writeSecret(t, filepath.Join(dir, name), bytes.Repeat([]byte{'x'}, size), mode)
	}
	private := filepath.Join(dir, "directory")
	if err := os.Mkdir(private, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, path, want string }{
		{"private", file("private", 8, 0o600), ""},
		{"read-only", file("read-only", 8, 0o400), ""},
		{"group", file("group", 8, 0o640), "has mode -rw-r-----; a secret must be readable by its owner only"},
		{"others", file("others", 8, 0o604), "has mode -rw----r--"},
		{"directory", private, "is not a regular file"},
		{"1MiB", file("1MiB", 1<<20, 0o600), ""},
		{"1MiB and an octet", file("large", 1<<20+1, 0o600), "is larger than 1MiB"},
		{"missing", filepath.Join(dir, "missing"), "no such file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			link := filepath.Join(dir, "link to "+tc.name)
			if err := os.Symlink(tc.path, link); err != nil {
				t.Skip(err)
			}
			for _, path := range []string{tc.path, link} {
				b, rerr := ReadSecretFile(path)
				warning, cerr := CheckSecretFile(path)
				for _, err := range []error{rerr, cerr} {
					if tc.want == "" {
						if err != nil {
							t.Errorf("%s: %v", path, err)
						}
					} else if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), path) {
						t.Errorf("%s: %v, want %q and the path", path, err, tc.want)
					}
				}
				if fi, err := os.Stat(path); tc.want == "" && (err != nil || int64(len(b)) != fi.Size()) {
					t.Errorf("%s: read %d octets", path, len(b))
				}
				if warning != "" {
					t.Errorf("%s: warning %q about a file of this user", path, warning)
				}
			}
		})
	}
}

// TestSecretFileReplaced: what is checked is what is read, whatever is at the
// path by then.
func TestSecretFileReplaced(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		name          string
		opened, there fs.FileMode
		want          string
	}{
		{"a private file by an open one", 0o600, 0o644, ""},
		{"an open file by a private one", 0o644, 0o600, "has mode -rw-r--r--"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writeSecret(t, filepath.Join(dir, "secret"), []byte("opened"), tc.opened)
			f, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if err := os.Rename(writeSecret(t, filepath.Join(dir, "other"), []byte("replaced"), tc.there), path); err != nil {
				t.Skip(err)
			}
			b, err := readSecret(f, path)
			if tc.want != "" {
				if err == nil || !strings.Contains(err.Error(), tc.want) || b != nil {
					t.Errorf("read %q, %v, want %q", b, err, tc.want)
				}
			} else if err != nil || string(b) != "opened" {
				t.Errorf("read %q, %v, want what was opened", b, err)
			}
		})
	}
}

// TestSecretFileUnreadable: a descriptor that fails gives an error, and not
// an empty secret.
func TestSecretFileUnreadable(t *testing.T) {
	path := writeSecret(t, filepath.Join(t.TempDir(), "secret"), []byte("x"), 0o600)
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := readSecret(f, path); err == nil {
		t.Errorf("read %q from a file open for writing", b)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if b, err := readSecret(f, path); err == nil {
		t.Errorf("read %q from a closed file", b)
	}
}

// TestSecretFileOwner: a file that someone else can change gives a warning,
// unless it is root or the user the packages run gotwampd as.
func TestSecretFileOwner(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root to give a file away")
	}
	const nobody = 65534
	path := writeSecret(t, filepath.Join(t.TempDir(), "secret"), []byte("x"), 0o600)
	if err := os.Chown(path, nobody, -1); err != nil {
		t.Skip(err)
	}
	account := func(uid string, err error) {
		lookupUser = func(name string) (*user.User, error) {
			if name != "gotwamp" {
				t.Errorf("looked up %q", name)
			}
			return &user.User{Uid: uid}, err
		}
	}
	defer func(f func(string) (*user.User, error)) { lookupUser = f }(lookupUser)

	for _, uid := range []string{"none", "995"} {
		account(uid, map[string]error{"none": errors.New("no such user")}[uid])
		warning, err := CheckSecretFile(path)
		if err != nil || !strings.Contains(warning, path+" is owned by uid 65534, which is neither root nor") {
			t.Errorf("gotwamp has uid %s: %q, %v", uid, warning, err)
		}
	}
	account("65534", nil)
	if warning, err := CheckSecretFile(path); err != nil || warning != "" {
		t.Errorf("file of gotwamp: %q, %v", warning, err)
	}
	if _, err := ReadSecretFile(path); err != nil {
		t.Errorf("the owner is no reason to refuse: %v", err)
	}
}

// TestLoadKeyPair: the key is read as a secret, the certificate is not one.
func TestLoadKeyPair(t *testing.T) {
	pair := testpki.NewCA(t, "ca").Server("server")
	if err := os.Chmod(pair.Cert, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := LoadKeyPair(pair.Cert, pair.Key)
	if err != nil {
		t.Fatal(err)
	}
	want, err := tls.LoadX509KeyPair(pair.Cert, pair.Key)
	if err != nil || !bytes.Equal(got.Certificate[0], want.Certificate[0]) || got.Leaf == nil {
		t.Errorf("another pair than tls.LoadX509KeyPair, %v", err)
	}
	for _, missing := range []testpki.Pair{{Cert: pair.Cert + ".missing", Key: pair.Key}, {Cert: pair.Cert, Key: pair.Key + ".missing"}} {
		if _, err := LoadKeyPair(missing.Cert, missing.Key); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("missing file: %v", err)
		}
	}
	if err := os.Chmod(pair.Key, 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadKeyPair(pair.Cert, pair.Key); runtime.GOOS != "windows" && (err == nil || !strings.Contains(err.Error(), "has mode -rw-r-----")) {
		t.Errorf("key readable by the group: %v", err)
	}
}
