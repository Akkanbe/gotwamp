//go:build load && linux

package load

import (
	"context"
	"flag"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/control/keystore"
	"github.com/Akkanbe/gotwamp/internal/control/server"
	"github.com/Akkanbe/gotwamp/internal/reflector"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

var (
	flagPPS        = flag.Int("load.pps", 10_000, "packets per second, all flows together")
	flagDuration   = flag.Duration("load.duration", 60*time.Second, "how long to send")
	flagFlows      = flag.Int("load.flows", 10, "flows: source ports the packets are spread over")
	flagPadding    = flag.Int("load.padding", 27, "padding octets of each test packet")
	flagReadBuffer = flag.Int("load.read-buffer", 0, "SO_RCVBUF the reflector asks for, in octets; 0 is what gotwampd uses (1 MiB). net.core.rmem_max caps it")
	flagMode       = flag.String("load.timestamping", "auto", "receive timestamping of the reflector: auto, kernel or userspace")
	flagProcs      = flag.Int("load.procs", 0, "GOMAXPROCS of the reflector's process; 0 leaves the default")
	flagSecurity   = flag.String("load.security", "unauthenticated", "mode of the TWAMP Full sessions: unauthenticated, authenticated or encrypted")
	flagMaxLoss    = flag.Float64("load.max-loss", 0, "largest acceptable share of packets the reflector did not reflect")
	flagMinRate    = flag.Float64("load.min-rate", 0.99, "smallest share of -load.pps the generator must reach for the run to count")
)

// TestMain runs the generator instead of the tests in the child process that
// the load tests start.
func TestMain(m *testing.M) {
	if isGenerator() {
		os.Exit(generatorMain())
	}
	os.Exit(m.Run())
}

// TestLoadLight loads the TWAMP Light reflector: one socket for all flows.
func TestLoadLight(t *testing.T) {
	light, err := reflector.ListenLight(reflector.Config{
		Listeners:    []netip.AddrPort{netip.MustParseAddrPort("127.0.0.1:0")},
		ReadBuffer:   *flagReadBuffer,
		Timestamping: timestamping(t),
	}, reflector.Deps{})
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- light.Serve(context.Background()) }()
	defer func() {
		if err := light.Close(); err != nil {
			t.Error(err)
		}
		if err := <-served; err != nil {
			t.Error(err)
		}
	}()
	target := light.Addrs()[0]
	measure(t, generatorSpec{Target: target}, subject{
		name:         "TWAMP Light",
		counters:     func() reflector.Counters { return light.Status().Counters },
		ports:        func() []uint16 { return []uint16{target.Port()} },
		timestamping: func() tstamp.Mode { return light.Status().Listeners[0].Timestamping },
	})
}

// TestLoadFull loads the TWAMP Full reflector: every flow is a session of its
// own, set up by a Control-Client in the generator over its own control
// connection, with its own reflector socket.
func TestLoadFull(t *testing.T) {
	security, ok := map[string]wire.SecurityMode{
		"unauthenticated": wire.SecurityUnauthenticated,
		"authenticated":   wire.SecurityAuthenticated,
		"encrypted":       wire.SecurityEncrypted,
	}[*flagSecurity]
	if !ok {
		t.Fatalf("unknown -load.security %q", *flagSecurity)
	}
	var effective atomic.Value // the tstamp.Mode of the session sockets
	full, err := reflector.NewFull(reflector.FullConfig{
		ReadBuffer:   *flagReadBuffer,
		Timestamping: timestamping(t),
	}, reflector.Deps{
		Listen: func(network string, local netip.AddrPort, opts tstamp.Options) (tstamp.Conn, error) {
			conn, err := tstamp.Listen(network, local, opts)
			if err == nil {
				effective.Store(conn.Mode())
			}
			return conn, err
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := server.New(server.Config{
		MaxConnections: *flagFlows,
		MaxSessions:    *flagFlows,
		Modes:          security.Mode(),
		Keys:           keystore.Map{controlKeyID: []byte(controlPassphrase)},
	}, full, nil)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ctx, ln) }()
	defer func() {
		cancel()
		if err := <-served; err != nil {
			t.Error(err)
		}
	}()
	measure(t, generatorSpec{Target: ln.Addr().(*net.TCPAddr).AddrPort(), Security: security}, subject{
		name:     "TWAMP Full, " + security.String(),
		counters: full.Counters,
		ports: func() []uint16 {
			var ports []uint16
			for _, s := range srv.Sessions() {
				ports = append(ports, s.Reflector.Port())
			}
			return ports
		},
		timestamping: func() tstamp.Mode { return effective.Load().(tstamp.Mode) },
	})
}

// timestamping returns the mode -load.timestamping asks for.
func timestamping(t *testing.T) tstamp.Mode {
	t.Helper()
	mode, ok := map[string]tstamp.Mode{
		"auto": tstamp.ModeAuto, "kernel": tstamp.ModeKernel, "userspace": tstamp.ModeUserspace,
	}[*flagMode]
	if !ok {
		t.Fatalf("unknown -load.timestamping %q", *flagMode)
	}
	return mode
}

// subject is the reflector under load. ports and timestamping are called once
// the generator is ready: a Full reflector has no socket before that.
type subject struct {
	name         string
	counters     func() reflector.Counters
	ports        func() []uint16 // of the reflector's UDP sockets
	timestamping func() tstamp.Mode
}

// drops sums the receive-buffer drops of the reflector's sockets.
func (s subject) drops() uint64 {
	var n uint64
	for _, p := range s.ports() {
		n += socketDrops(p)
	}
	return n
}

// measure runs the generator against s at the size the flags give, spec
// naming the target, and reports. What it measures starts after the sessions
// are set up and ends before they are stopped.
func measure(t *testing.T, spec generatorSpec, s subject) {
	t.Helper()
	if *flagPPS < 1 || *flagFlows < 1 || *flagDuration < time.Second {
		t.Fatal("need at least 1 pps, one flow and one second")
	}
	if *flagProcs > 0 {
		defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(*flagProcs))
	}
	spec.PPS, spec.Duration, spec.Flows, spec.Padding = *flagPPS, *flagDuration, *flagFlows, *flagPadding
	gen, err := startGenerator(t.Context(), spec)
	if err != nil {
		t.Fatal(err)
	}
	ports := s.ports()
	t.Logf("%s: %d pps for %v over %d flows, padding %d, against %v (reflector sockets %d, timestamping %v, SO_RCVBUF in effect %d octets each, GOMAXPROCS %d of %d CPUs, host load %s)",
		s.name, *flagPPS, *flagDuration, *flagFlows, *flagPadding, spec.Target, len(ports), s.timestamping(),
		receiveBuffer(ports[0]), runtime.GOMAXPROCS(0), runtime.NumCPU(), loadavg())

	runtime.GC()
	before := readUsage()
	res, err := gen.run()
	if err != nil {
		t.Fatal(err)
	}
	used := readUsage().since(before)
	report(t, s.counters(), s.drops(), res, used)
	if err := gen.stop(); err != nil {
		t.Error(err)
	}
}

// report accounts for every packet and judges the run. Three sums are
// compared: what the generator sent, what the reflector's counters saw and
// what came back; the kernel's per-socket drop counters say where the
// difference went.
func report(t *testing.T, c reflector.Counters, drops uint64, gen generatorResult, used usage) {
	t.Helper()
	rate := float64(gen.Sent) / gen.Elapsed.Seconds()
	t.Logf("generator: sent %d in %v (%.0f pps), send errors %d; latest %v behind schedule; CPU %.1f%% of one core",
		gen.Sent, gen.Elapsed.Round(time.Millisecond), rate, gen.SendErrors, gen.MaxLate.Round(time.Microsecond),
		100*gen.CPU.Seconds()/gen.Elapsed.Seconds())
	t.Logf("reflector: received %d, reflected %d, receive-buffer drops %d, other drops: %s, send errors %d",
		c.Received, c.Reflected, drops, dropsByReason(c), c.SendErrors)
	t.Logf("reflector: CPU %v (%.1f%% of one core, %.1f µs per packet); %.4f allocations per packet, %d GCs; threads waited %v for a CPU",
		used.cpu.Round(time.Millisecond), 100*used.cpu.Seconds()/gen.Elapsed.Seconds(),
		float64(used.cpu.Microseconds())/float64(max(c.Received, 1)),
		float64(used.mallocs)/float64(max(c.Received, 1)), used.gcs, used.runDelay.Round(time.Millisecond))
	t.Logf("replies: %d, duplicates %d, generator receive-buffer drops %d; largest RTT %v (host load %s)",
		gen.Replies, gen.Duplicates, gen.Drops, gen.MaxRTT.Round(time.Microsecond), loadavg())

	// A generator that could not keep up did not test the reflector.
	if gen.SendErrors != 0 {
		t.Errorf("invalid run: the generator failed to send %d packets", gen.SendErrors)
	}
	if rate < *flagMinRate*float64(*flagPPS) {
		t.Errorf("invalid run: the generator reached %.0f pps of %d", rate, *flagPPS)
	}

	lost := int64(gen.Sent) - int64(c.Reflected)
	ratio := float64(lost) / float64(max(gen.Sent, 1))
	t.Logf("reflector lost %d of %d (%.4f%%); total loss sent to reply %d",
		lost, gen.Sent, 100*ratio, int64(gen.Sent)-int64(gen.Replies))
	if ratio > *flagMaxLoss {
		t.Errorf("the reflector did not reflect %d of %d packets (%.4f%%, allowed %.4f%%); %d overflowed its receive buffer",
			lost, gen.Sent, 100*ratio, 100**flagMaxLoss, drops)
	}
	if n := int64(gen.Sent) - int64(c.Received) - int64(drops); n != 0 {
		t.Errorf("%d packets sent neither reached the reflector nor were counted as receive-buffer drops", n)
	}
	if n := int64(c.Reflected) - int64(gen.Replies) - int64(gen.Duplicates) - int64(gen.Drops); n != 0 {
		t.Errorf("%d replies neither reached the generator nor were counted as its receive-buffer drops", n)
	}
}

// dropsByReason lists the packets the reflector discarded.
func dropsByReason(c reflector.Counters) string {
	var by []string
	for _, r := range reflector.DropReasons() {
		if n := c.Dropped[r]; n != 0 {
			by = append(by, fmt.Sprintf("%v %d", r, n))
		}
	}
	if len(by) == 0 {
		return "none"
	}
	return strings.Join(by, ", ")
}

// usage is what this process, the reflector's, has consumed.
type usage struct {
	cpu      time.Duration // user + system
	mallocs  uint64
	gcs      uint32
	runDelay time.Duration
}

func readUsage() usage {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return usage{cpu: selfCPU(), mallocs: ms.Mallocs, gcs: ms.NumGC, runDelay: runDelay()}
}

func (u usage) since(b usage) usage {
	return usage{cpu: u.cpu - b.cpu, mallocs: u.mallocs - b.mallocs, gcs: u.gcs - b.gcs, runDelay: u.runDelay - b.runDelay}
}

// selfCPU returns the CPU time of the calling process.
//
//declscope:shared // the generator reports its own
func selfCPU() time.Duration {
	var ru syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &ru)
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}

// runDelay sums the time the threads of this process were runnable but
// waited for a CPU (the second field of /proc/self/task/*/schedstat).
// Threads that exited are missed, which only lowers the sum.
func runDelay() time.Duration {
	var sum time.Duration
	tasks, _ := filepath.Glob("/proc/self/task/*/schedstat")
	for _, p := range tasks {
		b, err := os.ReadFile(p)
		if f := strings.Fields(string(b)); err == nil && len(f) >= 2 {
			ns, _ := strconv.ParseInt(f[1], 10, 64)
			sum += time.Duration(ns)
		}
	}
	return sum
}

// loadavg returns the 1-minute load average of the host.
func loadavg() string {
	b, err := os.ReadFile("/proc/loadavg")
	if f := strings.Fields(string(b)); err == nil && len(f) > 0 {
		return f[0]
	}
	return "unknown"
}
