//go:build unix

//declscope:namespace secretfile

package keystore

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestSecretFileFIFO: a configuration cannot name a FIFO, which has its
// content once. Reading one takes what its writer sends, as the shell's
// --keys-file <(command) needs, within the rules for the mode and the size,
// and does not wait for a writer that is not there.
func TestSecretFileFIFO(t *testing.T) {
	fifo := func(t *testing.T, mode uint32) string {
		path := filepath.Join(t.TempDir(), "fifo")
		if err := syscall.Mkfifo(path, mode); err != nil {
			t.Skip(err)
		}
		return path
	}
	read := func(t *testing.T, path string) ([]byte, error) {
		type result struct {
			b   []byte
			err error
		}
		done := make(chan result, 1)
		go func() {
			b, err := ReadSecretFile(path)
			done <- result{b, err}
		}()
		select {
		case r := <-done:
			return r.b, r.err
		case <-time.After(5 * time.Second):
			t.Fatal("still waiting")
			return nil, nil
		}
	}
	// writer holds the FIFO open for writing, as the command of <(command)
	// does before gotwamp opens it, and sends b.
	writer := func(t *testing.T, path string, b []byte) {
		w, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			t.Skip(err)
		}
		go func() {
			time.Sleep(20 * time.Millisecond) // the reader is waiting by now, or will find it later
			_, _ = w.Write(b)
			_ = w.Close()
		}()
	}

	t.Run("validation", func(t *testing.T) {
		if _, err := CheckSecretFile(fifo(t, 0o600)); err == nil || !strings.Contains(err.Error(), "is not a regular file") {
			t.Errorf("check: %v", err)
		}
	})
	t.Run("no writer", func(t *testing.T) {
		if b, err := read(t, fifo(t, 0o600)); err != nil || len(b) != 0 {
			t.Errorf("read: %d octets, %v", len(b), err)
		}
	})
	t.Run("writer", func(t *testing.T) {
		path := fifo(t, 0o600)
		writer(t, path, []byte("alice\t00\n"))
		if b, err := read(t, path); err != nil || string(b) != "alice\t00\n" {
			t.Errorf("read: %q, %v", b, err)
		}
	})
	t.Run("mode", func(t *testing.T) {
		if _, err := read(t, fifo(t, 0o644)); err == nil || !strings.Contains(err.Error(), "readable by its owner only") {
			t.Errorf("read: %v", err)
		}
	})
	t.Run("too large", func(t *testing.T) {
		path := fifo(t, 0o600)
		writer(t, path, make([]byte, maxSecretFile+1))
		if _, err := read(t, path); err == nil || !strings.Contains(err.Error(), "larger than 1MiB") {
			t.Errorf("read: %v", err)
		}
	})
}
