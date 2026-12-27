package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"google.golang.org/protobuf/proto"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// pingPrinter renders the events of a RunTest stream: as lines while they
// arrive (table), as one JSON line each (jsonl), or as one JSON document at
// the end (json).
type pingPrinter struct {
	w      io.Writer
	output string
	quiet  bool
	// twping renders the events in a format of twping instead; output is
	// then neither of the others.
	twping func(*gotwampv1.TestEvent) error

	// compare is set for a comparison: rows are then its rows that have
	// started, and comparison takes the place of summary.
	compare    *gotwampv1.TestComparison
	rows       []*gotwampv1.RunStarted
	comparison *gotwampv1.ComparisonSummary

	started *gotwampv1.RunStarted
	summary *gotwampv1.RunSummary
	runErr  *gotwampv1.RunError
	// replies and lost count what arrived, for an interrupted run.
	replies, lost int
	// doc collects the events of the json output.
	doc []json.RawMessage
}

// newPingPrinter returns the printer of one ping, a comparison if compare is
// not nil. twping, if not nil, takes the place of output.
//
//declscope:shared // runPing renders the stream through it
func newPingPrinter(w io.Writer, output string, quiet bool, compare *gotwampv1.TestComparison, twping func(*gotwampv1.TestEvent) error) *pingPrinter {
	if twping != nil {
		output = "twping"
	}
	return &pingPrinter{w: w, output: output, quiet: quiet, compare: compare, twping: twping}
}

// event renders one event.
//
//declscope:shared // runPing renders the stream through it
func (p *pingPrinter) event(ev *gotwampv1.TestEvent) error {
	switch e := ev.GetEvent().(type) {
	case *gotwampv1.TestEvent_Started:
		p.started = e.Started
		p.rows = append(p.rows, e.Started)
	case *gotwampv1.TestEvent_Packet:
		p.replies++
	case *gotwampv1.TestEvent_Lost:
		p.lost++
	case *gotwampv1.TestEvent_Summary:
		p.summary = e.Summary
	case *gotwampv1.TestEvent_Error:
		p.runErr = e.Error
	case *gotwampv1.TestEvent_Comparison:
		p.comparison = e.Comparison
	}
	if p.twping != nil {
		return p.twping(ev)
	}
	perPacket := ev.GetPacket() != nil || ev.GetLost() != nil
	switch p.output {
	case "jsonl":
		if p.quiet && perPacket {
			return nil
		}
		return p.printJSON(ev)
	case "json":
		if p.quiet && perPacket {
			return nil
		}
		b, err := jsonl.Marshal(ev)
		if err != nil {
			return err
		}
		p.doc = append(p.doc, b)
		return nil
	}
	switch e := ev.GetEvent().(type) {
	case *gotwampv1.TestEvent_Started:
		if p.compare == nil {
			return p.printf("%s\n", startLine(e.Started))
		}
		if len(p.rows) == len(p.compare.GetValues()) {
			return p.printf("%s\n", comparisonStart(p.compare, p.rows))
		}
	case *gotwampv1.TestEvent_Packet:
		if !p.quiet {
			return p.printf("%s%s\n", rowPrefix(p.compare, ev, true), packetLine(e.Packet))
		}
	case *gotwampv1.TestEvent_Lost:
		if !p.quiet {
			return p.printf("%sseq=%-3d *LOST*\n", rowPrefix(p.compare, ev, true), e.Lost.GetSeq())
		}
	case *gotwampv1.TestEvent_Summary:
		return p.printf("%s", summaryText(p.target(), e.Summary))
	case *gotwampv1.TestEvent_Error:
		return p.printf("%serror in %s\n", rowPrefix(p.compare, ev, false), errorText(e.Error))
	case *gotwampv1.TestEvent_Comparison:
		text, err := comparisonSummary(e.Comparison)
		if err != nil {
			return err
		}
		return p.printf("%s", text)
	}
	return nil
}

// finish writes what is written at the end: the json document.
//
//declscope:shared // runPing ends the output through it
func (p *pingPrinter) finish() error {
	if p.output != "json" {
		return nil
	}
	b, err := json.MarshalIndent(map[string][]json.RawMessage{"events": p.doc}, "", "  ")
	if err != nil {
		return err
	}
	return p.printf("%s\n", b)
}

// interrupted reports a run cut short by SIGINT, whose summary could
// no longer be delivered.
//
//declscope:shared // runPing reports interruptions through it
func (p *pingPrinter) interrupted() error {
	if err := p.finish(); err != nil {
		return err
	}
	if p.output != "table" {
		return nil
	}
	return p.printf("--- %s TWAMP statistics (interrupted) ---\n%d replies, %d lost so far\n", p.target(), p.replies, p.lost)
}

// localStage reports whether a run failed on this side (the test packets,
// the sending process itself) rather than in the exchange with the server.
//
//declscope:shared // the rows of a comparison fail in the same stages
func localStage(s gotwampv1.RunStage) bool {
	return s == gotwampv1.RunStage_RUN_STAGE_TEST || s == gotwampv1.RunStage_RUN_STAGE_INTERNAL
}

// exitStatus is ExitOK when at least one reply arrived and no threshold
// speaks against the results of spec (SPEC §10.4).
//
//declscope:shared // runPing exits with it
func (p *pingPrinter) exitStatus(spec *gotwampv1.TestSpec) error {
	if p.comparison != nil {
		return comparisonStatus(p.comparison, spec, p.output == "table")
	}
	if e := p.runErr; e != nil && p.summary == nil {
		code := ExitProtocol
		if localStage(e.GetStage()) {
			code = ExitFailure
		}
		if p.output == "table" {
			return exitf(code, "") // the error line is already out
		}
		return exitf(code, "%s", errorText(e))
	}
	if p.summary == nil {
		return exitf(ExitFailure, "the run ended without a summary")
	}
	// A control failure after the summary (control connection lost,
	// Stop-Sessions failed) leaves results marked invalid (SPEC §5.6): they
	// are shown, but the run failed (SPEC §10.4). So did one that ended because
	// the reflector does not support the SSID, as it was told to.
	if e := p.runErr; e != nil && (!localStage(e.GetStage()) || e.GetReason() == gotwampv1.RunErrorReason_RUN_ERROR_REASON_SSID_NOT_RETURNED) || p.summary.GetInvalid() {
		if p.output == "table" {
			return exitf(ExitProtocol, "")
		}
		msg := "the results are invalid"
		if e := p.runErr; e != nil {
			msg = errorText(e)
		}
		return exitf(ExitProtocol, "%s", msg)
	}
	verdict := p.summary.GetThresholds()
	if p.summary.GetReceived() == 0 && verdict.GetOutcome() != gotwampv1.ThresholdOutcome_THRESHOLD_OUTCOME_BREACHED {
		// The summary already says it; exit quietly.
		return exitf(ExitFailure, "")
	}
	if verdict == nil && spec.GetThresholds() != "" {
		return errQualityUnknown() // another gotwampd than the one that was asked
	}
	return thresholdStatus(verdict, p.output == "table")
}

// runStatus returns the error a ping with this outcome ends with.
//
//declscope:shared // the probes of selftest and doctor exit as a ping does
func runStatus(s *gotwampv1.RunSummary, e *gotwampv1.RunError) error {
	return (&pingPrinter{output: "table", summary: s, runErr: e}).exitStatus(nil)
}

func (p *pingPrinter) printJSON(m proto.Message) error {
	b, err := jsonl.Marshal(m)
	if err != nil {
		return err
	}
	return p.printf("%s\n", b)
}

func (p *pingPrinter) printf(format string, args ...any) error {
	_, err := fmt.Fprintf(p.w, format, args...)
	return err
}

func (p *pingPrinter) target() string {
	if p.started != nil {
		if t := p.started.GetSpec().GetTarget(); t != "" {
			return t
		}
		return p.started.GetRemote().GetAddress()
	}
	return "target"
}

// startLine is the first line of a ping (SPEC §10.3): for Full the
// TWAMP-Control server, for Light the local socket, then the reflector.
func startLine(s *gotwampv1.RunStarted) string {
	spec := s.GetSpec()
	mode := strings.ToLower(strings.TrimPrefix(spec.GetMode().String(), "MODE_"))
	from := endpoint(s.GetLocal())
	if spec.GetMode() == gotwampv1.Mode_MODE_FULL {
		from = controlEndpoint(spec)
	}
	return fmt.Sprintf("TWAMP %s %s -> reflector %s, %d packets, %s, padding %d, dscp %s%s",
		mode, from, endpoint(s.GetRemote()), spec.GetCount(),
		intervalText(spec), spec.GetPadding(), dscpName(spec.GetDscp()), dontFragmentText(spec))
}

// controlEndpoint is the TWAMP-Control server of a Full test.
//
//declscope:shared // the first line of a comparison has it too
func controlEndpoint(spec *gotwampv1.TestSpec) string {
	host := spec.GetTarget()
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return fmt.Sprintf("%s:%d", host, spec.GetControlPort())
}

// dscpName returns the name of a DSCP value (ef, afXY, csN, va), or its
// number.
//
//declscope:shared // summaries name the DSCP the reflector saw
func dscpName(v uint32) string {
	switch {
	case v == 46:
		return "ef"
	case v == 44:
		return "va"
	case v != 0 && v%8 == 0 && v <= 56:
		return fmt.Sprintf("cs%d", v/8)
	case v >= 10 && v <= 38 && v%2 == 0 && (v%8)/2 >= 1 && (v%8)/2 <= 3:
		return fmt.Sprintf("af%d%d", v/8, (v%8)/2)
	}
	return fmt.Sprint(v)
}
