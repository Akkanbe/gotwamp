//declscope:ignore overexported // API for cmd/gotwampd, which shrink does not judge (package main)

// Package daemon wires gotwampd together (SPEC §4.1, §4.2, §9): from the
// configuration it starts the reflector role (Light reflector, TWAMP-Control
// server and Full reflector), the clock monitor, the monitoring sessions with
// their result store and exporters, and the gRPC API on a Unix domain
// socket and, if configured, over TCP with mutual TLS. It reloads on SIGHUP
// and shuts down gracefully when its context ends.
package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"slices"
	"sync"
	"time"

	"google.golang.org/grpc"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/clock"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/export/jsonl"
	"github.com/Akkanbe/gotwamp/internal/export/otlp"
	"github.com/Akkanbe/gotwamp/internal/export/prom"
	"github.com/Akkanbe/gotwamp/internal/schedule"
	"github.com/Akkanbe/gotwamp/internal/store"
	"github.com/Akkanbe/gotwamp/internal/testrun"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
)

// ErrStartup marks failures to bind a socket or acquire a resource at
// startup; gotwampd exits with status 2 on them (SPEC §9.1).
var ErrStartup = errors.New("startup failed")

// ErrRuntime marks a part of the daemon that failed after startup (the API
// server, a reflector listener, the metrics endpoint); the daemon stops on
// it rather than running on without it.
var ErrRuntime = errors.New("failed while running")

// shutdownBudget bounds the whole shutdown, within the 5 s of NFR-05.
const shutdownBudget = 4500 * time.Millisecond

// connectTimeout bounds how long a client may take from its connection to the
// API to the HTTP/2 preface, over TCP after the TLS handshake. gRPC gives it
// 120 s by default.
const connectTimeout = 10 * time.Second

// Options are the inputs of the daemon besides its configuration.
type Options struct {
	// ConfigPath is the file the configuration came from, re-read by
	// ReloadConfig and Reload. Empty means the built-in defaults.
	ConfigPath string
	// Version and Commit identify the build, for GetStatus and the metrics.
	Version, Commit string
	// Logger receives the daemon's logs; nil discards them.
	Logger *slog.Logger
	// LogLevel, when set, is the level of Logger; a reload sets it from
	// daemon.log.level. Nil leaves the level as it is, as when the command
	// line fixes it.
	LogLevel *slog.LevelVar
	// Reload asks for a reload with every value, as SIGHUP does. What it
	// holds when Start is called is for a reload once the daemon serves: the
	// process subscribes to the signal before anything else, since SIGHUP
	// ends one that has not. Nil leaves ReloadConfig alone.
	Reload <-chan os.Signal
}

// Daemon is a running gotwampd.
type Daemon struct {
	log *slog.Logger

	clock *clock.Monitor
	refl  *reflectors // nil when the reflector role is off
	// tsMode is the timestamping mode of the daemon's sockets.
	tsMode tstamp.Mode
	sched  *schedule.Scheduler
	// controls holds the control connections that monitoring sessions share.
	controls *testrun.ControlPool
	jsonl    *jsonl.Writer
	otlp     *otlp.Exporter // nil when off
	// results is the result store; with sqlite, shutdown writes it out.
	results *resultStore
	metrics *metricsServer
	//declscope:shared(test) // access_test.go checks the RPCs it serves
	grpc *grpc.Server
	sock net.Listener
	// remote serves the API over TCP with mutual TLS; nil when off.
	remote net.Listener
	rl     *reloader

	// runCtx ends when the daemon stops; ad-hoc runs and watches end with it.
	runCtx context.Context //nolint:containedctx // the daemon's lifetime
	stop   context.CancelFunc
	wg     sync.WaitGroup
	// serving counts the listeners that grpc serves. It is not part of wg,
	// which has no time limit: a client that connects and sends nothing holds
	// up even the end of grpc.
	serving sync.WaitGroup
	// abort stops the daemon after a failure, as the end of the context
	// given to Start does. It is set before anything that can fail runs.
	abort context.CancelFunc
	errMu sync.Mutex
	errs  []error
}

// Run starts the daemon and serves until ctx is done, then shuts down.
// Startup failures wrap ErrStartup.
func Run(ctx context.Context, cfg *config.Config, opts Options) error {
	d, err := Start(ctx, cfg, opts)
	if err != nil {
		return err
	}
	if err := notifyReady(); err != nil {
		d.log.Warn("systemd was not told that gotwampd has started", "error", err)
	}
	return d.Wait()
}

// Start binds every socket and starts serving in the background. The daemon
// stops when ctx is done; Wait returns once it has.
func Start(ctx context.Context, cfg *config.Config, opts Options) (_ *Daemon, err error) {
	d := &Daemon{log: opts.Logger}
	if d.log == nil {
		d.log = slog.New(slog.DiscardHandler)
	}
	started := time.Now()
	d.runCtx, d.stop = context.WithCancel(context.Background())
	ctx, d.abort = context.WithCancel(ctx)
	defer func() {
		if err != nil {
			d.release()
		}
	}()
	keys, err := loadKeys(cfg)
	if err != nil {
		return nil, err
	}
	live := &liveConfig{keys: keys.sender}
	live.p.Store(cfg)

	syncMode, err := clock.ParseSync(cfg.Daemon.Clock.Sync)
	if err != nil {
		return nil, err
	}
	tai, err := clock.ParseTAI(cfg.Daemon.Clock.TAIOffset)
	if err != nil {
		return nil, err
	}
	d.clock = clock.NewMonitor(clock.Config{Sync: syncMode, MaxError: cfg.Daemon.Clock.MaxError, TAI: tai, Logger: d.log})
	d.clock.Start(d.runCtx)

	open := &socketOpener{iface: cfg.Daemon.HardwareInterface, log: d.log.With("component", "tstamp")}
	if cfg.Reflector.Enabled {
		if d.refl, err = startReflectors(cfg, keys, open, d.clock, d.log); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrStartup, err)
		}
	}
	warnReadBuffers(cfg, probeReadBuffer, d.log)
	d.tsMode = timestampingInEffect(d.refl, cfg.Daemon.Timestamping, cfg.Daemon.HardwareInterface)

	// The API sockets come before the results and the sessions: while another
	// gotwampd serves them, this one must not write to its files nor send a
	// packet. Clients that connect already are answered once Serve runs.
	mode, err := cfg.Daemon.API.FileMode()
	if err != nil {
		return nil, err
	}
	if d.sock, err = listenUnix(cfg.Daemon.API.Socket, mode, cfg.Daemon.API.SocketGroup, d.log); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrStartup, err)
	}
	// The same server answers on both listeners: the API over TCP differs
	// only in who may reach it and call what (ADR 0010).
	listeners := []net.Listener{d.sock}
	var renewal func(config.APITCP, time.Time) (func(), error)
	if t := cfg.Daemon.API.TCP; t.Listen != "" {
		ln, err := listenRemote(t, d.log.With("component", "api-tcp"))
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrStartup, err)
		}
		d.remote, renewal = ln, ln.renewal
		listeners = append(listeners, d.remote)
		d.log.Info("API listening over TCP with mutual TLS", "address", d.remote.Addr().String(), "allowed_names", t.AllowedNames,
			"delegated_names", t.DelegatedNames, "read_only_names", t.ReadOnlyNames)
	}

	// Results flow from the scheduler through the SID filler to the store
	// and the exporters.
	if d.results, err = openStore(cfg, d.log.With("component", "store")); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrStartup, err)
	}
	thresholds := newThresholdLog(d.log)
	sinks := store.Fanout{d.results, thresholds}
	if j := cfg.Export.JSONL; jsonlExporter.enabled(cfg) {
		records, err := jsonl.ParseRecords(j.Records)
		if err != nil {
			return nil, err
		}
		if d.jsonl, err = jsonl.Open(jsonl.Config{
			Path: j.Path, Records: records, MaxSize: int64(j.Rotate.MaxSize), MaxFiles: j.Rotate.MaxFiles, Daily: j.Rotate.Daily,
			Logger: d.log.With("component", "jsonl"),
		}); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrStartup, err)
		}
		sinks = append(sinks, d.jsonl)
	}
	if d.otlp, err = openOTLP(cfg, opts.Version, d.log.With("component", "otlp")); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrStartup, err)
	}
	if d.otlp != nil {
		sinks = append(sinks, d.otlp)
	}
	dg, err := newDelegation(cfg.Daemon.Delegation, cfg.Daemon.API.TCP.DelegatedNames, d.log.With("component", "audit"))
	if err != nil {
		return nil, err
	}
	var collector *prom.Collector
	if prometheusExporter.enabled(cfg) {
		collector = d.newCollector(cfg, opts, open, dg)
		sinks = append(sinks, collector)
		if d.metrics, err = listenMetrics(cfg.Daemon.Metrics.Listen, collector); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrStartup, err)
		}
	}
	runs := newRunSink(sinks)
	var controlSetup func(*store.SessionInfo, time.Duration)
	// forget frees the metrics of a deleted session, whether the API or a
	// reload deleted it. Its results, which may take the database long, go
	// after the metrics of every session deleted with it.
	forget := func(name string) {
		runs.forget(name)
		thresholds.forget(name)
		if collector != nil {
			collector.Forget(name)
		}
		if d.otlp != nil {
			d.otlp.Forget(name)
		}
	}
	if collector != nil {
		controlSetup = collector.ObserveControlSetup
	}
	run := newRunner(d.clock.Status, d.clock.TAIOffset, withReadBuffer(live, open.listenTo), runs, controlSetup)
	d.controls = testrun.NewControlPool(d.log.With("component", "control-client"))
	run.tests.Controls = d.controls
	if cfg.Sender.Enabled {
		d.sched = schedule.New(schedule.Config{
			Runner: run, Sink: runs, MaxSessions: cfg.Daemon.Limits.MaxSessions, Logger: d.log.With("component", "schedule"),
			Ended: d.controls.Leave, Forget: forget, Removed: d.results.Delete,
		})
		specs, err := configSessions(cfg, keys.sender)
		if err != nil {
			return nil, err
		}
		if _, err := d.sched.Update(specs); err != nil {
			return nil, err
		}
	}

	d.rl = &reloader{path: opts.ConfigPath, cfg: live, sched: d.sched, renewal: renewal, level: opts.LogLevel, log: d.log}
	d.grpc = grpc.NewServer(slices.Concat([]grpc.ServerOption{grpc.MaxConcurrentStreams(maxStreams(cfg.Daemon.Limits)), grpc.ConnectionTimeout(connectTimeout)}, statusServerOptions(),
		accessServerOptions(d.log.With("component", "api")), reflectionServerOptions(d.runCtx))...)
	gotwampv1.RegisterDaemonServiceServer(d.grpc, newDaemonService(live, opts, started, d.clock, d.tsMode, d.sched, d.rl, d.results, open, d.jsonl, d.otlp, dg))
	gotwampv1.RegisterReflectorServiceServer(d.grpc, reflectorService(d.refl))
	gotwampv1.RegisterSenderServiceServer(d.grpc, newSenderService(d.runCtx, live, run, d.sched, d.results, thresholds.forget, dg, d.log))
	registerReflection(d.grpc)

	d.refl.serve(d.runCtx, &d.wg, d.fail)
	if d.metrics != nil {
		d.wg.Go(func() {
			if err := d.metrics.serve(); err != nil {
				d.fail(err)
			}
		})
	}
	for _, ln := range listeners {
		d.serving.Go(func() {
			// A shutdown right after Start may stop the server before Serve
			// begins; that is a normal stop.
			if err := d.grpc.Serve(ln); err != nil && !errors.Is(err, grpc.ErrServerStopped) {
				d.fail(fmt.Errorf("grpc on %v: %w", ln.Addr(), err))
			}
		})
	}
	// A reload runs beside the shutdown, which does not wait for it: a file
	// that cannot be read for long must not hold up the exit.
	go d.reloadOnSignal(ctx, opts.Reload)
	d.wg.Go(func() {
		<-ctx.Done()
		d.shutdown()
	})
	d.log.Info("gotwampd started", "version", opts.Version, "socket", cfg.Daemon.API.Socket,
		"sender", cfg.Sender.Enabled, "reflector", cfg.Reflector.Enabled, "sessions", len(cfg.Sender.Sessions),
		"timestamping", d.tsMode.String(), "config", opts.ConfigPath)
	return d, nil
}

// newCollector returns the Prometheus collector of the daemon.
func (d *Daemon) newCollector(cfg *config.Config, opts Options, open *socketOpener, dg *delegation) *prom.Collector {
	pc := prom.Config{
		Buckets: cfg.Daemon.Metrics.RTTBuckets,
		Clock:   d.clock,
		Version: opts.Version,
		Commit:  opts.Commit,
	}
	pc.Timestamping = d.tsMode.String()
	if testrun.TimestampingMode(cfg.Daemon.Timestamping) == tstamp.ModeHardware {
		pc.HardwareRejected = open.rejected.count
	}
	if d.refl != nil {
		pc.Reflector = prom.ReflectorSourceFunc(d.refl.snapshot)
	}
	if w := d.jsonl; w != nil {
		pc.JSONLDropped = w.Dropped
	}
	pc.OTLP = otlpStats(d.otlp)
	pc.Store = d.results.stats()
	pc.Delegation = dg.metrics()
	// /healthz is 200 while the API answers (SPEC §12.4).
	socket := cfg.Daemon.API.Socket
	pc.Health = func() error {
		c, err := net.DialTimeout("unix", socket, time.Second)
		if err != nil {
			return fmt.Errorf("API socket: %w", err)
		}
		return c.Close()
	}
	return prom.New(pc)
}

// release frees what Start acquired before it failed.
func (d *Daemon) release() {
	d.stop()
	d.abort()
	if d.sched != nil {
		d.sched.Close()
	}
	if d.controls != nil {
		d.controls.Close()
	}
	d.refl.close()
	if d.metrics != nil {
		_ = d.metrics.ln.Close()
	}
	if d.jsonl != nil {
		_ = d.jsonl.Close()
	}
	stopOTLP(d.otlp, time.Now(), d.log)() // no results yet
	_ = d.results.close()
	if d.remote != nil {
		_ = d.remote.Close()
	}
	if d.sock != nil {
		_ = d.sock.Close()
	}
}

// reloadOnSignal reloads on every value of hup until ctx is done.
func (d *Daemon) reloadOnSignal(ctx context.Context, hup <-chan os.Signal) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-hup:
			_, _ = d.rl.reload() // reload logs what happened
		}
	}
}

// shutdown stops the sessions (their Full runs send Stop-Sessions), the
// RPCs (streams end with runCtx), the reflector, the exporters and the
// clock monitor, all within shutdownBudget: each step that overruns its
// share is given up so that the next ones still run.
func (d *Daemon) shutdown() {
	d.log.Info("gotwampd stopping")
	deadline := time.Now().Add(shutdownBudget)
	d.stop()
	if d.sched != nil && !within(deadline.Add(-2*time.Second), d.sched.Close) {
		d.log.Warn("monitoring sessions did not stop in time; leaving them")
	}
	within(deadline.Add(-1500*time.Millisecond), d.controls.Close)
	defer stopOTLP(d.otlp, deadline, d.log)()
	// The RPCs end beside the steps that follow: a client that does not read
	// its stream holds them up, and must not take the time in which the last
	// results are written.
	rpcs := make(chan struct{})
	go func() {
		defer close(rpcs)
		if !within(deadline.Add(-time.Second), d.grpc.GracefulStop) {
			d.log.Warn("RPCs did not finish in time; closing them")
			d.grpc.Stop()
		}
		d.serving.Wait()
	}()
	defer func() {
		// Stop waits for a connection on which the client has sent nothing.
		// The steps above may have taken all the time while the RPCs ended:
		// the margin tells that from RPCs that have not.
		if !within(deadline.Add(100*time.Millisecond), func() { <-rpcs }) {
			d.log.Warn("API connections did not close in time; leaving them")
		}
	}()
	if d.metrics != nil {
		d.metrics.shutdown(time.Until(deadline.Add(-time.Second)))
	}
	if d.jsonl != nil {
		// The file gets what is left of the budget but the share of the
		// store; a sink that does not take the records (a stalled pipe, FIFO
		// or network file system) loses the rest instead of holding up the
		// exit or costing the store its last results.
		ctx, cancel := context.WithDeadline(context.Background(), deadline.Add(-500*time.Millisecond))
		err := d.jsonl.Shutdown(ctx)
		cancel()
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			d.log.Warn("JSON Lines output did not take every record in time; dropped the rest",
				"dropped", d.jsonl.Dropped())
		case err != nil:
			d.record(fmt.Errorf("jsonl: %w", err))
		}
	}
	// The scheduler has stopped: the database gets the last results queued,
	// within what is left of the budget.
	var serr error
	if !within(deadline, func() { serr = d.results.close() }) {
		d.log.Warn("result store did not close in time; the last results may be lost")
	} else if serr != nil {
		d.record(fmt.Errorf("store: %w", serr))
	}
}

// within runs f and reports whether it returned by deadline. An f that
// overruns keeps running in the background.
func within(deadline time.Time, f func()) bool {
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	t := time.NewTimer(time.Until(deadline))
	defer t.Stop()
	select {
	case <-done:
		return true
	case <-t.C:
		return false
	}
}

// fail records a failure of a running part and stops the daemon.
func (d *Daemon) fail(err error) {
	d.log.Error("gotwampd part failed; stopping", "error", err)
	d.record(err)
	d.abort()
}

// record keeps err for Wait.
func (d *Daemon) record(err error) {
	d.errMu.Lock()
	d.errs = append(d.errs, err)
	d.errMu.Unlock()
}

// Wait blocks until the daemon has stopped and returns the failures of its
// parts, which wrap ErrRuntime.
func (d *Daemon) Wait() error {
	d.wg.Wait()
	d.log.Info("gotwampd stopped")
	d.errMu.Lock()
	defer d.errMu.Unlock()
	if err := errors.Join(d.errs...); err != nil {
		return fmt.Errorf("%w: %w", ErrRuntime, err)
	}
	return nil
}

// LightAddrs returns the bound addresses of the Light reflector, or nil when
// it is off.
func (d *Daemon) LightAddrs() []netip.AddrPort { return d.refl.lightAddrs() }

// ControlAddrs returns the bound addresses of the TWAMP-Control server, or
// nil when it is off.
func (d *Daemon) ControlAddrs() []netip.AddrPort { return d.refl.controlAddrs() }

// RemoteAddr returns the bound address of the API over TCP, or nil when it
// is off.
func (d *Daemon) RemoteAddr() net.Addr {
	if d.remote == nil {
		return nil
	}
	return d.remote.Addr()
}

// MetricsAddr returns the bound address of the metrics endpoint, or nil
// when it is off.
func (d *Daemon) MetricsAddr() net.Addr {
	if d.metrics == nil {
		return nil
	}
	return d.metrics.addr()
}
