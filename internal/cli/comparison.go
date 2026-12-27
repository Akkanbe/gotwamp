package cli

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
)

// parseComparison parses the value of --compare, such as "dscp=be,ef" or
// "padding=0,1400". How many values there may be, and which, is checked with
// the rest of the test.
//
//declscope:shared // ping has the flag
func parseComparison(s string) (*gotwampv1.TestComparison, error) {
	name, list, ok := strings.Cut(s, "=")
	c := &gotwampv1.TestComparison{}
	switch name = strings.ToLower(strings.TrimSpace(name)); {
	case !ok:
		return nil, fmt.Errorf("%q is not DIMENSION=VALUE,VALUE,..., such as dscp=be,ef or padding=0,1400", s)
	case name == "dscp":
		c.Dimension = gotwampv1.ComparisonDimension_COMPARISON_DIMENSION_DSCP
	case name == "padding":
		c.Dimension = gotwampv1.ComparisonDimension_COMPARISON_DIMENSION_PADDING
	default:
		return nil, fmt.Errorf("%q cannot be compared: dscp and padding can", name)
	}
	for text := range strings.SplitSeq(list, ",") {
		text = strings.TrimSpace(text)
		if c.GetDimension() == gotwampv1.ComparisonDimension_COMPARISON_DIMENSION_DSCP {
			d, err := config.ParseDSCP(text)
			if err != nil {
				return nil, err
			}
			c.Values = append(c.Values, uint32(d))
			continue
		}
		v, err := strconv.ParseUint(text, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("%q is not a number of octets", text)
		}
		c.Values = append(c.Values, uint32(v))
	}
	return c, nil
}

// comparedName is the parameter that the rows differ in, as the flag has it.
//
//declscope:shared // a dry run has no single value for it
func comparedName(c *gotwampv1.TestComparison) string {
	return strings.ToLower(strings.TrimPrefix(c.GetDimension().String(), "COMPARISON_DIMENSION_"))
}

// comparisonText is a comparison as the flag has it, with DSCPs as numbers.
//
//declscope:shared // a dry run prints it
func comparisonText(c *gotwampv1.TestComparison) string {
	var values []string
	for _, v := range c.GetValues() {
		values = append(values, strconv.FormatUint(uint64(v), 10))
	}
	return comparedName(c) + "=" + strings.Join(values, ",")
}

// className is dscpName for output about classes, where 0 is best effort.
func className(dscp uint32) string {
	if dscp == 0 {
		return "be"
	}
	return dscpName(dscp)
}

// rowName names the row with the value v.
func rowName(c *gotwampv1.TestComparison, v uint32) string {
	if c.GetDimension() == gotwampv1.ComparisonDimension_COMPARISON_DIMENSION_DSCP {
		return className(v)
	}
	return fmt.Sprint(v)
}

// rowNames are the names of the rows of c in their order.
func rowNames(c *gotwampv1.TestComparison) []string {
	var names []string
	for _, v := range c.GetValues() {
		names = append(names, rowName(c, v))
	}
	return names
}

// rowPrefix starts a line about the row that ev belongs to. It is empty for
// a test that is no comparison. With align the lines of all rows have the
// same width.
//
//declscope:shared // the ping printer marks its lines with it
func rowPrefix(c *gotwampv1.TestComparison, ev *gotwampv1.TestEvent, align bool) string {
	names := rowNames(c)
	if ev.Row == nil || int(ev.GetRow()) >= len(names) {
		return ""
	}
	name, width := names[ev.GetRow()], 0
	if !align {
		return name + ": "
	}
	for _, n := range names {
		width = max(width, len(n))
	}
	return fmt.Sprintf("%-*s  ", width, name)
}

// comparisonStart is the first line of a comparison whose rows have all
// started (SPEC §10.3). The rows tell the parameters of the whole.
//
//declscope:shared // the ping printer starts with it
func comparisonStart(c *gotwampv1.TestComparison, rows []*gotwampv1.RunStarted) string {
	spec := rows[0].GetSpec()
	at := endpoint(rows[0].GetRemote())
	if spec.GetMode() == gotwampv1.Mode_MODE_FULL {
		at = controlEndpoint(spec)
	}
	var count uint32
	for _, r := range rows {
		count += r.GetSpec().GetCount()
	}
	whole := proto.CloneOf(spec)
	whole.Interval = durationpb.New(spec.GetInterval().AsDuration() / time.Duration(len(rows)))
	other := fmt.Sprintf("padding %d", spec.GetPadding())
	if c.GetDimension() == gotwampv1.ComparisonDimension_COMPARISON_DIMENSION_PADDING {
		other = "dscp " + className(spec.GetDscp())
	}
	return fmt.Sprintf("TWAMP %s %s: comparison of %s %s, %d packets in turn, %s, %s%s",
		strings.ToLower(strings.TrimPrefix(spec.GetMode().String(), "MODE_")), at, comparedName(c), strings.Join(rowNames(c), ","),
		count, intervalText(whole), other, dontFragmentText(spec))
}

// comparisonSummary renders the results of a comparison: the totals, a table
// with a line for each row, and the thresholds of each row.
//
//declscope:shared // the ping printer ends with it
func comparisonSummary(s *gotwampv1.ComparisonSummary) (string, error) {
	var b strings.Builder
	c := s.GetSpec().GetCompare()
	names := rowNames(c)
	title := "TWAMP comparison"
	if s.GetAborted() {
		title += " (aborted)"
	}
	loss := 0.0
	if s.GetSent() > 0 {
		loss = 100 * float64(s.GetLost()) / float64(s.GetSent())
	}
	fmt.Fprintf(&b, "--- %s %s ---\n%d sent, %d lost (%.3f%%), %d rows of %s, compared with %s\n",
		s.GetSpec().GetTarget(), title, s.GetSent(), s.GetLost(), loss, len(names), comparedName(c), names[0])
	t := newTable(&b, strings.ToUpper(comparedName(c)), "SENT", "LOST", "MEDIAN", "P95", "P99", "P95 VS BASE", "DSCP AT REFLECTOR/SENDER", "NOTE")
	base := s.GetRows()[0].GetSummary()
	for i, r := range s.GetRows() {
		name := names[i]
		if i == 0 {
			name += " *"
		}
		sum := r.GetSummary()
		if sum == nil {
			t.row(name, "-", "-", "-", "-", "-", "-", "-", rowNote(r))
			continue
		}
		rtt, diff := sum.GetRtt(), "-"
		if i > 0 && sum.GetQuality().GetRtt().GetUsable() && base.GetQuality().GetRtt().GetUsable() {
			d := rtt.GetP95().AsDuration() - base.GetRtt().GetP95().AsDuration()
			diff = fmt.Sprintf("%+.2fms", float64(d)/float64(time.Millisecond))
		}
		t.row(name, fmt.Sprint(sum.GetSent()), fmt.Sprintf("%d (%.3f%%)", sum.GetLost(), 100*sum.GetLossRatio()),
			ms(rtt.GetMedian()), ms(rtt.GetP95()), ms(rtt.GetP99()), diff, dscpSeen(r), rowNote(r))
	}
	if err := t.flush(); err != nil {
		return "", err
	}
	for i, r := range s.GetRows() {
		for line := range strings.Lines(thresholdsText(r.GetSummary())) {
			b.WriteString(names[i] + ": " + line)
		}
	}
	return b.String(), nil
}

// dscpSeen is the most frequent DSCP that the packets of a row had at the
// reflector and that its replies had here, "-" for one that is not known.
func dscpSeen(r *gotwampv1.ComparisonRow) string {
	there, here := "-", "-"
	if d := r.GetSummary().GetDscpReflected(); d.GetCount() > 0 {
		there = className(d.GetMode())
	}
	if d := r.GetDscpReceived(); d.GetCount() > 0 {
		here = className(d.GetMode())
	}
	return there + "/" + here
}

// rowNote is what a reader of the line of a row must know.
//
//declscope:shared(test) // notsent_test.go compares it with the other outputs
func rowNote(r *gotwampv1.ComparisonRow) string {
	var notes []string
	if e := r.GetError(); e != nil {
		notes = append(notes, "failed")
	}
	s := r.GetSummary()
	if s.GetInvalid() {
		notes = append(notes, "invalid")
	}
	if s.GetAborted() {
		notes = append(notes, "aborted")
	}
	if n := notSentNote(s); n != "" {
		notes = append(notes, n)
	}
	if q := s.GetQuality().GetRtt(); s != nil && !q.GetUsable() {
		reasons := slices.DeleteFunc(slices.Clone(q.GetReasons()), func(r gotwampv1.QualityReason) bool {
			return r == gotwampv1.QualityReason_QUALITY_REASON_ABORTED_RUN || r == gotwampv1.QualityReason_QUALITY_REASON_INVALID_RUN
		})
		if len(reasons) > 0 {
			notes = append(notes, reasonsText(reasons))
		}
	}
	if d := discardList(s.GetRepliesDiscarded()); d != "" {
		notes = append(notes, "discarded: "+d)
	}
	if n := s.GetDscpReflected().GetRemarked(); n > 0 {
		notes = append(notes, fmt.Sprintf("%d remarked on the way there", n))
	}
	if n := r.GetDscpReceived().GetOther(); n > 0 {
		notes = append(notes, fmt.Sprintf("%d replies with another DSCP", n))
	}
	return orDash(strings.Join(notes, "; "))
}

// comparisonStatus returns the error that a ping ends with after the
// comparison s (SPEC §10.4). quiet is set when the output says why.
//
//declscope:shared // ping exits with it
func comparisonStatus(s *gotwampv1.ComparisonSummary, spec *gotwampv1.TestSpec, quiet bool) error {
	names := rowNames(s.GetSpec().GetCompare())
	exit := func(code int, format string, args ...any) error {
		if quiet {
			return exitf(code, "")
		}
		return exitf(code, format, args...)
	}
	var local error
	for i, r := range s.GetRows() {
		e := r.GetError()
		switch {
		case r.GetSummary().GetInvalid() && e == nil:
			return exit(ExitProtocol, "%s: the results are invalid", names[i])
		case e == nil:
		case !localStage(e.GetStage()) || e.GetReason() == gotwampv1.RunErrorReason_RUN_ERROR_REASON_SSID_NOT_RETURNED || r.GetSummary().GetInvalid():
			return exit(ExitProtocol, "%s: %s", names[i], errorText(e))
		case local == nil:
			local = exit(ExitFailure, "%s: %s", names[i], errorText(e))
		}
	}
	switch {
	case local != nil:
		return local
	case s.GetReceived() == 0 && s.GetOutcome() != gotwampv1.ThresholdOutcome_THRESHOLD_OUTCOME_BREACHED:
		return exitf(ExitFailure, "") // the results already say it
	case s.Outcome == nil && spec.GetThresholds() != "":
		return errQualityUnknown()
	case s.Outcome == nil || s.GetOutcome() == gotwampv1.ThresholdOutcome_THRESHOLD_OUTCOME_PASSED:
		return nil
	}
	v := &gotwampv1.ThresholdVerdict{Outcome: s.GetOutcome()}
	for i, r := range s.GetRows() {
		for _, t := range r.GetSummary().GetThresholds().GetConditions() {
			named := proto.CloneOf(t)
			named.Condition = names[i] + ": " + t.GetCondition()
			v.Conditions = append(v.Conditions, named)
		}
	}
	return thresholdStatus(v, quiet)
}

// widestRow returns the test of the row of the resolved comparison spec with
// the largest packets, or spec itself if it is no comparison.
//
//declscope:shared // a dry run warns of large packets
func widestRow(spec *gotwampv1.TestSpec) *gotwampv1.TestSpec {
	if spec.GetCompare().GetDimension() != gotwampv1.ComparisonDimension_COMPARISON_DIMENSION_PADDING {
		return spec
	}
	row := proto.CloneOf(spec)
	row.Padding = proto.Uint32(slices.Max(spec.GetCompare().GetValues()))
	return row
}

//declscope:shared // what asks gotwampd for a comparison refuses an old one with it
func errComparisonUnknown() error {
	return exitf(ExitProtocol, "this gotwampd is too old for comparisons (--compare)")
}
