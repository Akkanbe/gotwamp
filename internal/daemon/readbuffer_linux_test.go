//go:build linux

package daemon

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// socketReadBuffer returns the SO_RCVBUF in effect on this process's IPv4 UDP
// socket bound to port, without the kernel's doubling, or 0.
func socketReadBuffer(t *testing.T, port uint32) int {
	t.Helper()
	n, _ := socketOption(t, port, unix.SOL_SOCKET, unix.SO_RCVBUF)
	return n / 2
}

// socketOption returns an option of this process's IPv4 UDP socket bound to
// port, and whether there is one.
//
//declscope:shared // the test of dont_fragment reads one too
func socketOption(t *testing.T, port uint32, level, option int) (int, bool) {
	t.Helper()
	ents, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Skipf("/proc: %v", err)
	}
	for _, e := range ents {
		fd, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		if typ, err := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_TYPE); err != nil || typ != unix.SOCK_DGRAM {
			continue
		}
		sa, err := unix.Getsockname(fd)
		if in, ok := sa.(*unix.SockaddrInet4); err != nil || !ok || in.Port != int(port) {
			continue
		}
		n, err := unix.GetsockoptInt(fd, level, option)
		if err != nil {
			t.Fatal(err)
		}
		return n, true
	}
	return 0, false
}

// readBufferLimit returns net.core.rmem_max.
func readBufferLimit(t *testing.T) int {
	t.Helper()
	b, err := os.ReadFile("/proc/sys/net/core/rmem_max")
	if err != nil {
		t.Skipf("net.core.rmem_max: %v", err)
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// TestReadBufferReachesSockets: reflector.read_buffer is in effect on the
// Light listener and on a Full session's socket, sender.read_buffer on the
// sender's, also after a reload changed it.
func TestReadBufferReachesSockets(t *testing.T) {
	limit := readBufferLimit(t)
	c := testConfig(t)
	c.Sender.ReadBuffer, c.Reflector.ReadBuffer = 64<<10, 96<<10
	path := filepath.Join(t.TempDir(), "gotwampd.yaml")
	r := start(t, c, Options{ConfigPath: path})
	defer r.stop(t)

	// check runs a test against the daemon's own reflector and reads the
	// buffers of both sockets while it runs.
	check := func(name string, spec *gotwampv1.TestSpec, sender int) {
		t.Helper()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		stream, err := gotwampv1.NewSenderServiceClient(r.conn).RunTest(ctx, &gotwampv1.RunTestRequest{Spec: spec})
		if err != nil {
			t.Fatal(err)
		}
		ev, err := stream.Recv()
		if err != nil || ev.GetStarted() == nil {
			t.Fatalf("%s: first event %v, %v; want started", name, ev, err)
		}
		if got, want := socketReadBuffer(t, ev.GetStarted().GetLocal().GetPort()), min(sender, limit); got != want {
			t.Errorf("%s: sender socket has %d octets, want %d", name, got, want)
		}
		if got, want := socketReadBuffer(t, ev.GetStarted().GetRemote().GetPort()), min(96<<10, limit); got != want {
			t.Errorf("%s: reflector socket has %d octets, want %d", name, got, want)
		}
	}
	light := lightSpec(r.d.LightAddrs()[0], 1000)
	full := &gotwampv1.TestSpec{
		Target:      "127.0.0.1",
		Mode:        gotwampv1.Mode_MODE_FULL,
		ControlPort: uint32(r.d.ControlAddrs()[0].Port()),
		Count:       proto.Uint32(1000),
		Interval:    durationpb.New(10 * time.Millisecond),
	}
	check("light", light, 64<<10)
	check("full", full, 64<<10)

	reload := func(size string) string {
		t.Helper()
		writeFile(t, path, "sender: {enabled: true, read_buffer: "+size+"}\n")
		resp, err := gotwampv1.NewDaemonServiceClient(r.conn).ReloadConfig(t.Context(), &gotwampv1.ReloadConfigRequest{})
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(resp.GetWarnings(), "\n")
	}
	if w := reload("128KiB"); limit >= 128<<10 && strings.Contains(w, "sender.read_buffer") {
		t.Errorf("reload warnings = %q, want none of sender.read_buffer", w)
	}
	check("light after a reload", light, 128<<10)
	check("full after a reload", full, 128<<10)

	if limit < 512<<20 {
		if w := reload("512MiB"); !strings.Contains(w, "sender.read_buffer: the kernel grants a receive buffer of "+strconv.Itoa(limit)+" octets") {
			t.Errorf("reload warnings = %q, want one of sender.read_buffer", w)
		}
	}
}

// TestStartWarnsReadBuffer: gotwampd says at startup, once per setting, that
// the kernel capped the buffers.
func TestStartWarnsReadBuffer(t *testing.T) {
	const size = 512 << 20
	if limit := readBufferLimit(t); limit >= size {
		t.Skipf("net.core.rmem_max is %d", limit)
	}
	c := testConfig(t)
	c.Sender.ReadBuffer, c.Reflector.ReadBuffer = size, size
	r := start(t, c, Options{})
	defer r.stop(t)
	for _, key := range []string{"sender.read_buffer", "reflector.read_buffer"} {
		if n := strings.Count(r.logs.String(), key+": the kernel grants"); n != 1 {
			t.Errorf("%d warnings of %s, want 1:\n%s", n, key, r.logs.String())
		}
	}
}
