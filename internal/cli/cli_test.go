package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

func TestStatus(t *testing.T) {
	h := newHarness(t)
	code, out, errs := h.run(t.Context(), "status")
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, errs)
	}
	for _, want := range []string{
		"gotwampd      v0.2.0 (commit abc1234, go1.26.7)", "uptime        1h30m0s", "roles         reflector",
		"timestamping  userspace", "clock         synchronized, max error 250µs (kernel)", "config        (built-in defaults)",
		"store         sqlite /var/lib/gotwamp/results.db (12 results written, 1 dropped, 0 failed)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}

	code, out, _ = h.run(t.Context(), "status", "--json")
	var v map[string]any
	if code != ExitOK || json.Unmarshal([]byte(out), &v) != nil || v["version"] != "v0.2.0" || v["timestamping_mode"] != "TIMESTAMPING_MODE_USERSPACE" {
		t.Errorf("--json: exit %d, %s", code, out)
	}
	if o, _ := v["otlp"].(map[string]any); o["endpoint"] != "collector:4317" || o["results_sent"] != "9" || o["last_error"] != "down" {
		t.Errorf("--json: otlp = %v", v["otlp"])
	}
	if _, ok := v["jsonl"]; ok {
		t.Error("--json shows an exporter that is off")
	}
	code, out, _ = h.run(t.Context(), "--output", "jsonl", "status")
	if code != ExitOK || strings.Count(out, "\n") != 1 {
		t.Errorf("jsonl: exit %d, %q", code, out)
	}
}

func TestUnavailable(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "nothing.sock")
	var errb bytes.Buffer
	code := Main(t.Context(), []string{"--socket", sock, "status", "--timeout", "2s"}, BuildInfo{}, Env{Stderr: &errb})
	if code != ExitUnavailable || !strings.Contains(errb.String(), "cannot connect to gotwampd at "+sock) {
		t.Errorf("exit %d: %s", code, errb.String())
	}
}

func TestSocketPaths(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	lis, err := net.Listen("unix", "d.sock")
	if err != nil {
		t.Fatal(err)
	}
	srv := grpc.NewServer()
	gotwampv1.RegisterDaemonServiceServer(srv, newFakeDaemon())
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	const special = "a%20b?#.sock"
	if err := os.Symlink("d.sock", special); err != nil {
		t.Fatal(err)
	}
	for _, sock := range []string{"d.sock", "./d.sock", filepath.Join(dir, "d.sock"), special, filepath.Join(dir, special)} {
		var out, errb bytes.Buffer
		code := Main(t.Context(), []string{"--socket", sock, "status", "--timeout", "5s"}, BuildInfo{},
			Env{Stdout: &out, Stderr: &errb, Getenv: func(string) string { return "" }})
		if code != ExitOK || !strings.Contains(out.String(), "uptime") {
			t.Errorf("--socket %s: exit %d: %s%s", sock, code, out.String(), errb.String())
		}
	}
}

func TestSocketFromEnvironment(t *testing.T) {
	var got string
	Main(t.Context(), []string{"status"}, BuildInfo{}, Env{
		Getenv: func(k string) string {
			if k == "GOTWAMP_SOCKET" {
				return "/tmp/from-env.sock"
			}
			return ""
		},
		Dial: func(s string) (*grpc.ClientConn, error) {
			got = s
			return nil, exitf(ExitUnavailable, "no")
		},
	})
	if got != "/tmp/from-env.sock" {
		t.Errorf("dialed %q", got)
	}
}

func TestVersionAndUsage(t *testing.T) {
	h := newHarness(t)
	if code, out, _ := h.run(t.Context(), "version"); code != ExitOK || !strings.HasPrefix(out, "gotwamp v0.2.0 (commit abc1234, go") {
		t.Errorf("version: %d %q", code, out)
	}
	if code, out, _ := h.run(t.Context(), "--version"); code != ExitOK || !strings.HasPrefix(out, "gotwamp v0.2.0") {
		t.Errorf("--version: %d %q", code, out)
	}
	if code, out, _ := h.run(t.Context(), "version", "--json"); code != ExitOK || !strings.Contains(out, `"commit": "abc1234"`) {
		t.Errorf("version --json: %d %q", code, out)
	}
	if code, out, _ := h.run(t.Context(), "version", "--output", "jsonl"); code != ExitOK || strings.Count(out, "\n") != 1 {
		t.Errorf("version jsonl: %d %q", code, out)
	}
	if code := Main(t.Context(), []string{"version"}, BuildInfo{}, Env{}); code != ExitOK {
		t.Errorf("version with an empty Env: %d", code)
	}
	// Without linked values, the JSON shows what the table shows.
	var out bytes.Buffer
	if code := Main(t.Context(), []string{"version", "--json"}, BuildInfo{}, Env{Stdout: &out}); code != ExitOK ||
		!strings.Contains(out.String(), `"version": "dev"`) || !strings.Contains(out.String(), `"commit": "unknown"`) {
		t.Errorf("version --json without build info: %d %q", code, out.String())
	}
	for _, args := range [][]string{{"frobnicate"}, {"status", "extra"}, {"--output", "xml", "status"}, {"ping"}, {"status", "--bogus"}} {
		if code, _, _ := h.run(t.Context(), args...); code != ExitUsage {
			t.Errorf("%v: exit %d, want %d", args, code, ExitUsage)
		}
	}
}

// TestUnknownSubcommand: a mistyped subcommand is an error, as an unknown
// command is, with nothing on stdout; a command that only groups others prints
// its help without one.
func TestUnknownSubcommand(t *testing.T) {
	h := newHarness(t)
	for _, group := range []string{"session", "config", "profile", "reflector"} {
		for _, args := range [][]string{{group, "frob"}, {"--json", group, "frob", "x"}} {
			if code, out, errs := h.run(t.Context(), args...); code != ExitUsage || out != "" ||
				errs != "gotwamp: unknown command \"frob\" for \"gotwamp "+group+"\" (its commands: gotwamp "+group+" --help)\n" {
				t.Errorf("%v: exit %d, %q\n%s", args, code, errs, out)
			}
		}
		for _, args := range [][]string{{group}, {group, "--help"}, {group, "frob", "--help"}, {"help", group}} {
			if code, out, errs := h.run(t.Context(), args...); code != ExitOK || errs != "" || !strings.Contains(out, "Available Commands:") {
				t.Errorf("%v: exit %d, %q\n%s", args, code, errs, out)
			}
		}
	}
}

// fullDisk is an output that fails.
type fullDisk struct{}

var errFullDisk = errors.New("no space left on device")

func (fullDisk) Write([]byte) (int, error) { return 0, errFullDisk }

// TestOutputFails: a result that cannot be written is a failure, not a usage
// error, whatever command had it.
func TestOutputFails(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.fake.events = scriptedRun()
	h.fake.watch = scriptedRun()
	file := filepath.Join(t.TempDir(), "gotwampd.yaml")
	if err := os.WriteFile(file, []byte("sender: {defaults: {padding: 1500}}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"version"},
		{"status"},
		{"capabilities"},
		{"config", "validate", "-f", file},
		{"config", "resolve", "-f", file},
		{"config", "schema"},
		{"config", "reload"},
		{"profile", "list"},
		{"profile", "show", "junos"},
		{"ping", "192.0.2.10"},
		{"session", "list"},
		{"session", "show", "tokyo"},
		{"session", "stop", "tokyo"},
		{"session", "remove", "tokyo"},
		{"stats", "tokyo"},
		{"watch"},
		{"reflector", "status"},
		{"reflector", "sessions"},
	} {
		for _, output := range outputFormats {
			code, errs := h.runOutput(t.Context(), fullDisk{}, append([]string{"--output", output}, args...)...)
			if code != ExitFailure || !strings.Contains(errs, errFullDisk.Error()) {
				t.Errorf("%v --output %s: exit %d, %s", args, output, code, errs)
			}
		}
	}
}

// TestRPCErrorMessages: failures gotwampd explains are shown in its words,
// without the gRPC code's name, and a timeout names the flag to raise.
func TestRPCErrorMessages(t *testing.T) {
	g := &globals{socket: "/run/x.sock", timeout: 3 * time.Second}
	cases := []struct {
		err  error
		code int
		want string
	}{
		{status.Error(codes.NotFound, `no session "x"`), ExitFailure, `no session "x"`},
		{status.Error(codes.FailedPrecondition, "the sender role is disabled"), ExitFailure, "the sender role is disabled"},
		{status.Error(codes.Aborted, "gotwampd is shutting down"), ExitFailure, "gotwampd is shutting down"},
		{status.Error(codes.DeadlineExceeded, "context deadline exceeded"), ExitFailure, "gotwampd did not answer within --rpc-timeout 3s: context deadline exceeded"},
		{status.Error(codes.Internal, "boom"), ExitFailure, "Internal: boom"},
		{status.Error(codes.InvalidArgument, "count 0"), ExitUsage, "count 0"},
		{status.Error(codes.Unavailable, "refused"), ExitUnavailable, "cannot connect to gotwampd at /run/x.sock: refused"},
	}
	for _, tc := range cases {
		var ee *exitError
		if err := g.rpcError(tc.err); !errors.As(err, &ee) || ee.code != tc.code || err.Error() != tc.want {
			t.Errorf("rpcError(%v) = %v (exit %v), want %q (exit %d)", tc.err, err, ee, tc.want, tc.code)
		}
	}
}

func TestBuiltinOutputFails(t *testing.T) {
	h := newHarness(t)
	for _, args := range [][]string{{"--version"}, {"--help"}, {"ping", "--help"}, {"help", "ping"}, {"config"}} {
		code, errs := h.runOutput(t.Context(), fullDisk{}, args...)
		if code != ExitFailure || !strings.Contains(errs, errFullDisk.Error()) {
			t.Errorf("%v: exit %d, stderr %q", args, code, errs)
		}
	}
}

// TestGlobalFlagRefusals: --json does not win over another --output, and an RPC
// timeout is positive.
func TestGlobalFlagRefusals(t *testing.T) {
	h := newHarness(t)
	for _, tc := range []struct {
		args []string
		code int
		errs string
	}{
		{[]string{"status", "--json", "--output", "jsonl"}, ExitUsage, "excludes --output jsonl"},
		{[]string{"status", "--json", "--output", "table"}, ExitUsage, "excludes --output table"},
		{[]string{"status", "--json", "--output", "json"}, ExitOK, ""},
		{[]string{"status", "--json=false", "--output", "jsonl"}, ExitOK, ""},
		{[]string{"status", "--rpc-timeout", "-5s"}, ExitUsage, "--rpc-timeout -5s leaves gotwampd no time to answer: give a positive duration"},
		{[]string{"status", "--timeout", "-5s"}, ExitUsage, "--timeout -5s leaves gotwampd no time"},
		{[]string{"ping", "192.0.2.10", "--rpc-timeout", "-1ns"}, ExitUsage, "--rpc-timeout -1ns leaves gotwampd no time"},
		{[]string{"status", "--rpc-timeout", "5s"}, ExitOK, ""},
		{[]string{"status", "--rpc-timeout", "0"}, ExitUsage, "--rpc-timeout 0s leaves gotwampd no time to answer: give a positive duration"},
		{[]string{"status", "--timeout", "0s"}, ExitUsage, "--timeout 0s leaves gotwampd no time"},
		{[]string{"stats", "tokyo", "--timeout", "0"}, ExitUsage, "--timeout 0s leaves gotwampd no time"},
		{[]string{"watch", "--rpc-timeout", "0"}, ExitUsage, "--rpc-timeout 0s leaves gotwampd no time"},
		{[]string{"ping", "192.0.2.10", "--rpc-timeout", "0"}, ExitUsage, "--rpc-timeout 0s leaves gotwampd no time"},
		{[]string{"status", "--rpc-timeout", "1m"}, ExitOK, ""},
		{[]string{"status", "--rpc-timeout", "8760h"}, ExitOK, ""},
		{[]string{"status", "--rpc-timeout", "1000000h"}, ExitUsage, "--rpc-timeout 1000000h0m0s is too long: give at most 8760h"},
	} {
		if code, _, errs := h.run(t.Context(), tc.args...); code != tc.code || !strings.Contains(errs, tc.errs) || tc.errs == "" && errs != "" {
			t.Errorf("%v: exit %d, want %d: %s", tc.args, code, tc.code, errs)
		}
	}
	// The --timeout of ping is the loss timeout, which gotwampd judges.
	h.fake.events = scriptedRun()
	if code, _, errs := h.run(t.Context(), "ping", "--timeout", "0", "192.0.2.10"); code != ExitOK || h.fake.lastSpec().Timeout == nil {
		t.Errorf("ping --timeout 0: exit %d: %s", code, errs)
	}
}

// BenchmarkPrintProto is the JSON output of a large answer.
func BenchmarkPrintProto(b *testing.B) {
	for name, text := range benchmarkTexts {
		m := largeStats(2000, text)
		g := &globals{output: "json", env: Env{Stdout: io.Discard}}
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if err := g.printProto(m); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// Each individual RPC succeeds within its timeout. A cycle would otherwise
// keep appending the same data indefinitely. End the fixture after four calls.
func TestPageCycle(t *testing.T) {
	for _, args := range [][]string{{"session", "list"}, {"reflector", "sessions", "--limit", "0"}, {"stats", "tokyo"}} {
		var calls atomic.Int32
		h := newHarness(t, grpc.UnaryInterceptor(func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handle grpc.UnaryHandler) (any, error) {
			reply, err := handle(ctx, req)
			if err != nil {
				return nil, err
			}
			n := calls.Add(1)
			if n > 3 {
				return reply, nil
			}
			token := "a"
			if n == 2 {
				token = "b"
			}
			switch r := reply.(type) {
			case *gotwampv1.ListSessionsResponse:
				r.NextPageToken = token
			case *gotwampv1.ListReflectorSessionsResponse:
				r.NextPageToken = token
			case *gotwampv1.GetSessionStatsResponse:
				r.NextPageToken = &token
			}
			return reply, nil
		}))
		code, out, errs := h.run(t.Context(), args...)
		if code != ExitFailure || out != "" || !strings.Contains(errs, "repeated page token") || calls.Load() != 3 {
			t.Errorf("%v: exit %d after %d calls, %d output bytes, stderr %q", args, code, calls.Load(), len(out), errs)
		}
	}
}
