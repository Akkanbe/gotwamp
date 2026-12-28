package otlp

import (
	"maps"
	"time"

	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/stats"
	"github.com/Akkanbe/gotwamp/internal/store"
)

// counter is a packet counter of the summaries. The names, translated by the
// rules of OpenTelemetry for Prometheus, are those of internal/export/prom:
// gotwamp.sender.packets.sent is gotwamp_sender_packets_sent_total.
//
//declscope:shared // metrics.go turns the counters into metrics
type counter struct {
	name, help string
	// key and attr are the attribute that tells the counters of one name
	// apart, empty for none.
	key, attr string
	//declscope:private
	value func(*sender.Summary) uint64
}

// counters are the packet counters exported. Entries of the same name become
// data points of one metric.
//
//declscope:shared // metrics.go turns the counters into metrics
var counters = [...]counter{
	{"gotwamp.sender.packets.sent", "Test packets sent.", "", "", func(s *sender.Summary) uint64 { return s.Sent }},
	{"gotwamp.sender.packets.received", "Distinct test packets reflected back.", "", "", func(s *sender.Summary) uint64 { return s.Received }},
	{"gotwamp.sender.packets.lost", "Test packets with no reply within the timeout.", "", "", func(s *sender.Summary) uint64 { return s.Lost }},
	{"gotwamp.sender.packets.not_sent_too_large", "Test packets that the host refused to send for their size, with dont_fragment. They are among the sent and the lost ones.", "", "", func(s *sender.Summary) uint64 { return s.NotSentTooLarge }},
	{"gotwamp.sender.packets.send_errors", "Test packets that were due and that the host could not send. They are neither among the sent nor among the lost ones.", "", "", func(s *sender.Summary) uint64 { return s.SendErrors }},
	{"gotwamp.sender.packets.duplicate", "Duplicate replies, by the path that duplicated them.", "direction", "forward", func(s *sender.Summary) uint64 { return s.DupForward }},
	{"gotwamp.sender.packets.duplicate", "Duplicate replies, by the path that duplicated them.", "direction", "reverse", func(s *sender.Summary) uint64 { return s.DupReverse }},
	{"gotwamp.sender.packets.reordered", "Replies reordered (RFC 4737).", "", "", func(s *sender.Summary) uint64 { return s.Reordered }},
	{"gotwamp.sender.replies.discarded", "Datagrams received but not used for measurement, by reason.", "reason", "malformed", func(s *sender.Summary) uint64 { return s.Malformed }},
	{"gotwamp.sender.replies.discarded", "Datagrams received but not used for measurement, by reason.", "reason", "auth", func(s *sender.Summary) uint64 { return s.AuthFailed }},
	{"gotwamp.sender.replies.discarded", "Datagrams received but not used for measurement, by reason.", "reason", "late", func(s *sender.Summary) uint64 { return s.Late }},
	{"gotwamp.sender.replies.discarded", "Datagrams received but not used for measurement, by reason.", "reason", "stray", func(s *sender.Summary) uint64 { return s.Stray }},
	{"gotwamp.sender.replies.discarded", "Datagrams received but not used for measurement, by reason.", "reason", "foreign_source", func(s *sender.Summary) uint64 { return s.ForeignSource }},
	{"gotwamp.sender.invalid_rtt", "Replies with a negative RTT, left out of the statistics (a clock step).", "", "", func(s *sender.Summary) uint64 { return s.InvalidRTT }},
	{"gotwamp.sender.negative_owd", "Replies with a negative one-way delay, a sign of unsynchronized clocks.", "", "", func(s *sender.Summary) uint64 { return s.NegativeOWD }},
	{"gotwamp.sender.tx_timestamp_missing", "Replies whose kernel transmit timestamp did not arrive in time.", "", "", func(s *sender.Summary) uint64 { return s.TxMissing }},
	{"gotwamp.sender.tx_timestamp_invalid", "Replies whose kernel transmit timestamp was rejected as inconsistent.", "", "", func(s *sender.Summary) uint64 { return s.TxInvalid }},
	{"gotwamp.sender.unsupported_timestamp_format", "Replies with timestamps that could not be converted, their format indicator being inconsistent, left out of the delays.", "", "", func(s *sender.Summary) uint64 { return s.Unsupported }},
	{"gotwamp.sender.reflected_mismatch", "Replies that did not return the padding asked to be reflected (RFC 6038).", "", "", func(s *sender.Summary) uint64 { return s.ReflectedMismatch }},
	{"gotwamp.sender.dscp_remarked", "Test packets whose DSCP the forward path changed (RFC 7750).", "", "", func(s *sender.Summary) uint64 { return s.DSCPReflected.Remarked }},
	{"gotwamp.sender.ecn_ce", "Test packets marked Congestion Experienced on the forward path (RFC 7750).", "", "", func(s *sender.Summary) uint64 { return s.DSCPReflected.CE }},
}

// Indexes of the results of runs, and their attribute values.
const (
	runOK = iota
	runFailed
	// runSkipped is the result of a run skipped while another is in progress.
	//
	//declscope:shared // metrics.go sends no other result with a skipped run
	runSkipped
)

// runResults are the values of the result attribute.
//
//declscope:shared // metrics.go exports a data point for each
var runResults = [...]string{runOK: "success", runFailed: "error", runSkipped: "skipped"}

// tally holds the values of the counters: totals, or those of one event.
//
//declscope:shared // metrics.go reads the values
type tally struct {
	packets [len(counters)]uint64
	runs    [len(runResults)]uint64
	// stages counts the failed runs by the stage that failed. The results in
	// the queue share the map with the totals: it is replaced, never changed.
	stages map[string]uint64
	// thresholds counts the runs and windows by the outcome of their
	// thresholds, in the order of stats.Outcomes.
	thresholds [len(stats.Outcomes)]uint64
}

// result is an event as it waits in the queue, with the counter values that
// go with it.
//
//declscope:shared // the unit the exporter queues and metrics.go converts
type result struct {
	event store.Event
	// good reports a summary whose statistics can be trusted: neither
	// aborted nor invalid.
	good bool
	// start and end are the time range of the statistics of the event.
	start, end time.Time
	// since is the start of the counters: that of the series when they are
	// cumulative, or of the event.
	since time.Time
	tally tally
	// beforeSkip reports, for cumulative counters, that the session has
	// skipped a run since end, so that the point of the skipped runs would go
	// back in time.
	beforeSkip bool
	// verdict is the outcome of the thresholds of a good summary.
	verdict stats.Verdict
}

// counts keeps the counters of the sessions. It is not safe for concurrent
// use.
//
//declscope:shared // the exporter keeps one
type counts struct {
	//declscope:private
	delta bool
	// epoch is the time from which the counters of a session not seen yet
	// count.
	//
	//declscope:private
	epoch time.Time
	//declscope:private
	sessions map[string]*sessionCounts
}

// sessionCounts are the totals of one session.
type sessionCounts struct {
	info  *store.SessionInfo
	since time.Time
	// last are the ends of the latest summary (runOK, whether the run was a
	// success or not), failure and skipped run. Each of the three advances
	// series of its own.
	last  [len(runResults)]time.Time
	total tally
}

// newCounts returns counters that start at now. With delta, each result
// carries its own values only.
//
//declscope:shared // the exporter keeps one
func newCounts(delta bool, now time.Time) *counts {
	return &counts{delta: delta, epoch: now, sessions: map[string]*sessionCounts{}}
}

// add counts e and returns it with the counter values to export.
//
//declscope:shared // Publish counts every event
func (c *counts) add(e store.Event) result {
	r := result{event: e, end: e.Time, start: e.Time}
	if s := e.Summary; s != nil {
		r.start, r.end = s.StartedAt, s.EndedAt
		r.good = !s.Aborted && !s.Invalid
	}
	if !r.start.Before(r.end) {
		// A failure is an instant, but a data point covers a time range.
		r.start = r.end.Add(-time.Nanosecond)
	}
	t := c.session(e.Session, r.start, r.end)

	kind := runOK
	switch e.Kind {
	case store.EventRunError:
		kind = runFailed
		r.tally.runs[runFailed] = 1
		r.tally.stages = map[string]uint64{e.Error.Stage: 1}
		stages := maps.Clone(t.total.stages)
		if stages == nil {
			stages = map[string]uint64{}
		}
		stages[e.Error.Stage]++
		t.total.stages = stages
	case store.EventRunSkipped:
		kind = runSkipped
		r.tally.runs[runSkipped] = 1
	default:
		for i := range counters {
			r.tally.packets[i] = counters[i].value(e.Summary)
		}
		if r.good {
			r.tally.runs[runOK] = 1
			_, r.verdict = e.Session.Criteria.Judge(&e.Summary.Summary, false, false)
			for i, o := range stats.Outcomes {
				if r.verdict.Outcome == o { // none without thresholds
					r.tally.thresholds[i] = 1
				}
			}
		}
	}
	for i, v := range r.tally.packets {
		t.total.packets[i] += v
	}
	for i, v := range r.tally.runs {
		t.total.runs[i] += v
	}
	for i, v := range r.tally.thresholds {
		t.total.thresholds[i] += v
	}

	r.since = r.start
	if c.delta {
		// The windows of a continuous session overlap by the time the last
		// replies take; the time ranges of a delta counter must not. An end
		// before the last one means that the clock was stepped back.
		if last := t.last[kind]; last.After(r.since) && last.Before(r.end) {
			r.since = last
		}
		t.last[kind] = r.end
		return r
	}
	r.beforeSkip = r.end.Before(t.last[runSkipped])
	t.last[kind] = r.end
	r.since = t.since
	r.tally = t.total
	return r
}

// session returns the totals of the session info, whose latest event lasted
// from start to end. A session whose target, mode or labels changed is another
// series and starts from zero. So does one whose clock was set back to before
// the start of its counters: a sum that starts after its own time is not valid.
func (c *counts) session(info *store.SessionInfo, start, end time.Time) *sessionCounts {
	t := c.sessions[info.Name]
	switch {
	case t == nil:
		since := c.epoch
		if start.Before(since) {
			since = start
		}
		t = &sessionCounts{since: since}
		c.sessions[info.Name] = t
	case !t.info.SameSeries(info), !c.delta && end.Before(t.since):
		t = &sessionCounts{since: start}
		c.sessions[info.Name] = t
	}
	t.info = info
	return t
}

// forget drops the totals of session at now.
//
//declscope:shared // Forget
func (c *counts) forget(session string, now time.Time) {
	if _, ok := c.sessions[session]; ok {
		delete(c.sessions, session)
		c.epoch = now
	}
}
