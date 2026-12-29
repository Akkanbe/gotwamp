package prom

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/stats"
	"github.com/Akkanbe/gotwamp/internal/store"
)

var (
	end   = time.Date(2026, 10, 4, 0, 0, 0, 0, time.UTC)
	alpha = &store.SessionInfo{Name: "alpha", Target: "192.0.2.10", Mode: "light", Labels: map[string]string{"site": "tokyo"}}
	beta  = &store.SessionInfo{Name: "beta", Target: "192.0.2.11", Mode: "full", Labels: map[string]string{"link": "primary", "bad-name": "x", "mode": "y"}}
)

func ms(v float64) time.Duration { return time.Duration(v * float64(time.Millisecond)) }

func packet(kind stats.Kind, rtt, fwd, rev float64, valid bool) store.Event {
	return store.Event{Kind: store.EventPacket, Session: alpha, Packet: sender.PacketResult{Result: stats.Result{
		Kind: kind,
		Metrics: stats.Metrics{
			RTT: ms(rtt), Forward: ms(fwd), Reverse: ms(rev), ReflectorDelay: ms(0.5),
			DelayUsable: true, OWDValid: valid,
		},
	}}}
}

func dist(lo, mean, median, hi, p95, p99, sd float64) stats.Distribution {
	return stats.Distribution{
		Count: 2, Min: ms(lo), Mean: ms(mean), Median: ms(median), Max: ms(hi),
		P95: ms(p95), P99: ms(p99), StdDev: ms(sd),
	}
}

// scenario feeds two sessions: alpha had a run and then a failure; beta, a
// Full session, had one run with valid one-way delays.
func scenario(c *Collector) {
	c.Publish(packet(stats.KindAccepted, 5, 2, 3, true))
	c.Publish(packet(stats.KindAccepted, 20, 9, 11, false))
	c.Publish(packet(stats.KindDupReverse, 1, 1, 1, true))
	c.Publish(packet(stats.KindAccepted, -1, 1, 1, true))
	rtt := dist(5, 12.5, 12.5, 20, 19.25, 19.85, 10)
	c.Publish(store.Event{Kind: store.EventRunSummary, Time: end, Session: alpha, Summary: &sender.Summary{
		Summary: stats.Summary{
			Sent: 10, Received: 8, Lost: 2, DupReverse: 1, Reordered: 1, LossRatio: 0.2, RTT: rtt,
			Jitter: stats.Jitter{
				IPDVRTT: stats.Distribution{Count: 1, Mean: ms(15), Max: ms(15)},
				PDV:     stats.Distribution{Count: 2, P95: ms(14.25), P99: ms(14.85)},
				RFC3550: ms(1), P95P50: ms(6.75),
			},
			ForwardHops: stats.Hops{Count: 2, Mode: 4},
		},
		EndedAt: end,
	}})
	c.Publish(store.Event{Kind: store.EventRunSkipped, Session: alpha})
	c.Publish(store.Event{Kind: store.EventRunError, Time: end.Add(time.Minute), Session: alpha, Error: &store.RunError{Stage: "connect"}})
	c.Publish(store.Event{Kind: store.EventRunSummary, Session: alpha, Summary: &sender.Summary{
		Summary: stats.Summary{Sent: 3, Pending: 3}, Aborted: true,
	}})

	fwd := stats.Distribution{Count: 1, Min: ms(4), Mean: ms(4), Median: ms(4), Max: ms(4), P95: ms(4), P99: ms(4)}
	c.Publish(store.Event{Kind: store.EventWindowSummary, Time: end, Session: beta, Summary: &sender.Summary{
		Summary: stats.Summary{Sent: 5, Received: 5, OWDValid: true, Forward: fwd, Reverse: fwd},
		EndedAt: end,
	}})
	c.ObserveControlSetup(beta, ms(5))

	// Ad hoc measurements are not exported.
	adhoc := &store.SessionInfo{Target: "192.0.2.12"}
	c.Publish(store.Event{Kind: store.EventRunSummary, Session: adhoc, Summary: &sender.Summary{Summary: stats.Summary{Sent: 1}}})
	c.ObserveControlSetup(adhoc, time.Second)
}

const (
	a = `link="",mode="light",session="alpha",site="tokyo",target="192.0.2.10"`
	b = `link="primary",mode="full",session="beta",site="",target="192.0.2.11"`
)

// sortedLabels inserts extra into the label set base, keeping the names sorted as the
// exposition format writes them.
func sortedLabels(base, extra string) string {
	pairs := append(strings.Split(base, ","), extra)
	slices.Sort(pairs)
	return strings.Join(pairs, ",")
}

func TestSessionMetrics(t *testing.T) {
	c := New(Config{Buckets: []time.Duration{10 * time.Millisecond, time.Millisecond}})
	scenario(c)
	g := func(v float64) string { return fmt.Sprint(v) }
	tests := map[string]string{
		"gotwamp_sender_packets_sent_total": `
# HELP gotwamp_sender_packets_sent_total Test packets sent.
# TYPE gotwamp_sender_packets_sent_total counter
gotwamp_sender_packets_sent_total{` + a + `} 13
gotwamp_sender_packets_sent_total{` + b + `} 5
`,
		"gotwamp_sender_packets_duplicate_total": `
# HELP gotwamp_sender_packets_duplicate_total Duplicate replies, by the path that duplicated them.
# TYPE gotwamp_sender_packets_duplicate_total counter
gotwamp_sender_packets_duplicate_total{` + sortedLabels(a, `direction="forward"`) + `} 0
gotwamp_sender_packets_duplicate_total{` + sortedLabels(a, `direction="reverse"`) + `} 1
gotwamp_sender_packets_duplicate_total{` + sortedLabels(b, `direction="forward"`) + `} 0
gotwamp_sender_packets_duplicate_total{` + sortedLabels(b, `direction="reverse"`) + `} 0
`,
		// The duplicate and the negative RTT are not observed.
		"gotwamp_sender_rtt_seconds": `
# HELP gotwamp_sender_rtt_seconds Round-trip time excluding the reflector's processing time.
# TYPE gotwamp_sender_rtt_seconds histogram
gotwamp_sender_rtt_seconds_bucket{` + a + `,le="0.001"} 0
gotwamp_sender_rtt_seconds_bucket{` + a + `,le="0.01"} 1
gotwamp_sender_rtt_seconds_bucket{` + a + `,le="+Inf"} 2
gotwamp_sender_rtt_seconds_sum{` + a + `} ` + g(ms(5).Seconds()+ms(20).Seconds()) + `
gotwamp_sender_rtt_seconds_count{` + a + `} 2
gotwamp_sender_rtt_seconds_bucket{` + b + `,le="0.001"} 0
gotwamp_sender_rtt_seconds_bucket{` + b + `,le="0.01"} 0
gotwamp_sender_rtt_seconds_bucket{` + b + `,le="+Inf"} 0
gotwamp_sender_rtt_seconds_sum{` + b + `} 0
gotwamp_sender_rtt_seconds_count{` + b + `} 0
`,
		// Only the packet with valid one-way delays.
		"gotwamp_sender_forward_delay_seconds": `
# HELP gotwamp_sender_forward_delay_seconds Forward one-way delay, of packets with valid one-way delays.
# TYPE gotwamp_sender_forward_delay_seconds histogram
gotwamp_sender_forward_delay_seconds_bucket{` + a + `,le="0.001"} 0
gotwamp_sender_forward_delay_seconds_bucket{` + a + `,le="0.01"} 1
gotwamp_sender_forward_delay_seconds_bucket{` + a + `,le="+Inf"} 1
gotwamp_sender_forward_delay_seconds_sum{` + a + `} 0.002
gotwamp_sender_forward_delay_seconds_count{` + a + `} 1
gotwamp_sender_forward_delay_seconds_bucket{` + b + `,le="0.001"} 0
gotwamp_sender_forward_delay_seconds_bucket{` + b + `,le="0.01"} 0
gotwamp_sender_forward_delay_seconds_bucket{` + b + `,le="+Inf"} 0
gotwamp_sender_forward_delay_seconds_sum{` + b + `} 0
gotwamp_sender_forward_delay_seconds_count{` + b + `} 0
`,
		// Only Full sessions have a control setup.
		"gotwamp_sender_control_setup_seconds": `
# HELP gotwamp_sender_control_setup_seconds TWAMP-Control setup time, from connect to Start-Ack.
# TYPE gotwamp_sender_control_setup_seconds histogram
gotwamp_sender_control_setup_seconds_bucket{` + b + `,le="0.001"} 0
gotwamp_sender_control_setup_seconds_bucket{` + b + `,le="0.01"} 1
gotwamp_sender_control_setup_seconds_bucket{` + b + `,le="+Inf"} 1
gotwamp_sender_control_setup_seconds_sum{` + b + `} 0.005
gotwamp_sender_control_setup_seconds_count{` + b + `} 1
`,
		"gotwamp_sender_last_run_rtt_seconds": `
# HELP gotwamp_sender_last_run_rtt_seconds RTT statistics of the latest run or window.
# TYPE gotwamp_sender_last_run_rtt_seconds gauge
gotwamp_sender_last_run_rtt_seconds{` + sortedLabels(a, `stat="min"`) + `} 0.005
gotwamp_sender_last_run_rtt_seconds{` + sortedLabels(a, `stat="mean"`) + `} 0.0125
gotwamp_sender_last_run_rtt_seconds{` + sortedLabels(a, `stat="median"`) + `} 0.0125
gotwamp_sender_last_run_rtt_seconds{` + sortedLabels(a, `stat="max"`) + `} 0.02
gotwamp_sender_last_run_rtt_seconds{` + sortedLabels(a, `stat="p95"`) + `} 0.01925
gotwamp_sender_last_run_rtt_seconds{` + sortedLabels(a, `stat="p99"`) + `} 0.01985
gotwamp_sender_last_run_rtt_seconds{` + sortedLabels(a, `stat="stddev"`) + `} 0.01
`,
		// Exported only when valid: beta's, not alpha's.
		"gotwamp_sender_last_run_forward_delay_seconds": `
# HELP gotwamp_sender_last_run_forward_delay_seconds Forward delay statistics of the latest run or window, when valid.
# TYPE gotwamp_sender_last_run_forward_delay_seconds gauge
gotwamp_sender_last_run_forward_delay_seconds{` + sortedLabels(b, `stat="min"`) + `} 0.004
gotwamp_sender_last_run_forward_delay_seconds{` + sortedLabels(b, `stat="mean"`) + `} 0.004
gotwamp_sender_last_run_forward_delay_seconds{` + sortedLabels(b, `stat="median"`) + `} 0.004
gotwamp_sender_last_run_forward_delay_seconds{` + sortedLabels(b, `stat="max"`) + `} 0.004
gotwamp_sender_last_run_forward_delay_seconds{` + sortedLabels(b, `stat="p95"`) + `} 0.004
gotwamp_sender_last_run_forward_delay_seconds{` + sortedLabels(b, `stat="p99"`) + `} 0.004
gotwamp_sender_last_run_forward_delay_seconds{` + sortedLabels(b, `stat="stddev"`) + `} 0
`,
		"gotwamp_sender_last_run_jitter_seconds": `
# HELP gotwamp_sender_last_run_jitter_seconds Delay variation of the latest run or window.
# TYPE gotwamp_sender_last_run_jitter_seconds gauge
gotwamp_sender_last_run_jitter_seconds{` + sortedLabels(a, `kind="ipdv_mean"`) + `} 0.015
gotwamp_sender_last_run_jitter_seconds{` + sortedLabels(a, `kind="ipdv_max"`) + `} 0.015
gotwamp_sender_last_run_jitter_seconds{` + sortedLabels(a, `kind="pdv_p95"`) + `} 0.01425
gotwamp_sender_last_run_jitter_seconds{` + sortedLabels(a, `kind="pdv_p99"`) + `} 0.01485
gotwamp_sender_last_run_jitter_seconds{` + sortedLabels(a, `kind="rfc3550"`) + `} 0.001
gotwamp_sender_last_run_jitter_seconds{` + sortedLabels(a, `kind="p95_p50"`) + `} 0.00675
`,
		// alpha's last run failed after its last summary.
		"gotwamp_sender_last_run_success gotwamp_sender_last_run_timestamp_seconds gotwamp_sender_last_run_loss_ratio gotwamp_sender_last_run_owd_valid": `
# HELP gotwamp_sender_last_run_success 1 when the latest run completed, 0 when it failed.
# TYPE gotwamp_sender_last_run_success gauge
gotwamp_sender_last_run_success{` + a + `} 0
gotwamp_sender_last_run_success{` + b + `} 1
# HELP gotwamp_sender_last_run_timestamp_seconds End time of the latest run or window, as a Unix time.
# TYPE gotwamp_sender_last_run_timestamp_seconds gauge
gotwamp_sender_last_run_timestamp_seconds{` + a + `} ` + g(float64(end.Add(time.Minute).Unix())) + `
gotwamp_sender_last_run_timestamp_seconds{` + b + `} ` + g(float64(end.Unix())) + `
# HELP gotwamp_sender_last_run_loss_ratio Loss ratio of the latest run or window.
# TYPE gotwamp_sender_last_run_loss_ratio gauge
gotwamp_sender_last_run_loss_ratio{` + a + `} 0.2
gotwamp_sender_last_run_loss_ratio{` + b + `} 0
# HELP gotwamp_sender_last_run_owd_valid 1 when the one-way delays of the latest run are valid.
# TYPE gotwamp_sender_last_run_owd_valid gauge
gotwamp_sender_last_run_owd_valid{` + a + `} 0
gotwamp_sender_last_run_owd_valid{` + b + `} 1
`,
		"gotwamp_sender_path_hops gotwamp_sender_runs_total gotwamp_sender_run_errors_total": `
# HELP gotwamp_sender_path_hops Most frequent hop count of the latest run.
# TYPE gotwamp_sender_path_hops gauge
gotwamp_sender_path_hops{` + sortedLabels(a, `direction="forward"`) + `} 4
# HELP gotwamp_sender_runs_total Runs and windows, by result.
# TYPE gotwamp_sender_runs_total counter
gotwamp_sender_runs_total{` + sortedLabels(a, `result="success"`) + `} 1
gotwamp_sender_runs_total{` + sortedLabels(a, `result="error"`) + `} 1
gotwamp_sender_runs_total{` + sortedLabels(a, `result="skipped"`) + `} 1
gotwamp_sender_runs_total{` + sortedLabels(b, `result="success"`) + `} 1
gotwamp_sender_runs_total{` + sortedLabels(b, `result="error"`) + `} 0
gotwamp_sender_runs_total{` + sortedLabels(b, `result="skipped"`) + `} 0
# HELP gotwamp_sender_run_errors_total Failed runs, by the stage that failed.
# TYPE gotwamp_sender_run_errors_total counter
gotwamp_sender_run_errors_total{` + sortedLabels(a, `stage="connect"`) + `} 1
`,
	}
	for names, want := range tests {
		t.Run(strings.Fields(names)[0], func(t *testing.T) {
			if err := testutil.CollectAndCompare(c, strings.NewReader(want), strings.Fields(names)...); err != nil {
				t.Error(err)
			}
		})
	}

	if n := testutil.CollectAndCount(c, "gotwamp_sender_packets_received_total"); n != 2 {
		t.Errorf("%d received series", n)
	}
	c.Forget("alpha")
	if n := testutil.CollectAndCount(c, "gotwamp_sender_packets_received_total"); n != 1 {
		t.Errorf("%d received series after Forget", n)
	}
}

// TestThresholdMetrics: the gauge has the conditions of the latest run that
// completed, and the counter every one of them; a session without thresholds
// has neither.
func TestThresholdMetrics(t *testing.T) {
	list, err := stats.ParseThresholds("loss>10%,rtt.max>1s,dup>0")
	if err != nil {
		t.Fatal(err)
	}
	info := &store.SessionInfo{Name: "a", Target: "192.0.2.10", Mode: "light", Criteria: stats.Criteria{Thresholds: list}}
	c := New(Config{})
	run := func(info *store.SessionInfo, lost uint64, aborted bool) {
		s := &sender.Summary{Summary: stats.Summary{Sent: 10, Lost: lost, Received: 10 - lost}, Aborted: aborted, EndedAt: end}
		s.RTT.Count = s.Received
		c.Publish(store.Event{Kind: store.EventRunSummary, Time: end, Session: info, Summary: s})
	}
	run(alpha, 5, false)
	run(info, 0, false)
	run(info, 5, false)
	run(info, 10, false)
	run(info, 0, true) // does not count
	const labels = `session="a",site="",target="192.0.2.10"`
	if err := testutil.CollectAndCompare(c, strings.NewReader(`
# HELP gotwamp_sender_last_run_thresholds Thresholds of the latest run or window, by outcome.
# TYPE gotwamp_sender_last_run_thresholds gauge
gotwamp_sender_last_run_thresholds{mode="light",result="breached",`+labels+`} 1
gotwamp_sender_last_run_thresholds{mode="light",result="not_evaluated",`+labels+`} 2
gotwamp_sender_last_run_thresholds{mode="light",result="passed",`+labels+`} 0
# HELP gotwamp_sender_threshold_results_total Runs and windows compared with thresholds, by outcome.
# TYPE gotwamp_sender_threshold_results_total counter
gotwamp_sender_threshold_results_total{mode="light",result="breached",`+labels+`} 2
gotwamp_sender_threshold_results_total{mode="light",result="not_evaluated",`+labels+`} 0
gotwamp_sender_threshold_results_total{mode="light",result="passed",`+labels+`} 1
`), "gotwamp_sender_last_run_thresholds", "gotwamp_sender_threshold_results_total"); err != nil {
		t.Error(err)
	}
	if problems, err := testutil.CollectAndLint(c); err != nil || len(problems) > 0 {
		t.Errorf("lint: %v, %v", problems, err)
	}
}

func TestLint(t *testing.T) {
	c := New(Config{
		Clock:        clockFunc(func() (bool, time.Duration) { return true, time.Millisecond }),
		Reflector:    ReflectorSourceFunc(snapshot),
		Timestamping: "kernel",
		JSONLDropped: func() uint64 { return 0 },

		HardwareRejected: func() uint64 { return 0 },
	})
	scenario(c)
	problems, err := testutil.CollectAndLint(c)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range problems {
		t.Errorf("%s: %s", p.Metric, p.Text)
	}
}

type clockFunc func() (bool, time.Duration)

func (f clockFunc) Status() (bool, time.Duration) { return f() }

func snapshot() ReflectorSnapshot {
	return ReflectorSnapshot{
		Listeners: []ReflectorListener{
			{Kind: "light", Listener: "0.0.0.0:862", Received: 10, Reflected: 9},
			{Kind: "full", Listener: "[::]:20000", Received: 4, Reflected: 4},
		},
		Dropped:                  []ReflectorDrops{{Kind: "light", Reason: "acl", Count: 1}},
		ControlConnectionsActive: 2,
		ControlConnections:       map[string]uint64{"accepted": 5, "rejected": 1},
		SessionsActive:           map[string]int{"full": 1, "light": 3},
		LightFlowsOverflow:       7,
	}
}

func TestDaemonMetrics(t *testing.T) {
	c := New(Config{
		Clock:        clockFunc(func() (bool, time.Duration) { return true, 250 * time.Microsecond }),
		Reflector:    ReflectorSourceFunc(snapshot),
		Timestamping: "userspace",
		Version:      "v0.9.0",
		Commit:       "abc1234",
		JSONLDropped: func() uint64 { return 3 },

		HardwareRejected: func() uint64 { return 37 },
	})
	want := `
# HELP gotwamp_build_info Build information.
# TYPE gotwamp_build_info gauge
gotwamp_build_info{commit="abc1234",go_version="` + runtime.Version() + `",version="v0.9.0"} 1
# HELP gotwamp_clock_max_error_seconds Maximum error of the local clock.
# TYPE gotwamp_clock_max_error_seconds gauge
gotwamp_clock_max_error_seconds 0.00025
# HELP gotwamp_clock_synchronized 1 when the local clock is synchronized.
# TYPE gotwamp_clock_synchronized gauge
gotwamp_clock_synchronized 1
# HELP gotwamp_jsonl_dropped_total JSON Lines records dropped: the writer fell behind, could not write, or was stopped with records waiting.
# TYPE gotwamp_jsonl_dropped_total counter
gotwamp_jsonl_dropped_total 3
# HELP gotwamp_reflector_control_connections_active Open TWAMP-Control connections.
# TYPE gotwamp_reflector_control_connections_active gauge
gotwamp_reflector_control_connections_active 2
# HELP gotwamp_reflector_control_connections_total TWAMP-Control connections, by result.
# TYPE gotwamp_reflector_control_connections_total counter
gotwamp_reflector_control_connections_total{result="accepted"} 5
gotwamp_reflector_control_connections_total{result="rejected"} 1
# HELP gotwamp_reflector_light_flows_overflow_total Packets of new Light flows handled statelessly because the flow table, or the share of their source, was full.
# TYPE gotwamp_reflector_light_flows_overflow_total counter
gotwamp_reflector_light_flows_overflow_total 7
# HELP gotwamp_reflector_packets_dropped_total Test packets dropped by the reflector, by reason.
# TYPE gotwamp_reflector_packets_dropped_total counter
gotwamp_reflector_packets_dropped_total{kind="light",reason="acl"} 1
# HELP gotwamp_reflector_packets_received_total Test packets received by the reflector.
# TYPE gotwamp_reflector_packets_received_total counter
gotwamp_reflector_packets_received_total{kind="full",listener="[::]:20000"} 4
gotwamp_reflector_packets_received_total{kind="light",listener="0.0.0.0:862"} 10
# HELP gotwamp_reflector_packets_reflected_total Test packets reflected.
# TYPE gotwamp_reflector_packets_reflected_total counter
gotwamp_reflector_packets_reflected_total{kind="full",listener="[::]:20000"} 4
gotwamp_reflector_packets_reflected_total{kind="light",listener="0.0.0.0:862"} 9
# HELP gotwamp_reflector_sessions_active Full sessions and Light flows with state.
# TYPE gotwamp_reflector_sessions_active gauge
gotwamp_reflector_sessions_active{kind="full"} 1
gotwamp_reflector_sessions_active{kind="light"} 3
# HELP gotwamp_timestamping_hardware_rejected_total Hardware receive timestamps not used because they disagreed with the kernel's by more than a millisecond.
# TYPE gotwamp_timestamping_hardware_rejected_total counter
gotwamp_timestamping_hardware_rejected_total 37
# HELP gotwamp_timestamping_mode The timestamping mode in effect.
# TYPE gotwamp_timestamping_mode gauge
gotwamp_timestamping_mode{mode="userspace"} 1
`
	if err := testutil.CollectAndCompare(c, strings.NewReader(want)); err != nil {
		t.Error(err)
	}

	// Without sources only the build information remains.
	if n := testutil.CollectAndCount(New(Config{})); n != 1 {
		t.Errorf("%d metrics without sources", n)
	}
}

// updateExposition writes testdata/exposition.txt again.
var updateExposition = flag.Bool("update", false, "write testdata/exposition.txt again")

// everything returns a Collector with a series of every metric: three sessions
// whose labels differ in name and number, and every source of the daemon.
func everything(t *testing.T) *Collector {
	t.Helper()
	c := New(Config{
		Buckets:          []time.Duration{time.Millisecond, 10 * time.Millisecond},
		Clock:            clockFunc(func() (bool, time.Duration) { return true, 250 * time.Microsecond }),
		Reflector:        ReflectorSourceFunc(snapshot),
		Timestamping:     "hardware",
		Version:          "v0.9.0",
		Commit:           "abc1234",
		HardwareRejected: func() uint64 { return 37 },
		JSONLDropped:     func() uint64 { return 3 },
		Store:            func() StoreStats { return StoreStats{Written: 5, Dropped: 1, Failed: 2} },
		OTLP:             func() OTLPStats { return OTLPStats{Sent: 5, Dropped: 1, Failed: 2, RejectedPoints: 7} },
		Delegation: func() DelegationStats {
			return DelegationStats{
				Tests: map[string]uint64{"completed": 3, "failed": 0}, Refused: map[string]uint64{"budget": 2, "path": 1},
				Running: 1, PacketsSent: 30, BudgetRemaining: 70,
				Clients: map[string]DelegationClientStats{"agent": {Refused: 2, Running: 1, PacketsSent: 30, BudgetUsed: 25}, "(other)": {BudgetUsed: 5}},
			}
		},
	})
	scenario(c)
	thresholds, err := stats.ParseThresholds("loss>10%,rtt.max>1s,dup>0")
	if err != nil {
		t.Fatal(err)
	}
	// Its label names sort before, between and after those of the Collector.
	gamma := &store.SessionInfo{
		Name: "gamma", Target: "2001:db8::1", Mode: "full", Criteria: stats.Criteria{Thresholds: thresholds},
		Labels: map[string]string{"Zone": "z", "a": `quo"te \ and` + "\nline", "kinds": "東京", "resul": "r", "zone": "", "__own": "left out"},
	}
	d := dist(1, 2, 2, 3, 2.5, 2.75, 0.5)
	c.Publish(store.Event{Kind: store.EventRunSummary, Time: end, Session: gamma, Summary: &sender.Summary{
		Summary: stats.Summary{
			Sent: 100, Received: 97, Lost: 3, DupForward: 1, DupReverse: 2, Reordered: 4, LossRatio: 0.03,
			InvalidRTT: 5, NegativeOWD: 6, Unsupported: 7, Late: 8, Stray: 9, SendErrors: 19,
			OWDValid: true, RTT: d, Forward: d, Reverse: d,
			Jitter:      stats.Jitter{IPDVRTT: d, PDV: d, RFC3550: ms(1), P95P50: ms(0.5)},
			ForwardHops: stats.Hops{Count: 97, Mode: 4}, ReverseHops: stats.Hops{Count: 97, Mode: 5},
			DSCPReflected: stats.DSCPReflected{Count: 97, Mode: 46, Remarked: 11, CE: 12},
		},
		TxMissing: 10, TxInvalid: 13, Malformed: 14, AuthFailed: 15, ForeignSource: 16, ReflectedMismatch: 17, NotSentTooLarge: 18, NotSentMTU: 1500,
		EndedAt: end,
	}})
	for _, stage := range []string{"test", "connect"} {
		c.Publish(store.Event{Kind: store.EventRunError, Time: end, Session: gamma, Error: &store.RunError{Stage: stage}})
	}
	return c
}

// The first argument of each descriptor constructor in collector.go.
const metricNamePattern = `(?:desc|newStatDescs)\("(gotwamp_[a-z0-9_]+)"`

// TestExposition: a scrape of every metric has the octets of
// testdata/exposition.txt: names, help, types, labels, values and their order.
func TestExposition(t *testing.T) {
	const path = "testdata/exposition.txt"
	reg := prometheus.NewRegistry() // without the metrics of the Go runtime, which vary
	reg.MustRegister(everything(t))
	rec := httptest.NewRecorder()
	promhttp.HandlerFor(reg, promhttp.HandlerOpts{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("%d: %s", rec.Code, rec.Body)
	}
	got := strings.ReplaceAll(rec.Body.String(), runtime.Version(), "GOVERSION")
	if *updateExposition {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(b) {
		wantLines := strings.Split(string(b), "\n")
		for i, line := range strings.Split(got, "\n") {
			if i >= len(wantLines) || line != wantLines[i] {
				t.Errorf("line %d is new or differs: %s", i+1, line)
				break
			}
		}
		t.Errorf("the exposition is not that of %s; if that is intended, run: go test ./internal/export/prom -run TestExposition -update", path)
	}
	src, err := os.ReadFile("collector.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range regexp.MustCompile(metricNamePattern).FindAllSubmatch(src, -1) {
		if !strings.Contains(got, "# TYPE "+string(m[1])+" ") {
			t.Errorf("the fixture has no series of %s", m[1])
		}
	}
}

// TestLabelsFollowSession: a scrape has the labels, target and mode that the
// sessions have now, and no label name that none of them has any more.
func TestLabelsFollowSession(t *testing.T) {
	c := New(Config{})
	publish := func(name, target, mode string, labels map[string]string) {
		c.Publish(store.Event{Kind: store.EventRunSkipped, Session: &store.SessionInfo{Name: name, Target: target, Mode: mode, Labels: labels}})
	}
	series := func(want ...string) {
		t.Helper()
		body := "# HELP gotwamp_sender_packets_sent_total Test packets sent.\n# TYPE gotwamp_sender_packets_sent_total counter\n"
		for _, labels := range want {
			body += "gotwamp_sender_packets_sent_total{" + labels + "} 0\n"
		}
		if err := testutil.CollectAndCompare(c, strings.NewReader(body), "gotwamp_sender_packets_sent_total"); err != nil {
			t.Error(err)
		}
	}
	publish("a", "192.0.2.1", "light", map[string]string{"site": "tokyo"})
	publish("b", "192.0.2.2", "light", map[string]string{"link": "primary"})
	series(`link="",mode="light",session="a",site="tokyo",target="192.0.2.1"`, `link="primary",mode="light",session="b",site="",target="192.0.2.2"`)
	// Changed by an update or a reload.
	publish("a", "192.0.2.3", "full", map[string]string{"site": "osaka", "rack": "7"})
	series(`link="",mode="full",rack="7",session="a",site="osaka",target="192.0.2.3"`, `link="primary",mode="light",rack="",session="b",site="",target="192.0.2.2"`)
	c.Forget("b")
	series(`mode="full",rack="7",session="a",site="osaka",target="192.0.2.3"`)
	// Deleted and created again.
	c.Forget("a")
	publish("a", "192.0.2.4", "light", nil)
	series(`mode="light",session="a",target="192.0.2.4"`)
}

// TestRedefinedSession: a session with another target does not show the values
// of the old one, and one with another packet count keeps its own.
func TestRedefinedSession(t *testing.T) {
	c := New(Config{Buckets: []time.Duration{10 * time.Millisecond}})
	names := []string{
		"gotwamp_sender_packets_sent_total", "gotwamp_sender_last_run_loss_ratio", "gotwamp_sender_last_run_success", "gotwamp_sender_rtt_seconds",
	}
	const oldLabels, newLabels = `mode="light",session="alpha",site="tokyo",target="192.0.2.10"`, `mode="light",session="alpha",site="tokyo",target="192.0.2.99"`
	const (
		sent    = "# HELP gotwamp_sender_packets_sent_total Test packets sent.\n# TYPE gotwamp_sender_packets_sent_total counter\ngotwamp_sender_packets_sent_total{%s} %d\n"
		loss    = "# HELP gotwamp_sender_last_run_loss_ratio Loss ratio of the latest run or window.\n# TYPE gotwamp_sender_last_run_loss_ratio gauge\ngotwamp_sender_last_run_loss_ratio{%s} 0.2\n"
		success = "# HELP gotwamp_sender_last_run_success 1 when the latest run completed, 0 when it failed.\n# TYPE gotwamp_sender_last_run_success gauge\ngotwamp_sender_last_run_success{%s} %d\n"
		rtt     = "# HELP gotwamp_sender_rtt_seconds Round-trip time excluding the reflector's processing time.\n# TYPE gotwamp_sender_rtt_seconds histogram\n" +
			"gotwamp_sender_rtt_seconds_bucket{%[1]s,le=\"0.01\"} %[2]d\ngotwamp_sender_rtt_seconds_bucket{%[1]s,le=\"+Inf\"} %[2]d\ngotwamp_sender_rtt_seconds_sum{%[1]s} %[3]s\ngotwamp_sender_rtt_seconds_count{%[1]s} %[2]d\n"
	)
	check := func(want string) {
		t.Helper()
		if err := testutil.CollectAndCompare(c, strings.NewReader(want), names...); err != nil {
			t.Error(err)
		}
	}
	run := func(info *store.SessionInfo) {
		c.Publish(store.Event{Kind: store.EventRunSummary, Time: end, Session: info, Summary: &sender.Summary{
			Summary: stats.Summary{Sent: 10, Received: 8, Lost: 2, LossRatio: 0.2}, EndedAt: end,
		}})
	}
	c.Publish(packet(stats.KindAccepted, 5, 2, 3, true))
	run(alpha)
	count := *alpha
	count.Count = 5
	run(&count)
	check(fmt.Sprintf(sent+loss+success, oldLabels, 20, oldLabels, oldLabels, 1) + fmt.Sprintf(rtt, oldLabels, 1, "0.005"))

	moved := *alpha
	moved.Target = "192.0.2.99"
	c.Publish(store.Event{Kind: store.EventRunError, Time: end, Session: &moved, Error: &store.RunError{Stage: "connect"}})
	check(fmt.Sprintf(sent+success, newLabels, 0, newLabels, 0) + fmt.Sprintf(rtt, newLabels, 0, "0"))
}

func TestHandler(t *testing.T) {
	var health error
	c := New(Config{Health: func() error { return health }})
	scenario(c)
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()

	get := func(path string) (int, string) {
		t.Helper()
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}
	code, body := get("/metrics")
	if code != http.StatusOK || !strings.Contains(body, "gotwamp_sender_packets_sent_total{") ||
		!strings.Contains(body, "go_goroutines") {
		t.Errorf("/metrics: %d\n%s", code, body)
	}
	if code, body := get("/healthz"); code != http.StatusOK || body != "ok\n" {
		t.Errorf("/healthz: %d %q", code, body)
	}

	// The answer is written in pieces, and has the octets of the encoder: here
	// those of the collector alone, with and without compression.
	large := loaded(300)
	reg := prometheus.NewRegistry()
	reg.MustRegister(large)
	rec := httptest.NewRecorder()
	promhttp.HandlerFor(reg, promhttp.HandlerOpts{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	want := rec.Body.String()
	if len(want) < 20*scrapeBuffer {
		t.Fatalf("the answer has %d octets, too few for the test", len(want))
	}
	largeSrv := httptest.NewServer(large.Handler())
	defer largeSrv.Close()
	for _, compressed := range []bool{false, true} {
		client := &http.Client{Transport: &http.Transport{DisableCompression: !compressed}}
		resp, err := client.Get(largeSrv.URL + "/metrics")
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		client.CloseIdleConnections()
		var own strings.Builder
		for line := range strings.Lines(string(body)) {
			if strings.HasPrefix(line, "gotwamp_") || strings.HasPrefix(line, "# HELP gotwamp_") || strings.HasPrefix(line, "# TYPE gotwamp_") {
				own.WriteString(line)
			}
		}
		if err != nil || resp.Uncompressed != compressed || own.String() != want || !strings.Contains(string(body), "go_goroutines") {
			t.Errorf("compressed %v: %v, %d octets of the collector, want %d", compressed, err, own.Len(), len(want))
		}
	}

	health = errors.New("api down")
	if code, body := get("/healthz"); code != http.StatusServiceUnavailable || !strings.Contains(body, "api down") {
		t.Errorf("/healthz: %d %q", code, body)
	}
	if code, _ := get("/nope"); code != http.StatusNotFound {
		t.Errorf("/nope: %d", code)
	}
}

// loaded returns a Collector with n sessions, each with a summary and some
// packets behind it.
func loaded(n int) *Collector {
	c := New(Config{})
	for i := range n {
		info := &store.SessionInfo{Name: fmt.Sprintf("s%03d", i), Target: "192.0.2.10", Mode: "light", Labels: map[string]string{"site": "x"}}
		for range 10 {
			e := packet(stats.KindAccepted, 5, 2, 3, true)
			e.Session = info
			c.Publish(e)
		}
		rtt := dist(5, 12.5, 12.5, 20, 19.25, 19.85, 10)
		c.Publish(store.Event{Kind: store.EventWindowSummary, Time: end, Session: info, Summary: &sender.Summary{
			Summary: stats.Summary{Sent: 10, Received: 10, RTT: rtt, OWDValid: true, Forward: rtt, Reverse: rtt}, EndedAt: end,
		}})
	}
	return c
}

// BenchmarkCollect is one scrape of 100 sessions.
func BenchmarkCollect(b *testing.B) {
	c := loaded(100)
	ch := make(chan prometheus.Metric, 1<<16)
	b.ReportAllocs()
	for b.Loop() {
		c.Collect(ch)
		for len(ch) > 0 {
			<-ch
		}
	}
}

// BenchmarkPublishPacket is the per-packet work of the Collector.
func BenchmarkPublishPacket(b *testing.B) {
	c := loaded(100)
	e := packet(stats.KindAccepted, 5, 2, 3, true)
	b.ReportAllocs()
	for b.Loop() {
		c.Publish(e)
	}
}

// TestAnomalyCounters: the per-packet anomalies are counted, and an invalid
// summary is no success.
func TestAnomalyCounters(t *testing.T) {
	c := New(Config{})
	info := &store.SessionInfo{Name: "x", Target: "192.0.2.1", Mode: "full"}
	c.Publish(store.Event{Kind: store.EventRunSummary, Time: end, Session: info, Summary: &sender.Summary{
		Summary:   stats.Summary{Sent: 5, InvalidRTT: 1, NegativeOWD: 2, Unsupported: 4, Stray: 1, Late: 2, SendErrors: 6},
		TxMissing: 3, TxInvalid: 7, Invalid: true, EndedAt: end, Malformed: 3, AuthFailed: 4, ForeignSource: 5, ReflectedMismatch: 8, NotSentTooLarge: 9, NotSentMTU: 1500,
	}})
	lv := `mode="full",session="x",target="192.0.2.1"`
	want := `
# HELP gotwamp_sender_invalid_rtt_total Replies with a negative RTT, left out of the statistics (a clock step).
# TYPE gotwamp_sender_invalid_rtt_total counter
gotwamp_sender_invalid_rtt_total{` + lv + `} 1
# HELP gotwamp_sender_negative_owd_total Replies with a negative one-way delay, a sign of unsynchronized clocks.
# TYPE gotwamp_sender_negative_owd_total counter
gotwamp_sender_negative_owd_total{` + lv + `} 2
# HELP gotwamp_sender_tx_timestamp_missing_total Replies whose kernel transmit timestamp did not arrive in time.
# TYPE gotwamp_sender_tx_timestamp_missing_total counter
gotwamp_sender_tx_timestamp_missing_total{` + lv + `} 3
# HELP gotwamp_sender_tx_timestamp_invalid_total Replies whose kernel transmit timestamp was rejected as inconsistent, so that the user-space T1 was used.
# TYPE gotwamp_sender_tx_timestamp_invalid_total counter
gotwamp_sender_tx_timestamp_invalid_total{` + lv + `} 7
# HELP gotwamp_sender_unsupported_timestamp_format_total Replies with timestamps that could not be converted, their format indicator being inconsistent, left out of the delays.
# TYPE gotwamp_sender_unsupported_timestamp_format_total counter
gotwamp_sender_unsupported_timestamp_format_total{` + lv + `} 4
# HELP gotwamp_sender_replies_discarded_total Datagrams received but not used for measurement, by reason.
# TYPE gotwamp_sender_replies_discarded_total counter
gotwamp_sender_replies_discarded_total{` + sortedLabels(lv, `reason="auth"`) + `} 4
gotwamp_sender_replies_discarded_total{` + sortedLabels(lv, `reason="foreign_source"`) + `} 5
gotwamp_sender_replies_discarded_total{` + sortedLabels(lv, `reason="late"`) + `} 2
gotwamp_sender_replies_discarded_total{` + sortedLabels(lv, `reason="malformed"`) + `} 3
gotwamp_sender_replies_discarded_total{` + sortedLabels(lv, `reason="stray"`) + `} 1
# HELP gotwamp_sender_reflected_mismatch_total Replies that did not return the padding asked to be reflected (RFC 6038 Reflect Octets).
# TYPE gotwamp_sender_reflected_mismatch_total counter
gotwamp_sender_reflected_mismatch_total{` + lv + `} 8
# HELP gotwamp_sender_packets_not_sent_too_large_total Test packets that the host refused to send for their size, with dont_fragment. They are among the sent and the lost ones.
# TYPE gotwamp_sender_packets_not_sent_too_large_total counter
gotwamp_sender_packets_not_sent_too_large_total{` + lv + `} 9
# HELP gotwamp_sender_packets_send_errors_total Test packets that were due and that the host could not send. They are neither among the sent nor among the lost ones.
# TYPE gotwamp_sender_packets_send_errors_total counter
gotwamp_sender_packets_send_errors_total{` + lv + `} 6
# HELP gotwamp_sender_runs_total Runs and windows, by result.
# TYPE gotwamp_sender_runs_total counter
gotwamp_sender_runs_total{` + sortedLabels(lv, `result="error"`) + `} 0
gotwamp_sender_runs_total{` + sortedLabels(lv, `result="skipped"`) + `} 0
gotwamp_sender_runs_total{` + sortedLabels(lv, `result="success"`) + `} 0
`
	names := []string{
		"gotwamp_sender_invalid_rtt_total", "gotwamp_sender_negative_owd_total", "gotwamp_sender_tx_timestamp_missing_total",
		"gotwamp_sender_tx_timestamp_invalid_total", "gotwamp_sender_unsupported_timestamp_format_total", "gotwamp_sender_runs_total", "gotwamp_sender_replies_discarded_total",
		"gotwamp_sender_reflected_mismatch_total", "gotwamp_sender_packets_not_sent_too_large_total", "gotwamp_sender_packets_send_errors_total",
	}
	if err := testutil.CollectAndCompare(c, strings.NewReader(want), names...); err != nil {
		t.Error(err)
	}
}

// TestPublishDuringScrape: a scrape stalled on a slow consumer does not hold
// up Publish, which runs on the receive path of every session (review M1).
func TestPublishDuringScrape(t *testing.T) {
	c := loaded(10)
	ch := make(chan prometheus.Metric) // unbuffered: Collect stalls on every send
	done := make(chan struct{})
	go func() {
		c.Collect(ch)
		close(done)
	}()
	<-ch // Collect is mid-scrape now
	published := make(chan struct{})
	go func() {
		c.Publish(packet(stats.KindAccepted, 5, 2, 3, true))
		close(published)
	}()
	select {
	case <-published:
	case <-time.After(2 * time.Second):
		t.Error("Publish waited for the scrape")
	}
	for {
		select {
		case <-ch:
		case <-done:
			<-published
			return
		}
	}
}

// BenchmarkSnapshot is how long a scrape of 100 sessions holds the lock
// that Publish takes.
func BenchmarkSnapshot(b *testing.B) {
	c := loaded(100)
	b.ReportAllocs()
	for b.Loop() {
		_ = c.snapshot()
	}
}

// BenchmarkPublishDuringScrape is what a packet pays while a daemon with
// 5,000 sessions is being scraped over and over.
func BenchmarkPublishDuringScrape(b *testing.B) {
	c := loaded(5000)
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				_ = c.snapshot()
			}
		}
	}()
	e := packet(stats.KindAccepted, 5, 2, 3, true)
	b.ReportAllocs()
	for b.Loop() {
		c.Publish(e)
	}
	close(stop)
	<-done
}

// TestDSCPMetrics: the DSCP and ECN the reflector saw (RFC 7750).
func TestDSCPMetrics(t *testing.T) {
	c := New(Config{})
	info := &store.SessionInfo{Name: "x", Target: "192.0.2.1", Mode: "light"}
	for range 2 {
		c.Publish(store.Event{Kind: store.EventRunSummary, Time: end, Session: info, Summary: &sender.Summary{
			Summary: stats.Summary{Sent: 5, DSCPReflected: stats.DSCPReflected{Count: 5, Mode: 10, Remarked: 5, CE: 1}},
			EndedAt: end,
		}})
	}
	lv := `mode="light",session="x",target="192.0.2.1"`
	want := `
# HELP gotwamp_sender_dscp_remarked_total Test packets whose DSCP the forward path changed (RFC 7750).
# TYPE gotwamp_sender_dscp_remarked_total counter
gotwamp_sender_dscp_remarked_total{` + lv + `} 10
# HELP gotwamp_sender_ecn_ce_total Test packets marked Congestion Experienced on the forward path (RFC 7750).
# TYPE gotwamp_sender_ecn_ce_total counter
gotwamp_sender_ecn_ce_total{` + lv + `} 2
# HELP gotwamp_sender_last_run_dscp_reflected Most frequent DSCP the reflector saw in the latest run or window (RFC 7750).
# TYPE gotwamp_sender_last_run_dscp_reflected gauge
gotwamp_sender_last_run_dscp_reflected{` + lv + `} 10
`
	names := []string{"gotwamp_sender_dscp_remarked_total", "gotwamp_sender_ecn_ce_total", "gotwamp_sender_last_run_dscp_reflected"}
	if err := testutil.CollectAndCompare(c, strings.NewReader(want), names...); err != nil {
		t.Error(err)
	}
	// Without RFC 7750 there is no reflected DSCP to show.
	if n := testutil.CollectAndCount(New(Config{}), "gotwamp_sender_last_run_dscp_reflected"); n != 0 {
		t.Errorf("%d series without data", n)
	}
}

// TestStoreMetrics: the counters of a database result store.
func TestStoreMetrics(t *testing.T) {
	c := New(Config{Store: func() StoreStats { return StoreStats{Written: 5, Dropped: 1, Failed: 2} }})
	want := `
# HELP gotwamp_store_results_dropped_total Results not kept because the database writer was behind.
# TYPE gotwamp_store_results_dropped_total counter
gotwamp_store_results_dropped_total 1
# HELP gotwamp_store_results_failed_total Results the result store's database refused.
# TYPE gotwamp_store_results_failed_total counter
gotwamp_store_results_failed_total 2
# HELP gotwamp_store_results_written_total Results committed to the result store's database.
# TYPE gotwamp_store_results_written_total counter
gotwamp_store_results_written_total 5
`
	if err := testutil.CollectAndCompare(c, strings.NewReader(want),
		"gotwamp_store_results_written_total", "gotwamp_store_results_dropped_total", "gotwamp_store_results_failed_total"); err != nil {
		t.Error(err)
	}
}

// TestOTLPMetrics: the counters of the OTLP exporter.
func TestOTLPMetrics(t *testing.T) {
	c := New(Config{OTLP: func() OTLPStats { return OTLPStats{Sent: 5, Dropped: 1, Failed: 2, RejectedPoints: 7} }})
	want := `
# HELP gotwamp_otlp_points_rejected_total Data points the OTLP receiver refused out of requests it took.
# TYPE gotwamp_otlp_points_rejected_total counter
gotwamp_otlp_points_rejected_total 7
# HELP gotwamp_otlp_results_dropped_total Results not exported because the OTLP queue was full or gotwampd stopped.
# TYPE gotwamp_otlp_results_dropped_total counter
gotwamp_otlp_results_dropped_total 1
# HELP gotwamp_otlp_results_failed_total Results the OTLP receiver refused or that were retried in vain.
# TYPE gotwamp_otlp_results_failed_total counter
gotwamp_otlp_results_failed_total 2
# HELP gotwamp_otlp_results_sent_total Results the OTLP receiver took.
# TYPE gotwamp_otlp_results_sent_total counter
gotwamp_otlp_results_sent_total 5
`
	if err := testutil.CollectAndCompare(c, strings.NewReader(want), "gotwamp_otlp_results_sent_total", "gotwamp_otlp_results_dropped_total",
		"gotwamp_otlp_results_failed_total", "gotwamp_otlp_points_rejected_total"); err != nil {
		t.Error(err)
	}
	if problems, err := testutil.CollectAndLint(c); err != nil || len(problems) > 0 {
		t.Errorf("lint: %v, %v", problems, err)
	}
}

// TestDelegation: the delegated tests are counted by result and reason, and
// have no series where nothing is delegated.
func TestDelegation(t *testing.T) {
	c := New(Config{Delegation: func() DelegationStats {
		return DelegationStats{
			Tests: map[string]uint64{"completed": 3, "failed": 0}, Refused: map[string]uint64{"budget": 2},
			Running: 1, PacketsSent: 30, BudgetRemaining: 70,
			Clients: map[string]DelegationClientStats{"agent": {Refused: 2, Running: 1, PacketsSent: 30, BudgetUsed: 25}, "(other)": {BudgetUsed: 5}},
		}
	}})
	want := `
# HELP gotwamp_delegated_budget_remaining_packets Packets that delegated clients can still ask for now.
# TYPE gotwamp_delegated_budget_remaining_packets gauge
gotwamp_delegated_budget_remaining_packets 70
# HELP gotwamp_delegated_client_budget_used_packets Packets of the budget of all delegated clients that one client takes now.
# TYPE gotwamp_delegated_client_budget_used_packets gauge
gotwamp_delegated_client_budget_used_packets{client="(other)"} 5
gotwamp_delegated_client_budget_used_packets{client="agent"} 25
# HELP gotwamp_delegated_client_packets_sent_total Test packets sent for one delegated client.
# TYPE gotwamp_delegated_client_packets_sent_total counter
gotwamp_delegated_client_packets_sent_total{client="(other)"} 0
gotwamp_delegated_client_packets_sent_total{client="agent"} 30
# HELP gotwamp_delegated_client_tests_refused_total Ad hoc tests of one delegated client refused before anything was sent.
# TYPE gotwamp_delegated_client_tests_refused_total counter
gotwamp_delegated_client_tests_refused_total{client="(other)"} 0
gotwamp_delegated_client_tests_refused_total{client="agent"} 2
# HELP gotwamp_delegated_client_tests_running Ad hoc tests of one delegated client running now.
# TYPE gotwamp_delegated_client_tests_running gauge
gotwamp_delegated_client_tests_running{client="(other)"} 0
gotwamp_delegated_client_tests_running{client="agent"} 1
# HELP gotwamp_delegated_packets_sent_total Test packets sent for delegated clients.
# TYPE gotwamp_delegated_packets_sent_total counter
gotwamp_delegated_packets_sent_total 30
# HELP gotwamp_delegated_tests_refused_total Ad hoc tests of delegated clients refused before anything was sent, by the bound.
# TYPE gotwamp_delegated_tests_refused_total counter
gotwamp_delegated_tests_refused_total{reason="budget"} 2
# HELP gotwamp_delegated_tests_running Ad hoc tests of delegated clients running now.
# TYPE gotwamp_delegated_tests_running gauge
gotwamp_delegated_tests_running 1
# HELP gotwamp_delegated_tests_total Ad hoc tests of delegated clients, by how they ended.
# TYPE gotwamp_delegated_tests_total counter
gotwamp_delegated_tests_total{result="completed"} 3
gotwamp_delegated_tests_total{result="failed"} 0
`
	names := []string{
		"gotwamp_delegated_tests_total", "gotwamp_delegated_tests_refused_total", "gotwamp_delegated_tests_running",
		"gotwamp_delegated_packets_sent_total", "gotwamp_delegated_budget_remaining_packets",
		"gotwamp_delegated_client_tests_refused_total", "gotwamp_delegated_client_tests_running",
		"gotwamp_delegated_client_packets_sent_total", "gotwamp_delegated_client_budget_used_packets",
	}
	if err := testutil.CollectAndCompare(c, strings.NewReader(want), names...); err != nil {
		t.Error(err)
	}
	if err := testutil.CollectAndCompare(New(Config{}), strings.NewReader(""), names...); err != nil {
		t.Errorf("where nothing is delegated: %v", err)
	}
}

// TestDocumentedMetrics: docs/ops/metrics.md lists exactly the metrics the
// Collector has.
func TestDocumentedMetrics(t *testing.T) {
	names := func(path, pattern string) []string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		set := map[string]bool{}
		for _, m := range regexp.MustCompile(pattern).FindAllSubmatch(b, -1) {
			set[string(m[1])] = true
		}
		return slices.Sorted(maps.Keys(set))
	}
	code := names("collector.go", metricNamePattern)
	doc := names("../../../docs/ops/metrics.md", "`(gotwamp_[a-z0-9_]+[a-z0-9])[`{]")
	if len(code) < 50 {
		t.Fatalf("found only %d metrics in the code", len(code))
	}
	for _, n := range code {
		if !slices.Contains(doc, n) {
			t.Errorf("%s is not in docs/ops/metrics.md", n)
		}
	}
	for _, n := range doc {
		if !slices.Contains(code, n) {
			t.Errorf("docs/ops/metrics.md has %s, which does not exist", n)
		}
	}
}

// TestDocumentsNameMetrics: a metric that the README, a document of docs/ops, an
// example alert or the Grafana dashboard names exists. metrics.md has every
// metric (TestDocumentedMetrics); the others name some.
func TestDocumentsNameMetrics(t *testing.T) {
	read := func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	exists := map[string]bool{}
	for _, m := range regexp.MustCompile(metricNamePattern).FindAllStringSubmatch(read("collector.go"), -1) {
		exists[m[1]] = true
	}
	files, err := filepath.Glob("../../../docs/ops/*")
	if err != nil {
		t.Fatal(err)
	}
	// "gotwamp_sender_*" and the names of the packages (gotwamp_0.9.0_…) are
	// no metrics: a name ends in a letter or digit, and has a letter first.
	name := regexp.MustCompile(`\bgotwamp_[a-z][a-z0-9_]*[a-z0-9]\b`)
	series := regexp.MustCompile(`_(bucket|sum|count)$`)
	found := 0
	for _, path := range append(files, "../../../README.md") {
		for _, n := range name.FindAllString(read(path), -1) {
			found++
			if !exists[n] && !exists[series.ReplaceAllString(n, "")] {
				t.Errorf("%s names %s, which does not exist", filepath.Base(path), n)
			}
		}
	}
	if found < 100 {
		t.Fatalf("found only %d names in the documents", found)
	}
}

// TestReservedLabels: the configuration refuses every label name the
// Collector uses itself, which it would otherwise leave out in silence.
func TestReservedLabels(t *testing.T) {
	const doc = "sender: {enabled: true, sessions: [{name: a, target: 192.0.2.1, schedule: {frequency: 60s}, labels: {%s: x}}]}"
	if _, err := config.Parse(fmt.Appendf(nil, doc, "site")); err != nil {
		t.Fatalf("ordinary label: %v", err)
	}
	for name := range reserved {
		if _, err := config.Parse(fmt.Appendf(nil, doc, name)); err == nil {
			t.Errorf("the configuration accepts the label %q", name)
		}
	}
}
