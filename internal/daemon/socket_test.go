package daemon

import (
	"fmt"
	"log/slog"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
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

// otherGroup returns a group that a file of this process can be given to and
// does not have by itself.
func otherGroup(t *testing.T) (name string, gid int) {
	t.Helper()
	gids, err := os.Getgroups()
	if err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() == 0 {
		gids = append(gids, 1, 2, 100)
	}
	for _, gid := range gids {
		if g, err := user.LookupGroupId(strconv.Itoa(gid)); err == nil && gid != os.Getegid() {
			return g.Name, gid
		}
	}
	t.Skip("no other group to give a file to")
	return "", 0
}

// TestSocketDirGroup: the group of the socket can pass the directories that
// gotwampd creates for it. One that exists is left alone.
func TestSocketDirGroup(t *testing.T) {
	name, gid := otherGroup(t)
	base := t.TempDir()
	path := filepath.Join(base, "run", "gotwamp", "d.sock")
	ln, err := listenUnix(path, 0o660, name, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	for p, want := range map[string]int{path: gid, filepath.Dir(path): gid, filepath.Join(base, "run"): gid, base: os.Getegid()} {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if got := int(fi.Sys().(*syscall.Stat_t).Gid); got != want {
			t.Errorf("%s has group %d, want %d", p, got, want)
		}
	}
}

// TestSocketDirUmask: the umask of the process does not take the group's access
// to a directory that is created for the socket.
func TestSocketDirUmask(t *testing.T) {
	defer syscall.Umask(syscall.Umask(0o077))
	path := filepath.Join(t.TempDir(), "run", "gotwamp", "d.sock")
	ln, err := listenUnix(path, 0o660, "", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	for _, dir := range []string{filepath.Dir(path), filepath.Dir(filepath.Dir(path))} {
		if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o750 {
			t.Errorf("%s: %v, %v, want mode 0750", dir, fi.Mode(), err)
		}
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
