// Package prom exports the results and the state of gotwampd as Prometheus
// metrics (SPEC §9.6), and serves /metrics and /healthz.
//
// The Collector is a store.ResultSink: it keeps per-session counters,
// histograms and the latest summary, and builds the metrics at scrape time.
// Sessions carry user labels of their own, so the label set of every metric
// is the session, target and mode labels plus the union of the user label
// names, empty where a session lacks one.
package prom

import (
	"bufio"
	"maps"
	"net/http"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	dto "github.com/prometheus/client_model/go"

	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/stats"
	"github.com/Akkanbe/gotwamp/internal/store"
)

// defaultBuckets are the delay histogram buckets of SPEC §9.2 rtt_buckets.
var defaultBuckets = []time.Duration{
	50 * time.Microsecond, 100 * time.Microsecond, 200 * time.Microsecond, 500 * time.Microsecond,
	time.Millisecond, 2 * time.Millisecond, 5 * time.Millisecond, 10 * time.Millisecond,
	20 * time.Millisecond, 50 * time.Millisecond, 100 * time.Millisecond, 200 * time.Millisecond,
	500 * time.Millisecond, time.Second,
}

// StoreStats are the counters of a database result store.
type StoreStats struct {
	Written, Dropped, Failed uint64
}

// OTLPStats are the counters of the OTLP exporter.
type OTLPStats struct {
	// Sent, Dropped and Failed count results.
	Sent, Dropped, Failed uint64
	// RejectedPoints counts data points refused out of accepted requests.
	RejectedPoints uint64
}

// Config parameterizes a Collector. Every source is optional; the metrics
// of a missing one are not exported.
type Config struct {
	// Buckets are the upper bounds of the delay histograms. Nil means
	// the rtt_buckets of SPEC §9.2.
	Buckets []time.Duration
	// Clock reports the clock state.
	Clock ClockSource
	// Reflector reports the reflector counters.
	Reflector ReflectorSource
	// Timestamping is the timestamping mode in effect: hardware, kernel or
	// userspace (tstamp.Mode.String).
	Timestamping string
	// Version and Commit identify the build in gotwamp_build_info.
	Version, Commit string
	// HardwareRejected reports the hardware receive timestamps not used
	// because they disagreed with the kernel's; nil without hardware
	// timestamping.
	HardwareRejected func() uint64
	// Delegation reports the ad hoc tests of delegated clients; nil where
	// nothing is delegated.
	Delegation func() DelegationStats
	// JSONLDropped reports the JSON Lines records dropped.
	JSONLDropped func() uint64
	// OTLP reports the counters of the OTLP exporter; nil without one.
	OTLP func() OTLPStats
	// Store reports the counters of a database result store; nil without
	// one.
	Store func() StoreStats
	// Health decides /healthz: nil or a nil error is 200.
	Health func() error
}

// Collector is the Prometheus collector of gotwampd. It implements
// prometheus.Collector and store.ResultSink, and is safe for concurrent use.
type Collector struct {
	cfg     Config
	buckets []float64

	mu       sync.Mutex
	sessions map[string]*sessionMetrics
}

// sessionMetrics holds what one session contributed.
type sessionMetrics struct {
	info *store.SessionInfo

	sent, received, lost   uint64
	dupForward, dupReverse uint64
	reordered              uint64
	notSentTooLarge        uint64
	sendErrors             uint64
	// The per-packet anomalies of SPEC §7.4, §7.6, §8.1 and §8.2.
	invalidRTT, negativeOWD, txMissing, txInvalid uint64
	unsupported                                   uint64
	discarded                                     discards
	// reflectedMismatch counts the replies that did not return the padding
	// asked to be reflected (RFC 6038).
	reflectedMismatch            uint64
	dscpRemarked, ecnCE          uint64
	rtt, forward, reverse, refl  histogram
	controlSetup                 histogram
	last                         *sender.Summary
	lastSuccess, lastSuccessSet  bool
	lastTime                     time.Time
	runsOK, runsFailed, runsSkip uint64
	runErrors                    map[string]uint64
	// thresholdResults counts the runs and windows by the outcome of their
	// thresholds, in the order of stats.Outcomes; lastVerdict is that of last.
	thresholdResults [len(stats.Outcomes)]uint64
	lastVerdict      stats.Verdict
}

// discards counts the replies not used for measurement by the reason label of
// gotwamp_sender_replies_discarded_total (SPEC §6.5, ADR 0016).
type discards struct {
	malformed, auth, late, stray, foreignSource uint64
}

func (d *discards) add(s *sender.Summary) {
	d.malformed += s.Malformed
	d.auth += s.AuthFailed
	d.late += s.Late
	d.stray += s.Stray
	d.foreignSource += s.ForeignSource
}

// collect exports every reason, those at zero too.
func (d *discards) collect(e emitter, desc *prometheus.Desc) {
	for _, x := range []struct {
		reason string
		n      uint64
	}{
		{"malformed", d.malformed},
		{"auth", d.auth},
		{"late", d.late},
		{"stray", d.stray},
		{"foreign_source", d.foreignSource},
	} {
		e.value(desc, prometheus.CounterValue, float64(x.n), x.reason)
	}
}

type histogram struct {
	counts []uint64 // per bucket, not cumulative; the last one is +Inf
	count  uint64
	sum    float64
}

// cloneInto returns an independent copy of h, whose counts it appends to
// backing.
func (h histogram) cloneInto(backing *[]uint64) histogram {
	if h.counts == nil {
		return h // nothing observed
	}
	start := len(*backing)
	*backing = append(*backing, h.counts...)
	h.counts = (*backing)[start:len(*backing):len(*backing)]
	return h
}

// snapshot copies the state of every session, sorted by name. The session
// info and the last summary are never modified once published, so the
// copies share them.
func (c *Collector) snapshot() []*sessionMetrics {
	out := c.copySessions()
	slices.SortFunc(out, func(a, b *sessionMetrics) int { return strings.Compare(a.info.Name, b.info.Name) })
	return out
}

// copySessions is the part of snapshot that holds the lock: it allocates
// little and does not sort.
func (c *Collector) copySessions() []*sessionMetrics {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]*sessionMetrics, 0, len(c.sessions))
	copies := make([]sessionMetrics, len(c.sessions))
	const histograms = 5 // of a session
	counts := make([]uint64, 0, len(c.sessions)*histograms*(len(c.buckets)+1))
	for _, m := range c.sessions {
		cp := &copies[len(out)]
		*cp = *m
		for _, h := range [histograms]*histogram{&cp.rtt, &cp.forward, &cp.reverse, &cp.refl, &cp.controlSetup} {
			*h = h.cloneInto(&counts)
		}
		cp.runErrors = maps.Clone(m.runErrors)
		out = append(out, cp)
	}
	return out
}

func (h *histogram) observe(bounds []float64, v float64) {
	if h.counts == nil {
		h.counts = make([]uint64, len(bounds)+1)
	}
	h.counts[sort.SearchFloat64s(bounds, v)]++
	h.count++
	h.sum += v
}

func (h *histogram) metric(desc *prometheus.Desc, bounds []float64) prometheus.Metric {
	cum := make(map[float64]uint64, len(bounds))
	var n uint64
	for i, ub := range bounds {
		if h.counts != nil {
			n += h.counts[i]
		}
		cum[ub] = n
	}
	return prometheus.MustNewConstHistogram(desc, h.count, h.sum, cum)
}

// New returns a Collector with no sessions.
func New(cfg Config) *Collector {
	if cfg.Buckets == nil {
		cfg.Buckets = defaultBuckets
	}
	b := make([]float64, len(cfg.Buckets))
	for i, d := range cfg.Buckets {
		b[i] = d.Seconds()
	}
	slices.Sort(b)
	return &Collector{cfg: cfg, buckets: slices.Compact(b), sessions: make(map[string]*sessionMetrics)}
}

// session returns the metrics of the session info. It is on the receive path:
// the packets of a run share one info.
func (c *Collector) session(info *store.SessionInfo) *sessionMetrics {
	if m := c.sessions[info.Name]; m != nil && m.info == info {
		return m
	}
	return c.define(info)
}

// define makes info the description of its session. A session redefined with
// other labels, the target among them, starts anew: the values of the old
// definition are not those of the new series.
func (c *Collector) define(info *store.SessionInfo) *sessionMetrics {
	m := c.sessions[info.Name]
	if m == nil || !m.info.SameSeries(info) {
		m = &sessionMetrics{runErrors: map[string]uint64{}}
		c.sessions[info.Name] = m
	}
	m.info = info
	return m
}

// Publish implements store.ResultSink. Ad hoc measurements (empty session
// name) are not exported.
func (c *Collector) Publish(e store.Event) {
	if e.Session.Name == "" {
		return
	}
	var verdict stats.Verdict
	if s := e.Summary; s != nil {
		_, verdict = e.Session.Criteria.Judge(&s.Summary, s.Aborted, s.Invalid)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	m := c.session(e.Session)
	switch e.Kind {
	case store.EventPacket:
		m.observe(c.buckets, e.Packet)
	case store.EventRunSummary, store.EventWindowSummary:
		s := e.Summary
		m.sent += s.Sent
		m.received += s.Received
		m.lost += s.Lost
		m.notSentTooLarge += s.NotSentTooLarge
		m.sendErrors += s.SendErrors
		m.dupForward += s.DupForward
		m.dupReverse += s.DupReverse
		m.reordered += s.Reordered
		m.invalidRTT += s.InvalidRTT
		m.negativeOWD += s.NegativeOWD
		m.txMissing += s.TxMissing
		m.txInvalid += s.TxInvalid
		m.reflectedMismatch += s.ReflectedMismatch
		m.unsupported += s.Unsupported
		m.discarded.add(s)
		m.dscpRemarked += s.DSCPReflected.Remarked
		m.ecnCE += s.DSCPReflected.CE
		// A run cut short, or one whose results may be wrong, is no success.
		if !s.Aborted && !s.Invalid {
			m.last = s
			m.lastSuccess, m.lastSuccessSet, m.lastTime = true, true, s.EndedAt
			m.runsOK++
			m.lastVerdict = verdict
			for i, o := range stats.Outcomes {
				if verdict.Outcome == o {
					m.thresholdResults[i]++
				}
			}
		}
	case store.EventRunError:
		m.lastSuccess, m.lastSuccessSet, m.lastTime = false, true, e.Time
		m.runsFailed++
		m.runErrors[e.Error.Stage]++
	case store.EventRunSkipped:
		m.runsSkip++
	case store.EventLost:
		// The summary counts it.
	}
}

// observe records one reply in the histograms: only first replies with
// usable timestamps, and one-way delays only when valid (SPEC §7.4).
func (m *sessionMetrics) observe(bounds []float64, p sender.PacketResult) {
	r := p.Result
	if r.Kind != stats.KindAccepted || !r.Metrics.DelayUsable || r.Metrics.RTT < 0 {
		return
	}
	m.rtt.observe(bounds, r.Metrics.RTT.Seconds())
	m.refl.observe(bounds, r.Metrics.ReflectorDelay.Seconds())
	if r.Metrics.OWDValid {
		m.forward.observe(bounds, r.Metrics.Forward.Seconds())
		m.reverse.observe(bounds, r.Metrics.Reverse.Seconds())
	}
}

// ObserveControlSetup records the time from connect to Start-Ack of a Full
// run of session.
func (c *Collector) ObserveControlSetup(session *store.SessionInfo, d time.Duration) {
	if session.Name == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.session(session).controlSetup.observe(c.buckets, d.Seconds())
}

// Forget drops the metrics of a deleted session.
func (c *Collector) Forget(session string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.sessions, session)
}

// Describe implements prometheus.Collector. It describes nothing: the
// label names depend on the sessions, so the Collector is unchecked.
func (c *Collector) Describe(chan<- *prometheus.Desc) {}

var labelName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

// reserved are the label names the Collector uses itself.
var reserved = map[string]bool{
	"session": true, "target": true, "mode": true, "direction": true, "stat": true,
	"kind": true, "result": true, "stage": true, "reason": true, "le": true,
}

// desc describes a metric by the labels it has besides those of the session.
func desc(name, help string, labels ...string) *prometheus.Desc {
	return prometheus.NewDesc(name, help, labels, nil)
}

// emitter sends the metrics of one session, or those of the daemon.
type emitter struct {
	ch chan<- prometheus.Metric
	// session are the label pairs of the session, sorted by name; nil for the
	// metrics of the daemon.
	session []*dto.LabelPair
}

// value sends one value; labels are the values of the labels of d.
func (e emitter) value(d *prometheus.Desc, t prometheus.ValueType, v float64, labels ...string) {
	e.send(prometheus.MustNewConstMetric(d, t, v, labels...))
}

func (e emitter) send(m prometheus.Metric) {
	if e.session != nil {
		m = sessionSeries{m, e.session}
	}
	e.ch <- m
}

// sessionSeries is a metric with the labels of its session added. The series of
// a session, 60 or so, share the pairs: a copy for each, which client_golang
// would make, is most of what a scrape allocates.
type sessionSeries struct {
	prometheus.Metric
	session []*dto.LabelPair
}

// Write implements prometheus.Metric.
func (s sessionSeries) Write(out *dto.Metric) error {
	if err := s.Metric.Write(out); err != nil {
		return err
	}
	if len(out.Label) == 0 {
		out.Label = s.session
		return nil
	}
	out.Label = slices.Concat(s.session, out.Label)
	slices.SortFunc(out.Label, func(a, b *dto.LabelPair) int { return strings.Compare(a.GetName(), b.GetName()) })
	return nil
}

// Collect implements prometheus.Collector. It holds the lock only to copy
// the per-session state: Publish runs on the receive path of every session
// and must not wait for a scrape (SPEC §4.4).
func (c *Collector) Collect(ch chan<- prometheus.Metric) {
	sessions := c.snapshot()

	// User labels the Collector cannot export are skipped. The configuration
	// rejects them, except the names starting with "__", which Prometheus
	// keeps for itself.
	keySet := map[string]bool{}
	for _, m := range sessions {
		for k := range m.info.Labels {
			if labelName.MatchString(k) && !reserved[k] && !strings.HasPrefix(k, "__") {
				keySet[k] = true
			}
		}
	}
	keys := sortedKeys(keySet)
	// No metric: it only gives MakeLabelPairs the names.
	names := prometheus.NewDesc("session", "", append([]string{"session", "target", "mode"}, keys...), nil)
	d := sessionDescs()

	for _, m := range sessions {
		lv := []string{m.info.Name, m.info.Target, m.info.Mode}
		for _, k := range keys {
			lv = append(lv, m.info.Labels[k])
		}
		c.collectSession(emitter{ch, prometheus.MakeLabelPairs(names, lv)}, d, m)
	}
	c.collectDaemon(emitter{ch: ch})
}

// Only the session labels vary between scrapes. The metric descriptors
// are immutable and can be shared across collectors.
var sessionDescs = sync.OnceValue(newDescs)

type descs struct {
	sent, received, lost, dup, reordered   *prometheus.Desc
	notSentTooLarge                        *prometheus.Desc
	sendErrors                             *prometheus.Desc
	invalidRTT, negativeOWD                *prometheus.Desc
	txMissing, txInvalid, unsupported      *prometheus.Desc
	discarded, reflectedMismatch           *prometheus.Desc
	dscpRemarked, ecnCE, lastDSCP          *prometheus.Desc
	rtt, forward, reverse, refl, setup     *prometheus.Desc
	lastRTT, lastForward, lastReverse      statDescs
	lastJitter, lastLoss, lastTime, lastOK *prometheus.Desc
	lastOWDValid, hops, runs, runErrors    *prometheus.Desc
	lastThresholds, thresholdResults       *prometheus.Desc
}

func newDescs() *descs {
	return &descs{
		sent:              desc("gotwamp_sender_packets_sent_total", "Test packets sent."),
		received:          desc("gotwamp_sender_packets_received_total", "Distinct test packets reflected back."),
		lost:              desc("gotwamp_sender_packets_lost_total", "Test packets with no reply within the timeout."),
		notSentTooLarge:   desc("gotwamp_sender_packets_not_sent_too_large_total", "Test packets that the host refused to send for their size, with dont_fragment. They are among the sent and the lost ones."),
		sendErrors:        desc("gotwamp_sender_packets_send_errors_total", "Test packets that were due and that the host could not send. They are neither among the sent nor among the lost ones."),
		dup:               desc("gotwamp_sender_packets_duplicate_total", "Duplicate replies, by the path that duplicated them.", "direction"),
		reordered:         desc("gotwamp_sender_packets_reordered_total", "Replies reordered (RFC 4737)."),
		invalidRTT:        desc("gotwamp_sender_invalid_rtt_total", "Replies with a negative RTT, left out of the statistics (a clock step)."),
		negativeOWD:       desc("gotwamp_sender_negative_owd_total", "Replies with a negative one-way delay, a sign of unsynchronized clocks."),
		txMissing:         desc("gotwamp_sender_tx_timestamp_missing_total", "Replies whose kernel transmit timestamp did not arrive in time."),
		txInvalid:         desc("gotwamp_sender_tx_timestamp_invalid_total", "Replies whose kernel transmit timestamp was rejected as inconsistent, so that the user-space T1 was used."),
		dscpRemarked:      desc("gotwamp_sender_dscp_remarked_total", "Test packets whose DSCP the forward path changed (RFC 7750)."),
		ecnCE:             desc("gotwamp_sender_ecn_ce_total", "Test packets marked Congestion Experienced on the forward path (RFC 7750)."),
		lastDSCP:          desc("gotwamp_sender_last_run_dscp_reflected", "Most frequent DSCP the reflector saw in the latest run or window (RFC 7750)."),
		discarded:         desc("gotwamp_sender_replies_discarded_total", "Datagrams received but not used for measurement, by reason.", "reason"),
		reflectedMismatch: desc("gotwamp_sender_reflected_mismatch_total", "Replies that did not return the padding asked to be reflected (RFC 6038 Reflect Octets)."),
		unsupported:       desc("gotwamp_sender_unsupported_timestamp_format_total", "Replies with timestamps that could not be converted, their format indicator being inconsistent, left out of the delays."),
		rtt:               desc("gotwamp_sender_rtt_seconds", "Round-trip time excluding the reflector's processing time."),
		forward:           desc("gotwamp_sender_forward_delay_seconds", "Forward one-way delay, of packets with valid one-way delays."),
		reverse:           desc("gotwamp_sender_reverse_delay_seconds", "Reverse one-way delay, of packets with valid one-way delays."),
		refl:              desc("gotwamp_sender_reflector_delay_seconds", "Reflector processing time, T3 - T2."),
		setup:             desc("gotwamp_sender_control_setup_seconds", "TWAMP-Control setup time, from connect to Start-Ack."),
		lastRTT:           newStatDescs("gotwamp_sender_last_run_rtt_seconds", "RTT statistics of the latest run or window."),
		lastForward:       newStatDescs("gotwamp_sender_last_run_forward_delay_seconds", "Forward delay statistics of the latest run or window, when valid."),
		lastReverse:       newStatDescs("gotwamp_sender_last_run_reverse_delay_seconds", "Reverse delay statistics of the latest run or window, when valid."),
		lastJitter:        desc("gotwamp_sender_last_run_jitter_seconds", "Delay variation of the latest run or window.", "kind"),
		lastLoss:          desc("gotwamp_sender_last_run_loss_ratio", "Loss ratio of the latest run or window."),
		lastTime:          desc("gotwamp_sender_last_run_timestamp_seconds", "End time of the latest run or window, as a Unix time."),
		lastOK:            desc("gotwamp_sender_last_run_success", "1 when the latest run completed, 0 when it failed."),
		lastOWDValid:      desc("gotwamp_sender_last_run_owd_valid", "1 when the one-way delays of the latest run are valid."),
		hops:              desc("gotwamp_sender_path_hops", "Most frequent hop count of the latest run.", "direction"),
		runs:              desc("gotwamp_sender_runs_total", "Runs and windows, by result.", "result"),
		runErrors:         desc("gotwamp_sender_run_errors_total", "Failed runs, by the stage that failed.", "stage"),
		lastThresholds:    desc("gotwamp_sender_last_run_thresholds", "Thresholds of the latest run or window, by outcome.", "result"),
		thresholdResults:  desc("gotwamp_sender_threshold_results_total", "Runs and windows compared with thresholds, by outcome.", "result"),
	}
}

func boolValue(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

func (c *Collector) collectSession(e emitter, d *descs, m *sessionMetrics) {
	counter, gauge := prometheus.CounterValue, prometheus.GaugeValue
	e.value(d.sent, counter, float64(m.sent))
	e.value(d.received, counter, float64(m.received))
	e.value(d.lost, counter, float64(m.lost))
	e.value(d.notSentTooLarge, counter, float64(m.notSentTooLarge))
	e.value(d.sendErrors, counter, float64(m.sendErrors))
	e.value(d.dup, counter, float64(m.dupForward), "forward")
	e.value(d.dup, counter, float64(m.dupReverse), "reverse")
	e.value(d.reordered, counter, float64(m.reordered))
	e.value(d.invalidRTT, counter, float64(m.invalidRTT))
	e.value(d.negativeOWD, counter, float64(m.negativeOWD))
	e.value(d.txMissing, counter, float64(m.txMissing))
	e.value(d.txInvalid, counter, float64(m.txInvalid))
	e.value(d.unsupported, counter, float64(m.unsupported))
	m.discarded.collect(e, d.discarded)
	e.value(d.reflectedMismatch, counter, float64(m.reflectedMismatch))
	e.value(d.dscpRemarked, counter, float64(m.dscpRemarked))
	e.value(d.ecnCE, counter, float64(m.ecnCE))
	e.send(m.rtt.metric(d.rtt, c.buckets))
	e.send(m.forward.metric(d.forward, c.buckets))
	e.send(m.reverse.metric(d.reverse, c.buckets))
	e.send(m.refl.metric(d.refl, c.buckets))
	if m.info.Mode == "full" {
		e.send(m.controlSetup.metric(d.setup, c.buckets))
	}
	e.value(d.runs, counter, float64(m.runsOK), "success")
	e.value(d.runs, counter, float64(m.runsFailed), "error")
	e.value(d.runs, counter, float64(m.runsSkip), "skipped")
	stages := make([]string, 0, len(m.runErrors))
	for s := range m.runErrors {
		stages = append(stages, s)
	}
	slices.Sort(stages)
	for _, s := range stages {
		e.value(d.runErrors, counter, float64(m.runErrors[s]), s)
	}
	m.collectThresholds(e, d)
	if m.lastSuccessSet {
		e.value(d.lastOK, gauge, boolValue(m.lastSuccess))
		e.value(d.lastTime, gauge, float64(m.lastTime.UnixNano())/1e9)
	}

	s := m.last
	if s == nil {
		return
	}
	e.value(d.lastLoss, gauge, s.LossRatio)
	e.value(d.lastOWDValid, gauge, boolValue(s.OWDValid))
	stat(e, d.lastRTT, s.RTT)
	if s.OWDValid {
		stat(e, d.lastForward, s.Forward)
		stat(e, d.lastReverse, s.Reverse)
	}
	j := s.Jitter
	jitter := []struct {
		kind    string
		v       time.Duration
		defined bool
	}{
		{"ipdv_mean", j.IPDVRTT.Mean, j.IPDVRTT.Count > 0},
		{"ipdv_max", j.IPDVRTT.Max, j.IPDVRTT.Count > 0},
		{"pdv_p95", j.PDV.P95, j.PDV.Count > 0},
		{"pdv_p99", j.PDV.P99, j.PDV.Count > 0},
		{"rfc3550", j.RFC3550, s.RTT.Count > 1},
		{"p95_p50", j.P95P50, s.RTT.Count > 0},
	}
	for _, x := range jitter {
		if x.defined {
			e.value(d.lastJitter, gauge, x.v.Seconds(), x.kind)
		}
	}
	if s.DSCPReflected.Count > 0 {
		e.value(d.lastDSCP, gauge, float64(s.DSCPReflected.Mode))
	}
	if s.ForwardHops.Count > 0 {
		e.value(d.hops, gauge, float64(s.ForwardHops.Mode), "forward")
	}
	if s.ReverseHops.Count > 0 {
		e.value(d.hops, gauge, float64(s.ReverseHops.Mode), "reverse")
	}
}

// collectThresholds exports the outcomes of the thresholds. A session that
// never had any has no such metrics.
func (m *sessionMetrics) collectThresholds(e emitter, d *descs) {
	if len(m.info.Criteria.Thresholds) > 0 || m.thresholdResults != [len(stats.Outcomes)]uint64{} {
		for i, o := range stats.Outcomes {
			e.value(d.thresholdResults, prometheus.CounterValue, float64(m.thresholdResults[i]), string(o))
		}
	}
	if m.lastVerdict.Outcome != "" {
		for _, o := range stats.Outcomes {
			e.value(d.lastThresholds, prometheus.GaugeValue, float64(len(m.lastVerdict.Conditions(o))), string(o))
		}
	}
}

// Every distribution uses the same seven stat values. Making them constant
// labels lets client_golang reuse the label pairs for every session and scrape.
type statDescs struct {
	min, mean, median, max, p95, p99, stddev *prometheus.Desc
}

func newStatDescs(name, help string) statDescs {
	label := func(stat string) *prometheus.Desc {
		return prometheus.NewDesc(name, help, nil, prometheus.Labels{"stat": stat})
	}
	return statDescs{
		min: label("min"), mean: label("mean"), median: label("median"), max: label("max"),
		p95: label("p95"), p99: label("p99"), stddev: label("stddev"),
	}
}

// stat exports the statistics of one distribution; an empty one has none
// (SPEC §7.5).
func stat(e emitter, d statDescs, dist stats.Distribution) {
	if dist.Count == 0 {
		return
	}
	e.value(d.min, prometheus.GaugeValue, dist.Min.Seconds())
	e.value(d.mean, prometheus.GaugeValue, dist.Mean.Seconds())
	e.value(d.median, prometheus.GaugeValue, dist.Median.Seconds())
	e.value(d.max, prometheus.GaugeValue, dist.Max.Seconds())
	e.value(d.p95, prometheus.GaugeValue, dist.P95.Seconds())
	e.value(d.p99, prometheus.GaugeValue, dist.P99.Seconds())
	e.value(d.stddev, prometheus.GaugeValue, dist.StdDev.Seconds())
}

// collectDaemon exports the reflector, clock and build metrics, which carry
// no session labels.
func (c *Collector) collectDaemon(e emitter) {
	counter, gauge := prometheus.CounterValue, prometheus.GaugeValue
	if src := c.cfg.Reflector; src != nil {
		snap := src.ReflectorSnapshot()
		recv := desc("gotwamp_reflector_packets_received_total", "Test packets received by the reflector.", "kind", "listener")
		refl := desc("gotwamp_reflector_packets_reflected_total", "Test packets reflected.", "kind", "listener")
		for _, l := range snap.Listeners {
			e.value(recv, counter, float64(l.Received), l.Kind, l.Listener)
			e.value(refl, counter, float64(l.Reflected), l.Kind, l.Listener)
		}
		drop := desc("gotwamp_reflector_packets_dropped_total", "Test packets dropped by the reflector, by reason.", "kind", "reason")
		for _, x := range snap.Dropped {
			e.value(drop, counter, float64(x.Count), x.Kind, x.Reason)
		}
		e.value(desc("gotwamp_reflector_control_connections_active", "Open TWAMP-Control connections."),
			gauge, float64(snap.ControlConnectionsActive))
		conns := desc("gotwamp_reflector_control_connections_total", "TWAMP-Control connections, by result.", "result")
		for _, k := range sortedKeys(snap.ControlConnections) {
			e.value(conns, counter, float64(snap.ControlConnections[k]), k)
		}
		active := desc("gotwamp_reflector_sessions_active", "Full sessions and Light flows with state.", "kind")
		for _, k := range sortedKeys(snap.SessionsActive) {
			e.value(active, gauge, float64(snap.SessionsActive[k]), k)
		}
		e.value(desc("gotwamp_reflector_light_flows_overflow_total", "Packets of new Light flows handled statelessly because the flow table, or the share of their source, was full."),
			counter, float64(snap.LightFlowsOverflow))
	}
	if src := c.cfg.Clock; src != nil {
		synced, maxErr := src.Status()
		e.value(desc("gotwamp_clock_synchronized", "1 when the local clock is synchronized."), gauge, boolValue(synced))
		e.value(desc("gotwamp_clock_max_error_seconds", "Maximum error of the local clock."), gauge, maxErr.Seconds())
	}
	if c.cfg.Timestamping != "" {
		e.value(desc("gotwamp_timestamping_mode", "The timestamping mode in effect.", "mode"), gauge, 1, c.cfg.Timestamping)
	}
	if c.cfg.HardwareRejected != nil {
		e.value(desc("gotwamp_timestamping_hardware_rejected_total", "Hardware receive timestamps not used because they disagreed with the kernel's by more than a millisecond."),
			counter, float64(c.cfg.HardwareRejected()))
	}
	if c.cfg.Delegation != nil {
		s := c.cfg.Delegation()
		tests := desc("gotwamp_delegated_tests_total", "Ad hoc tests of delegated clients, by how they ended.", "result")
		for _, r := range sortedKeys(s.Tests) {
			e.value(tests, counter, float64(s.Tests[r]), r)
		}
		refused := desc("gotwamp_delegated_tests_refused_total", "Ad hoc tests of delegated clients refused before anything was sent, by the bound.", "reason")
		for _, r := range sortedKeys(s.Refused) {
			e.value(refused, counter, float64(s.Refused[r]), r)
		}
		e.value(desc("gotwamp_delegated_tests_running", "Ad hoc tests of delegated clients running now."), gauge, float64(s.Running))
		e.value(desc("gotwamp_delegated_packets_sent_total", "Test packets sent for delegated clients."), counter, float64(s.PacketsSent))
		e.value(desc("gotwamp_delegated_budget_remaining_packets", "Packets that delegated clients can still ask for now."), gauge, float64(s.BudgetRemaining))
		clientRefused := desc("gotwamp_delegated_client_tests_refused_total", "Ad hoc tests of one delegated client refused before anything was sent.", "client")
		clientRunning := desc("gotwamp_delegated_client_tests_running", "Ad hoc tests of one delegated client running now.", "client")
		clientSent := desc("gotwamp_delegated_client_packets_sent_total", "Test packets sent for one delegated client.", "client")
		clientUsed := desc("gotwamp_delegated_client_budget_used_packets", "Packets of the budget of all delegated clients that one client takes now.", "client")
		for _, name := range sortedKeys(s.Clients) {
			cs := s.Clients[name]
			e.value(clientRefused, counter, float64(cs.Refused), name)
			e.value(clientRunning, gauge, float64(cs.Running), name)
			e.value(clientSent, counter, float64(cs.PacketsSent), name)
			e.value(clientUsed, gauge, float64(cs.BudgetUsed), name)
		}
	}
	if c.cfg.JSONLDropped != nil {
		e.value(desc("gotwamp_jsonl_dropped_total", "JSON Lines records dropped: the writer fell behind, could not write, or was stopped with records waiting."),
			counter, float64(c.cfg.JSONLDropped()))
	}
	if c.cfg.OTLP != nil {
		s := c.cfg.OTLP()
		e.value(desc("gotwamp_otlp_results_sent_total", "Results the OTLP receiver took."), counter, float64(s.Sent))
		e.value(desc("gotwamp_otlp_results_dropped_total", "Results not exported because the OTLP queue was full or gotwampd stopped."), counter, float64(s.Dropped))
		e.value(desc("gotwamp_otlp_results_failed_total", "Results the OTLP receiver refused or that were retried in vain."), counter, float64(s.Failed))
		e.value(desc("gotwamp_otlp_points_rejected_total", "Data points the OTLP receiver refused out of requests it took."), counter, float64(s.RejectedPoints))
	}
	if c.cfg.Store != nil {
		s := c.cfg.Store()
		e.value(desc("gotwamp_store_results_written_total", "Results committed to the result store's database."), counter, float64(s.Written))
		e.value(desc("gotwamp_store_results_dropped_total", "Results not kept because the database writer was behind."), counter, float64(s.Dropped))
		e.value(desc("gotwamp_store_results_failed_total", "Results the result store's database refused."), counter, float64(s.Failed))
	}
	e.value(desc("gotwamp_build_info", "Build information.", "version", "commit", "go_version"),
		gauge, 1, c.cfg.Version, c.cfg.Commit, runtime.Version())
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// Handler serves /metrics, with the Go runtime and process metrics, and
// /healthz.
func (c *Collector) Handler() http.Handler {
	reg := prometheus.NewRegistry()
	reg.MustRegister(c, collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	mux := http.NewServeMux()
	mux.Handle("/metrics", buffered(promhttp.HandlerFor(reg, promhttp.HandlerOpts{})))
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		if c.cfg.Health != nil {
			if err := c.cfg.Health(); err != nil {
				http.Error(w, err.Error(), http.StatusServiceUnavailable)
				return
			}
		}
		w.Header().Set("Content-Length", strconv.Itoa(3))
		_, _ = w.Write([]byte("ok\n"))
	})
	return mux
}

// scrapeBuffer is the size of the pieces in which the answer to a scrape is
// written. The encoder writes a line or less at a time, and the HTTP server
// passes on every 4 KiB of them: for an answer of hundreds of megabytes without
// compression that is a system call every few lines, here and in the client.
const scrapeBuffer = 64 << 10

// buffered is h with the body of its answer written in pieces of scrapeBuffer.
// The octets are the same.
func buffered(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := bufio.NewWriterSize(w, scrapeBuffer)
		h.ServeHTTP(bufferedResponse{w, body}, r)
		_ = body.Flush() // the client is gone
	})
}

// bufferedResponse is a ResponseWriter whose body goes through body.
type bufferedResponse struct {
	http.ResponseWriter
	body *bufio.Writer
}

func (b bufferedResponse) Write(p []byte) (int, error) { return b.body.Write(p) }
