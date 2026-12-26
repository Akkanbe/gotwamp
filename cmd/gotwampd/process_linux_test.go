// The harness of the tests that run the real binaries: startup_linux_test.go
// and sigterm_linux_test.go use all of it.
//
//declscope:shared

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

// buildBinary builds the command ./cmd/<name> of this module as it is
// released, statically and without the race detector, whatever the flags of
// this test, and returns its path. It skips the test under -short.
func buildBinary(t *testing.T, name string) string {
	t.Helper()
	if testing.Short() {
		t.Skip("builds and runs the real binaries")
	}
	path := filepath.Join(t.TempDir(), name)
	cmd := exec.CommandContext(t.Context(), "go", "build", "-o", path, "github.com/Akkanbe/gotwamp/cmd/"+name)
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build %s: %v\n%s", name, err, out)
	}
	return path
}

// daemonProcess is a gotwampd running in a process of its own.
type daemonProcess struct {
	// began is just before the process was started.
	began time.Time

	//declscope:private
	cmd *exec.Cmd
	//declscope:private
	socket string
	//declscope:private
	logPath string
	// exited is closed once the process is gone and waitErr is set.
	//
	//declscope:private
	exited chan struct{}
	//declscope:private
	waitErr error
}

// startDaemonProcess starts the gotwampd binary bin with a configuration whose
// API socket is socket. The process is killed when the test ends, and a
// failed test shows the end of its log.
func startDaemonProcess(t *testing.T, bin, configPath, socket string) *daemonProcess {
	t.Helper()
	p := &daemonProcess{socket: socket, logPath: filepath.Join(t.TempDir(), "gotwampd.log"), exited: make(chan struct{})}
	logFile, err := os.Create(p.logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer logFile.Close() // the process has its own copy
	p.cmd = exec.Command(bin, "--config", configPath)
	p.cmd.Stdout, p.cmd.Stderr = logFile, logFile
	p.began = time.Now()
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		p.waitErr = p.cmd.Wait()
		close(p.exited)
	}()
	t.Cleanup(func() {
		_ = p.cmd.Process.Kill()
		<-p.exited
		if t.Failed() {
			l := p.log(t)
			t.Logf("end of the log of gotwampd:\n%s", l[max(0, len(l)-4096):])
		}
	})
	return p
}

// connect waits until the API socket accepts connections and returns a
// client connection to it.
func (p *daemonProcess) connect(t *testing.T) *grpc.ClientConn {
	t.Helper()
	p.waitFor(t, "the API socket", func() bool {
		c, err := net.Dial("unix", p.socket)
		if err != nil {
			return false
		}
		_ = c.Close()
		return true
	})
	conn, err := grpc.NewClient("unix://"+p.socket, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// waitFor polls cond while the process runs, for 30 s at most.
func (p *daemonProcess) waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !cond() {
		select {
		case <-p.exited:
			t.Fatalf("gotwampd exited (%v) while waiting for %s", p.waitErr, what)
		case <-time.After(2 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// signal sends sig to the process.
func (p *daemonProcess) signal(t *testing.T, sig os.Signal) {
	t.Helper()
	if err := p.cmd.Process.Signal(sig); err != nil {
		t.Fatal(err)
	}
}

// terminate sends SIGTERM and checks NFR-05 as far as the process shows it:
// it exits within 5 s, with status 0, and leaves no socket behind. It
// returns how long the exit took.
func (p *daemonProcess) terminate(t *testing.T) time.Duration {
	t.Helper()
	const limit = 5 * time.Second
	begin := time.Now()
	p.signal(t, syscall.SIGTERM)
	select {
	case <-p.exited:
	case <-time.After(3 * limit):
		t.Fatalf("gotwampd still runs %v after SIGTERM", 3*limit)
	}
	took := time.Since(begin)
	if took > limit {
		t.Errorf("gotwampd took %v to exit after SIGTERM, want at most %v (NFR-05)", took, limit)
	}
	if p.waitErr != nil {
		t.Errorf("gotwampd exited with %v after SIGTERM, want status 0", p.waitErr)
	}
	if _, err := os.Lstat(p.socket); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("API socket after the exit: %v, want it gone", err)
	}
	return took
}

// log returns what the process has logged so far.
func (p *daemonProcess) log(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(p.logPath)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// openFiles returns how many file descriptors the process has open.
func (p *daemonProcess) openFiles(t *testing.T) int {
	t.Helper()
	fds, err := os.ReadDir(fmt.Sprintf("/proc/%d/fd", p.cmd.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	return len(fds)
}

// memory returns the resident set size of the process and its peak, in MiB.
func (p *daemonProcess) memory(t *testing.T) (rss, peak float64) {
	t.Helper()
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", p.cmd.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(b)) {
		var kib float64
		if n, _ := fmt.Sscanf(line, "VmRSS: %f kB", &kib); n == 1 {
			rss = kib / 1024
		}
		if n, _ := fmt.Sscanf(line, "VmHWM: %f kB", &kib); n == 1 {
			peak = kib / 1024
		}
	}
	if rss == 0 || peak == 0 {
		t.Fatalf("no VmRSS or VmHWM in %q", b)
	}
	return rss, peak
}
