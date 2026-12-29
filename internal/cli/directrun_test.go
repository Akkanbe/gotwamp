package cli

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/daemon"
)

// peer is a gotwampd with both roles on loopback: its reflector answers the
// tests of both ways of measuring, and its sender carries out those that go
// through the daemon.
//
//declscope:shared // the other end-to-end tests run against one
type peer struct {
	socket, keysFile string
	control, light   netip.AddrPort
}

// startPeer runs a gotwampd until the test ends. edit changes its
// configuration.
//
//declscope:shared // the other end-to-end tests run against one
func startPeer(t *testing.T, edit func(*config.Config)) *peer {
	t.Helper()
	return startPeerAs(t, daemon.Options{}, edit)
}

// startPeerAs is startPeer with options of the daemon.
//
//declscope:shared // outputdoc_test.go needs a version and a configuration file
func startPeerAs(t *testing.T, opts daemon.Options, edit func(*config.Config)) *peer {
	t.Helper()
	dir := t.TempDir()
	p := &peer{socket: filepath.Join(dir, "d.sock"), keysFile: filepath.Join(dir, "keys.pfs")}
	if err := os.WriteFile(p.keysFile, []byte("alice "+hex.EncodeToString([]byte("secret"))+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := config.Default()
	c.Sender.Enabled = true
	c.Sender.KeysFile = p.keysFile
	c.Daemon.API.Socket = p.socket
	c.Daemon.Metrics.Listen = ""
	c.Reflector.Control.Listen = []string{"127.0.0.1:0"}
	c.Reflector.Control.KeysFile = p.keysFile
	c.Reflector.Light.Listeners = []config.LightListener{{Listen: "127.0.0.1:0"}}
	if edit != nil {
		edit(c)
	}
	ctx, cancel := context.WithCancel(t.Context())
	d, err := daemon.Start(ctx, c, opts)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		if err := d.Wait(); err != nil {
			t.Errorf("gotwampd: %v", err)
		}
	})
	p.control, p.light = d.ControlAddrs()[0], d.LightAddrs()[0]
	return p
}

// outcome is what a user sees of one gotwamp.
//
//declscope:shared // what the other end-to-end tests look at
type outcome struct {
	code           int
	stdout, stderr string
}

// gotwamp runs the command as the binary does, but for the environment.
//
//declscope:shared // the other end-to-end tests run commands with it
func gotwamp(ctx context.Context, interrupts <-chan struct{}, env map[string]string, args ...string) outcome {
	var out, errb bytes.Buffer
	code := Main(ctx, args, BuildInfo{}, Env{
		Stdout: &out, Stderr: &errb, Interrupt: interrupts, Getenv: func(k string) string { return env[k] },
	})
	return outcome{code, out.String(), errb.String()}
}

var number = regexp.MustCompile(`-?\d+(\.\d+)?`)

// shape is o without what differs between two runs of one measurement: the
// numbers of the text, and the values of the JSON but for flags and enums.
//
//declscope:shared // the test of the discards compares the two ways of measuring too
func (o outcome) shape(t *testing.T) string {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(o.stdout))
	if !strings.HasPrefix(o.stdout, "{") {
		return fmt.Sprintf("exit %d\n%s\n%s", o.code, number.ReplaceAllString(o.stdout, "N"), number.ReplaceAllString(o.stderr, "N"))
	}
	var docs strings.Builder
	for dec.More() {
		var v any
		if err := dec.Decode(&v); err != nil {
			t.Fatalf("%v in %s", err, o.stdout)
		}
		b, _ := json.Marshal(jsonShape("", v))
		fmt.Fprintf(&docs, "%s\n", b)
	}
	return fmt.Sprintf("exit %d\n%s\n%s", o.code, docs.String(), number.ReplaceAllString(o.stderr, "N"))
}

var upperCase = regexp.MustCompile(`^[A-Z][A-Z0-9_]+$`)

func jsonShape(key string, v any) any {
	switch v := v.(type) {
	case map[string]any:
		for k := range v {
			v[k] = jsonShape(k, v[k])
		}
		return v
	case []any:
		for i := range v {
			v[i] = jsonShape(key, v[i])
		}
		return v
	case bool:
		// Whether the kernel's transmit time arrives within a millisecond
		// depends on the load of the machine.
		if key == "t1_from_kernel" {
			return "bool"
		}
		return v
	case string:
		if upperCase.MatchString(v) && key != "run_id" {
			return v
		}
		return "string"
	default:
		return reflect.TypeOf(v).String()
	}
}

// oddLoss relays test packets to the reflector at to and back, but for those
// with an odd Sequence Number.
//
//declscope:shared // outputdoc_test.go shows a lost packet with it
func oddLoss(t *testing.T, to netip.AddrPort) netip.AddrPort {
	t.Helper()
	return lossy(t, to, func(b []byte) bool { return binary.BigEndian.Uint32(b)%2 == 1 })
}

// lossy relays test packets to the reflector at to and back, but for those
// that drop chooses.
//
//declscope:shared // comparison_test.go drops the packets of one row with it
func lossy(t *testing.T, to netip.AddrPort, drop func([]byte) bool) netip.AddrPort {
	t.Helper()
	front, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	back, err := net.DialUDP("udp4", nil, net.UDPAddrFromAddrPort(to))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	t.Cleanup(func() {
		_ = front.Close()
		_ = back.Close()
		<-done
	})
	go func() {
		defer close(done)
		b := make([]byte, 2048)
		for {
			n, from, err := front.ReadFromUDPAddrPort(b)
			if err != nil {
				return
			}
			if n < 4 || drop(b[:n]) {
				continue
			}
			_, _ = back.Write(b[:n])
			_ = back.SetReadDeadline(time.Now().Add(time.Second))
			if n, err = back.Read(b); err == nil {
				_, _ = front.WriteToUDPAddrPort(b[:n], from)
			}
		}
	}()
	return front.LocalAddr().(*net.UDPAddr).AddrPort()
}

// silent is a UDP port that never answers.
//
//declscope:shared // the tests of the doctor and of the output document probe one
func silent(t *testing.T) netip.AddrPort {
	t.Helper()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c.LocalAddr().(*net.UDPAddr).AddrPort()
}

// refused is a TCP port nobody listens on, which no other socket gets before
// the test ends: it is the local port of a connection.
//
//declscope:shared // the tests of the doctor and of the output document probe one
func refused(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	c, err := net.Dial("tcp4", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return fmt.Sprint(c.LocalAddr().(*net.TCPAddr).Port)
}

// TestDirectMatchesDaemon: ping --direct prints what ping prints through
// gotwampd and exits with the same status, whatever the measurement and its
// outcome (PLAN N5).
func TestDirectMatchesDaemon(t *testing.T) {
	t.Parallel()
	p := startPeer(t, nil)
	other := startPeer(t, func(c *config.Config) { // no keys, STAMP
		c.Reflector.Control.KeysFile = ""
		c.Reflector.Light.STAMP = true
		c.Reflector.Light.DSCPECNMonitoring = false
	})
	port := func(a netip.AddrPort) string { return fmt.Sprint(a.Port()) }
	// Every packet is answered: the timeout only gives a busy machine time.
	light := []string{"--light", "-r", port(p.light), "-c", "4", "-i", "10ms", "-L", "5s", "127.0.0.1"}
	full := []string{"-p", port(p.control), "-c", "4", "-i", "10ms", "-L", "5s", "127.0.0.1"}
	with := func(base []string, more ...string) []string { return append(slices.Clone(base), more...) }
	for _, tc := range []struct {
		name string
		args []string
		code int
		want string // in the standard output, or the standard error of a usage error
	}{
		{"light", light, ExitOK, "4 sent, 0 lost"},
		{"full", full, ExitOK, "4 sent, 0 lost"},
		{"ipv4 only", with(full, "-4", "-S", "127.0.0.1"), ExitOK, "4 sent, 0 lost"},
		{"quiet", with(full, "-q"), ExitOK, "4 sent, 0 lost"},
		{"jsonl", with(full, "--output", "jsonl"), ExitOK, `"summary"`},
		{"light jsonl", with(light, "--output", "jsonl"), ExitOK, `"packet"`},
		{"json", with(full, "--json"), ExitOK, `"events"`},
		{"json quiet", with(light, "--json", "-q"), ExitOK, `"events"`},
		{"authenticated", with(full, "--security", "auth", "--key-id", "alice"), ExitOK, "padding 64"},
		{"encrypted jsonl", with(full, "--security", "encrypted", "--key-id", "alice", "--output", "jsonl"), ExitOK, "SECURITY_MODE_ENCRYPTED"},
		{"mixed", with(full, "--security", "mixed", "--key-id", "alice"), ExitOK, "padding 27"},
		{"extensions", with(full, "--isc", "--symmetrical", "--reflect-octets", "0xbeef", "--padding-to-reflect", "8", "-s", "100"), ExitOK, "4 sent, 0 lost"},
		{
			"stamp",
			[]string{"--light", "--stamp", "--ssid", "7", "-r", port(other.light), "-c", "4", "-i", "10ms", "-L", "5s", "127.0.0.1"},
			ExitOK, "4 sent, 0 lost",
		},
		{"oversized", with(light, "-s", "2000"), ExitOK, "4 sent, 0 lost"},
		// The loopback interface takes it whole.
		{"oversized, whole", with(light, "-s", "2000", "--dont-fragment"), ExitOK, "4 sent, 0 lost"},
		{"full, whole", with(full, "--dont-fragment", "-q"), ExitOK, "4 sent, 0 lost"},
		{"whole json", with(full, "--dont-fragment", "--json", "-q"), ExitOK, `"not_sent_too_large"`},
		{
			"all lost",
			[]string{"--light", "-r", port(silent(t)), "-c", "3", "-i", "10ms", "-L", "100ms", "127.0.0.1"},
			ExitFailure, "3 sent, 3 lost (100.000%)",
		},
		{
			"partial loss",
			[]string{"--light", "-r", port(oddLoss(t, p.light)), "-c", "4", "-i", "10ms", "-L", "300ms", "127.0.0.1"},
			ExitOK, "4 sent, 2 lost (50.000%)",
		},
		{"control refused", []string{"-p", refused(t), "127.0.0.1"}, ExitProtocol, "error in connect"},
		{"control refused jsonl", []string{"-p", refused(t), "--output", "jsonl", "127.0.0.1"}, ExitProtocol, "RUN_STAGE_CONNECT"},
		{
			"mode not offered",
			[]string{"-p", port(other.control), "--security", "encrypted", "--key-id", "alice", "127.0.0.1"},
			ExitProtocol, "error in ",
		},
		{"sender port taken", with(light, "--sender-port", port(silent(t)), "-S", "127.0.0.1"), ExitFailure, "error in test"},
		{"no address in the family", []string{"-6", "127.0.0.1"}, ExitUsage, "127.0.0.1"},
		{"count", with(full, "-c", "0"), ExitUsage, "count"},
		{"count too large", []string{"-c", "200000", "127.0.0.1"}, ExitUsage, "limit of an ad hoc test"},
		{"padding", with(light, "-s", "9001"), ExitUsage, "padding"},
		{"interval", []string{"-i", "1us", "127.0.0.1"}, ExitUsage, "interval"},
		{"dscp-ecn with full", with(full, "--dscp-ecn", "-D", "ef", "--output", "jsonl"), ExitOK, `"dscp_reflected"`},
		{"dscp-ecn with full encrypted", with(full, "--dscp-ecn", "--symmetrical", "--security", "encrypted", "--key-id", "alice"), ExitOK, "4 sent, 0 lost"},
		{"families", with(full, "-4", "-6"), ExitUsage, "exclude each other"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{"GOTWAMP_KEYS_FILE": p.keysFile}
			args := append([]string{"ping"}, tc.args...)
			direct := gotwamp(t.Context(), nil, env, append(slices.Clone(args), "--direct")...)
			through := gotwamp(t.Context(), nil, env, append(slices.Clone(args), "--socket", p.socket)...)
			if got, want := direct.shape(t), through.shape(t); got != want {
				t.Errorf("--direct:\n%s\nthrough gotwampd:\n%s", got, want)
			}
			text := direct.stdout
			if tc.code == ExitUsage {
				text = direct.stderr
			}
			if direct.code != tc.code || !strings.Contains(text, tc.want) {
				t.Errorf("exit %d, want %d and %q:\n%s%s", direct.code, tc.code, tc.want, direct.stdout, direct.stderr)
			}
		})
	}
}

// TestDirectInterrupted: the first interrupt ends the run with its aborted
// summary, as through gotwampd.
func TestDirectInterrupted(t *testing.T) {
	t.Parallel()
	p := startPeer(t, nil)
	for name, args := range map[string][]string{
		"light": {"--light", "-r", fmt.Sprint(p.light.Port())},
		"full":  {"-p", fmt.Sprint(p.control.Port())},
	} {
		for _, mode := range [][]string{{"--direct"}, {"--socket", p.socket}} {
			interrupts := make(chan struct{}, 2)
			time.AfterFunc(500*time.Millisecond, func() { interrupts <- struct{}{} })
			start := time.Now()
			o := gotwamp(t.Context(), interrupts, nil, append(append([]string{"ping", "-c", "1000", "-i", "20ms", "127.0.0.1"}, args...), mode...)...)
			if o.code != ExitInterrupted || !strings.Contains(o.stdout, "--- 127.0.0.1 TWAMP statistics (aborted) ---") || time.Since(start) > 10*time.Second {
				t.Errorf("%s %v: exit %d after %v:\n%s%s", name, mode, o.code, time.Since(start), o.stdout, o.stderr)
			}
		}
	}
}

// silentServer accepts TWAMP-Control connections and never greets.
//
//declscope:shared // daemonrun_test.go measures against it through gotwampd
func silentServer(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return fmt.Sprint(l.Addr().(*net.TCPAddr).Port)
}

// TestDirectInterruptedEarly: an interrupt before the server has accepted
// the session, and the end of the context, leave no summary; the output is
// that of a run through gotwampd.
func TestDirectInterruptedEarly(t *testing.T) {
	p := startPeer(t, nil)
	server := silentServer(t)
	var got []outcome
	for _, mode := range [][]string{{"--direct"}, {"--socket", p.socket}} {
		interrupts := make(chan struct{}, 2)
		time.AfterFunc(200*time.Millisecond, func() { interrupts <- struct{}{} })
		got = append(got, gotwamp(t.Context(), interrupts, nil, append([]string{"ping", "-p", server, "127.0.0.1"}, mode...)...))
	}
	if got[0] != got[1] || got[0].code != ExitInterrupted || !strings.Contains(got[0].stdout, "--- 127.0.0.1 TWAMP statistics (interrupted) ---\n0 replies, 0 lost so far") {
		t.Errorf("--direct: %+v\nthrough gotwampd: %+v", got[0], got[1])
	}

	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	o := gotwamp(ctx, nil, nil, "ping", "--direct", "--light", "-r", fmt.Sprint(p.light.Port()), "-c", "1000", "-i", "20ms", "127.0.0.1")
	if o.code != ExitInterrupted || !strings.Contains(o.stdout, "TWAMP statistics (interrupted) ---") {
		t.Errorf("canceled context: %+v", o)
	}
}

// runGoroutines returns the stacks of the goroutines that carry out a run in
// this process.
func runGoroutines() []string {
	b := make([]byte, 4<<20)
	var runs []string
	for _, g := range strings.Split(string(b[:runtime.Stack(b, true)]), "\n\n") {
		if strings.Contains(g, "internal/testrun.") || strings.Contains(g, "internal/sender.") || strings.Contains(g, "cli.(*directFlags)") {
			runs = append(runs, g)
		}
	}
	return runs
}

// TestDirectLeavesNothing: a run leaves no goroutines behind, however it
// ends.
func TestDirectLeavesNothing(t *testing.T) {
	p := startPeer(t, nil)
	port := fmt.Sprint(p.light.Port())
	gotwamp(t.Context(), nil, nil, "ping", "--direct", "--light", "-r", port, "-c", "2", "-i", "10ms", "-L", "100ms", "127.0.0.1")
	gotwamp(t.Context(), nil, nil, "ping", "--direct", "-6", "127.0.0.1")
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	gotwamp(ctx, nil, nil, "ping", "--direct", "--light", "-r", port, "-c", "1000", "-i", "10ms", "127.0.0.1")
	deadline := time.Now().Add(5 * time.Second)
	for runs := runGoroutines(); len(runs) > 0; runs = runGoroutines() {
		if time.Now().After(deadline) {
			t.Fatalf("%d goroutines left:\n%s", len(runs), strings.Join(runs, "\n\n"))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestDirectFlags: the flags of the two ways of measuring exclude each
// other, and a run in a security mode needs a key from a private file.
func TestDirectFlags(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, mode os.FileMode, body string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
		// Set the exact permissions even under a restrictive umask.
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		return path
	}
	good, open, bad := write("good", 0o600, "alice 00ff\n"), write("open", 0o644, "alice 00ff\n"), write("bad", 0o600, "alice\n")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--direct", "--socket", "/x"}, "--socket is about gotwampd"},
		{[]string{"--direct", "--server", "h:1", "--tls-ca", "a", "--tls-cert", "b", "--tls-key", "c"}, "--server is about gotwampd"},
		{[]string{"--direct", "--tls-ca", "a"}, "--tls-ca is about gotwampd"},
		{[]string{"--direct", "--rpc-timeout", "1s"}, "--rpc-timeout is about gotwampd"},
		{[]string{"--direct", "--timestamping", "hardware"}, "needs gotwampd"},
		{[]string{"--direct", "--timestamping", "sundial"}, `"sundial" is not auto`},
		{[]string{"--timestamping", "kernel"}, "applies to --direct only"},
		{[]string{"--tai-offset", "37s"}, "applies to --direct only"},
		{[]string{"--direct", "--tai-offset", "1.5s"}, "--tai-offset"},
		{[]string{"--keys-file", good}, "applies to --direct only"},
		{[]string{"--direct", "--security", "auth", "--key-id", "alice"}, "needs --keys-file"},
		{[]string{"--direct", "--security", "auth", "--key-id", "alice", "--keys-file", open}, "readable by its owner only"},
		{[]string{"--direct", "--security", "auth", "--key-id", "alice", "--keys-file", bad}, "line 1"},
		{[]string{"--direct", "--security", "auth", "--key-id", "alice", "--keys-file", filepath.Join(dir, "none")}, "no such file"},
		{[]string{"--direct", "--security", "auth", "--key-id", "bob", "--keys-file", good}, `--key-id "bob" is not in`},
		{[]string{"--direct", "--light", "--security", "auth"}, "applies to TWAMP-Control"},
	} {
		if o := gotwamp(t.Context(), nil, nil, append([]string{"ping", "x"}, tc.args...)...); o.code != ExitUsage || !strings.Contains(o.stderr, tc.want) || o.stdout != "" {
			t.Errorf("%v: %+v, want exit %d with %q", tc.args, o, ExitUsage, tc.want)
		}
	}
}

// TestDirectMaxPBKDF2Count: --max-pbkdf2-count reaches a direct run (RFC 5357
// §6). The peer sends a Count of 2048.
func TestDirectMaxPBKDF2Count(t *testing.T) {
	p := startPeer(t, nil)
	for limit, want := range map[string]int{"1024": ExitProtocol, "2048": ExitOK} {
		o := gotwamp(t.Context(), nil, nil, "ping", "--direct", "-c", "1", "-p", fmt.Sprint(p.control.Port()), "--max-pbkdf2-count", limit, "127.0.0.1")
		if o.code != want || strings.Contains(o.stdout, "greeting count too large: 2048 > 1024") != (want == ExitProtocol) {
			t.Errorf("limit %s: %+v, want exit %d", limit, o, want)
		}
	}
	o := gotwamp(t.Context(), nil, nil, "ping", "--direct", "--max-pbkdf2-count", "4194305", "127.0.0.1")
	if o.code != ExitUsage || !strings.Contains(o.stderr, "max_pbkdf2_count: 4194305 is out of range") {
		t.Errorf("limit 4194305: %+v", o)
	}
}

// TestDirectIgnoresDaemonEnvironment: where gotwampd is does not matter to a
// direct run, even when the settings are incomplete.
func TestDirectIgnoresDaemonEnvironment(t *testing.T) {
	p := startPeer(t, nil)
	env := map[string]string{"GOTWAMP_SOCKET": "/none", "GOTWAMP_SERVER": "gotwampd.example:9443"}
	o := gotwamp(t.Context(), nil, env, "ping", "--direct", "--light", "-r", fmt.Sprint(p.light.Port()), "-c", "1", "-L", "300ms", "127.0.0.1")
	if o.code != ExitOK || o.stderr != "" {
		t.Errorf("%+v", o)
	}
}

// TestDirectTimestamping: --timestamping picks the mode the summary reports.
func TestDirectTimestamping(t *testing.T) {
	p := startPeer(t, nil)
	o := gotwamp(t.Context(), nil, nil, "ping", "--direct", "--timestamping", "userspace", "--light", "-r", fmt.Sprint(p.light.Port()),
		"-c", "1", "-L", "300ms", "127.0.0.1")
	if o.code != ExitOK || !strings.Contains(o.stdout, "timestamps: userspace (sender)") {
		t.Errorf("%+v", o)
	}
}

// TestDirectIPv6: Light and Full over IPv6, as through gotwampd.
func TestDirectIPv6(t *testing.T) {
	if c, err := net.ListenUDP("udp6", &net.UDPAddr{IP: net.IPv6loopback}); err != nil {
		skipWithoutIPv6(t, err)
	} else {
		_ = c.Close()
	}
	p := startPeer(t, func(c *config.Config) {
		c.Reflector.Control.Listen = []string{"[::1]:0"}
		c.Reflector.Light.Listeners = []config.LightListener{{Listen: "[::1]:0"}}
	})
	for _, args := range [][]string{
		{"--light", "-r", fmt.Sprint(p.light.Port())},
		{"-6", "-p", fmt.Sprint(p.control.Port())},
	} {
		args = append([]string{"ping", "-c", "3", "-i", "10ms", "-L", "300ms", "::1"}, args...)
		direct := gotwamp(t.Context(), nil, nil, append(slices.Clone(args), "--direct")...)
		through := gotwamp(t.Context(), nil, nil, append(slices.Clone(args), "--socket", p.socket)...)
		if direct.code != ExitOK || direct.shape(t) != through.shape(t) {
			t.Errorf("--direct: %+v\nthrough gotwampd: %+v", direct, through)
		}
	}
}

// skipWithoutIPv6 skips the test on a host that lacks the IPv6 it needs, as
// err says. With GOTWAMP_REQUIRE_IPV6 set, as in CI, it fails the test
// instead: a skip is easy to miss, and would leave IPv6 untested.
func skipWithoutIPv6(t *testing.T, err error) {
	t.Helper()
	if os.Getenv("GOTWAMP_REQUIRE_IPV6") != "" {
		t.Fatalf("GOTWAMP_REQUIRE_IPV6 is set, but this host lacks the IPv6 the test needs: %v", err)
	}
	t.Skipf("this host lacks the IPv6 the test needs: %v", err)
}
