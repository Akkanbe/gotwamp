//go:build interop

package twamplight_test

import (
	"bytes"
	"encoding/csv"
	"errors"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// The peer runs natively from the directory TWAMPLIGHT_BIN, or in containers
// of the image TWAMPLIGHT_IMAGE on the host network. make interop-twamplight
// sets one of them; without either the tests are skipped.
var (
	peerBin   = os.Getenv("TWAMPLIGHT_BIN")
	peerImage = os.Getenv("TWAMPLIGHT_IMAGE")
)

// serverPort is the port of twamp-light-server. This and the other fixed
// ports of the cases (PLAN §8.3, I-16) are below Linux's ephemeral range so
// that no other socket takes them.
const serverPort = 28862

// The other fixed ports.
//
//declscope:shared // both directions and the binaries' tests use them
const (
	reflectorPort = 28863 // gotwamp's Light reflector
	senderPort    = 28864 // gotwamp's Session-Sender
	clientPort    = 28865 // twamp-light-client
)

// family is an address family the cases run over.
//
//declscope:shared // the tests of both directions take one
type family struct {
	loopback netip.Addr
	// ip is the peer's --ip.
	//
	//declscope:private
	ip string
}

// eachFamily runs the cases over IPv4 and IPv6 loopback. It skips the tests
// without a peer to run, and IPv6 where the peer cannot use it: the peer
// resolves its local address with AI_ADDRCONFIG, which fails for ::1 on a
// host that has no other IPv6 address.
//
//declscope:shared // every test starts with it
func eachFamily(t *testing.T, cases func(t *testing.T, f family)) {
	t.Helper()
	if peerBin == "" && peerImage == "" {
		t.Skip("neither TWAMPLIGHT_BIN nor TWAMPLIGHT_IMAGE is set: use make interop-twamplight")
	}
	t.Run("ipv4", func(t *testing.T) {
		cases(t, family{loopback: netip.MustParseAddr("127.0.0.1"), ip: "4"})
	})
	t.Run("ipv6", func(t *testing.T) {
		if !hasIPv6(t) {
			t.Skip("this host has no IPv6 address besides loopback")
		}
		cases(t, family{loopback: netip.IPv6Loopback(), ip: "6"})
	})
}

// hasIPv6 reports whether the host has ::1 and another IPv6 address.
func hasIPv6(t *testing.T) bool {
	t.Helper()
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	var loopback, other bool
	for _, a := range addrs {
		p, err := netip.ParsePrefix(a.String())
		if err != nil || !p.Addr().Is6() {
			continue
		}
		loopback = loopback || p.Addr().IsLoopback()
		other = other || !p.Addr().IsLoopback()
	}
	return loopback && other
}

// peerCommand returns the command that runs the peer's binary name.
func peerCommand(name string, args ...string) *exec.Cmd {
	if peerBin != "" {
		return exec.Command(filepath.Join(peerBin, name), args...)
	}
	// --init forwards the SIGTERM that stops the server.
	return exec.Command("docker", append([]string{"run", "--rm", "--init", "--network", "host", peerImage, name}, args...)...)
}

// startServer runs twamp-light-server on f's loopback address until the test
// ends, and returns the address it reflects on.
//
//declscope:shared // the tests of gotwamp's sender and binaries reflect off it
func startServer(t *testing.T, f family, args ...string) netip.AddrPort {
	t.Helper()
	addr := netip.AddrPortFrom(f.loopback, serverPort)
	// -t ends a server left behind by a killed test run.
	cmd := peerCommand("twamp-light-server", append([]string{
		"--ip", f.ip, "-a", f.loopback.String(), "-P", strconv.Itoa(serverPort), "-t", "60",
	}, args...)...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatalf("start twamp-light-server: %v", err)
	}
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait() // it ends by a signal
		close(exited)
	}()
	t.Cleanup(func() {
		select {
		case <-exited:
			t.Errorf("twamp-light-server exited during the test: %v\n%s", cmd.ProcessState, out.String())
			return
		default:
		}
		_ = cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-exited:
		case <-time.After(20 * time.Second):
			_ = cmd.Process.Kill()
			<-exited
			t.Error("twamp-light-server did not stop on SIGTERM")
		}
	})
	awaitReply(t, addr, exited)
	return addr
}

// awaitReply sends one test packet after another to addr from a socket of its
// own until one is answered: the server prints nothing when it is ready.
func awaitReply(t *testing.T, addr netip.AddrPort, exited <-chan struct{}) {
	t.Helper()
	conn, err := net.DialUDP("udp", nil, net.UDPAddrFromAddrPort(addr))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	probe := (&wire.SenderPacket{Padding: make([]byte, wire.DefaultPaddingLength)}).Append(nil)
	buf := make([]byte, 1500)
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		select {
		case <-exited:
			return // the cleanup of startServer reports it
		default:
		}
		// Until the server is bound, the port answers with ICMP errors.
		if _, err := conn.Write(probe); err != nil {
			continue
		}
		_ = conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		if _, err := conn.Read(buf); err == nil {
			return
		}
	}
	t.Fatalf("twamp-light-server does not answer on %v", addr)
}

// runClient runs twamp-light-client from its fixed port against addr and
// returns the lines it printed, split into columns, without the header.
//
//declscope:shared // the tests of gotwamp's reflector and binaries measure with it
func runClient(t *testing.T, addr netip.AddrPort, args ...string) []map[string]string {
	t.Helper()
	cmd := peerCommand("twamp-light-client", append([]string{
		"-P", strconv.Itoa(clientPort), "-i", "10", "--constant-inter-packet-delay", "-t", "2",
		// IPv6 addresses take no brackets. The address goes before args: -l
		// takes every argument up to the next option.
		addr.Addr().String() + ":" + strconv.Itoa(int(addr.Port())),
	}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s: %v\n%s%s", strings.Join(cmd.Args, " "), err, out, stderr.String())
	}
	if stderr.Len() > 0 {
		t.Errorf("twamp-light-client complains: %s", stderr.String())
	}
	records, err := csv.NewReader(bytes.NewReader(out)).ReadAll()
	if err == nil && len(records) == 0 {
		err = errors.New("no output")
	}
	if err != nil {
		t.Fatalf("twamp-light-client: %v\n%s", err, out)
	}
	rows := make([]map[string]string, 0, len(records)-1)
	for _, r := range records[1:] {
		row := map[string]string{}
		for i, name := range records[0] {
			row[name] = r[i]
		}
		rows = append(rows, row)
	}
	return rows
}

// checkColumn checks one column of what runClient returned in every row.
//
//declscope:shared // the tests of gotwamp's reflector and binaries check what runClient returned
func checkColumn(t *testing.T, rows []map[string]string, column string, want func(i int) int) {
	t.Helper()
	for i, row := range rows {
		if row[column] != strconv.Itoa(want(i)) {
			t.Errorf("row %d: %s = %q, want %d", i, column, row[column], want(i))
			return
		}
	}
}

// peerVersion is what twamp-light-client -V prints: release and commits.
//
//declscope:shared // the tests log the peer they ran against
func peerVersion(t *testing.T) string {
	t.Helper()
	out, err := peerCommand("twamp-light-client", "-V").CombinedOutput()
	if err != nil {
		t.Fatalf("twamp-light-client -V: %v\n%s", err, out)
	}
	return strings.TrimSpace(string(out))
}
