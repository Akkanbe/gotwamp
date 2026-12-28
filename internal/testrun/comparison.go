package testrun

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/control/client"
	"github.com/Akkanbe/gotwamp/internal/control/keystore"
	"github.com/Akkanbe/gotwamp/internal/schedule"
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/stats"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

const (
	// minRows and maxRows bound the values of a comparison (SPEC §7.7.1).
	minRows, maxRows = 2, 8
	// startLead is the time from the moment the last row is ready to the
	// first packet: enough for every row to be waiting for its first one.
	startLead = 10 * time.Millisecond
)

// comparison is an ad hoc test whose rows differ in one parameter and share
// the traffic of one test (SPEC §7.7.1, ADR 0028).
//
//declscope:shared // an ad hoc test has one or none
type comparison struct {
	// spec is that of the whole.
	spec *gotwampv1.TestSpec
	//declscope:private
	rows []*comparisonRow
	//declscope:private
	thresholds []stats.Threshold
	// connections is how many control connections the rows were measured on,
	// 0 in Light, and separate why they were more than one.
	//declscope:private
	connections int
	//declscope:private
	separate string
}

// comparisonRow is one row, with its results once it has run.
type comparisonRow struct {
	stream
	value uint32
	// offset is how long after the common start a fixed schedule starts, and
	// length how long an exponential one can take.
	offset, length time.Duration

	summary *sender.Summary // nil without results
	err     error
	// replies counts the replies by their DSCP.
	replies [64]uint64
}

// rowError is the error of one row of a comparison.
//
//declscope:shared // the error event names the row
type rowError struct {
	row uint32
	//declscope:private
	err error
}

func (e rowError) Error() string { return fmt.Sprintf("row %d of the comparison: %v", e.row, e.err) }

func (e rowError) Unwrap() error { return e.err }

// newComparison checks the comparison that spec asks for and plans its rows.
// The parameters it returns are those of the whole.
//
//declscope:shared // NewAdHoc makes one
func newComparison(cfg *config.Config, keys keystore.Store, spec *gotwampv1.TestSpec) (*comparison, config.TestParams, error) {
	c := &comparison{}
	fail := func(format string, args ...any) (*comparison, config.TestParams, error) {
		return nil, config.TestParams{}, fmt.Errorf(format, args...)
	}
	params, err := requestParams(cfg, spec)
	if err != nil {
		return fail("%w", err)
	}
	values := spec.GetCompare().GetValues()
	n := len(values)
	set := func(p *config.TestParams, v uint32) { p.Padding = int(v) }
	switch spec.GetCompare().GetDimension() {
	case gotwampv1.ComparisonDimension_COMPARISON_DIMENSION_DSCP:
		if spec.Dscp != nil {
			return fail("the values take the place of dscp, which must not be set")
		}
		for _, v := range values {
			if _, err := dscp(v); err != nil {
				return fail("%w", err)
			}
		}
		set = func(p *config.TestParams, v uint32) { p.DSCP = config.DSCP(v) } //nolint:gosec // G115: checked above
	case gotwampv1.ComparisonDimension_COMPARISON_DIMENSION_PADDING:
		if spec.Padding != nil {
			return fail("the values take the place of padding, which must not be set")
		}
	default:
		return fail("dimension is required: DSCP or padding")
	}
	switch {
	case n < minRows || n > maxRows:
		return fail("%d values; a comparison has %d to %d", n, minRows, maxRows)
	case params.SenderPort != 0:
		return fail("every value needs a socket of its own, so sender_port must be 0, not %d", params.SenderPort)
	}
	for i, v := range values {
		if slices.Contains(values[:i], v) {
			return fail("%d is there twice", v)
		}
	}
	if c.thresholds, err = stats.ParseComparisonThresholds(params.Thresholds); err != nil {
		return fail("thresholds: %w", err)
	}

	// The validation of a test knows no baseline. The conditions are checked
	// already; it only needs to know that there are some, for min_samples.
	check := func(p config.TestParams) (Plan, error) {
		if len(c.thresholds) > 0 {
			p.Thresholds = "loss>0"
		}
		return planRequest(cfg, keys, spec, &p)
	}
	set(&params, values[0])
	if _, err := check(params); err != nil {
		return fail("%w", err)
	}
	if params.Count < n {
		return fail("%d packets are too few for %d values", params.Count, n)
	}
	// A row is a test with n times the interval and an nth of the packets,
	// which the validation of the rows below would name.
	if cycle := time.Duration(n) * params.Interval; cycle > config.MaxInterval {
		return fail("%d rows with an interval of %v make a cycle of %v, above the limit of %v; the interval can be at most %v",
			n, params.Interval, cycle, config.MaxInterval, (config.MaxInterval / time.Duration(n)).Truncate(time.Second))
	}
	if least := params.Count / n; len(c.thresholds) > 0 && params.MinSamples > least {
		return fail("%d packets for %d rows leave %d for a row, below min_samples %d: no threshold could be evaluated; it takes at least %d packets",
			params.Count, n, least, params.MinSamples, n*params.MinSamples)
	}
	for i, v := range values {
		p := params
		set(&p, v)
		p.Count = params.Count / n
		if i < params.Count%n {
			p.Count++
		}
		p.Interval *= time.Duration(n)
		plan, err := check(p)
		if err != nil {
			return fail("%s %d: %w", comparedField(spec), v, err)
		}
		row := &comparisonRow{stream: newStream(plan, spec, p), value: v}
		if p.IntervalDistribution == "exponential" {
			row.length = p.RunLength()
		} else {
			row.offset = time.Duration(i) * params.Interval
		}
		c.rows = append(c.rows, row)
		// What the whole is held to is the most that a row does.
		params.Padding = max(params.Padding, p.Padding)
	}
	c.spec = newStream(Plan{}, spec, params).spec
	c.spec.Compare = proto.CloneOf(spec.GetCompare())
	if spec.GetCompare().GetDimension() == gotwampv1.ComparisonDimension_COMPARISON_DIMENSION_DSCP {
		c.spec.Dscp = nil
	} else {
		c.spec.Padding = nil
	}
	return c, params, nil
}

// comparedField is the name of the field of TestSpec that the rows of spec
// differ in; it is empty without a comparison.
//
//declscope:shared // resolve.go tells no source for it
func comparedField(spec *gotwampv1.TestSpec) string {
	if spec.GetCompare() == nil {
		return ""
	}
	return strings.ToLower(strings.TrimPrefix(spec.GetCompare().GetDimension().String(), "COMPARISON_DIMENSION_"))
}

// String is the parameter with its values, such as "dscp=0,46".
func (c *comparison) String() string {
	var values []string
	for _, r := range c.rows {
		values = append(values, strconv.FormatUint(uint64(r.value), 10))
	}
	return comparedField(c.spec) + "=" + strings.Join(values, ",")
}

// lookup returns a plan with the target of the rows.
//
//declscope:shared // NewAdHoc looks the target up once for all rows
func (c *comparison) lookup() Plan { return c.rows[0].plan }

// length is how long the longest row can take on an exponential schedule,
// which varies more for the few packets of a row than for all together. On a
// fixed one it is 0: the rows end with the whole.
//
//declscope:shared // AdHoc.Length bounds the whole with it
func (c *comparison) length() time.Duration {
	var length time.Duration
	for _, r := range c.rows {
		length = max(length, r.length)
	}
	return length
}

// run carries out all rows on r towards addr. offer and put take their events,
// and at the end that of the comparison.
//
// A row that cannot be set up ends the test before any row sends. Once they
// have started, a row that fails leaves the others running. The error is that
// of the first row that failed, as a rowError, or one of the control
// connection that they share.
//
//declscope:shared // AdHoc.Run hands over to it
func (c *comparison) run(ctx context.Context, r *Runner, addr netip.Addr, runID string, offer, put func(*gotwampv1.TestEvent)) (sender.Summary, error) {
	for _, row := range c.rows {
		row.plan.addr = addr
	}
	var err error
	if c.rows[0].plan.Full {
		c.connections = 1
		if err = c.runJoint(ctx, r, offer, put); c.refusedSecond(err) {
			one := err
			if row, ok := errors.AsType[rowError](err); ok {
				one = row.err // which row it was is chance
			}
			c.connections, c.separate = len(c.rows), one.Error()
			if err = c.runRows(ctx, r, nil, offer, put); err != nil {
				err = bothFailed(err, one)
			}
		}
	} else {
		err = c.runRows(ctx, r, nil, offer, put)
	}
	if err != nil {
		return sender.Summary{}, err
	}

	var total sender.Summary
	var failed error
	for i, row := range c.rows {
		// The failure of a row says more than that the others were stopped.
		stopped := errors.Is(failed, context.Canceled) && !errors.Is(row.err, context.Canceled)
		if row.err != nil && (stopped || failureEvent(failed) == nil) {
			failed = rowError{uint32(i), row.err} //nolint:gosec // G115: at most maxRows
		}
		if s := row.summary; s != nil {
			total.Sent += s.Sent
			total.Received += s.Received
			total.Lost += s.Lost
			total.Aborted = total.Aborted || s.Aborted
			if !total.Remote.IsValid() {
				total.Remote = s.Remote
			}
		}
	}
	put(&gotwampv1.TestEvent{Event: &gotwampv1.TestEvent_Comparison{Comparison: c.summaryProto(&total, runID)}})
	return total, failed
}

// runJoint is runRows for Full rows on one control connection.
func (c *comparison) runJoint(ctx context.Context, r *Runner, offer, put func(*gotwampv1.TestEvent)) error {
	control, err := r.connectJoint(ctx, &c.rows[0].plan, len(c.rows))
	if err != nil {
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		return err
	}
	defer control.Close()
	err = c.runRows(ctx, r, control, offer, put)
	if c.refusedSecond(err) {
		control.HangUp(ctx)
	}
	return err
}

// runRows carries out all rows, on control if it is not nil, and otherwise
// each by itself. Its error tells that they did not start; the results of rows
// that did are in them. With control the started events wait until all rows are
// ready, because they may have to be set up again without it.
func (c *comparison) runRows(ctx context.Context, r *Runner, control *sender.Control, offer, put func(*gotwampv1.TestEvent)) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	started := make([]*gotwampv1.TestEvent, len(c.rows))
	gate := &startGate{missing: len(c.rows), open: make(chan struct{}), opening: func() {
		for _, ev := range started {
			if ev != nil {
				put(ev)
			}
		}
	}}
	var wg sync.WaitGroup
	for i, row := range c.rows {
		index := uint32(i) //nolint:gosec // G115: at most maxRows
		mark := func(to func(*gotwampv1.TestEvent)) func(*gotwampv1.TestEvent) {
			return func(ev *gotwampv1.TestEvent) { ev.Row = &index; to(ev) }
		}
		tell := put
		if control != nil {
			tell = func(ev *gotwampv1.TestEvent) {
				if ev.GetStarted() != nil {
					started[i] = ev
				} else {
					put(ev)
				}
			}
		}
		row.plan.control = control
		wg.Go(func() {
			_, row.err = row.run(ctx, r, streamEvents{
				offer: mark(offer), put: mark(tell),
				packet: func(p sender.PacketResult) {
					if p.TOS >= 0 {
						row.replies[p.TOS>>2&63]++
					}
				},
				summary: func(s sender.Summary) { row.summary = &s },
				ready: func(ctx context.Context) (time.Time, error) {
					t0, err := gate.wait(ctx)
					return t0.Add(row.offset), err
				},
			})
			switch {
			case row.err == nil || gate.passed() || errors.Is(row.err, client.ErrAbandoned): // another row has the cause
			case control != nil && failedStage(row.err) == "start": // one command started all
				cancel(row.err)
			default:
				cancel(rowError{index, row.err})
			}
		})
	}
	wg.Wait()
	if !gate.passed() {
		return context.Cause(ctx)
	}
	return nil
}

// failedStage is the stage of err, or empty if it has none.
func failedStage(err error) string {
	if se, ok := errors.AsType[*schedule.StageError](err); ok {
		return se.Stage
	}
	return ""
}

// refusedSecond reports whether err, with which the rows failed on one control
// connection, may be due to their number: the Server took one of them, and then
// refused another one or closed the connection. Accept 3 is about the request
// itself (RFC 4656 §3.3), which would be the same on another connection.
func (c *comparison) refusedSecond(err error) bool {
	se, ok := errors.AsType[*schedule.StageError](err)
	if !ok || se.Stage != "request" || !slices.ContainsFunc(c.rows, func(r *comparisonRow) bool { return r.sid != nil }) {
		return false
	}
	if se.Accept != 0 {
		return wire.Accept(se.Accept) != wire.AcceptNotSupported //nolint:gosec // G115: an octet of the message
	}
	return connectionEnded(err)
}

// bothFailed is err, with which the rows failed on control connections of
// their own, with the reason one why they were not on a single one.
func bothFailed(err, one error) error {
	if errors.Is(err, context.Canceled) {
		return err
	}
	note := func(err error) error { return fmt.Errorf("%w (before, on one control connection: %v)", err, one) } //nolint:errorlint // only err is the cause
	row, inRow := errors.AsType[rowError](err)
	if inRow {
		err = row.err
	}
	if se, ok := errors.AsType[*schedule.StageError](err); ok {
		err = &schedule.StageError{Stage: se.Stage, Accept: se.Accept, Err: note(se.Err)}
	} else {
		err = note(err)
	}
	if inRow {
		return rowError{row.row, err}
	}
	return err
}

// summaryProto returns the results of the rows, judged by the thresholds.
func (c *comparison) summaryProto(total *sender.Summary, runID string) *gotwampv1.ComparisonSummary {
	sum := &gotwampv1.ComparisonSummary{
		Spec: c.spec, Sent: clamp32(total.Sent), Received: clamp32(total.Received), Lost: clamp32(total.Lost), Aborted: total.Aborted,
		ControlConnections: u32(c.connections), ControlSeparate: c.separate,
	}
	var base *stats.Baseline
	if s := c.rows[0].summary; s != nil {
		base = &stats.Baseline{Summary: &s.Summary, Aborted: s.Aborted, Invalid: s.Invalid}
	}
	outcome := gotwampv1.ThresholdOutcome_THRESHOLD_OUTCOME_PASSED
	for i, row := range c.rows {
		p := &gotwampv1.ComparisonRow{Value: row.value, Error: failureEvent(row.err).GetError(), DscpReceived: receivedProto(&row.replies)}
		verdict := &gotwampv1.ThresholdVerdict{Outcome: gotwampv1.ThresholdOutcome_THRESHOLD_OUTCOME_NOT_EVALUATED}
		if row.summary != nil {
			thresholds := c.thresholds
			if i == 0 { // it is not compared with itself
				thresholds = slices.DeleteFunc(slices.Clone(thresholds), stats.Threshold.Relative)
			}
			p.Summary = summaryFields(*row.summary, "", runID, row.spec, row.sid, gotwampv1.SummaryKind_SUMMARY_KIND_RUN)
			p.Summary.Quality, verdict = judge(*row.summary, row.spec, thresholds, base)
			p.Summary.Thresholds = verdict
		}
		switch verdict.GetOutcome() {
		case gotwampv1.ThresholdOutcome_THRESHOLD_OUTCOME_BREACHED:
			outcome = verdict.GetOutcome()
		case gotwampv1.ThresholdOutcome_THRESHOLD_OUTCOME_NOT_EVALUATED:
			if outcome == gotwampv1.ThresholdOutcome_THRESHOLD_OUTCOME_PASSED {
				outcome = verdict.GetOutcome()
			}
		}
		sum.Rows = append(sum.Rows, p)
	}
	if len(c.thresholds) > 0 {
		sum.Outcome = &outcome
	}
	return sum
}

// receivedProto converts the replies counted by DSCP; nil without any.
func receivedProto(replies *[64]uint64) *gotwampv1.DscpReceived {
	var d gotwampv1.DscpReceived
	for v, n := range replies {
		d.Count += n
		if n > replies[d.Mode] {
			d.Mode = uint32(v) //nolint:gosec // G115: 0-63
		}
	}
	if d.Count == 0 {
		return nil
	}
	d.Other = d.Count - replies[d.Mode]
	return &d
}

// startGate has the rows of a comparison wait for each other, so that none
// sends before all are set up.
type startGate struct {
	mu sync.Mutex
	// missing counts the rows that are not ready yet; broken is set when one
	// that was gave up, after which the gate stays closed.
	missing int
	broken  bool
	// open is closed when all are ready, and at is then their common start.
	open chan struct{}
	at   time.Time
	// opening, when set, is called before open is closed.
	opening func()
}

// wait returns the common start once every row waits for it, or the cause of
// the end of ctx.
func (g *startGate) wait(ctx context.Context) (time.Time, error) {
	g.mu.Lock()
	g.missing--
	if g.missing == 0 && !g.broken {
		if g.opening != nil {
			g.opening()
		}
		g.at = time.Now().Add(startLead)
		close(g.open)
	}
	g.mu.Unlock()
	select {
	case <-g.open:
		return g.at, nil
	case <-ctx.Done():
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.missing == 0 && !g.broken { // opened at the same moment
		return g.at, nil
	}
	g.broken = true
	return time.Time{}, context.Cause(ctx)
}

// passed reports whether the rows have started.
func (g *startGate) passed() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.missing == 0 && !g.broken
}
