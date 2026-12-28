package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/clock"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/control/keystore"
	"github.com/Akkanbe/gotwamp/internal/export/jsonl"
	"github.com/Akkanbe/gotwamp/internal/export/otlp"
	"github.com/Akkanbe/gotwamp/internal/schedule"
	"github.com/Akkanbe/gotwamp/internal/testrun"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
)

// liveConfig is the configuration in effect, which a reload replaces.
//
//declscope:shared // every service reads the configuration through it
type liveConfig struct {
	p atomic.Pointer[config.Config]
	// keys are sender.keys_file, read at startup; a reload keeps them.
	keys keystore.Store
}

// get returns the configuration in effect.
//
//declscope:shared // every service reads the configuration through it
func (c *liveConfig) get() *config.Config { return c.p.Load() }

// reloader re-reads the configuration file and applies what can change
// without a restart (SPEC §9.3): the monitoring sessions, sender.defaults,
// sender.read_buffer, the log level and the certificate files of the API
// over TCP.
//
//declscope:shared // Start builds it; SIGHUP and ReloadConfig use it
type reloader struct {
	path  string
	cfg   *liveConfig
	sched *schedule.Scheduler // nil when the sender role is off
	// renewal re-reads the certificate files of the API over TCP and
	// returns what puts them in effect, nil when nothing changed; the field
	// is nil when that API is off.
	renewal func(next config.APITCP, now time.Time) (func(), error)
	// drop frees the results and the metrics of a removed session.
	drop func(name string)
	// level is the daemon's log level, which a reload sets from
	// daemon.log.level; nil when it is fixed (gotwampd --log-level).
	level *slog.LevelVar
	log   *slog.Logger
	//declscope:private
	mu sync.Mutex
}

// errNoConfigFile is returned by a reload of a daemon running on defaults.
var errNoConfigFile = errors.New("gotwampd runs on the built-in defaults; there is no file to reload")

// reload applies the configuration file. On error nothing changes, and the
// failure is logged whether SIGHUP or ReloadConfig asked for the reload.
//
//declscope:shared // SIGHUP reloads through it
func (r *reloader) reload() (*gotwampv1.ReloadConfigResponse, error) {
	resp, err := r.apply()
	if err != nil {
		r.log.Error("reload failed; keeping the running configuration", "config", r.path, "error", err)
	}
	return resp, err
}

// apply is reload without the logging of failures.
func (r *reloader) apply() (*gotwampv1.ReloadConfigResponse, error) {
	if r.path == "" {
		return nil, errNoConfigFile
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	next, err := config.Load(r.path)
	if err != nil {
		return nil, err
	}
	cur := r.cfg.get()
	diff := config.Diff(cur, next)
	// Read the certificates before anything changes: files that cannot be
	// used fail the reload as a whole, and the API keeps the ones it has.
	var renew func()
	if r.renewal != nil {
		if renew, err = r.renewal(next.Daemon.API.TCP, time.Now()); err != nil {
			return nil, err
		}
	}

	// Only what applies at once is taken over; the rest waits for a restart.
	eff := *cur
	eff.Sender.Defaults = next.Sender.Defaults
	eff.Sender.Sessions = next.Sender.Sessions
	eff.Sender.ReadBuffer = next.Sender.ReadBuffer
	if r.level != nil {
		eff.Daemon.Log.Level = next.Daemon.Log.Level
	}

	resp := &gotwampv1.ReloadConfigResponse{
		SessionsAdded:     diff.SessionsAdded,
		SessionsRemoved:   diff.SessionsRemoved,
		SessionsUpdated:   diff.SessionsChanged,
		SessionsUnchanged: count32(len(diff.SessionsUnchanged)),
	}
	if r.sched != nil {
		if err := checkDefaultKey(&eff, r.cfg.keys); err != nil {
			return nil, fmt.Errorf("%w (sender.keys_file as of the start of gotwampd; a new key takes a restart)", err)
		}
		specs, err := configSessions(&eff, r.cfg.keys)
		if err != nil {
			return nil, err
		}
		// The sessions it starts open their sockets at once, with the
		// sender.read_buffer in effect.
		ch, err := r.sched.UpdateWith(specs, func() { r.cfg.p.Store(&eff) })
		if errors.Is(err, schedule.ErrTooMany) {
			// The file passed validation: the sessions of the API count too,
			// and the limit in effect may be another than the file's.
			return nil, fmt.Errorf("%w (daemon.limits.max_sessions as of the start of gotwampd; a new value takes a restart)", err)
		}
		if err != nil {
			return nil, err
		}
		// Update has stopped the removed sessions: nothing publishes for them
		// any more.
		for _, name := range ch.Removed {
			r.drop(name)
		}
		resp.SessionsAdded, resp.SessionsRemoved, resp.SessionsUpdated = ch.Added, ch.Removed, ch.Changed
		resp.SessionsUnchanged = count32(len(ch.Unchanged))
	} else {
		r.cfg.p.Store(&eff)
		if len(next.Sender.Sessions) > 0 {
			resp.Warnings = append(resp.Warnings, "the sender role is off; sessions start after it is enabled and gotwampd restarts")
		}
	}
	if renew != nil {
		renew()
	}
	switch {
	case r.level != nil:
		var lv slog.Level
		if err := lv.UnmarshalText([]byte(next.Daemon.Log.Level)); err == nil {
			r.level.Set(lv)
		}
	case next.Daemon.Log.Level != cur.Daemon.Log.Level:
		resp.Warnings = append(resp.Warnings, "daemon.log.level is not applied: the log level is fixed by gotwampd --log-level")
	}
	if r.sched != nil && next.Sender.ReadBuffer != cur.Sender.ReadBuffer {
		if w := readBufferWarning("sender.read_buffer", next.Sender.ReadBuffer, probeReadBuffer); w != "" {
			resp.Warnings = append(resp.Warnings, w)
		}
	}

	for _, w := range next.Warnings() {
		resp.Warnings = append(resp.Warnings, w.String())
	}
	if len(diff.Restart) > 0 {
		resp.Warnings = append(resp.Warnings, "restart gotwampd to apply changes of "+strings.Join(diff.Restart, ", "))
	}
	// A SIGHUP has no one to answer: the warnings go to the log too.
	for _, w := range resp.Warnings {
		r.log.Warn("reload: "+w, "config", r.path)
	}
	r.log.Info("configuration reloaded", "config", r.path,
		"added", resp.SessionsAdded, "removed", resp.SessionsRemoved, "updated", resp.SessionsUpdated,
		"unchanged", resp.SessionsUnchanged, "applied", diff.Applied, "restart_needed", diff.Restart)
	return resp, nil
}

// daemonService implements gotwamp.v1.DaemonService.
type daemonService struct {
	gotwampv1.UnimplementedDaemonServiceServer
	cfg      *liveConfig
	opts     Options
	started  time.Time
	clock    *clock.Monitor
	tsMode   tstamp.Mode
	sched    *schedule.Scheduler
	reloader *reloader
	results  *resultStore
	open     *socketOpener
	jsonl    *jsonl.Writer  // nil when off
	otlp     *otlp.Exporter // nil when off
	// delegation tells what a caller may do.
	delegation *delegation
}

// newDaemonService returns the DaemonService of a daemon started at started.
// jw and ox are the exporters, nil when off.
//
//declscope:shared // Start registers it
func newDaemonService(cfg *liveConfig, opts Options, started time.Time, clk *clock.Monitor, ts tstamp.Mode, sched *schedule.Scheduler, rl *reloader, results *resultStore, open *socketOpener, jw *jsonl.Writer, ox *otlp.Exporter, dg *delegation) *daemonService {
	return &daemonService{cfg: cfg, opts: opts, started: started, clock: clk, tsMode: ts, sched: sched, reloader: rl, results: results, open: open, jsonl: jw, otlp: ox, delegation: dg}
}

func (s *daemonService) GetStatus(ctx context.Context, _ *gotwampv1.GetStatusRequest) (*gotwampv1.GetStatusResponse, error) {
	c, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	cfg := s.cfg.get()
	synced, maxErr := s.clock.Status()
	source := gotwampv1.ClockSyncSource_CLOCK_SYNC_SOURCE_KERNEL
	if cfg.Daemon.Clock.Sync != "auto" {
		source = gotwampv1.ClockSyncSource_CLOCK_SYNC_SOURCE_CONFIG
	}
	var sessions int
	if s.sched != nil {
		sessions = s.sched.Len()
	}
	return &gotwampv1.GetStatusResponse{
		Version:          s.opts.Version,
		Commit:           s.opts.Commit,
		GoVersion:        runtime.Version(),
		StartedAt:        timestamppb.New(s.started),
		Uptime:           durationpb.New(time.Since(s.started)),
		SenderEnabled:    cfg.Sender.Enabled,
		ReflectorEnabled: cfg.Reflector.Enabled,
		TimestampingMode: testrun.TimestampingProto(s.tsMode),
		Clock: &gotwampv1.ClockStatus{
			Synchronized: synced,
			MaxError:     durationpb.New(maxErr),
			Source:       source,
		},
		SessionCount: count32(sessions),
		ConfigPath:   s.opts.ConfigPath,
		Store:        s.results.status(),

		HardwareTimestampsRejected: s.open.rejected.count(),

		// A reload keeps cfg.Export: it is what the exporters run on.
		Otlp:  otlpStatus(s.otlp, cfg.Export.OTLP),
		Jsonl: jsonlStatus(s.jsonl, cfg.Export.JSONL.Path),

		Access: s.delegation.access(c),
	}, nil
}

func (s *daemonService) GetCapabilities(ctx context.Context, _ *gotwampv1.GetCapabilitiesRequest) (*gotwampv1.GetCapabilitiesResponse, error) {
	c, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	caps := daemonCapabilities(s.cfg.get(), s.opts, s.tsMode)
	caps.Access = s.delegation.access(c)
	return &gotwampv1.GetCapabilitiesResponse{Capabilities: caps}, nil
}

func (s *daemonService) ReloadConfig(context.Context, *gotwampv1.ReloadConfigRequest) (*gotwampv1.ReloadConfigResponse, error) {
	resp, err := s.reloader.reload()
	switch {
	case errors.Is(err, errNoConfigFile):
		return nil, status.Error(codes.FailedPrecondition, err.Error())
	case errors.Is(err, schedule.ErrClosed):
		return nil, errShuttingDown()
	case err != nil:
		return nil, status.Error(codes.InvalidArgument, fmt.Sprintf("reload failed, nothing changed: %v", err))
	}
	return resp, nil
}
