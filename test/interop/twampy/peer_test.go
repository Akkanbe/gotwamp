//go:build interop

package twampy_test

import (
	"bytes"
	"context"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// The peer runs natively from the checkout TWAMPY_DIR, which fetch.sh makes,
// or in containers of the image TWAMPY_IMAGE on the host network. make
// interop-twampy sets one of them; without either the tests are skipped.
var (
	peerDir   = os.Getenv("TWAMPY_DIR")
	peerImage = os.Getenv("TWAMPY_IMAGE")
)

// responderPort is the port of twampy responder. This and the other fixed
// ports of the cases are below Linux's ephemeral range so that no other socket
// takes them.
const responderPort = 28940

// The other fixed ports.
//
//declscope:shared // the tests of every direction and of the binaries use them
const (
	reflectorPort = 28941 // gotwamp's Light reflector
	senderPort    = 28942 // gotwamp's Session-Sender
	twampyPort    = 28943 // twampy sender and controller
	fullPort      = 28944 // the Receiver Port twampy controller requests
)

// family is an address family the cases run over.
//
//declscope:shared // the tests of every direction take one
type family struct {
	loopback netip.Addr
}

// at returns port on the family's loopback address. twampy reads the string
// form of it, with an IPv6 address in brackets.
//
//declscope:shared // the tests of every direction address both ends with it
func (f family) at(port uint16) netip.AddrPort { return netip.AddrPortFrom(f.loopback, port) }

// eachFamily runs the cases over IPv4 and IPv6 loopback. It skips the tests
// without a peer to run, and IPv6 where the host has none.
//
//declscope:shared // every test starts with it
func eachFamily(t *testing.T, cases func(t *testing.T, f family)) {
	t.Helper()
	if peerDir == "" && peerImage == "" {
		t.Skip("neither TWAMPY_DIR nor TWAMPY_IMAGE is set: use make interop-twampy")
	}
	t.Run("ipv4", func(t *testing.T) {
		cases(t, family{loopback: netip.MustParseAddr("127.0.0.1")})
	})
	t.Run("ipv6", func(t *testing.T) {
		c, err := net.ListenPacket("udp6", "[::1]:0")
		if err != nil {
			t.Skipf("this host has no IPv6 loopback address: %v", err)
		}
		_ = c.Close()
		cases(t, family{loopback: netip.IPv6Loopback()})
	})
}

// peerCommand returns the command that runs twampy with args.
func peerCommand(ctx context.Context, args ...string) *exec.Cmd {
	args = append([]string{"python3", "-m", "twampy"}, args...)
	var cmd *exec.Cmd
	if peerDir != "" {
		cmd = exec.CommandContext(ctx, args[0], args[1:]...)
		cmd.Env = append(os.Environ(), "PYTHONPATH="+filepath.Join(peerDir, "src"), "PYTHONDONTWRITEBYTECODE=1")
	} else {
		// --init forwards the SIGTERM that stops it.
		cmd = exec.CommandContext(ctx, "docker", append([]string{"run", "--rm", "--init", "--network", "host", peerImage}, args...)...)
	}
	// The SIGTERM ends twampy at once, and the container with it.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 20 * time.Second
	return cmd
}

// peerVersion is the release and commit fetch.sh wrote down.
//
//declscope:shared // the tests log the peer they ran against, and the captures name it
func peerVersion(t *testing.T) string {
	t.Helper()
	read := func() ([]byte, error) { return os.ReadFile(filepath.Join(peerDir, "VERSION")) }
	if peerDir == "" {
		read = exec.CommandContext(t.Context(), "docker", "run", "--rm", peerImage, "cat", "/opt/twampy/VERSION").Output
	}
	b, err := read()
	if err != nil {
		t.Fatalf("version of twampy: %v", err)
	}
	return strings.TrimSpace(string(b))
}

// startPeer runs twampy with args, which never ends by itself, until the test
// ends or stop is called. stop returns what it printed.
//
//declscope:shared // the test of controlclient starts one too
func startPeer(t *testing.T, args ...string) (stop func() string) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	cmd := peerCommand(ctx, args...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatalf("start twampy: %v", err)
	}
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait() // it ends by a signal
		close(exited)
	}()
	stop = sync.OnceValue(func() string {
		early := false
		select {
		case <-exited:
			early = true
		default:
		}
		cancel()
		<-exited
		if early {
			t.Errorf("twampy %s ended during the test: %v\n%s", args[0], cmd.ProcessState, out.String())
		}
		return out.String()
	})
	t.Cleanup(func() { stop() })
	return stop
}

// startResponder runs twampy responder on f's loopback address until the test
// ends, and returns the address it reflects on.
//
//declscope:shared // the tests of gotwamp's sender and binaries reflect off it
func startResponder(t *testing.T, f family, args ...string) (netip.AddrPort, func() string) {
	t.Helper()
	addr := f.at(responderPort)
	stop := startPeer(t, append(append([]string{"responder", "-d"}, args...), addr.String())...)
	awaitReply(t, addr)
	return addr, stop
}

// awaitReply sends one test packet after another to addr from a socket of its
// own until one is answered, by however few octets.
func awaitReply(t *testing.T, addr netip.AddrPort) {
	t.Helper()
	conn, err := net.DialUDP("udp", nil, net.UDPAddrFromAddrPort(addr))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	probe := (&wire.SenderPacket{Padding: make([]byte, probePadding)}).Append(nil)
	buf := make([]byte, 9216)
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		// Until twampy is bound, the port answers with ICMP errors.
		if _, err := conn.Write(probe); err != nil {
			continue
		}
		_ = conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		if _, err := conn.Read(buf); err == nil {
			return
		}
	}
	t.Fatalf("twampy responder does not answer on %v", addr)
}

// probePadding is the padding of the packets of awaitReply, which no test
// uses: it tells them apart in the log of the responder.
//
//declscope:shared // the test that reads the responder's log leaves them out
const probePadding = 1

// runPeer runs twampy with args and extensive logging until it ends, and
// returns what it printed.
//
//declscope:shared // the tests of gotwamp's reflectors and binaries measure with it
func runPeer(t *testing.T, args ...string) report {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	cmd := peerCommand(ctx, append([]string{args[0], "-d"}, args[1:]...)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil || stderr.Len() > 0 {
		t.Fatalf("twampy %s: %v\n%s%s", strings.Join(args, " "), err, stdout.String(), stderr.String())
	}
	r, err := parseReport(stdout.String())
	if err != nil {
		t.Fatalf("twampy %s: %v\n%s", strings.Join(args, " "), err, stdout.String())
	}
	return r
}
