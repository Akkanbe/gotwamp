package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"
	"testing/synctest"
	"time"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// fakeRun is a run that delivers events, and then waits for its context when
// it hangs.
type fakeRun struct {
	ctx    context.Context
	events []*gotwampv1.TestEvent
	hangs  bool
	closed bool
}

func (f *fakeRun) recv() (*gotwampv1.TestEvent, error) {
	if len(f.events) > 0 {
		ev := f.events[0]
		f.events = f.events[1:]
		return ev, nil
	}
	if f.hangs {
		<-f.ctx.Done()
		return nil, exitf(ExitInterrupted, "")
	}
	return nil, io.EOF
}

func (f *fakeRun) stop()              {}
func (f *fakeRun) close()             { f.closed = true }
func (f *fakeRun) warnings() []string { return nil }

func (f *fakeRun) open(ctx context.Context, _ *gotwampv1.TestSpec) (eventSource, error) {
	f.ctx = ctx
	return f, nil
}

// TestProbeTimeLimit: a probe ends after its limit whatever it waits for, and
// is told from one the user interrupted.
func TestProbeTimeLimit(t *testing.T) {
	spec := probeSpec(gotwampv1.Mode_MODE_FULL, "192.0.2.1", time.Second)
	synctest.Test(t, func(t *testing.T) {
		run := &fakeRun{hangs: true, events: []*gotwampv1.TestEvent{{Event: &gotwampv1.TestEvent_Started{Started: &gotwampv1.RunStarted{}}}}}
		begin := time.Now()
		p := runProbe(t.Context(), run.open, spec)
		if took := time.Since(begin); took != probeLimit || !p.timedOut || p.err != nil || !run.closed {
			t.Errorf("ended after %v: %+v, closed %v", took, p, run.closed)
		}
		if p.lastStage() != stageRequest || p.exitCode() != ExitFailure || p.failure() != "the probe was ended after 15s" {
			t.Errorf("stage %s, exit %d, %q", p.lastStage(), p.exitCode(), p.failure())
		}
	})
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		run := &fakeRun{hangs: true}
		if p := runProbe(ctx, run.open, spec); p.timedOut || p.exitCode() != ExitInterrupted || !run.closed {
			t.Errorf("interrupted: %+v, exit %d, closed %v", p, p.exitCode(), run.closed)
		}
	})
}

// TestProbeStages: the last stage is one known to have succeeded, and the
// exit status that of a ping.
func TestProbeStages(t *testing.T) {
	const full, light = gotwampv1.Mode_MODE_FULL, gotwampv1.Mode_MODE_LIGHT
	begun := &gotwampv1.RunStarted{}
	fail := func(s gotwampv1.RunStage) *gotwampv1.RunError { return &gotwampv1.RunError{Stage: s, Message: "m"} }
	for _, tc := range []struct {
		name  string
		p     probe
		stage probeStage
		code  int
	}{
		{"connect", probe{mode: full, runErr: fail(gotwampv1.RunStage_RUN_STAGE_CONNECT)}, stageNone, ExitProtocol},
		{"greeting", probe{mode: full, runErr: fail(gotwampv1.RunStage_RUN_STAGE_GREETING)}, stageConnect, ExitProtocol},
		{"setup", probe{mode: full, runErr: fail(gotwampv1.RunStage_RUN_STAGE_SETUP)}, stageGreeting, ExitProtocol},
		{"test socket", probe{mode: full, runErr: fail(gotwampv1.RunStage_RUN_STAGE_TEST)}, stageSetup, ExitFailure},
		{"request", probe{mode: full, runErr: fail(gotwampv1.RunStage_RUN_STAGE_REQUEST)}, stageSetup, ExitProtocol},
		{"start", probe{mode: full, started: begun, runErr: fail(gotwampv1.RunStage_RUN_STAGE_START)}, stageRequest, ExitProtocol},
		{"stop", probe{mode: full, started: begun, runErr: fail(gotwampv1.RunStage_RUN_STAGE_STOP)}, stageStart, ExitProtocol},
		{"silence", probe{mode: full, started: begun, summary: &gotwampv1.RunSummary{Sent: 5}}, stageSent, ExitFailure},
		{"replies", probe{mode: full, started: begun, summary: &gotwampv1.RunSummary{Sent: 5, Received: 1}}, stageReplies, ExitOK},
		{"light socket", probe{mode: light, runErr: fail(gotwampv1.RunStage_RUN_STAGE_TEST)}, stageNone, ExitFailure},
		{"light started", probe{mode: light, started: begun}, stageNone, ExitFailure},
		{"light silence", probe{mode: light, summary: &gotwampv1.RunSummary{Sent: 5}}, stageSent, ExitFailure},
		{"no target", probe{mode: light, err: exitf(ExitUsage, "m")}, stageNone, ExitUsage},
		{"other", probe{mode: light, err: errors.New("m")}, stageNone, ExitFailure},
	} {
		if got, code := tc.p.lastStage(), tc.p.exitCode(); got != tc.stage || code != tc.code {
			t.Errorf("%s: %s, exit %d, want %s, exit %d", tc.name, got, code, tc.stage, tc.code)
		}
	}
}

// TestProbeJSON: a probe always has the same fields; what did not come is
// null.
func TestProbeJSON(t *testing.T) {
	b, err := json.Marshal(&probe{mode: gotwampv1.Mode_MODE_LIGHT, runErr: &gotwampv1.RunError{Message: "m"}})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"local", "remote", "summary"} {
		if v, ok := m[key]; !ok || v != nil {
			t.Errorf("%s = %v in %s", key, v, b)
		}
	}
	if m["mode"] != "light" || m["last_stage"] != "none" || m["error"].(map[string]any)["message"] != "m" || len(m["suggestions"].([]any)) != 0 {
		t.Errorf("probe %s", b)
	}
}
