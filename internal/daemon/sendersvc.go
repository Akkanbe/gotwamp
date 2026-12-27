package daemon

import (
	"context"
	"encoding/hex"
	"errors"
	"log/slog"
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/schedule"
	"github.com/Akkanbe/gotwamp/internal/store"
	"github.com/Akkanbe/gotwamp/internal/testrun"
)

// senderService implements gotwamp.v1.SenderService: ad-hoc tests and the
// monitoring sessions.
type senderService struct {
	gotwampv1.UnimplementedSenderServiceServer
	// runCtx ends when the daemon stops; runs and watches end with it.
	runCtx context.Context //nolint:containedctx // the daemon's lifetime, not a request's
	cfg    *liveConfig
	runner *runner
	sched  *schedule.Scheduler // nil when the sender role is off
	store  store.Store
	// drop frees the results and the metrics of a deleted session.
	drop func(session string)
	// stopped tells that a session was stopped and has no run any more.
	// What it starts with after StartSession is a start, not a continuation.
	stopped func(session string)
	// delegation bounds the ad-hoc tests of delegated clients.
	delegation *delegation
	log        *slog.Logger

	// maxTests and maxWatchers are daemon.limits.max_concurrent_tests and
	// max_watchers; watchers counts the open watches.
	maxTests, maxWatchers int
	watchers              atomic.Int64
	// deliveryWait bounds the delivery of a finished run's last events;
	// delivering counts the RPCs waiting on it, at most maxTests.
	deliveryWait time.Duration
	delivering   atomic.Int64

	mu   sync.Mutex
	runs map[string]adHocRun // ad-hoc runs in progress by run ID
}

// adHocRun is an ad-hoc run in progress.
type adHocRun struct {
	cancel context.CancelFunc
	// delegatedTo is the ID of the delegated client that asked for it, empty
	// for one with full access.
	delegatedTo string
}

// newSenderService returns the SenderService of a daemon whose runs end
// with runCtx.
//
//declscope:shared // Start registers it
func newSenderService(runCtx context.Context, cfg *liveConfig, r *runner, sched *schedule.Scheduler, st store.Store, drop, stopped func(string), dg *delegation, log *slog.Logger) *senderService {
	limits := cfg.get().Daemon.Limits
	return &senderService{
		runCtx: runCtx, cfg: cfg, runner: r, sched: sched, store: st, drop: drop, stopped: stopped, delegation: dg, log: log,
		maxTests: max(limits.MaxConcurrentTests, 1), maxWatchers: max(limits.MaxWatchers, 1),
		deliveryWait: finalDeliveryWait,
		runs:         map[string]adHocRun{},
	}
}

// RunTest runs one ad-hoc test, Full or Light, and streams its events (SPEC
// §9.5). Invalid requests fail with a gRPC status; failures during the run
// are a RunError event.
//
// The test of a delegated client is held within daemon.delegation, and
// refused before anything is sent.
func (s *senderService) RunTest(req *gotwampv1.RunTestRequest, stream gotwampv1.SenderService_RunTestServer) error {
	c, err := callerOf(stream.Context())
	if err != nil {
		return err
	}
	dt := s.delegation.request(c, req.GetSpec()) // nil for a client with full access
	test, err := s.planTest(req.GetSpec(), dt != nil)
	if test != nil {
		dt.describe(test)
	}
	if err != nil {
		return dt.refused(err)
	}

	// The run ends when the client goes away, StopTest is called or the
	// daemon stops. The lookup of the target does not outlast the client or
	// the daemon either.
	ctx, cancel := context.WithCancel(stream.Context())
	defer cancel()
	defer context.AfterFunc(s.runCtx, cancel)()
	err = dt.admit(ctx, test, &s.runner.tests)
	if s.runCtx.Err() != nil {
		err = errShuttingDown()
	}
	if err != nil {
		return dt.refused(err)
	}
	run := adHocRun{cancel: cancel}
	if dt != nil {
		run.delegatedTo = c.id
	}
	s.mu.Lock()
	if len(s.runs) >= s.maxTests {
		s.mu.Unlock()
		return dt.refused(status.Errorf(codes.ResourceExhausted, "%d ad-hoc tests are running (daemon.limits.max_concurrent_tests)", s.maxTests))
	}
	s.runs[test.ID] = run
	s.mu.Unlock()

	log := s.log.With("run_id", test.ID, "target", req.GetSpec().GetTarget(), "mode", test.Params.Mode)
	log.Info("ad-hoc test started", "count", test.Params.Count)
	dt.started(cancel)
	// The run goes on its own goroutine and only queues its events; another
	// one sends them on the stream.
	done := make(chan error, 1)
	go func() {
		sum, err := test.Run(ctx, &s.runner.tests)
		// The slot is free once the run is over, even while a client that
		// stopped reading holds up the delivery of its last events.
		s.mu.Lock()
		delete(s.runs, test.ID)
		s.mu.Unlock()
		log.Info("ad-hoc test ended", "remote", sum.Remote, "sid", hex.EncodeToString(test.SID()), "sent", sum.Sent,
			"received", sum.Received, "lost", sum.Lost, "aborted", sum.Aborted, "error", err)
		dt.ended(&sum, test.SID(), err)
		done <- err
	}()

	// A Send to a client that does not read returns
	// only when the RPC ends, that is when this handler returns, so the
	// handler must not wait on it without a limit.
	sent := make(chan error, 1) // the outcome once the last events are sent
	go func() { sent <- test.Deliver(stream.Send, cancel) }()

	err = <-done
	if err != nil && s.runCtx.Err() != nil {
		err = errors.New("gotwampd is shutting down")
	}
	test.End(err)
	if err := s.deliver(sent, log); err != nil {
		return err
	}
	return dt.overtime()
}

// planTest checks and plans the ad-hoc test spec, which has to be within
// daemon.delegation if delegated is set. It does not touch the network.
// RunTest and ResolveTest both go through it. A valid test beyond a bound is
// returned with the error.
func (s *senderService) planTest(spec *gotwampv1.TestSpec, delegated bool) (*testrun.AdHoc, error) {
	cfg := s.cfg.get()
	if !cfg.Sender.Enabled {
		return nil, status.Error(codes.FailedPrecondition, "the sender role is disabled (sender.enabled: false)")
	}
	test, err := testrun.NewAdHoc(cfg, s.cfg.keys, spec)
	if err != nil {
		return nil, invalid("%v", err)
	}
	if delegated {
		if err := s.delegation.check(test, &cfg.Sender.Defaults, spec); err != nil {
			return test, err
		}
	}
	return test, nil
}

// ResolveTest returns the test that RunTest would run, without running it.
func (s *senderService) ResolveTest(ctx context.Context, req *gotwampv1.ResolveTestRequest) (*gotwampv1.ResolveTestResponse, error) {
	c, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	test, err := s.planTest(req.GetSpec(), c.level == accessDelegated)
	if err != nil {
		return nil, err
	}
	// Report the same plan that passed the checks, even across a reload.
	resp, err := test.Resolved(req.GetSpec())
	if err != nil {
		return nil, invalid("%v", err)
	}
	return resp, nil
}

// finalDeliveryWait is how long a finished ad-hoc run's last events may take
// to reach a client that has stopped reading.
const finalDeliveryWait = 5 * time.Second

// deliver waits for the sender of a finished run to deliver its last
// events. A client that does not take them within deliveryWait, or one
// beyond the maxTests RPCs already waiting so, has its RPC ended, which
// releases the blocked Send and everything the RPC holds (Codex M1).
func (s *senderService) deliver(sent <-chan error, log *slog.Logger) error {
	select {
	case err := <-sent:
		return err
	default:
	}
	if n := s.delivering.Add(1); n > int64(s.maxTests) {
		s.delivering.Add(-1)
		log.Warn("too many finished tests wait for their clients to read; ending this one", "waiting", n-1)
		return status.Errorf(codes.ResourceExhausted, "%d finished tests wait for their clients to read the results", n-1)
	}
	defer s.delivering.Add(-1)
	t := time.NewTimer(s.deliveryWait)
	defer t.Stop()
	select {
	case err := <-sent:
		return err
	case <-t.C:
		log.Warn("the client did not read the last results in time; ending the RPC", "wait", s.deliveryWait)
		return status.Errorf(codes.DeadlineExceeded, "the results were not read within %v of the end of the test", s.deliveryWait)
	}
}

// mergeWatchers returns the events of every watcher on one channel, closed
// once every watcher's is. A single watcher's channel is returned as is.
func mergeWatchers(ctx context.Context, watchers []*store.Watcher) <-chan store.Event {
	if len(watchers) == 1 {
		return watchers[0].C()
	}
	out := make(chan store.Event)
	var wg sync.WaitGroup
	for _, w := range watchers {
		wg.Go(func() {
			for e := range w.C() {
				select {
				case out <- e:
				case <-ctx.Done():
					return
				}
			}
		})
	}
	go func() {
		wg.Wait()
		close(out)
	}()
	return out
}

// StopTest ends an ad-hoc test; its stream then delivers the aborted summary.
// A delegated client finds its own tests only.
func (s *senderService) StopTest(ctx context.Context, req *gotwampv1.StopTestRequest) (*gotwampv1.StopTestResponse, error) {
	if err := checkRunID(req.GetRunId()); err != nil {
		return nil, err
	}
	c, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	run, ok := s.runs[req.GetRunId()]
	s.mu.Unlock()
	if !ok || (c.level < accessFull && (c.id == "" || run.delegatedTo != c.id)) {
		return nil, status.Errorf(codes.NotFound, "no ad-hoc test %q is running", req.GetRunId())
	}
	run.cancel()
	return &gotwampv1.StopTestResponse{}, nil
}

// scheduler returns the scheduler, or an error when the sender role is off.
func (s *senderService) scheduler() (*schedule.Scheduler, error) {
	if s.sched == nil {
		return nil, status.Error(codes.FailedPrecondition, "the sender role is disabled (sender.enabled: false)")
	}
	return s.sched, nil
}

// errShuttingDown refuses what a daemon that is stopping does not start any
// more (SPEC §9.1). It is not Unavailable: the CLI reads that as "cannot
// connect" (exit 3), but the daemon answered (B5).
//
//declscope:shared // ReloadConfig refuses with it too
func errShuttingDown() error {
	return status.Error(codes.Aborted, "gotwampd is shutting down")
}

// schedError converts a scheduler error.
func schedError(name string, err error) error {
	switch {
	case errors.Is(err, schedule.ErrNotFound):
		return status.Errorf(codes.NotFound, "no session %q", name)
	case errors.Is(err, schedule.ErrTooMany):
		return status.Errorf(codes.ResourceExhausted, "cannot create session %q: %v (daemon.limits.max_sessions)", name, err)
	case errors.Is(err, schedule.ErrClosed):
		return errShuttingDown()
	default:
		return status.Error(codes.FailedPrecondition, err.Error())
	}
}

// sessionView builds the API view of a session.
func (s *senderService) sessionView(st schedule.Status) *gotwampv1.Session {
	opts, _ := st.Spec.Options.(sessionOptions)
	v := &gotwampv1.Session{
		Spec:        sessionSpecProto(opts.def),
		State:       gotwampv1.SessionState_SESSION_STATE_RUNNING,
		Source:      gotwampv1.SessionSource_SESSION_SOURCE_CONFIG,
		Running:     st.Running,
		RunsOk:      st.RunsOK,
		RunsFailed:  st.RunsFailed,
		RunsSkipped: st.Skipped,
		LastRunAt:   optTimestamp(st.LastRun),
	}
	if g := opts.def.ControlGroup; g != "" {
		v.Control = controlConnectionProto(g, s.runner.tests.Controls.Status(st.Spec.Name))
	}
	if st.State == schedule.StateStopped {
		v.State = gotwampv1.SessionState_SESSION_STATE_STOPPED
	}
	if st.Spec.Source == schedule.SourceAPI {
		v.Source = gotwampv1.SessionSource_SESSION_SOURCE_API
	}
	// A session whose latest result is an error shows the last summary too.
	for _, e := range slices.Backward(s.recent(st.Spec.Name, 1)) {
		if e.Kind == store.EventRunError && v.LastSummary == nil && v.LastError == nil {
			v.LastError = storeEvent(e).GetError()
			continue
		}
		if e.Kind == store.EventRunSummary || e.Kind == store.EventWindowSummary {
			v.LastSummary = storeEvent(e).GetSummary()
			break
		}
	}
	return v
}

// ListSessions lists the monitoring sessions by name, in pages.
func (s *senderService) ListSessions(_ context.Context, req *gotwampv1.ListSessionsRequest) (*gotwampv1.ListSessionsResponse, error) {
	sched, err := s.scheduler()
	if err != nil {
		return nil, err
	}
	return sessionPage(req, sched.List(), s.sessionView)
}

func (s *senderService) GetSession(_ context.Context, req *gotwampv1.GetSessionRequest) (*gotwampv1.GetSessionResponse, error) {
	sched, err := s.scheduler()
	if err != nil {
		return nil, err
	}
	if err := checkName(req.GetName()); err != nil {
		return nil, err
	}
	st, err := sched.Get(req.GetName())
	if err != nil {
		return nil, schedError(req.GetName(), err)
	}
	return &gotwampv1.GetSessionResponse{Session: s.sessionView(st)}, nil
}

// apiSession reads and validates a session definition of the API.
func (s *senderService) apiSession(ps *gotwampv1.SessionSpec) (schedule.SessionSpec, error) {
	return checkSessionRequest(s.cfg.get(), s.cfg.keys, ps)
}

// apiOwned fails for a session that does not exist or is not the API's.
func apiOwned(sched *schedule.Scheduler, name string) (schedule.Status, error) {
	st, err := sched.Get(name)
	if err != nil {
		return st, schedError(name, err)
	}
	if st.Spec.Source != schedule.SourceAPI {
		return st, status.Errorf(codes.FailedPrecondition, "session %q is defined in the configuration file; edit it there and reload", name)
	}
	return st, nil
}

func (s *senderService) CreateSession(_ context.Context, req *gotwampv1.CreateSessionRequest) (*gotwampv1.CreateSessionResponse, error) {
	sched, err := s.scheduler()
	if err != nil {
		return nil, err
	}
	spec, err := s.apiSession(req.GetSpec())
	if err != nil {
		return nil, err
	}
	if _, err := sched.Get(spec.Name); err == nil {
		return nil, status.Errorf(codes.AlreadyExists, "session %q exists", spec.Name)
	}
	if err := sched.Add(spec); err != nil {
		if _, gerr := sched.Get(spec.Name); gerr == nil {
			// Created meanwhile by a concurrent request.
			return nil, status.Errorf(codes.AlreadyExists, "session %q exists", spec.Name)
		}
		return nil, schedError(spec.Name, err)
	}
	s.log.Info("session created", "session", spec.Name)
	s.warnSSID(sched, spec)
	st, err := sched.Get(spec.Name)
	if err != nil {
		return nil, schedError(spec.Name, err)
	}
	return &gotwampv1.CreateSessionResponse{Session: s.sessionView(st)}, nil
}

// warnSSID logs a warning when the STAMP session spec of the API has the SSID
// of another one: "An implementation MUST NOT assign the same identifier to
// different STAMP test sessions" (RFC 8972 §3). Load warns of those of the
// file.
func (s *senderService) warnSSID(sched *schedule.Scheduler, spec schedule.SessionSpec) {
	opts, _ := spec.Options.(sessionOptions)
	if !opts.def.STAMP || opts.def.SSID == 0 {
		return
	}
	for _, st := range sched.List() {
		other, _ := st.Spec.Options.(sessionOptions)
		if st.Spec.Name != spec.Name && other.def.STAMP && other.def.SSID == opts.def.SSID {
			s.log.Warn("two STAMP sessions have the same SSID, against RFC 8972 section 3",
				"session", spec.Name, "other", st.Spec.Name, "ssid", opts.def.SSID)
			return
		}
	}
}

func (s *senderService) UpdateSession(_ context.Context, req *gotwampv1.UpdateSessionRequest) (*gotwampv1.UpdateSessionResponse, error) {
	sched, err := s.scheduler()
	if err != nil {
		return nil, err
	}
	spec, err := s.apiSession(req.GetSpec())
	if err != nil {
		return nil, err
	}
	if _, err := apiOwned(sched, spec.Name); err != nil {
		return nil, err
	}
	// One scheduler operation: a stopped session stays stopped, and nothing
	// can take the name between the old definition and the new.
	if err := sched.Replace(spec); err != nil {
		return nil, schedError(spec.Name, err)
	}
	s.log.Info("session updated", "session", spec.Name)
	s.warnSSID(sched, spec)
	st, err := sched.Get(spec.Name)
	if err != nil {
		return nil, schedError(spec.Name, err)
	}
	return &gotwampv1.UpdateSessionResponse{Session: s.sessionView(st)}, nil
}

func (s *senderService) DeleteSession(_ context.Context, req *gotwampv1.DeleteSessionRequest) (*gotwampv1.DeleteSessionResponse, error) {
	sched, err := s.scheduler()
	if err != nil {
		return nil, err
	}
	name := req.GetName()
	if err := checkName(name); err != nil {
		return nil, err
	}
	if _, err := apiOwned(sched, name); err != nil {
		return nil, err
	}
	if err := sched.Remove(name); err != nil {
		return nil, schedError(name, err)
	}
	s.drop(name)
	s.log.Info("session deleted", "session", name)
	return &gotwampv1.DeleteSessionResponse{}, nil
}

func (s *senderService) StartSession(_ context.Context, req *gotwampv1.StartSessionRequest) (*gotwampv1.StartSessionResponse, error) {
	v, err := s.setState(req.GetName(), (*schedule.Scheduler).Start)
	if err != nil {
		return nil, err
	}
	return &gotwampv1.StartSessionResponse{Session: v}, nil
}

func (s *senderService) StopSession(_ context.Context, req *gotwampv1.StopSessionRequest) (*gotwampv1.StopSessionResponse, error) {
	v, err := s.setState(req.GetName(), (*schedule.Scheduler).Stop)
	if err != nil {
		return nil, err
	}
	// Stop has waited for the run to end: no result of it comes later.
	s.stopped(req.GetName())
	return &gotwampv1.StopSessionResponse{Session: v}, nil
}

func (s *senderService) setState(name string, op func(*schedule.Scheduler, string) error) (*gotwampv1.Session, error) {
	sched, err := s.scheduler()
	if err != nil {
		return nil, err
	}
	if err := checkName(name); err != nil {
		return nil, err
	}
	if err := op(sched, name); err != nil {
		return nil, schedError(name, err)
	}
	st, err := sched.Get(name)
	if err != nil {
		return nil, schedError(name, err)
	}
	return s.sessionView(st), nil
}

func (s *senderService) GetSessionStats(_ context.Context, req *gotwampv1.GetSessionStatsRequest) (*gotwampv1.GetSessionStatsResponse, error) {
	sched, err := s.scheduler()
	if err != nil {
		return nil, err
	}
	name := req.GetName()
	if err := checkName(name); err != nil {
		return nil, err
	}
	if err := checkSince(req.GetSince()); err != nil {
		return nil, err
	}
	if _, err := sched.Get(name); err != nil && !slices.Contains(s.store.Sessions(), name) {
		return nil, schedError(name, err)
	}
	resp := &gotwampv1.GetSessionStatsResponse{}
	// Only convert the requested summaries. Run errors share the history
	// but do not count towards the limit.
	for _, e := range slices.Backward(s.statsEvents(name, req.GetSince(), int(req.GetLast()))) {
		if e.Kind != store.EventRunSummary && e.Kind != store.EventWindowSummary {
			continue
		}
		resp.Summaries = append(resp.Summaries, storeEvent(e).GetSummary())
		if len(resp.Summaries) == int(req.GetLast()) {
			break
		}
	}
	slices.Reverse(resp.Summaries)
	return resp, nil
}

// recent returns the latest results of a session in memory, oldest first, as
// far back as its last summaries, or all of them if summaries is 0. It does not
// copy the whole history for them, which thousands of sessions would make slow:
// run errors between the summaries, which it cannot count beforehand, have it
// look further back.
func (s *senderService) recent(name string, summaries int) []store.Event {
	for n := summaries; n > 0; n *= 8 {
		events := s.store.Recent(name, n)
		found := 0
		for _, e := range events {
			if e.Summary != nil {
				found++
			}
		}
		if found >= summaries || len(events) < n {
			return events
		}
	}
	return s.store.Recent(name, 0)
}

// rangeEnd is the end of a time range with none: the last time a Unix
// nanosecond count holds.
var rangeEnd = time.Unix(0, math.MaxInt64)

// statsEvents returns the results of GetSessionStats: those since since
// through the store's time range, which a database store answers from the
// file, as far back as its retention, and the memory store from its
// history; or, without since, those in memory with the last summaries, or all
// if last is 0.
func (s *senderService) statsEvents(name string, since *timestamppb.Timestamp, last int) []store.Event {
	if since == nil {
		return s.recent(name, last)
	}
	from := since.AsTime()
	if from.Before(time.Unix(0, 0)) {
		from = time.Unix(0, 0) // before 1970: no Unix nanosecond count
	}
	return s.store.Range(name, from, rangeEnd)
}

// WatchResults streams the results of the sessions asked for as they come.
// A subscriber too slow to keep up loses events and is told how many.
func (s *senderService) WatchResults(req *gotwampv1.WatchResultsRequest, stream gotwampv1.SenderService_WatchResultsServer) error {
	if _, err := s.scheduler(); err != nil {
		return err
	}
	if err := checkWatch(req); err != nil {
		return err
	}
	if n := s.watchers.Add(1); n > int64(s.maxWatchers) {
		s.watchers.Add(-1)
		return status.Errorf(codes.ResourceExhausted, "%d watches are open (daemon.limits.max_watchers)", s.maxWatchers)
	}
	defer s.watchers.Add(-1)
	// One subscription per session asked for, so that the events of the
	// others neither fill its buffer nor count as dropped (B31).
	names := req.GetSessions()
	var watchers []*store.Watcher
	defer func() {
		for _, w := range watchers {
			w.Close()
		}
	}()
	if len(names) == 0 {
		watchers = append(watchers, s.store.Watch(store.WatchOptions{Packets: req.GetPackets()}))
	}
	seen := map[string]bool{}
	for _, name := range names {
		if !seen[name] {
			seen[name] = true
			watchers = append(watchers, s.store.Watch(store.WatchOptions{Session: name, Packets: req.GetPackets()}))
		}
	}
	ctx, cancel := context.WithCancel(stream.Context())
	defer cancel()
	events := mergeWatchers(ctx, watchers)
	var dropped uint64
	for {
		select {
		case <-stream.Context().Done():
			return nil
		case <-s.runCtx.Done():
			return nil
		case e, ok := <-events:
			if !ok {
				return nil
			}
			if e.Session == nil || e.Session.Name == "" {
				continue
			}
			var d uint64
			for _, w := range watchers {
				d += w.Dropped()
			}
			if d > dropped {
				if err := stream.Send(&gotwampv1.TestEvent{Event: &gotwampv1.TestEvent_Dropped{Dropped: &gotwampv1.EventsDropped{Count: d - dropped}}}); err != nil {
					return err
				}
				dropped = d
			}
			// Nothing of the event outlives its delivery: a watch keeps no
			// session definition, deleted or not (Codex M8).
			if ev := storeEvent(e); ev != nil {
				if err := stream.Send(ev); err != nil {
					return err
				}
			}
		}
	}
}
