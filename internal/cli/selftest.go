package cli

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// newSelftestCommand returns "gotwamp selftest".
//
//declscope:shared // a subcommand of the root
func newSelftestCommand(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "selftest",
		Short: "Measure against a reflector in this process, on loopback, to check that gotwamp works here",
		Long: "Run a TWAMP Full and a TWAMP Light reflector inside this process, on loopback and on\n" +
			"ports the kernel chooses, and measure against both.\n\n" +
			"It needs no gotwampd, no configuration and no privileges, and sends nothing to other\n" +
			"hosts. It says nothing about the path to another host: gotwamp doctor TARGET probes one.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runSelftest(cmd.Context(), g, cmd)
		},
	}
}

// selftestReport is the JSON output of selftest.
type selftestReport struct {
	Passed bool     `json:"passed"`
	Checks []check  `json:"checks"`
	Probes []*probe `json:"probes"`
}

func runSelftest(ctx context.Context, g *globals, cmd *cobra.Command) error {
	rep := selftestReport{Probes: []*probe{}}
	code := ExitOK
	r, err := startSelfReflector()
	if err != nil {
		code = ExitFailure
		rep.Checks = append(rep.Checks, check{
			ID: "reflector", Result: checkFailed, Detail: err.Error(),
			Suggestion: "gotwamp doctor checks the sockets of this host",
		})
	} else {
		rep.Checks = append(rep.Checks, check{
			ID: "reflector", Result: checkOK, Detail: fmt.Sprintf("in this process: %v/tcp for TWAMP Full, %v/udp for TWAMP Light", r.control, r.light),
		})
		full := probeSpec(gotwampv1.Mode_MODE_FULL, r.control.Addr().String(), selftestInterval)
		full.ControlPort = uint32(r.control.Port())
		light := probeSpec(gotwampv1.Mode_MODE_LIGHT, r.light.Addr().String(), selftestInterval)
		light.ReceiverPort = new(uint32(r.light.Port()))
		for _, spec := range []*gotwampv1.TestSpec{full, light} {
			p := runProbe(ctx, plainDirect().runTest, spec)
			if ctx.Err() != nil {
				break
			}
			rep.Probes = append(rep.Probes, p)
			rep.Checks = append(rep.Checks, selftestChecks(p)...)
			if code == ExitOK {
				code = p.exitCode()
			}
		}
		if err := r.close(); err != nil && code == ExitOK {
			code = ExitFailure
			rep.Checks[0].Result, rep.Checks[0].Detail = checkFailed, err.Error()
		}
		if ctx.Err() != nil {
			return exitf(ExitInterrupted, "")
		}
	}

	rep.Passed = code == ExitOK
	w := cmd.OutOrStdout()
	if g.output != "table" {
		if err := printReport(g, w, rep); err != nil {
			return err
		}
	} else {
		if err := printChecks(w, rep.Checks); err != nil {
			return err
		}
		verdict := "selftest passed: gotwamp measures on this host"
		if !rep.Passed {
			verdict = "selftest failed"
		}
		if _, err := fmt.Fprintln(w, verdict); err != nil {
			return err
		}
	}
	if !rep.Passed {
		return exitf(code, "") // the report says it
	}
	return nil
}

// selftestInterval is short: nothing on the way needs sparing.
const selftestInterval = 20 * time.Millisecond

// selftestChecks breaks a probe down into its steps. Those after a failed one
// were not reached.
func selftestChecks(p *probe) []check {
	var checks []check
	failure, failed := p.failure(), false
	if failure == "" {
		failure = "no test packet could be sent"
	}
	step := func(name string, reached bool, detail string) {
		c := check{ID: p.modeName() + "." + name, Result: checkOK, Detail: detail}
		switch {
		case failed:
			c.Result, c.Detail = checkSkipped, "not reached"
		case !reached:
			failed = true
			c.Result, c.Detail = checkFailed, failure
		}
		checks = append(checks, c)
	}
	stage := p.lastStage()
	if p.mode == gotwampv1.Mode_MODE_FULL {
		// The set-up, or a failure of the connection after the packets.
		setup := stage != stageNone && stage != stageConnect && stage != stageGreeting
		step("control_connection", setup && !p.summary.GetInvalid(), fmt.Sprintf("to port %d/tcp", p.spec.GetControlPort()))
		step("session_request", setup && stage != stageSetup, fmt.Sprintf("accepted: %s to %s", endpoint(p.local()), endpoint(p.remote())))
	}
	s := p.summary
	step("test_packets", s.GetSent() > 0, fmt.Sprintf("%d sent", s.GetSent()))
	if stage == stageSent {
		failure = fmt.Sprintf("none of %d packets was answered", s.GetSent())
		if d := discardList(s.GetRepliesDiscarded()); d != "" {
			failure += " with a usable reply; discarded: " + d
		}
	}
	step("replies", stage == stageReplies, fmt.Sprintf("%d of %d, rtt median %s ms", s.GetReceived(), s.GetSent(), msN(s.GetRtt().GetMedian())))
	if last := &checks[len(checks)-1]; last.Result == checkOK && s.GetLost() > 0 {
		last.Result, last.Suggestion = checkWarning, "packets lost on loopback point to a busy host or a small receive buffer: see gotwamp doctor"
	}
	step("kernel_timestamps", true, "receive and transmit")
	if last := &checks[len(checks)-1]; last.Result == checkOK {
		clk := s.GetClock()
		switch {
		case clk.GetTimestampingMode() != gotwampv1.TimestampingMode_TIMESTAMPING_MODE_KERNEL:
			last.Result = checkWarning
			last.Detail = "not available; the times were taken in " + strings.ToLower(strings.TrimPrefix(clk.GetTimestampingMode().String(), "TIMESTAMPING_MODE_"))
			last.Suggestion = "the delays include the scheduling of this process; the kernel or the sandbox refuses SO_TIMESTAMPING"
		case !clk.GetTxTimestamps():
			last.Result, last.Detail = checkWarning, "receive only"
		}
	}
	return checks
}
