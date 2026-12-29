package daemon

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/Akkanbe/gotwamp/internal/config"
)

// socketDirMode is the mode of a socket directory gotwampd creates itself;
// systemd's RuntimeDirectory= normally creates it (SPEC §9.10).
const socketDirMode = 0o750

// listenUnix listens on the Unix domain socket at path with permission mode
// and, unless empty, group (SPEC §9.10). A missing parent directory is
// created with mode 0750 and the same group, which has to pass it to reach the
// socket; an existing one is left as it is, with a warning when anyone may
// replace the socket in it. A stale socket left by a crashed
// daemon is removed; a socket another daemon still serves, or a file that is
// not a socket, is an error. The socket is removed when the listener closes.
//
//declscope:shared // Start opens the API socket through it
func listenUnix(path string, mode fs.FileMode, group string, log *slog.Logger) (net.Listener, error) {
	own, err := socketGroup(group, log)
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(path)
	switch di, err := os.Stat(dir); {
	case errors.Is(err, fs.ErrNotExist):
		if err := makeSocketDir(dir, own); err != nil {
			return nil, fmt.Errorf("api socket directory: %w", err)
		}
		log.Info("created the api socket directory", "dir", dir, "mode", fs.FileMode(socketDirMode))
	case err != nil:
		return nil, fmt.Errorf("api socket directory: %w", err)
	case !di.IsDir():
		return nil, fmt.Errorf("api socket directory %s is not a directory", dir)
	case di.Mode().Perm()&0o002 != 0 && di.Mode()&fs.ModeSticky == 0:
		log.Warn("the api socket directory is writable by every user without the sticky bit; anyone can replace the socket",
			"dir", dir, "mode", di.Mode().Perm())
	}
	fi, err := os.Lstat(path)
	switch {
	case err == nil && fi.Mode().Type() != fs.ModeSocket:
		return nil, fmt.Errorf("api socket %s exists and is not a socket", path)
	case err == nil:
		if c, err := net.DialTimeout("unix", path, time.Second); err == nil {
			_ = c.Close()
			return nil, fmt.Errorf("api socket %s is in use by another gotwampd", path)
		}
		if err := os.Remove(path); err != nil {
			return nil, fmt.Errorf("remove stale api socket: %w", err)
		}
	case !errors.Is(err, fs.ErrNotExist):
		return nil, fmt.Errorf("api socket: %w", err)
	}

	ln, err := listenMasked(path, mode)
	if err != nil {
		return nil, fmt.Errorf("api socket: %w", err)
	}
	if err := os.Chmod(path, mode.Perm()); err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("api socket mode: %w", err)
	}
	if err := own(path); err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("api socket group: %w", err)
	}
	return ln, nil
}

// socketGroup returns what gives a file to the group of the socket, which is
// nothing for an empty name.
func socketGroup(name string, log *slog.Logger) (own func(path string) error, err error) {
	none := func(string) error { return nil }
	if name == "" {
		return none, nil
	}
	g, err := user.LookupGroup(name)
	switch {
	case err != nil && name == config.DefaultSocketGroup:
		// The default group is there once the package is installed.
		log.Warn("api socket group missing; keeping the process's group", "group", name, "error", err)
		return none, nil
	case err != nil:
		return nil, fmt.Errorf("api socket group: %w", err)
	}
	gid, err := strconv.Atoi(g.Gid)
	if err != nil {
		return nil, fmt.Errorf("api socket group %s: gid %q: %w", name, g.Gid, err)
	}
	return func(path string) error {
		err := os.Lchown(path, -1, gid)
		if err != nil && name == config.DefaultSocketGroup {
			log.Warn("api socket group not applied; keeping the process's group", "group", name, "error", err)
			return nil
		}
		return err
	}, nil
}

// makeSocketDir creates dir and the directories above it that are missing, and
// gives them to the group of the socket.
func makeSocketDir(dir string, own func(path string) error) error {
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := makeSocketDir(filepath.Dir(dir), own); err != nil {
		return err
	}
	switch err := os.Mkdir(dir, socketDirMode); {
	case errors.Is(err, fs.ErrExist): // created meanwhile, by another program
		return nil
	case err != nil:
		return err
	}
	// The umask may have taken the access of the group.
	fi, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if err := os.Chmod(dir, fi.Mode()|socketDirMode); err != nil {
		return err
	}
	return own(dir)
}

// umaskMu keeps two sockets from changing the umask at once, which would leave
// that of the first in place.
var umaskMu sync.Mutex

// listenMasked listens at path under a umask that lets no one outside mode
// connect before the socket has mode: that takes write permission. The umask
// is that of the whole process. It leaves out the execute bits, which a socket
// has no use for, so that a directory created meanwhile stays accessible.
func listenMasked(path string, mode fs.FileMode) (net.Listener, error) {
	umaskMu.Lock()
	defer umaskMu.Unlock()
	defer syscall.Umask(syscall.Umask(int(0o666 &^ mode.Perm())))
	return net.Listen("unix", path)
}
