package cli

// The renderings shared by the commands: per-packet lines, summaries,
// tables and JSON lines.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

//declscope:shared // ping and watch print JSON lines with it
var jsonl = protojson.MarshalOptions{UseProtoNames: true, EmitDefaultValues: true}

// printJSONLine writes m as one line of JSON.
//
//declscope:shared // ping and watch print JSON lines with it
func printJSONLine(w io.Writer, m proto.Message) error {
	b, err := jsonl.Marshal(m)
	if err != nil {
		return err
	}
	return printJSON(w, b)
}

// printReport writes v as one JSON document: indented for --output json, on
// one line for jsonl.
//
//declscope:shared // the commands whose document is not a message of the API print it
func printReport(g *globals, w io.Writer, v any) error {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if g.output == "json" {
		enc.SetIndent("", "  ")
	}
	if err := enc.Encode(v); err != nil {
		return err
	}
	return printJSON(w, bytes.TrimSuffix(b.Bytes(), []byte("\n")))
}

// endpoint formats an address and port.
//
//declscope:shared // ping and reflector print endpoints
func endpoint(e *gotwampv1.Endpoint) string {
	a := printable(e.GetAddress())
	if strings.Contains(a, ":") {
		a = "[" + a + "]"
	}
	return fmt.Sprintf("%s:%d", a, e.GetPort())
}

// packetLine renders one reply.
//
//declscope:shared // ping and watch print replies
func packetLine(pr *gotwampv1.PacketResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "seq=%-3d", pr.GetSeq())
	if pr.GetRtt() == nil {
		b.WriteString(" (timestamps unusable)")
	} else {
		fmt.Fprintf(&b, " rtt=%s  fwd=%s  rev=%s  refl=%s",
			ms(pr.GetRtt()), ms(pr.GetFwdDelay()), ms(pr.GetRevDelay()), us(pr.GetReflectorDelay()))
	}
	fmt.Fprintf(&b, "  ttl=%d/%d", pr.GetSenderTtlAtReflector(), pr.GetReflectorTtlReceived())
	if pr.GetRtt() != nil && !pr.GetOwdValid() {
		b.WriteString(" (unsync)")
	}
	switch pr.GetDuplicateKind() {
	case gotwampv1.DuplicateKind_DUPLICATE_KIND_FORWARD:
		b.WriteString("  DUP (forward)")
	case gotwampv1.DuplicateKind_DUPLICATE_KIND_REVERSE:
		b.WriteString("  DUP (reverse)")
	}
	if pr.GetReordered() {
		b.WriteString("  reordered")
	}
	return b.String()
}

// summaryText renders the summary block of SPEC §10.3.
//
//declscope:shared // ping and session show print summaries
func summaryText(target string, s *gotwampv1.RunSummary) string {
	var b strings.Builder
	title := "TWAMP statistics"
	if s.GetAborted() {
		title += " (aborted)"
	}
	if s.GetInvalid() {
		cause := "the control connection failed"
		if s.GetSpec().GetMode() == gotwampv1.Mode_MODE_LIGHT { // it has none
			cause = "the run failed"
		}
		if nothingSent(s) {
			cause = "no packet could be sent"
		}
		title += " (invalid: " + cause + ")"
	}
	fmt.Fprintf(&b, "--- %s %s ---\n", printable(target), title)
	fmt.Fprintf(&b, "%d sent, %d lost (%.3f%%), %d dup (fwd %d / rev %d), %d reordered",
		s.GetSent(), s.GetLost(), 100*s.GetLossRatio(), s.GetDupForward()+s.GetDupReverse(),
		s.GetDupForward(), s.GetDupReverse(), s.GetReordered())
	if n := sendErrorNote(s); n != "" {
		b.WriteString(", " + n)
	}
	b.WriteString("\n")
	b.WriteString(notSentText(s))
	discarded := discardText(s)
	b.WriteString(discarded)
	rtt := s.GetRtt()
	if rtt.GetSamples() == 0 {
		fmt.Fprintf(&b, "rtt      %s\n", noDelayText(s, discarded != ""))
		b.WriteString(featuresText(s) + stampText(s))
		b.WriteString(thresholdsText(s))
		return b.String()
	}
	fmt.Fprintf(&b, "rtt      min/median/mean/max = %s/%s/%s/%s ms, p95 %s ms, stddev %s ms\n",
		msN(rtt.GetMin()), msN(rtt.GetMedian()), msN(rtt.GetMean()), msN(rtt.GetMax()), msN(rtt.GetP95()), msN(rtt.GetStddev()))
	clk := s.GetClock()
	fwdNote, revNote := oneWayNotes(s)
	fwd, rev := s.GetFwdDelay(), s.GetRevDelay()
	fmt.Fprintf(&b, "forward  min/median/max = %s/%s/%s ms%s\n", msN(fwd.GetMin()), msN(fwd.GetMedian()), msN(fwd.GetMax()), fwdNote)
	fmt.Fprintf(&b, "reverse  min/median/max = %s/%s/%s ms%s\n", msN(rev.GetMin()), msN(rev.GetMedian()), msN(rev.GetMax()), revNote)
	refl := s.GetReflectorDelay()
	fmt.Fprintf(&b, "reflector processing min/max = %s/%s us\n", usN(refl.GetMin()), usN(refl.GetMax()))
	j := s.GetJitter()
	fmt.Fprintf(&b, "jitter   ipdv mean %s ms, max %s ms; pdv p95 %s ms; rfc3550 %s ms\n",
		msN(j.GetIpdvRttMean()), msN(j.GetIpdvRttMax()), msN(j.GetPdvRttP95()), msN(j.GetJitterRfc3550()))
	hops := s.GetHops()
	if hops == nil {
		hops = &gotwampv1.HopStats{}
	}
	fmt.Fprintf(&b, "hops     forward %s, reverse %s\n", hopCount(hops.Fwd), hopCount(hops.Rev))
	b.WriteString(featuresText(s) + stampText(s))
	if n := s.GetReflectedMismatch(); n > 0 {
		fmt.Fprintf(&b, "reflect octets: %d replies did not return the padding asked to be reflected\n", n)
	}
	ts := enumName(clk.GetTimestampingMode(), "TIMESTAMPING_MODE_")
	fmt.Fprintf(&b, "timestamps: %s (sender), reflector synced: %s\n", ts, yesNo(clk.GetReflectorSynced()))
	b.WriteString(timestampFormatText(s.GetTimestamps()))
	b.WriteString(thresholdsText(s))
	return b.String()
}

// oneWayNotes tells after the forward and the reverse delays of a summary what
// they are worth, or why they are not valid (SPEC §7.4). A cause applies to both.
func oneWayNotes(s *gotwampv1.RunSummary) (fwd, rev string) {
	clk := s.GetClock()
	why := ""
	switch {
	case s.GetOwdValid() && clk.GetMaxClockErrorUnknown():
		return "   (clocks synchronized, max error unknown)", ""
	case s.GetOwdValid():
		return fmt.Sprintf("   (clocks synchronized, max error %s ms)", msN(clk.GetMaxClockError())), ""
	// First, because the others can follow from an unknown TAI offset (SPEC §10.3).
	case ptpv2Used(s.GetTimestamps()) && s.GetTimestamps().TaiOffset == nil:
		why = "not valid: TAI offset unknown"
	case !clk.GetSenderSynced() || !clk.GetReflectorSynced():
		why = "unsync: clocks not synchronized"
	case clk.GetMaxClockErrorUnknown():
		why = "not valid: clocks synchronized, max error unknown"
	default:
		why = "not valid: clocks synchronized, but a delay is negative"
	}
	why = "   (" + why + ")"
	return why, why
}

// hopCount renders a hop count, which is unset when it is not known.
func hopCount(n *uint32) string {
	if n == nil {
		return "unknown"
	}
	return strconv.FormatUint(uint64(*n), 10)
}

// noDelayText tells why a summary has no delays; discarded says that datagrams
// arrived that were not measured.
func noDelayText(s *gotwampv1.RunSummary, discarded bool) string {
	switch {
	case s.GetReceived() > 0:
		var why []string
		if n := s.GetInvalidRtt(); n > 0 {
			why = append(why, fmt.Sprintf("%d with a negative round trip", n))
		}
		if n := s.GetUnsupportedTimestampFormat(); n > 0 {
			why = append(why, fmt.Sprintf("%d with an inconsistent format", n))
		}
		text := "the timestamps gave no usable delay"
		if len(why) > 0 {
			text += ": " + strings.Join(why, ", ")
		}
		return text
	case nothingSent(s):
		return "no packet could be sent"
	case discarded:
		return "no reply could be used"
	}
	return "no replies"
}

// errorText renders a run error as "stage: message [reason]", without the
// reason when the failure is not classified.
//
//declscope:shared // ping, watch and session print run errors
func errorText(e *gotwampv1.RunError) string {
	text := enumName(e.GetStage(), "RUN_STAGE_") + ": " + printable(e.GetMessage())
	if r := e.GetReason(); r != gotwampv1.RunErrorReason_RUN_ERROR_REASON_UNSPECIFIED {
		text += " [" + enumName(r, "RUN_ERROR_REASON_") + "]"
	}
	return text
}

//declscope:shared // capabilities prints it too
func yesNo(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}

// ms formats a duration in milliseconds with its unit, "-" when unset.
//
//declscope:shared // the rows of a comparison have delays too
func ms(d *durationpb.Duration) string {
	if d == nil {
		return "-"
	}
	return msN(d) + "ms"
}

// us formats a duration in microseconds with its unit.
func us(d *durationpb.Duration) string {
	if d == nil {
		return "-"
	}
	return usN(d) + "us"
}

//declscope:shared // stats prints delays too
func msN(d *durationpb.Duration) string {
	if d == nil {
		return "-"
	}
	return strconv.FormatFloat(float64(d.AsDuration())/float64(time.Millisecond), 'f', 2, 64)
}

func usN(d *durationpb.Duration) string {
	if d == nil {
		return "-"
	}
	return strconv.FormatInt(d.AsDuration().Microseconds(), 10)
}

// summaryLine is a one-line summary.
//
//declscope:shared // session list shows the latest result with it
func summaryLine(s *gotwampv1.RunSummary) string {
	line := fmt.Sprintf("%d/%d received, loss %.3f%%", s.GetReceived(), s.GetSent(), 100*s.GetLossRatio())
	if r := s.GetRtt(); r.GetSamples() > 0 {
		line += fmt.Sprintf(", rtt median %s ms", msN(r.GetMedian()))
	}
	if notes := summaryNotes(s); len(notes) > 0 {
		line += " (" + strings.Join(notes, "; ") + ")"
	}
	return line
}

// summaryNotes lists what a reader of a one-line summary must know.
//
//declscope:shared // stats has a column for them
func summaryNotes(s *gotwampv1.RunSummary) []string {
	var notes []string
	if s.GetInvalid() {
		notes = append(notes, "invalid")
	}
	if s.GetAborted() {
		notes = append(notes, "aborted")
	}
	if n := notSentNote(s); n != "" {
		notes = append(notes, n)
	}
	if d := discardList(s.GetRepliesDiscarded()); d != "" {
		notes = append(notes, "discarded: "+d)
	}
	if skipped := s.GetNegotiation().GetSkipped(); len(skipped) > 0 {
		notes = append(notes, "not offered: "+extensionList(skipped))
	}
	return append(notes, thresholdNotes(s.GetThresholds())...)
}

// table writes aligned columns.
type table struct {
	tw *tabwriter.Writer
}

// newTable starts a table with its header.
//
//declscope:shared // every listing command prints tables
func newTable(w io.Writer, header ...string) *table {
	t := &table{tw: tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)}
	t.row(header...)
	return t
}

// row adds a row. Its cells may hold any text (see printable).
//
//declscope:shared // every listing command prints tables
func (t *table) row(cells ...string) {
	for i, c := range cells {
		if i > 0 {
			_, _ = io.WriteString(t.tw, "\t")
		}
		_, _ = io.WriteString(t.tw, printable(c))
	}
	_, _ = io.WriteString(t.tw, "\n")
}

// flush writes the table out.
//
//declscope:shared // every listing command prints tables
func (t *table) flush() error { return t.tw.Flush() }
