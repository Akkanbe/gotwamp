//go:build interop

package stamp_test

import (
	"bytes"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// peerBin is the directory of the peers' binaries when they run natively.
// Without it each peer runs in containers of its own image, on the host
// network. make interop-stamp sets one or the other; without either the
// tests are skipped.
var peerBin = os.Getenv("STAMP_BIN")

// The fixed ports of the cases. They are below Linux's ephemeral range so
// that no other socket takes them, and apart from those of the other suites.
//
//declscope:shared // both directions and the drivers of the peers use them
const (
	stampSuitePort   = 28892 // stamp-suite as reflector
	teapartyPort     = 28893 // teaparty as reflector
	teapartyMetaPort = 28894 // TCP: the REST server teaparty always starts
	reflectorPort    = 28895 // gotwamp's Light reflector
	senderPort       = 28896 // gotwamp's Session-Sender
	peerSenderPort   = 28897 // the peers as senders
)

// peer is one of the STAMP implementations.
//
//declscope:shared // one is declared for each peer, and the tests run over them
type peer struct {
	// name is that of the program, which the subtests carry too.
	name string
	// image is the environment variable that holds its container image.
	image string
	// commit is the pinned one of its build.sh.
	commit string
}

// eachFamily runs the cases over IPv4 and IPv6 loopback, IPv6 where the host
// has it. It skips the tests without peers to run.
//
//declscope:shared // every test starts with it
func eachFamily(t *testing.T, cases func(t *testing.T, loopback netip.Addr)) {
	t.Helper()
	for _, p := range []peer{stampSuite, teaparty} {
		if peerBin == "" && os.Getenv(p.image) == "" {
			t.Skipf("neither STAMP_BIN nor %s is set: use make interop-stamp", p.image)
		}
	}
	t.Run("ipv4", func(t *testing.T) { cases(t, netip.MustParseAddr("127.0.0.1")) })
	t.Run("ipv6", func(t *testing.T) {
		conn, err := net.ListenPacket("udp6", "[::1]:0")
		if err != nil {
			t.Skipf("this host has no IPv6 loopback: %v", err)
		}
		_ = conn.Close()
		cases(t, netip.IPv6Loopback())
	})
}

// command returns the command that runs p's sender with args.
//
//declscope:shared // the drivers of the peers run their senders with it
func (p peer) command(args ...string) *exec.Cmd {
	return p.run(nil, args...)
}

// run returns the command that runs p with args, in a container with the
// options of docker run given.
func (p peer) run(options []string, args ...string) *exec.Cmd {
	if peerBin != "" {
		return exec.Command(filepath.Join(peerBin, p.name), args...)
	}
	// --init lets a signal end a program that does not handle it.
	docker := append([]string{"run", "--rm", "--init", "--network", "host"}, options...)
	return exec.Command("docker", append(append(docker, os.Getenv(p.image), p.name), args...)...)
}

// startReflector runs p as a reflector on addr until the test ends, which
// stops it with SIGTERM, or kills it when kill is set. probe is a packet p
// answers when it is ready. files are the host paths among the args.
//
//declscope:shared // the drivers of the peers start their reflectors with it
func (p peer) startReflector(t *testing.T, addr netip.AddrPort, probe []byte, kill bool, files []string, args ...string) {
	t.Helper()
	container := fmt.Sprintf("gotwamp-interop-%s-%d", p.name, os.Getpid())
	options := []string{"--name", container}
	for _, f := range files {
		options = append(options, "--volume", f+":"+f+":ro")
	}
	cmd := p.run(options, args...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatalf("start %s: %v", p.name, err)
	}
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait() // it ends by a signal
		close(exited)
	}()
	end := func() {
		if peerBin == "" {
			// Killing the docker command would leave the container.
			_ = exec.Command("docker", "kill", container).Run()
		} else {
			_ = cmd.Process.Kill()
		}
		<-exited
	}
	t.Cleanup(func() {
		select {
		case <-exited:
			t.Errorf("%s exited during the test: %v\n%s", p.name, cmd.ProcessState, out.String())
			return
		default:
		}
		if kill {
			end()
		} else {
			_ = cmd.Process.Signal(syscall.SIGTERM)
			select {
			case <-exited:
			case <-time.After(20 * time.Second):
				end()
				t.Errorf("%s did not stop on SIGTERM", p.name)
			}
		}
		if t.Failed() {
			t.Logf("%s printed:\n%s", p.name, out.String())
		}
	})
	awaitReply(t, p, addr, probe, exited)
}

// awaitReply sends probe to addr from a socket of its own until it is
// answered.
func awaitReply(t *testing.T, p peer, addr netip.AddrPort, probe []byte, exited <-chan struct{}) {
	t.Helper()
	conn, err := net.DialUDP("udp", nil, net.UDPAddrFromAddrPort(addr))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	buf := make([]byte, 1500)
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		select {
		case <-exited:
			return // the cleanup of startReflector reports it
		default:
		}
		// Until the reflector is bound, the port answers with ICMP errors.
		if _, err := conn.Write(probe); err != nil {
			continue
		}
		_ = conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		if _, err := conn.Read(buf); err == nil {
			return
		}
	}
	t.Fatalf("%s does not answer on %v", p.name, addr)
}
