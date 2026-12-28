package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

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

	// asked is the target of the request, until the run has started.
	asked string
	// compare is set for a comparison: rows are then its rows that have
	// started, and comparison takes the place of summary.
	compare    *gotwampv1.TestComparison
	rows       []*gotwampv1.RunStarted
	prefixes   []string // aligned once for all packet lines
	comparison *gotwampv1.ComparisonSummary

	started *gotwampv1.RunStarted
	summary *gotwampv1.RunSummary
	runErr  *gotwampv1.RunError
	// replies and lost count what arrived, for an interrupted run.
	replies, lost int
	// doc collects the events of the json output.
	doc []json.RawMessage
}

// newPingPrinter returns the printer of one ping, which asked for spec.
// twping, if not nil, takes the place of output.
//
//declscope:shared // runPing renders the stream through it
func newPingPrinter(w io.Writer, output string, quiet bool, spec *gotwampv1.TestSpec, twping func(*gotwampv1.TestEvent) error) *pingPrinter {
	if twping != nil {
		output = "twping"
	}
	return &pingPrinter{w: w, output: output, quiet: quiet, asked: spec.GetTarget(), compare: spec.GetCompare(), twping: twping}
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
		values := e.Comparison.GetSpec().GetCompare().GetValues()
		if len(values) == 0 || len(values) != len(e.Comparison.GetRows()) {
			return exitf(ExitProtocol, "incomplete comparison: %d values and %d rows", len(values), len(e.Comparison.GetRows()))
		}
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
		return printJSONLine(p.w, ev)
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
			return p.printf("%s%s\n", p.rowPrefix(ev, true), packetLine(e.Packet))
		}
	case *gotwampv1.TestEvent_Lost:
		if !p.quiet {
			return p.printf("%sseq=%-3d *LOST*\n", p.rowPrefix(ev, true), e.Lost.GetSeq())
		}
	case *gotwampv1.TestEvent_Summary:
		return p.printf("%s", summaryText(p.target(), e.Summary))
	case *gotwampv1.TestEvent_Error:
		return p.printf("%serror in %s\n", p.rowPrefix(ev, false), errorText(e.Error))
	case *gotwampv1.TestEvent_Comparison:
		text, err := comparisonSummary(e.Comparison)
		if err != nil {
			return err
		}
		return p.printf("%s", text)
	}
	return nil
}

// rowPrefix labels a comparison event, aligning packet lines across rows.
func (p *pingPrinter) rowPrefix(ev *gotwampv1.TestEvent, align bool) string {
	if ev.Row == nil || uint64(ev.GetRow()) >= uint64(len(p.compare.GetValues())) {
		return ""
	}
	if p.prefixes == nil {
		p.prefixes = rowNames(p.compare)
		width := 0
		for _, name := range p.prefixes {
			width = max(width, len(name))
		}
		for i, name := range p.prefixes {
			p.prefixes[i] = fmt.Sprintf("%-*s  ", width, name)
		}
	}
	prefix := p.prefixes[ev.GetRow()]
	if !align {
		return strings.TrimRight(prefix, " ") + ": "
	}
	return prefix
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
	return printJSON(p.w, b)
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
	return p.printf("--- %s TWAMP statistics (interrupted) ---\n%d replies, %d lost so far\n", printable(p.target()), p.replies, p.lost)
}

// interruptedStatus is the status of an interrupted run that delivered its
// summary, with the cause if it had failed until then.
//
//declscope:shared // runPing exits with it
func (p *pingPrinter) interruptedStatus() error {
	if p.runErr == nil || p.output == "table" { // the error line is already out
		return exitf(ExitInterrupted, "")
	}
	return exitf(ExitInterrupted, "%s", errorText(p.runErr))
}

// runFailure gives the exit code and explanation of a failed run, even
// when it delivered partial results. Invalid results mean a control failure
// (§5.6), and a missing SSID is a protocol error even in the test stage.
//
//declscope:shared // each comparison row follows the same rules
func runFailure(s *gotwampv1.RunSummary, e *gotwampv1.RunError) (int, string) {
	if e == nil {
		if s.GetInvalid() {
			return ExitProtocol, "the results are invalid"
		}
		return ExitOK, ""
	}
	local := e.GetStage() == gotwampv1.RunStage_RUN_STAGE_TEST || e.GetStage() == gotwampv1.RunStage_RUN_STAGE_INTERNAL
	if local && !s.GetInvalid() && e.GetReason() != gotwampv1.RunErrorReason_RUN_ERROR_REASON_SSID_NOT_RETURNED {
		return ExitFailure, errorText(e)
	}
	return ExitProtocol, errorText(e)
}

// exitStatus is ExitOK when at least one reply arrived and no threshold
// speaks against the results of spec (SPEC §10.4).
//
//declscope:shared // runPing exits with it
func (p *pingPrinter) exitStatus(spec *gotwampv1.TestSpec) error {
	if p.comparison != nil {
		return comparisonStatus(p.comparison, spec, p.output == "table")
	}
	if code, msg := runFailure(p.summary, p.runErr); code != ExitOK {
		if p.output == "table" {
			return exitf(code, "") // the error line is already out
		}
		return exitf(code, "%s", msg)
	}
	if p.summary == nil {
		return exitf(ExitFailure, "the run ended without a summary")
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
	return p.asked
}

// startLine is the first line of a ping (SPEC §10.3): for Full the
// TWAMP-Control server, for Light the local socket, then the reflector.
func startLine(s *gotwampv1.RunStarted) string {
	spec := s.GetSpec()
	mode := enumName(spec.GetMode(), "MODE_")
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
	host := printable(spec.GetTarget())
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
