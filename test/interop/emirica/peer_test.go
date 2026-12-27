//go:build interop && linux

package emirica_test

import (
	"bytes"
	"context"
	"errors"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/test/interop/interoptest"
)

// The programs of the peer run natively from the directory EMIRICA_BIN, or in
// containers of the image EMIRICA_IMAGE on the host network. make
// interop-emirica sets one of them, and then everything they need must be
// there; without either the tests are skipped.
var (
	peerBin   = os.Getenv("EMIRICA_BIN")
	peerImage = os.Getenv("EMIRICA_IMAGE")
)

// controlAddr is where the server of the peer listens and its client connects
// to. Neither has an option for another port.
//
//declscope:shared // the tests of both directions connect or listen there
var controlAddr = netip.MustParseAddrPort("127.0.0.1:862")

// requirePeer skips the tests without a peer to run.
//
//declscope:shared // every test starts with it
func requirePeer(t *testing.T) {
	t.Helper()
	if peerBin == "" && peerImage == "" {
		interoptest.SkipUnmet(t, "neither EMIRICA_BIN nor EMIRICA_IMAGE is set: use make interop-emirica")
	}
}

// The user root runs the peer as, and the capability it keeps for port 862.
const (
	nobody            = 65534
	capNetBindService = 10
)

// peerCommand returns the command that runs program, client or server.
func peerCommand(ctx context.Context, program string, args ...string) *exec.Cmd {
	var cmd *exec.Cmd
	if peerBin != "" {
		cmd = exec.CommandContext(ctx, filepath.Join(peerBin, program), args...)
		if os.Geteuid() == 0 {
			cmd.SysProcAttr = &syscall.SysProcAttr{
				Credential:  &syscall.Credential{Uid: nobody, Gid: nobody},
				AmbientCaps: []uintptr{capNetBindService},
			}
		}
	} else {
		// --init forwards the SIGTERM that stops it.
		cmd = exec.CommandContext(ctx, "docker", append([]string{"run", "--rm", "--init", "--network", "host", peerImage, program}, args...)...)
	}
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 20 * time.Second
	return cmd
}

// startServer runs the server of the peer with args until the test ends or
// stop is called, which returns what it printed to stderr. What it prints to
// stdout is lost in its buffer.
//
// The server does not set SO_REUSEADDR, so it cannot bind port 862 for a
// minute after gotwampd closed a connection of an earlier test.
//
//declscope:shared // the tests of gotwamp's client and of its binaries measure with it
func startServer(t *testing.T, args ...string) (stop func() string) {
	t.Helper()
	const inUse = "Address already in use"
	for deadline := time.Now().Add(90 * time.Second); ; time.Sleep(time.Second) {
		ctx, cancel := context.WithCancel(context.Background())
		cmd := peerCommand(ctx, "server", args...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Start(); err != nil {
			cancel()
			t.Fatalf("start the server of the peer: %v", err)
		}
		exited := make(chan struct{})
		go func() {
			_ = cmd.Wait() // it ends by a signal
			close(exited)
		}()
		stop := func() string {
			cancel()
			<-exited
			return stderr.String()
		}
		if awaitListening(t, exited) {
			t.Cleanup(func() { stop() })
			return stop
		}
		out := stop()
		if !strings.Contains(out, inUse) || time.Now().After(deadline) {
			t.Fatalf("the server of the peer does not listen on port 862:\n%s", out)
		}
	}
}

// awaitListening waits until a socket listens on port 862 of every address, as
// the server of the peer does, of IPv6 with -6. It returns false when exited is
// closed first. To connect instead would use up one of its connections.
func awaitListening(t *testing.T, exited <-chan struct{}) bool {
	t.Helper()
	const (
		listening  = " 00000000:035E 00000000:0000 0A "
		listening6 = " 00000000000000000000000000000000:035E 00000000000000000000000000000000:0000 0A "
	)
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); {
		select {
		case <-exited:
			return false
		case <-time.After(50 * time.Millisecond):
		}
		sockets, err := os.ReadFile("/proc/net/tcp")
		if err != nil {
			t.Fatal(err)
		}
		sockets6, err := os.ReadFile("/proc/net/tcp6")
		if err != nil && !errors.Is(err, os.ErrNotExist) { // a kernel without IPv6
			t.Fatal(err)
		}
		if strings.Contains(string(sockets), listening) || strings.Contains(string(sockets6), listening6) {
			return true
		}
	}
	return false
}

// runClient runs the client of the peer against controlAddr until it ends,
// and returns what it reported.
//
//declscope:shared // the tests of gotwampd and of its binaries measure with it
func runClient(t *testing.T, args ...string) clientReport {
	t.Helper()
	out := runClientOutput(t, args...)
	r, err := parseClientReport(out)
	if err != nil {
		t.Fatalf("client %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return r
}

// runClientOutput is runClient for a run that ends before the client has chosen
// a mode. It returns what the client printed.
//
//declscope:shared // the test of the access list has the client refused
func runClientOutput(t *testing.T, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	cmd := peerCommand(ctx, "client", append([]string{"-s", controlAddr.Addr().String()}, args...)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	// Its exit status is 1 when gotwampd ends the connection.
	err := cmd.Run()
	out := stdout.String() + stderr.String()
	if cmd.ProcessState == nil || ctx.Err() != nil {
		t.Fatalf("client %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}
