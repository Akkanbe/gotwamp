package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// openSockets lists the sockets of this process.
//
//declscope:shared // the test of the local checks counts them too
func openSockets(t *testing.T) []string {
	t.Helper()
	fds, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Skipf("the open sockets are not known here: %v", err)
	}
	var sockets []string
	for _, fd := range fds {
		if to, err := os.Readlink(filepath.Join("/proc/self/fd", fd.Name())); err == nil && strings.HasPrefix(to, "socket:") {
			sockets = append(sockets, to)
		}
	}
	return sockets
}

// ownGoroutines returns the stacks of the goroutines, other than the caller's,
// that run code of gotwamp.
func ownGoroutines() []string {
	b := make([]byte, 4<<20)
	all := strings.Split(string(b[:runtime.Stack(b, true)]), "\n\n")
	return slices.DeleteFunc(all[1:], func(g string) bool { return !strings.Contains(g, "gotwamp/internal/") })
}

// TestSelftest: the self-test passes on this host, whatever its timestamps,
// and leaves no socket and no goroutine, also when it is interrupted.
func TestSelftest(t *testing.T) {
	sockets, goroutines := openSockets(t), len(ownGoroutines())
	o := gotwamp(t.Context(), nil, nil, "selftest")
	for _, want := range []string{
		"reflector ", "full.control_connection ", "full.session_request ", "full.test_packets ", "full.replies ", "full.kernel_timestamps ",
		"light.test_packets ", "light.replies ", "light.kernel_timestamps ", "\nselftest passed",
	} {
		if !strings.Contains(o.stdout, want) {
			t.Errorf("no %q in\n%s", want, o.stdout)
		}
	}
	if o.code != ExitOK || o.stderr != "" || strings.Contains(o.stdout, "failed") || strings.Contains(o.stdout, "not_checked") {
		t.Errorf("%+v", o)
	}

	for _, format := range []string{"json", "jsonl"} {
		o := gotwamp(t.Context(), nil, nil, "selftest", "--output", format)
		var rep struct {
			Passed bool
			Checks []check
			Probes []struct {
				Mode      string
				LastStage string `json:"last_stage"`
				Summary   struct{ Received int }
				Remote    struct{ Address string }
			}
		}
		if err := json.Unmarshal([]byte(o.stdout), &rep); err != nil {
			t.Fatalf("%v in %s", err, o.stdout)
		}
		if o.code != ExitOK || !rep.Passed || len(rep.Checks) != 9 || len(rep.Probes) != 2 || (strings.Count(o.stdout, "\n") == 1) != (format == "jsonl") {
			t.Fatalf("%s: %+v", format, o)
		}
		for i, mode := range []string{"full", "light"} {
			if p := rep.Probes[i]; p.Mode != mode || p.LastStage != "replies" || p.Summary.Received == 0 || p.Remote.Address != "127.0.0.1" && p.Remote.Address != "::1" {
				t.Errorf("%s: probe %+v", format, p)
			}
		}
	}

	interrupts := make(chan struct{}, 1)
	time.AfterFunc(30*time.Millisecond, func() { interrupts <- struct{}{} })
	if o := gotwamp(t.Context(), interrupts, nil, "selftest"); o.code != ExitInterrupted || o.stdout != "" {
		t.Errorf("interrupted: %+v", o)
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		left, running := slices.DeleteFunc(openSockets(t), func(s string) bool { return slices.Contains(sockets, s) }), ownGoroutines()
		if len(left) == 0 && len(running) <= goroutines {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("sockets left: %v; %d goroutines were running, now %d:\n%s", left, goroutines, len(running), strings.Join(running, "\n\n"))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestSelftestChecks: the first step that did not succeed fails, those after
// it are not checked, and what still measures only warns.
func TestSelftestChecks(t *testing.T) {
	const full, light = gotwampv1.Mode_MODE_FULL, gotwampv1.Mode_MODE_LIGHT
	begun := &gotwampv1.RunStarted{}
	kernel := &gotwampv1.ClockInfo{TimestampingMode: gotwampv1.TimestampingMode_TIMESTAMPING_MODE_KERNEL, TxTimestamps: true}
	fail := func(s gotwampv1.RunStage) *gotwampv1.RunError { return &gotwampv1.RunError{Stage: s, Message: "m"} }
	for _, tc := range []struct {
		name string
		p    *probe
		want string
		text string
	}{
		{"all", &probe{mode: full, started: begun, summary: &gotwampv1.RunSummary{Sent: 5, Received: 5, Clock: kernel}}, "ok ok ok ok ok", "5 of 5"},
		{"setup", &probe{mode: full, runErr: fail(gotwampv1.RunStage_RUN_STAGE_SETUP)}, "failed not_checked not_checked not_checked not_checked", "setup: m"},
		{"request", &probe{mode: full, runErr: fail(gotwampv1.RunStage_RUN_STAGE_REQUEST)}, "ok failed not_checked not_checked not_checked", "request: m"},
		{"invalid", &probe{mode: full, started: begun, summary: &gotwampv1.RunSummary{Sent: 5, Received: 5, Invalid: true}, runErr: fail(gotwampv1.RunStage_RUN_STAGE_STOP)}, "failed not_checked not_checked not_checked not_checked", "stop: m"},
		{"socket", &probe{mode: light, runErr: fail(gotwampv1.RunStage_RUN_STAGE_TEST)}, "failed not_checked not_checked", "test: m"},
		{"silence", &probe{mode: light, summary: &gotwampv1.RunSummary{Sent: 5}}, "ok failed not_checked", "none of 5 packets was answered"},
		{"discards", &probe{mode: light, summary: &gotwampv1.RunSummary{Sent: 5, RepliesDiscarded: &gotwampv1.RepliesDiscarded{Malformed: 5}}}, "ok failed not_checked", "discarded: 5 malformed"},
		{"loss", &probe{mode: light, summary: &gotwampv1.RunSummary{Sent: 5, Received: 4, Lost: 1, Clock: kernel}}, "ok warning ok", "4 of 5"},
		{"userspace", &probe{mode: light, summary: &gotwampv1.RunSummary{Sent: 5, Received: 5, Clock: &gotwampv1.ClockInfo{TimestampingMode: gotwampv1.TimestampingMode_TIMESTAMPING_MODE_USERSPACE}}}, "ok ok warning", "taken in userspace"},
		{"receive only", &probe{mode: light, summary: &gotwampv1.RunSummary{Sent: 5, Received: 5, Clock: &gotwampv1.ClockInfo{TimestampingMode: kernel.TimestampingMode}}}, "ok ok warning", "receive only"},
	} {
		var results []string
		var text strings.Builder
		for _, c := range selftestChecks(tc.p) {
			results = append(results, string(c.Result))
			text.WriteString(c.Detail + "\n")
		}
		if got := strings.Join(results, " "); got != tc.want || !strings.Contains(text.String(), tc.text) {
			t.Errorf("%s: %s, want %s, with %q in\n%s", tc.name, got, tc.want, tc.text, text.String())
		}
	}
}
