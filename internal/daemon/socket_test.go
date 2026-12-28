package daemon

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/Akkanbe/gotwamp/internal/config"
)

// TestSocketGroup: the default group may be missing (the daemon keeps its
// own group, with a warning); a group the configuration names must exist
// (B12).
func TestSocketGroup(t *testing.T) {
	dir := t.TempDir()
	var logs strings.Builder
	log := slog.New(slog.NewTextHandler(&logs, nil))
	ln, err := listenUnix(filepath.Join(dir, "a.sock"), 0o660, config.DefaultSocketGroup, log)
	if err != nil {
		t.Fatalf("default group: %v", err)
	}
	_ = ln.Close()
	if _, err := listenUnix(filepath.Join(dir, "b.sock"), 0o660, "no-such-group-gotwamp-test", log); err == nil {
		t.Error("a missing configured group was accepted")
	}
	if config.Default().Daemon.API.SocketGroup != config.DefaultSocketGroup {
		t.Error("socket_group does not default to gotwamp (SPEC §9.2)")
	}
}

// TestSocketUmask: sockets that are opened at the same time leave the umask of
// the process as it was, and a directory created meanwhile stays accessible to
// its owner.
func TestSocketUmask(t *testing.T) {
	was := syscall.Umask(0o022)
	defer syscall.Umask(was)
	dir := t.TempDir()
	var wg sync.WaitGroup
	for g := range 4 {
		wg.Go(func() {
			for i := range 100 {
				name := filepath.Join(dir, fmt.Sprintf("%d-%d", g, i))
				ln, err := listenUnix(name+".sock", 0o660, "", slog.New(slog.DiscardHandler))
				if err != nil {
					t.Error(err)
					return
				}
				_ = ln.Close()
				if err := os.Mkdir(name, 0o755); err != nil {
					t.Error(err)
					return
				}
				if fi, err := os.Stat(name); err != nil || fi.Mode().Perm()&0o700 != 0o700 {
					t.Errorf("a directory created meanwhile: %v, %v", fi.Mode(), err)
					return
				}
			}
		})
	}
	wg.Wait()
	if now := syscall.Umask(0o022); now != 0o022 {
		t.Errorf("the umask is %#o after the sockets, want 022", now)
	}
}
