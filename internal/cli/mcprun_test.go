package cli

import (
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// newRunHarness has a gotwampd that takes delegated tests of the length d.
func newRunHarness(t *testing.T, d time.Duration) *harness {
	t.Helper()
	h := newHarness(t)
	h.fake.access = &gotwampv1.ClientAccess{Level: gotwampv1.AccessLevel_ACCESS_LEVEL_DELEGATED}
	h.fake.resolve = func(spec *gotwampv1.TestSpec) *gotwampv1.ResolveTestResponse {
		return &gotwampv1.ResolveTestResponse{Spec: &gotwampv1.TestSpec{Target: spec.GetTarget(), Count: new(uint32(1)), Interval: durationpb.New(d)}}
	}
	return h
}

func (h *harness) runTest(t *testing.T, args string) mcpAnswer {
	t.Helper()
	return callMCP(t, func(input io.Reader) (int, string, string) {
		return h.runInput(t.Context(), input, "mcp", "--allow-tests")
	}, "run_test", args)
}

func summaryEvent(s *gotwampv1.RunSummary) *gotwampv1.TestEvent {
	return &gotwampv1.TestEvent{RunId: "R1", Event: &gotwampv1.TestEvent_Summary{Summary: s}}
}

func comparisonEvent(aborted bool) *gotwampv1.TestEvent {
	return &gotwampv1.TestEvent{RunId: "R1", Event: &gotwampv1.TestEvent_Comparison{Comparison: &gotwampv1.ComparisonSummary{Sent: 4, Aborted: aborted}}}
}

// TestMCPRunTest: the answer is the summary, with a note when the test ended
// early, or the reason why there is none.
func TestMCPRunTest(t *testing.T) {
	started := &gotwampv1.TestEvent{RunId: "R1", Event: &gotwampv1.TestEvent_Started{Started: &gotwampv1.RunStarted{Spec: &gotwampv1.TestSpec{Count: new(uint32(2))}}}}
	failure := &gotwampv1.TestEvent{RunId: "R1", Event: &gotwampv1.TestEvent_Error{Error: &gotwampv1.RunError{Stage: gotwampv1.RunStage_RUN_STAGE_CONNECT, Message: "connection refused"}}}
	for _, tt := range []struct {
		name   string
		events []*gotwampv1.TestEvent
		err    string // start of the tool's error
		notes  string // part of the notes
		member string // a member of the result
	}{
		{"completed", []*gotwampv1.TestEvent{started, summaryEvent(&gotwampv1.RunSummary{Sent: 2})}, "", "", "summary"},
		{"aborted", []*gotwampv1.TestEvent{started, summaryEvent(&gotwampv1.RunSummary{Sent: 1, Aborted: true})}, "", "stopped early", "summary"},
		{"failed late", []*gotwampv1.TestEvent{started, summaryEvent(&gotwampv1.RunSummary{Sent: 1}), failure}, "", "The test failed", "error"},
		{"a comparison", []*gotwampv1.TestEvent{started, started, comparisonEvent(false)}, "", "", "comparison"},
		{"an aborted comparison", []*gotwampv1.TestEvent{started, started, comparisonEvent(true)}, "", "stopped early", "comparison"},
		{"a comparison with a row that failed", []*gotwampv1.TestEvent{started, started, comparisonEvent(true), failure}, "", "The test failed", "error"},
		{"failed", []*gotwampv1.TestEvent{failure}, "the test failed (RUN_STAGE_CONNECT,", "", ""},
		{"nothing", nil, "the test was stopped before it had results", "", ""},
	} {
		h := newRunHarness(t, time.Second)
		h.fake.events = tt.events
		a := h.runTest(t, `{"target":"192.0.2.1"}`)
		if tt.err != "" {
			if !a.IsError || !strings.HasPrefix(a.Content[0].Text, tt.err) {
				t.Errorf("%s: %+v", tt.name, a)
			}
			continue
		}
		if a.IsError || a.Structured["run_id"] != "R1" || a.Structured[tt.member] == nil || (tt.notes == "") != (a.notes() == "") || !strings.Contains(a.notes(), tt.notes) {
			t.Errorf("%s: %+v", tt.name, a)
		}
		if _, ok := a.Structured["summary"]; ok == strings.Contains(tt.name, "comparison") {
			t.Errorf("%s: %+v", tt.name, a)
		}
	}
}

// TestMCPRunTestWarnings: the answer has what ResolveTest warns of, and no
// member for it when there is nothing.
func TestMCPRunTestWarnings(t *testing.T) {
	h := newRunHarness(t, time.Second)
	h.fake.events = []*gotwampv1.TestEvent{summaryEvent(&gotwampv1.RunSummary{Sent: 1})}
	if a := h.runTest(t, `{"target":"192.0.2.1"}`); a.IsError || a.Structured["warnings"] != nil {
		t.Errorf("without warnings: %+v", a)
	}
	resolve := h.fake.resolve
	h.fake.resolve = func(spec *gotwampv1.TestSpec) *gotwampv1.ResolveTestResponse {
		resp := resolve(spec)
		resp.Warnings = []string{"key_id has no effect"}
		return resp
	}
	if a := h.runTest(t, `{"target":"192.0.2.1","key_id":"alice"}`); a.IsError || fmt.Sprint(a.Structured["warnings"]) != "[key_id has no effect]" {
		t.Errorf("with a warning: %+v", a)
	}
}

// TestMCPRunTestRefused: a test that gotwampd refuses gives its reason; one
// that this command must not ask for never gets there.
func TestMCPRunTestRefused(t *testing.T) {
	h := newRunHarness(t, time.Second)
	h.fake.runErr = status.Error(codes.PermissionDenied, "51 packets are more than (daemon.delegation.max_packets)")
	if a := h.runTest(t, `{"target":"192.0.2.1"}`); !a.IsError || !strings.Contains(a.Content[0].Text, "daemon.delegation.max_packets") {
		t.Errorf("refused by gotwampd: %+v", a)
	}

	for _, tt := range []struct {
		name   string
		change func(*fakeDaemon)
		args   string
		want   string
	}{
		{"no target", func(*fakeDaemon) {}, `{}`, `"target" is required`},
		{"unknown argument", func(*fakeDaemon) {}, `{"target":"192.0.2.1","force":true}`, "unknown field"},
		{"an old gotwampd", func(f *fakeDaemon) { f.access = nil }, `{"target":"192.0.2.1"}`, "too old"},
		{"no ResolveTest RPC", func(f *fakeDaemon) { f.resolve = nil }, `{"target":"192.0.2.1","dont_fragment":true}`, "ResolveTest"},
		{"no resolved spec", func(f *fakeDaemon) {
			f.resolve = func(*gotwampv1.TestSpec) *gotwampv1.ResolveTestResponse { return &gotwampv1.ResolveTestResponse{} }
		}, `{"target":"192.0.2.1","dont_fragment":true}`, "ResolveTest"},
		// It cannot be, but such an answer would mean that nothing is bounded.
		{"full access", func(f *fakeDaemon) { f.access.Level = gotwampv1.AccessLevel_ACCESS_LEVEL_FULL }, `{"target":"192.0.2.1"}`, "too old"},
		// The harness resolves a test without compare.
		{"a gotwampd without comparisons", func(*fakeDaemon) {}, `{"target":"192.0.2.1","compare":{"dimension":"COMPARISON_DIMENSION_DSCP","values":[0,46]}}`, "too old for compare"},
		{"a gotwampd without dont_fragment", func(f *fakeDaemon) {
			f.resolve = func(*gotwampv1.TestSpec) *gotwampv1.ResolveTestResponse {
				return &gotwampv1.ResolveTestResponse{Spec: &gotwampv1.TestSpec{}}
			}
		}, `{"target":"192.0.2.1","dont_fragment":true}`, "too old for dont_fragment"},
		{"read-only", func(f *fakeDaemon) { f.access.Level = gotwampv1.AccessLevel_ACCESS_LEVEL_READ_ONLY }, `{"target":"192.0.2.1"}`, "read_only_names"},
	} {
		h := newRunHarness(t, time.Second)
		tt.change(h.fake)
		if a := h.runTest(t, tt.args); !a.IsError || !strings.Contains(a.Content[0].Text, tt.want) || h.fake.lastSpec() != nil {
			t.Errorf("%s: %+v, gotwampd got %v", tt.name, a, h.fake.lastSpec())
		}
	}
	h = newRunHarness(t, mcpRunMax+time.Second)
	if a := h.runTest(t, `{"target":"192.0.2.1"}`); !a.IsError || !strings.Contains(a.Content[0].Text, "the test can take 5m1s, and a call at most 5m0s") || h.fake.lastSpec() != nil {
		t.Errorf("too long: %+v", a)
	}
}

// TestMCPRunTestControlTimeout: the call leaves the server of a Full test its
// control timeout for each answer, as ping does, so that gotwampd can say what
// did not come. A gotwampd that hangs ends it all the same.
func TestMCPRunTestControlTimeout(t *testing.T) {
	for _, tt := range []struct {
		name  string
		mode  gotwampv1.Mode
		pause time.Duration
		want  string
	}{
		{"a silent server", gotwampv1.Mode_MODE_FULL, 4 * time.Minute, "the test failed (RUN_STAGE_CONNECT, RUN_ERROR_REASON_CONTROL_TIMEOUT)"},
		{"a gotwampd that hangs", gotwampv1.Mode_MODE_FULL, time.Hour, "the test did not end within 6m31s"},
		{"a Light test", gotwampv1.Mode_MODE_LIGHT, 4 * time.Minute, "the test did not end within 1m31s"},
	} {
		synctest.Test(t, func(t *testing.T) {
			h := newRunHarness(t, time.Second)
			resolve := h.fake.resolve
			h.fake.resolve = func(spec *gotwampv1.TestSpec) *gotwampv1.ResolveTestResponse {
				resp := resolve(spec)
				resp.Spec.Mode, resp.Spec.ControlTimeout = tt.mode, durationpb.New(time.Minute)
				return resp
			}
			h.fake.events = []*gotwampv1.TestEvent{{RunId: "R1"}, {Event: &gotwampv1.TestEvent_Error{Error: &gotwampv1.RunError{
				Stage: gotwampv1.RunStage_RUN_STAGE_CONNECT, Reason: gotwampv1.RunErrorReason_RUN_ERROR_REASON_CONTROL_TIMEOUT,
			}}}}
			h.fake.pause = tt.pause
			more, end := io.Pipe() // the end of the input would cancel the call
			time.AfterFunc(2*time.Hour, func() { _ = end.Close() })
			a := callMCP(t, func(input io.Reader) (int, string, string) {
				return h.runInput(t.Context(), io.MultiReader(input, strings.NewReader("\n"), more), "mcp", "--allow-tests")
			}, "run_test", `{"target":"192.0.2.1"}`)
			if !a.IsError || !strings.HasPrefix(a.Content[0].Text, tt.want) {
				t.Errorf("%s: %+v", tt.name, a)
			}
		})
	}
}

// TestMCPToolsByFlag: without --allow-tests there is no tool that acts, and
// the texts say what the tools can do.
func TestMCPToolsByFlag(t *testing.T) {
	for _, allow := range []bool{false, true} {
		h := &mcpHost{globals: &globals{}, allowTests: allow}
		active := 0
		for _, tool := range mcpTools(h) {
			if tool.Active {
				active++
			}
			if strings.Contains(tool.Description, "run_test") && !allow {
				t.Errorf("%s names run_test, which is not there", tool.Name)
			}
		}
		if (active == 1) != allow || strings.Contains(mcpInstructions(h), "run_test") != allow {
			t.Errorf("allow-tests %v: %d active tools", allow, active)
		}
	}
}
