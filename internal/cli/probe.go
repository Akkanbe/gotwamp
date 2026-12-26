package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// probePackets is how many packets a probe sends (SPEC §10.7).
//
//declscope:shared // the help of the doctor names it
const probePackets = 5

// The time limits of a probe (SPEC §10.7).
const (
	probeControlTimeout = 5 * time.Second
	// probeLimit ends a probe whatever it is waiting for.
	probeLimit = 15 * time.Second
)

// probeStage is how far a probe came: the last step known to have succeeded.
// The values are part of the output.
type probeStage string

// The stages, in their order. Light goes from none to packets_sent. Those of
// the control connection have the names of the stages of a run error.
//
//declscope:shared // selftest.go and the files of the doctor read them
const (
	stageNone     probeStage = "none"
	stageConnect  probeStage = "connect"
	stageGreeting probeStage = "greeting"
	stageSetup    probeStage = "setup"
	//declscope:private
	stageRequest probeStage = "request"
	//declscope:private
	stageStart probeStage = "start"
	// stageSent tells that test packets were sent, not that any arrived.
	stageSent    probeStage = "packets_sent"
	stageReplies probeStage = "replies"
)

// probe is a short measurement and what is known of it.
//
//declscope:shared // selftest.go and the files of the doctor read them
type probe struct {
	mode gotwampv1.Mode
	// spec is the request; the one with the defaults is in started and summary.
	spec *gotwampv1.TestSpec
	// started, summary and runErr are the events of the run; nil when they did
	// not come.
	//
	//declscope:shared(test) // the tests of the reports make probes
	started *gotwampv1.RunStarted
	summary *gotwampv1.RunSummary
	runErr  *gotwampv1.RunError
	// err is why there was no run, such as a name that does not resolve. It
	// carries the exit status.
	err error
	// timedOut tells that the probe was ended after probeLimit.
	timedOut bool
	// suggestions are what may be done about the outcome.
	suggestions []string
}

// probeSpec returns the request of a probe: a few packets to the target of
// base, with short timeouts.
//
//declscope:shared // selftest and the doctor add the ports to it
func probeSpec(mode gotwampv1.Mode, target string, interval time.Duration) *gotwampv1.TestSpec {
	s := &gotwampv1.TestSpec{
		Target: target, Mode: mode, Count: proto.Uint32(probePackets),
		Interval: durationpb.New(interval), Timeout: durationpb.New(time.Second),
	}
	if mode == gotwampv1.Mode_MODE_FULL {
		s.ControlTimeout = durationpb.New(probeControlTimeout)
	}
	return s
}

// runProbe measures spec once with open, whose run must end with its context,
// and waits at most probeLimit for it. It ends the run before it returns.
//
//declscope:shared // selftest and the doctor measure with it
func runProbe(ctx context.Context, open openRun, spec *gotwampv1.TestSpec) *probe {
	p := &probe{mode: spec.GetMode(), spec: spec}
	limited, cancel := context.WithTimeout(ctx, probeLimit)
	defer cancel()
	src, err := open(limited, spec)
	if err != nil {
		p.err = err
		return p
	}
	defer src.close()
	for {
		ev, err := src.recv()
		switch {
		case errors.Is(err, io.EOF):
			return p
		case err != nil && limited.Err() != nil && ctx.Err() == nil:
			p.timedOut = true
			return p
		case err != nil:
			p.err = err
			return p
		}
		switch e := ev.GetEvent().(type) {
		case *gotwampv1.TestEvent_Started:
			p.started = e.Started
		case *gotwampv1.TestEvent_Summary:
			p.summary = e.Summary
		case *gotwampv1.TestEvent_Error:
			p.runErr = e.Error
		}
	}
}

// lastStage returns the last step known to have succeeded.
//
//declscope:shared // selftest.go and the files of the doctor read it
func (p *probe) lastStage() probeStage {
	full := p.mode == gotwampv1.Mode_MODE_FULL
	switch {
	case p.summary.GetReceived() > 0:
		return stageReplies
	case p.summary.GetSent() > 0:
		return stageSent
	case p.runErr != nil && full:
		switch p.runErr.GetStage() {
		case gotwampv1.RunStage_RUN_STAGE_GREETING:
			return stageConnect
		case gotwampv1.RunStage_RUN_STAGE_SETUP:
			return stageGreeting
		case gotwampv1.RunStage_RUN_STAGE_REQUEST:
			return stageSetup
		case gotwampv1.RunStage_RUN_STAGE_STOP:
			return stageStart
		case gotwampv1.RunStage_RUN_STAGE_TEST:
			if p.started == nil {
				// The test socket is opened between Setup and Request.
				return stageSetup
			}
		}
	}
	// A Full run is reported as started with Accept-Session.
	if full && p.started != nil {
		return stageRequest
	}
	return stageNone
}

// local returns the address and port the test packets came from; nil when the
// probe did not come so far.
//
//declscope:shared // the output of the doctor and of selftest
func (p *probe) local() *gotwampv1.Endpoint {
	if p.summary != nil {
		return p.summary.GetLocal()
	}
	return p.started.GetLocal()
}

// remote returns the address and port the test packets went to, as local.
//
//declscope:shared // the output of the doctor and of selftest
func (p *probe) remote() *gotwampv1.Endpoint {
	if p.summary != nil {
		return p.summary.GetRemote()
	}
	return p.started.GetRemote()
}

// failure tells what ended the probe early; it is empty when nothing did.
//
//declscope:shared // the output of the doctor and of selftest
func (p *probe) failure() string {
	switch {
	case p.timedOut:
		return fmt.Sprintf("the probe was ended after %v", probeLimit)
	case p.err != nil:
		return p.err.Error()
	case p.runErr != nil:
		return "error in " + errorText(p.runErr)
	case p.summary == nil:
		return "the run ended without a summary"
	}
	return ""
}

// exitCode returns the exit status of a probe, which is that of a ping with
// the same outcome (SPEC §10.4).
//
//declscope:shared // selftest and the doctor exit with it
func (p *probe) exitCode() int {
	if p.timedOut {
		return ExitFailure
	}
	if p.err != nil {
		return exitCode(p.err)
	}
	return exitCode(runStatus(p.summary, p.runErr))
}

// MarshalJSON writes the probe with the messages of the API as ping --json
// has them; those that did not come are null.
func (p *probe) MarshalJSON() ([]byte, error) {
	rec := struct {
		Mode      string          `json:"mode"`
		LastStage probeStage      `json:"last_stage"`
		Local     json.RawMessage `json:"local"`
		Remote    json.RawMessage `json:"remote"`
		Summary   json.RawMessage `json:"summary"`
		Error     json.RawMessage `json:"error"`
		// Failure is why the probe ended early, for people.
		Failure     string   `json:"failure,omitempty"`
		TimedOut    bool     `json:"timed_out"`
		Suggestions []string `json:"suggestions"`
	}{
		Mode: p.modeName(), LastStage: p.lastStage(), Failure: p.failure(), TimedOut: p.timedOut,
		Suggestions: append([]string{}, p.suggestions...),
	}
	for _, m := range []struct {
		to  *json.RawMessage
		msg proto.Message
		set bool
	}{
		{&rec.Local, p.local(), p.local() != nil},
		{&rec.Remote, p.remote(), p.remote() != nil},
		{&rec.Summary, p.summary, p.summary != nil},
		{&rec.Error, p.runErr, p.runErr != nil},
	} {
		if !m.set {
			continue // a nil RawMessage is null
		}
		b, err := jsonl.Marshal(m.msg)
		if err != nil {
			return nil, err
		}
		*m.to = b
	}
	return json.Marshal(rec)
}

// modeName is "full" or "light".
//
//declscope:shared // the checks of selftest and the output of the doctor start with it
func (p *probe) modeName() string {
	if p.mode == gotwampv1.Mode_MODE_FULL {
		return "full"
	}
	return "light"
}
