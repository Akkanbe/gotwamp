package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
)

// tripwire is a port of 127.0.0.1 over TCP and UDP that counts every
// connection and datagram that arrives.
//
//declscope:shared // profilecmd_test.go shows that a refused test sends nothing
type tripwire struct {
	port    int
	touched atomic.Int64
}

//declscope:shared // as tripwire
func newTripwire(t *testing.T) *tripwire {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	w := &tripwire{port: l.Addr().(*net.TCPAddr).Port}
	u, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: w.port})
	if err != nil {
		t.Skipf("the UDP port beside the TCP port is taken: %v", err)
	}
	t.Cleanup(func() { _ = u.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			w.touched.Add(1)
			_ = c.Close()
		}
	}()
	go func() {
		b := make([]byte, 64)
		for {
			if _, _, err := u.ReadFromUDP(b); err != nil {
				return
			}
			w.touched.Add(1)
		}
	}()
	return w
}

// TestDryRunSendsNothing: with --dry-run, neither gotwamp nor gotwampd opens
// a control connection, sends a test packet or looks up a name, whatever the
// mode. The same command without it does touch the target.
func TestDryRunSendsNothing(t *testing.T) {
	w := newTripwire(t)
	var queries atomic.Int64
	old := net.DefaultResolver
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) {
		queries.Add(1)
		return nil, errors.New("no DNS in this test")
	}}
	t.Cleanup(func() { net.DefaultResolver = old })

	p := startPeer(t, nil)
	port := fmt.Sprint(w.port)
	for _, way := range [][]string{{"--direct"}, {"--socket", p.socket}} {
		for _, test := range [][]string{
			{"-p", port, "-c", "2", "-i", "10ms", "-L", "100ms", "--control-timeout", "1s"},
			{"--light", "-r", port, "-c", "2", "-i", "10ms", "-L", "100ms"},
		} {
			args := append(append([]string{"ping"}, way...), test...)
			for _, format := range outputFormats {
				for _, target := range []string{"127.0.0.1", "reflector.example"} {
					o := gotwamp(t.Context(), nil, nil, append(args, "--dry-run", "--output", format, target)...)
					if o.code != ExitOK || o.stderr != "" || !strings.Contains(o.stdout, target) {
						t.Errorf("%v %s: exit %d\n%s%s", args, target, o.code, o.stdout, o.stderr)
					}
				}
			}
			// What a run in the background would send arrives by now.
			time.Sleep(50 * time.Millisecond)
			if n, q := w.touched.Load(), queries.Load(); n != 0 || q != 0 {
				t.Fatalf("%v --dry-run: %d packets or connections, %d DNS queries", args, n, q)
			}
			gotwamp(t.Context(), nil, nil, append(args, "127.0.0.1")...)
			gotwamp(t.Context(), nil, nil, append(args, "reflector.example")...)
			if w.touched.Swap(0) == 0 || queries.Swap(0) == 0 {
				t.Fatalf("%v: the run itself does not trip the wires", args)
			}
		}
	}
}

// TestDryRunIsTheRun: the parameters of a dry run are those the run then
// reports, with the sender.defaults of gotwampd.
func TestDryRunIsTheRun(t *testing.T) {
	p := startPeer(t, func(c *config.Config) {
		c.Sender.Defaults.Count, c.Sender.Defaults.Interval = 2, 10*time.Millisecond
		c.Sender.Defaults.Timeout, c.Sender.Defaults.TTL = 300*time.Millisecond, 77
	})
	for _, way := range [][]string{{"--direct", "--keys-file", p.keysFile}, {"--socket", p.socket}} {
		args := append([]string{
			"ping", "--output", "jsonl", "-p", fmt.Sprint(p.control.Port()), "-L", "500ms", "-c", "3", "-i", "10ms", "-D", "ef",
			"--security", "auth", "--key-id", "alice", "--require-extension", "symmetrical_size", "--dont-fragment", "127.0.0.1",
		}, way...)
		dry := &gotwampv1.ResolveTestResponse{}
		o := gotwamp(t.Context(), nil, nil, append(args, "--dry-run")...)
		if err := protojson.Unmarshal([]byte(o.stdout), dry); err != nil || o.code != ExitOK {
			t.Fatalf("%v: exit %d, %v\n%s%s", way, o.code, err, o.stdout, o.stderr)
		}
		o = gotwamp(t.Context(), nil, nil, args...)
		first, _, _ := strings.Cut(o.stdout, "\n")
		ev := &gotwampv1.TestEvent{}
		if err := protojson.Unmarshal([]byte(first), ev); err != nil {
			t.Fatalf("%v: %v in %s%s", way, err, o.stdout, o.stderr)
		}
		if got, want := protojson.Format(dry.GetSpec()), protojson.Format(ev.GetStarted().GetSpec()); unspaced(got) != unspaced(want) {
			t.Errorf("%v: dry run\n%s\nthe run\n%s", way, got, want)
		}
	}
	o := gotwamp(t.Context(), nil, nil, "ping", "--dry-run", "--socket", p.socket, "-i", "10ms", "--security", "auth", "--key-id", "alice", "-s", "1450", "--dont-fragment", "h")
	for _, want := range []string{
		"dry run: nothing was sent",
		"ttl 77 sender.defaults of gotwampd", "padding 1450 command line", "dont_fragment true command line", "interval 10ms command line",
		"dscp 0 default", "compat.sender_port_range 49152-57343 default", "What the peer supports is not known",
	} {
		if !strings.Contains(strings.Join(strings.Fields(o.stdout), " "), want) {
			t.Errorf("no %q in\n%s", want, o.stdout)
		}
	}
	if !strings.Contains(o.stderr, "warning: test packets of 1498 octets") {
		t.Errorf("stderr %q", o.stderr)
	}
}

// unspaced is s without the white space that protojson varies.
//
//declscope:shared // comparison_test.go looks for the rows of a dry run
func unspaced(s string) string { return strings.Join(strings.Fields(s), "") }

// TestDryRunErrors: a dry run fails as the run would, with its exit status.
func TestDryRunErrors(t *testing.T) {
	p := startPeer(t, func(c *config.Config) { c.Sender.Enabled = false })
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"--direct", "-i", "1us", "h"}, ExitUsage, "interval"},
		{[]string{"--direct", "--security", "auth", "--key-id", "x", "h"}, ExitUsage, "--keys-file"},
		{[]string{"--socket", p.socket, "h"}, ExitFailure, "the sender role is disabled"},
		{[]string{"--socket", filepath.Join(t.TempDir(), "none"), "h"}, ExitUnavailable, "cannot connect"},
	} {
		o := gotwamp(t.Context(), nil, nil, append([]string{"ping", "--dry-run"}, tc.args...)...)
		if o.code != tc.code || o.stdout != "" || !strings.Contains(o.stderr, tc.want) {
			t.Errorf("%v: exit %d, %q %q, want %d with %q", tc.args, o.code, o.stdout, o.stderr, tc.code, tc.want)
		}
	}
	// An older gotwampd has no RPC for it, and is not asked to run the test
	// instead.
	h := newHarness(t)
	code, _, stderr := h.run(t.Context(), "ping", "--dry-run", "h")
	if code != ExitProtocol || !strings.Contains(stderr, "too old") || h.fake.lastSpec() != nil {
		t.Errorf("older gotwampd: exit %d, %q, ran %v", code, stderr, h.fake.lastSpec())
	}
}
