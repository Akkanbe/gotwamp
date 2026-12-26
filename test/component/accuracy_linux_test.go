//go:build integration && linux

package component

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/netip"
	"os"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Akkanbe/gotwamp/internal/reflector"
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
)

var (
	accuracyOut   = flag.String("component.accuracy-out", "", "write the accuracy report to this path plus .json and .md")
	accuracyCount = flag.Uint("component.accuracy-count", 1000, "packets of each accuracy run")
)

const (
	// accuracyDelay is the netem delay, on B's egress only: one traversal
	// per round trip, after T3 and before T4.
	accuracyDelay    = 10 * time.Millisecond
	accuracyInterval = 5 * time.Millisecond
	// accuracyBound is a sanity bound on the median error, far above the
	// 50 µs guideline (SPEC NFR-01), which docs/ops/accuracy.md evaluates.
	accuracyBound = time.Millisecond
)

// accuracyReport is what the test writes to -component.accuracy-out.
type accuracyReport struct {
	Time       time.Time     `json:"time"`
	Kernel     string        `json:"kernel"`
	Go         string        `json:"go"`
	CPUs       int           `json:"cpus"`
	Race       bool          `json:"race"`
	IntervalNS time.Duration `json:"interval_ns"`
	DelayNS    time.Duration `json:"netem_delay_ns"`
	Runs       []accuracyRun `json:"runs"`
}

// accuracyRun is one measurement. The error of a packet is its RTT minus
// the netem delay on its path; on the bare veth it is the RTT itself.
type accuracyRun struct {
	Path         string        `json:"path"` // "veth" or "veth+netem"
	Mode         string        `json:"mode"`
	Timestamping string        `json:"timestamping"`
	Sent         uint64        `json:"sent"`
	Received     uint64        `json:"received"`
	TxMissing    uint64        `json:"tx_missing"` // replies measured without T1'
	TxInvalid    uint64        `json:"tx_invalid"`
	ErrorMin     time.Duration `json:"error_min_ns"`
	ErrorMedian  time.Duration `json:"error_median_ns"`
	ErrorP99     time.Duration `json:"error_p99_ns"`
	ErrorMax     time.Duration `json:"error_max_ns"`
	// MedianOverVeth is the median error minus that of the same measurement
	// on the bare veth; nil for the bare veth itself.
	MedianOverVeth *time.Duration `json:"error_median_over_veth_ns,omitempty"`
}

// TestAccuracyVethNetem measures the RTT error of Light and Full runs with
// kernel and with user-space timestamps, over a bare veth pair and with a
// 10 ms netem delay on it (PLAN M4). It reports the figures and asserts
// only a loose bound: the runners are too noisy for the guideline.
func TestAccuracyVethNetem(t *testing.T) {
	tp := newTopology(t)
	report := accuracyReport{
		Time: time.Now().UTC().Truncate(time.Second), Kernel: kernelRelease(), Go: runtime.Version(),
		CPUs: runtime.NumCPU(), Race: raceEnabled(), IntervalNS: accuracyInterval, DelayNS: accuracyDelay,
	}
	// Deferred, so that the bare veth figures survive a kernel without
	// netem, on which tp.netem ends the test.
	defer func() { report.write(t) }()

	baseline := map[string]time.Duration{}
	for _, path := range []struct {
		name  string
		delay time.Duration
	}{{"veth", 0}, {"veth+netem", accuracyDelay}} {
		if path.delay > 0 {
			tp.netem(tp.b, "delay", path.delay.String())
		}
		for _, mode := range []string{"light", "full"} {
			for _, ts := range []tstamp.Mode{tstamp.ModeKernel, tstamp.ModeUserspace} {
				kind := mode + "/" + ts.String()
				t.Run(path.name+"/"+kind, func(t *testing.T) {
					cfg := sender.DefaultConfig(netip.AddrPort{})
					cfg.Count = uint32(*accuracyCount)
					cfg.Interval = accuracyInterval
					cfg.Timeout = time.Second
					cfg.Timestamping = ts
					var sum sender.Summary
					if mode == "full" {
						sum = accuracyFull(t, tp, cfg)
					} else {
						sum = accuracyLight(t, tp, cfg)
					}
					if sum.Timestamping != ts || sum.TxTimestamps != (ts == tstamp.ModeKernel) {
						t.Fatalf("ran with %v timestamps (T1' %v), want %v", sum.Timestamping, sum.TxTimestamps, ts)
					}
					if sum.RTT.Count == 0 {
						t.Fatalf("no RTT: %+v", sum.Summary)
					}
					r := accuracyRun{
						Path: path.name, Mode: mode, Timestamping: ts.String(),
						Sent: sum.Sent, Received: sum.Received, TxMissing: sum.TxMissing, TxInvalid: sum.TxInvalid,
						ErrorMin: sum.RTT.Min - path.delay, ErrorMedian: sum.RTT.Median - path.delay,
						ErrorP99: sum.RTT.P99 - path.delay, ErrorMax: sum.RTT.Max - path.delay,
					}
					if path.delay == 0 {
						baseline[kind] = r.ErrorMedian
					} else if base, ok := baseline[kind]; ok {
						over := r.ErrorMedian - base
						r.MedianOverVeth = &over
					}
					report.Runs = append(report.Runs, r)
					t.Logf("rtt error min %v median %v p99 %v max %v (received %d of %d, T1' missing %d invalid %d)",
						r.ErrorMin, r.ErrorMedian, r.ErrorP99, r.ErrorMax, r.Received, r.Sent, r.TxMissing, r.TxInvalid)
					if r.ErrorMedian.Abs() >= accuracyBound {
						t.Errorf("median rtt error %v, want less than %v", r.ErrorMedian, accuracyBound)
					}
				})
			}
		}
	}
}

// accuracyFull runs cfg as TWAMP Full from A against a reflector in B that
// timestamps the same way.
func accuracyFull(t *testing.T, tp *topology, cfg sender.Config) sender.Summary {
	t.Helper()
	p := startFull(t, tp, tp.addrB4, cfg.Timestamping)
	sum, err := sender.RunFull(t.Context(), cfg, p.fc)
	if err != nil {
		t.Fatal(err)
	}
	return sum
}

// accuracyLight runs cfg from A against a Light reflector in B that
// timestamps the same way.
func accuracyLight(t *testing.T, tp *topology, cfg sender.Config) sender.Summary {
	t.Helper()
	var light *reflector.Light
	var err error
	tp.in(tp.b, func() {
		light, err = reflector.ListenLight(reflector.Config{
			Listeners: []netip.AddrPort{netip.AddrPortFrom(tp.addrB4, 0)}, Timestamping: cfg.Timestamping,
		}, reflector.Deps{})
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	served := make(chan error, 1)
	go func() { served <- light.Serve(ctx) }()
	defer func() {
		cancel()
		if err := <-served; err != nil {
			t.Errorf("Serve: %v", err)
		}
	}()

	cfg.Target = light.Addrs()[0]
	var s *sender.Sender
	tp.in(tp.a, func() { s, err = sender.New(cfg) })
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	sum, err := s.Run(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return sum
}

// write logs the report as a Markdown table and, with
// -component.accuracy-out, writes it as JSON and Markdown.
func (r *accuracyReport) write(t *testing.T) {
	t.Helper()
	md := r.markdown()
	logLines(t, "", md)
	if *accuracyOut == "" {
		return
	}
	js, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		t.Errorf("accuracy report: %v", err)
		return
	}
	for path, data := range map[string][]byte{*accuracyOut + ".json": append(js, '\n'), *accuracyOut + ".md": []byte(md)} {
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Errorf("accuracy report: %v", err)
		}
	}
}

func (r *accuracyReport) markdown() string {
	us := func(d time.Duration) string { return fmt.Sprintf("%.1f", float64(d)/float64(time.Microsecond)) }
	var b strings.Builder
	fmt.Fprintf(&b, "RTT error in µs, %s, kernel %s, %s, %d CPUs, race detector %v, interval %v, netem delay %v\n\n",
		r.Time.Format(time.RFC3339), r.Kernel, r.Go, r.CPUs, r.Race, r.IntervalNS, r.DelayNS)
	b.WriteString("| Path | Mode | Timestamps | Median | p99 | Min | Max | Median over veth | Received | T1' unused |\n")
	b.WriteString("|---|---|---|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, m := range r.Runs {
		over := "–"
		if m.MedianOverVeth != nil {
			over = us(*m.MedianOverVeth)
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s | %s | %s | %d/%d | %d |\n", m.Path, m.Mode, m.Timestamping,
			us(m.ErrorMedian), us(m.ErrorP99), us(m.ErrorMin), us(m.ErrorMax), over, m.Received, m.Sent, m.TxMissing+m.TxInvalid)
	}
	return b.String()
}

// kernelRelease is the running kernel, as uname -r prints it.
func kernelRelease() string {
	var u unix.Utsname
	if err := unix.Uname(&u); err != nil {
		return "unknown"
	}
	return unix.ByteSliceToString(u.Release[:])
}

// raceEnabled reports whether the test was built with -race, which slows
// the user-space timestamps.
func raceEnabled() bool {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return false
	}
	for _, s := range info.Settings {
		if s.Key == "-race" {
			return s.Value == "true"
		}
	}
	return false
}
