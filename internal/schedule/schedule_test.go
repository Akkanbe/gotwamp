package schedule

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/store"
	"github.com/Akkanbe/gotwamp/internal/twamp/ntptime"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// fakeRunner records the runs and carries them out with do.
type fakeRunner struct {
	do func(ctx context.Context, spec *SessionSpec, hooks sender.Hooks, n int) (sender.Summary, error)

	mu     sync.Mutex
	starts map[string][]time.Time
}

func newFakeRunner(do func(ctx context.Context, spec *SessionSpec, hooks sender.Hooks, n int) (sender.Summary, error)) *fakeRunner {
	return &fakeRunner{do: do, starts: map[string][]time.Time{}}
}

func (f *fakeRunner) Run(ctx context.Context, spec *SessionSpec, hooks sender.Hooks) (sender.Summary, error) {
	f.mu.Lock()
	n := len(f.starts[spec.Name])
	f.starts[spec.Name] = append(f.starts[spec.Name], time.Now())
	f.mu.Unlock()
	return f.do(ctx, spec, hooks, n)
}

// offsets returns the run starts of session relative to t0.
func (f *fakeRunner) offsets(session string, t0 time.Time) []time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []time.Duration
	for _, s := range f.starts[session] {
		out = append(out, s.Sub(t0))
	}
	return out
}

// lasting runs for d, then reports a summary.
func lasting(d time.Duration) func(context.Context, *SessionSpec, sender.Hooks, int) (sender.Summary, error) {
	return func(ctx context.Context, _ *SessionSpec, hooks sender.Hooks, _ int) (sender.Summary, error) {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-ctx.Done():
			s := sender.Summary{EndedAt: time.Now(), Aborted: true}
			hooks.Summary(s)
			return s, ctx.Err()
		case <-t.C:
		}
		hooks.Packet(sender.PacketResult{})
		hooks.Lost(sender.LostPacket{Seq: 1})
		s := sender.Summary{EndedAt: time.Now()}
		hooks.Summary(s)
		return s, nil
	}
}

type recordSink struct {
	mu     sync.Mutex
	events []store.Event
}

func (r *recordSink) Publish(e store.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
}

func (r *recordSink) count(k store.EventKind) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, e := range r.events {
		if e.Kind == k {
			n++
		}
	}
	return n
}

func (r *recordSink) of(k store.EventKind) []store.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []store.Event
	for _, e := range r.events {
		if e.Kind == k {
			out = append(out, e)
		}
	}
	return out
}

func periodic(name string, freq time.Duration) SessionSpec {
	return SessionSpec{
		Name:     name,
		Schedule: Schedule{Type: Periodic, Frequency: freq},
		Info:     store.SessionInfo{Target: "192.0.2.10", Mode: "light"},
		Test:     sender.Config{Count: 10},
	}
}

func secs(v ...float64) []time.Duration {
	out := make([]time.Duration, len(v))
	for i, s := range v {
		out[i] = time.Duration(s * float64(time.Second))
	}
	return out
}

func TestPeriodic(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newFakeRunner(lasting(time.Second))
		sink := &recordSink{}
		s := New(Config{Runner: r, Sink: sink})
		t0 := time.Now()
		if _, err := s.Update([]SessionSpec{periodic("a", 10*time.Second)}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(35 * time.Second)
		synctest.Wait()
		if got := r.offsets("a", t0); !slices.Equal(got, secs(0, 10, 20, 30)) {
			t.Errorf("runs at %v", got)
		}
		st, err := s.Get("a")
		if err != nil || st.RunsOK != 4 || st.Running || st.State != StateRunning || !st.LastRun.Equal(t0.Add(31*time.Second)) {
			t.Errorf("status %+v, %v", st, err)
		}
		if sink.count(store.EventRunSummary) != 4 || sink.count(store.EventPacket) != 4 || sink.count(store.EventLost) != 4 {
			t.Errorf("events: %d summaries", sink.count(store.EventRunSummary))
		}
		ev := sink.of(store.EventRunSummary)
		if ev[0].Session.Name != "a" || ev[0].Session.Target != "192.0.2.10" || len(ev[0].RunID) != 26 || ev[0].RunID == ev[1].RunID {
			t.Errorf("event %+v", ev[0])
		}
		s.Close()
	})
}

// TestStoppedAtStart: a session stopped at the very moment a run is due,
// when the timer may win over the stop, starts no run: nothing is run,
// counted or reported.
func TestStoppedAtStart(t *testing.T) {
	r := newFakeRunner(lasting(time.Second))
	sink := &recordSink{}
	var log bytes.Buffer
	s := newSession(periodic("a", 10*time.Second), deps{
		runner: r, sink: sink, rand: bytes.NewReader(make([]byte, 16)),
		logger: slog.New(slog.NewTextHandler(&log, nil)),
	})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, continuous := range []bool{false, true} {
		s.run(ctx, continuous)
	}
	if st := s.status(StateRunning); len(r.offsets("a", time.Now())) != 0 || len(sink.of(store.EventRunSummary)) != 0 || log.Len() != 0 || st.RunsOK+st.RunsFailed != 0 {
		t.Errorf("a run started after the stop: %+v\n%s", st, &log)
	}
}

func TestPeriodicSkip(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newFakeRunner(lasting(25 * time.Second))
		sink := &recordSink{}
		s := New(Config{Runner: r, Sink: sink})
		t0 := time.Now()
		if _, err := s.Update([]SessionSpec{periodic("a", 10*time.Second)}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(35 * time.Second)
		synctest.Wait()
		if got := r.offsets("a", t0); !slices.Equal(got, secs(0, 30)) {
			t.Errorf("runs at %v", got)
		}
		st, _ := s.Get("a")
		if st.Skipped != 2 || sink.count(store.EventRunSkipped) != 2 || !st.Running {
			t.Errorf("status %+v", st)
		}
		// Close aborts the run in progress and waits for it.
		s.Close()
		if got := sink.of(store.EventRunSummary); len(got) != 2 || !got[1].Summary.Aborted {
			t.Errorf("summaries %+v", got)
		}
		if st.RunsOK != 1 {
			t.Errorf("RunsOK = %d", st.RunsOK)
		}
	})
}

func TestJitter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newFakeRunner(lasting(time.Second))
		// 3e9 ns in the first 8 octets: the first run waits 3 s of 10.
		seed := []byte{0, 0, 0, 0, 0xb2, 0xd0, 0x5e, 0x00}
		s := New(Config{Runner: r, rand: bytes.NewReader(seed)})
		spec := periodic("a", 60*time.Second)
		spec.Schedule.Jitter = 10 * time.Second
		t0 := time.Now()
		if err := s.Add(spec); err != nil {
			t.Fatal(err)
		}
		time.Sleep(70 * time.Second)
		synctest.Wait()
		if got := r.offsets("a", t0); !slices.Equal(got, secs(3, 63)) {
			t.Errorf("runs at %v", got)
		}
		s.Close()
	})
}

func TestRunErrors(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newFakeRunner(func(_ context.Context, _ *SessionSpec, _ sender.Hooks, n int) (sender.Summary, error) {
			switch n {
			case 0:
				return sender.Summary{}, &StageError{Stage: "request", Accept: 5, Err: errors.New("temporary resource limitation")}
			case 1:
				return sender.Summary{}, errors.New("socket gone")
			default:
				panic("boom")
			}
		})
		sink := &recordSink{}
		s := New(Config{Runner: r, Sink: sink})
		if err := s.Add(periodic("a", 10*time.Second)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(25 * time.Second)
		synctest.Wait()
		ev := sink.of(store.EventRunError)
		if len(ev) != 3 {
			t.Fatalf("%d errors", len(ev))
		}
		want := []store.RunError{
			{Stage: "request", Accept: 5, Message: "request: temporary resource limitation"},
			{Stage: "test", Message: "socket gone"},
			{Stage: "internal", Message: "internal: panic: boom"},
		}
		for i, e := range ev {
			if *e.Error != want[i] {
				t.Errorf("error %d = %+v", i, *e.Error)
			}
		}
		st, _ := s.Get("a")
		if st.RunsFailed != 3 || st.LastError != "internal: panic: boom" {
			t.Errorf("status %+v", st)
		}
		s.Close()
	})
}

func TestContinuous(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newFakeRunner(func(ctx context.Context, spec *SessionSpec, hooks sender.Hooks, n int) (sender.Summary, error) {
			if spec.Test.Count != 0 || spec.Test.Window != time.Second {
				t.Errorf("test config %+v", spec.Test)
			}
			if n < 2 {
				return sender.Summary{}, errors.New("control connection refused")
			}
			for w := 0; ; w++ {
				select {
				case <-ctx.Done():
					s := sender.Summary{Window: w, EndedAt: time.Now(), Aborted: true}
					hooks.Summary(s)
					return s, ctx.Err()
				case <-time.After(time.Second):
					hooks.Summary(sender.Summary{Window: w, EndedAt: time.Now()})
				}
			}
		})
		sink := &recordSink{}
		s := New(Config{Runner: r, Sink: sink, retryDelay: 2 * time.Second})
		spec := SessionSpec{Name: "c", Schedule: Schedule{Type: Continuous, Window: time.Second}, Test: sender.Config{Count: 100}}
		t0 := time.Now()
		if _, err := s.Update([]SessionSpec{spec}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(7500 * time.Millisecond)
		synctest.Wait()
		// Two failures, retried 2 s apart; the third run lasts.
		if got := r.offsets("c", t0); !slices.Equal(got, secs(0, 2, 4)) {
			t.Errorf("runs at %v", got)
		}
		if n := sink.count(store.EventWindowSummary); n != 3 {
			t.Errorf("%d window summaries", n)
		}
		if err := s.Stop("c"); err != nil {
			t.Fatal(err)
		}
		ws := sink.of(store.EventWindowSummary)
		if len(ws) != 4 || !ws[3].Summary.Aborted || ws[3].Summary.Window != 3 {
			t.Errorf("windows %+v", ws)
		}
		st, _ := s.Get("c")
		if st.State != StateStopped || st.RunsOK != 3 || st.RunsFailed != 2 || st.LastError != "" {
			t.Errorf("status %+v", st)
		}
		s.Close()
	})
}

func TestUpdate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newFakeRunner(lasting(time.Second))
		s := New(Config{Runner: r})
		t0 := time.Now()
		ch, err := s.Update([]SessionSpec{periodic("a", 10*time.Second), periodic("b", 10*time.Second)})
		if err != nil || !slices.Equal(ch.Added, []string{"a", "b"}) {
			t.Fatalf("first update: %+v, %v", ch, err)
		}
		synctest.Wait()
		if err := s.Stop("b"); err != nil {
			t.Fatal(err)
		}
		if err := s.Add(periodic("api", 10*time.Second)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Second)

		changed := periodic("b", 20*time.Second)
		ch, err = s.Update([]SessionSpec{periodic("a", 10*time.Second), changed, periodic("c", 10*time.Second)})
		if err != nil {
			t.Fatal(err)
		}
		want := Changes{Added: []string{"c"}, Changed: []string{"b"}, Unchanged: []string{"a"}}
		if !slices.Equal(ch.Added, want.Added) || !slices.Equal(ch.Changed, want.Changed) ||
			!slices.Equal(ch.Unchanged, want.Unchanged) || len(ch.Removed) != 0 {
			t.Errorf("changes %+v", ch)
		}
		time.Sleep(10 * time.Second)
		synctest.Wait()
		// a kept its schedule; b was recreated stopped; c started at 5 s.
		if got := r.offsets("a", t0); !slices.Equal(got, secs(0, 10)) {
			t.Errorf("a runs at %v", got)
		}
		if got := r.offsets("b", t0); !slices.Equal(got, secs(0)) {
			t.Errorf("b runs at %v", got)
		}
		if got := r.offsets("c", t0); !slices.Equal(got, secs(5, 15)) {
			t.Errorf("c runs at %v", got)
		}
		if st, _ := s.Get("b"); st.State != StateStopped || st.Spec.Schedule.Frequency != 20*time.Second {
			t.Errorf("b = %+v", st)
		}

		ch, err = s.Update([]SessionSpec{periodic("c", 10*time.Second)})
		if err != nil || !slices.Equal(ch.Removed, []string{"a", "b"}) {
			t.Errorf("removal: %+v, %v", ch, err)
		}
		var names []string
		for _, st := range s.List() {
			names = append(names, st.Spec.Name)
		}
		if !slices.Equal(names, []string{"api", "c"}) {
			t.Errorf("sessions %v", names)
		}
		if st, _ := s.Get("api"); st.Spec.Source != SourceAPI {
			t.Errorf("api source %v", st.Spec.Source)
		}

		bad := [][]SessionSpec{
			{periodic("api", time.Second)},
			{periodic("x", time.Second), periodic("x", time.Second)},
			{periodic("", time.Second)},
			{periodic("x", 0)},
			{{Name: "x", Schedule: Schedule{Type: Continuous}}},
			{{Name: "x"}},
			{{Name: "x", Schedule: Schedule{Type: Periodic, Frequency: time.Second, Jitter: -1}}},
		}
		for i, specs := range bad {
			if _, err := s.Update(specs); err == nil {
				t.Errorf("bad update %d succeeded", i)
			}
		}
		if len(s.List()) != 2 || s.Len() != 2 {
			t.Error("a failed update changed the sessions")
		}
		s.Close()
	})
}

func TestLifecycle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newFakeRunner(lasting(time.Second))
		s := New(Config{Runner: r})
		t0 := time.Now()
		if err := s.Add(periodic("a", 10*time.Second)); err != nil {
			t.Fatal(err)
		}
		if err := s.Add(periodic("a", 10*time.Second)); err == nil {
			t.Error("duplicate Add succeeded")
		}
		if err := s.Add(periodic("", 10*time.Second)); err == nil {
			t.Error("Add without a name succeeded")
		}
		time.Sleep(time.Second)
		if err := s.Stop("a"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(14 * time.Second)
		if err := s.Start("a"); err != nil {
			t.Fatal(err)
		}
		if err := s.Start("a"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		// Restarting starts the schedule over.
		if got := r.offsets("a", t0); !slices.Equal(got, secs(0, 15)) {
			t.Errorf("runs at %v", got)
		}
		for _, f := range []func(string) error{s.Start, s.Stop, s.Remove} {
			if err := f("nope"); !errors.Is(err, ErrNotFound) {
				t.Errorf("unknown session: %v", err)
			}
		}
		if _, err := s.Get("nope"); !errors.Is(err, ErrNotFound) {
			t.Errorf("Get unknown: %v", err)
		}
		if err := s.Remove("a"); err != nil || len(s.List()) != 0 || s.Len() != 0 {
			t.Errorf("Remove: %v, %d left", err, len(s.List()))
		}
		s.Close()
		if err := s.Add(periodic("b", time.Second)); !errors.Is(err, ErrClosed) {
			t.Errorf("Add after Close: %v", err)
		}
		if _, err := s.Update(nil); !errors.Is(err, ErrClosed) {
			t.Errorf("Update after Close: %v", err)
		}
		for _, f := range []func(string) error{s.Start, s.Stop, s.Remove} {
			if err := f("a"); !errors.Is(err, ErrClosed) {
				t.Errorf("after Close: %v, want ErrClosed", err)
			}
		}
	})
}

// TestReplace: Replace swaps a session's definition in one step, keeping
// its state, and leaves it alone on an invalid definition.
func TestReplace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newFakeRunner(lasting(time.Second))
		s := New(Config{Runner: r})
		defer s.Close()
		if err := s.Add(periodic("a", 10*time.Second)); err != nil {
			t.Fatal(err)
		}
		if err := s.Stop("a"); err != nil {
			t.Fatal(err)
		}
		if err := s.Replace(periodic("a", 20*time.Second)); err != nil {
			t.Fatal(err)
		}
		st, err := s.Get("a")
		if err != nil || st.State != StateStopped || st.Spec.Schedule.Frequency != 20*time.Second || st.Spec.Source != SourceAPI {
			t.Errorf("after Replace of a stopped session: %+v, %v", st, err)
		}
		if err := s.Start("a"); err != nil {
			t.Fatal(err)
		}
		if err := s.Replace(periodic("a", 0)); err == nil {
			t.Error("Replace with an invalid definition succeeded")
		}
		if st, _ := s.Get("a"); st.State != StateRunning || st.Spec.Schedule.Frequency != 20*time.Second {
			t.Errorf("after an invalid Replace: %+v", st)
		}
		if err := s.Replace(periodic("nope", time.Second)); !errors.Is(err, ErrNotFound) {
			t.Errorf("Replace of an unknown session: %v", err)
		}
		s.Close()
		if err := s.Replace(periodic("a", time.Second)); !errors.Is(err, ErrClosed) {
			t.Errorf("Replace after Close: %v", err)
		}
	})
}

func TestStateString(t *testing.T) {
	if StateRunning.String() != "running" || StateStopped.String() != "stopped" {
		t.Error("State.String")
	}
}

func TestLightRunner(t *testing.T) {
	_, err := LightRunner(nil).Run(t.Context(), &SessionSpec{}, sender.Hooks{})
	if se, ok := errors.AsType[*StageError](err); !ok || se.Stage != "connect" || errors.Unwrap(se) == nil {
		t.Fatalf("invalid config: %v", err)
	}

	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Skip(err)
	}
	defer pc.Close()
	go echo(pc)
	cfg := sender.DefaultConfig(pc.LocalAddr().(*net.UDPAddr).AddrPort())
	cfg.Count, cfg.Interval, cfg.Timeout = 3, 5*time.Millisecond, time.Second
	var got []sender.Summary
	hooks := sender.Hooks{Summary: func(s sender.Summary) { got = append(got, s) }}
	clock := func() (bool, time.Duration) { return true, time.Millisecond }
	sum, err := LightRunner(clock).Run(t.Context(), &SessionSpec{Test: cfg}, hooks)
	if errors.Is(err, errors.ErrUnsupported) {
		t.Skip(err)
	}
	if err != nil || sum.Received != 3 || len(got) != 1 {
		t.Errorf("run: %+v, %v", sum, err)
	}
}

// echo is a minimal stateful reflector.
func echo(pc net.PacketConn) {
	buf := make([]byte, 65536)
	var seq uint32
	for {
		n, from, err := pc.ReadFrom(buf)
		if err != nil {
			return
		}
		p := wire.ReflectorPacket{Seq: seq, ReceiveTimestamp: ntptime.FromTime(time.Now()), SenderTTL: 255}
		seq++
		m, err := p.Reflect(buf, n)
		if err != nil {
			continue
		}
		_ = wire.PutTimestamp(buf, ntptime.FromTime(time.Now()))
		_, _ = pc.WriteTo(buf[:m], from)
	}
}

// TestUpdateClashChangesNothing: a name clash with an API session is found
// before any configuration session is touched, whatever the map order.
func TestUpdateClashChangesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(Config{Runner: newFakeRunner(lasting(time.Second))})
		var specs []SessionSpec
		for i := range 20 {
			specs = append(specs, periodic(string(rune('a'+i)), 10*time.Second))
		}
		if _, err := s.Update(specs); err != nil {
			t.Fatal(err)
		}
		if err := s.Add(periodic("api", 10*time.Second)); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Update([]SessionSpec{periodic("api", time.Second)}); err == nil {
			t.Fatal("clashing update succeeded")
		}
		if n := len(s.List()); n != 21 || s.Len() != n {
			t.Errorf("%d sessions left, want 21", n)
		}
		s.Close()
	})
}

// TestMaxSessions: the configured and the API sessions share Config.MaxSessions.
// An update beyond it changes nothing, and neither a replacement nor an update
// that keeps the number counts against it.
func TestMaxSessions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(Config{Runner: newFakeRunner(lasting(time.Second)), MaxSessions: 3})
		defer s.Close()
		specs := func(names ...string) []SessionSpec {
			var out []SessionSpec
			for _, n := range names {
				out = append(out, periodic(n, 10*time.Second))
			}
			return out
		}
		if _, err := s.Update(specs("a", "b")); err != nil {
			t.Fatal(err)
		}
		if err := s.Add(periodic("api", 10*time.Second)); err != nil {
			t.Fatal(err)
		}
		if err := s.Add(periodic("more", 10*time.Second)); !errors.Is(err, ErrTooMany) {
			t.Errorf("Add beyond the limit = %v, want ErrTooMany", err)
		}
		if err := s.Add(periodic("api", 10*time.Second)); err == nil || errors.Is(err, ErrTooMany) {
			t.Errorf("Add of an existing name at the limit = %v, want that it exists", err)
		}
		committed := false
		if _, err := s.UpdateWith(specs("a", "c", "d"), func() { committed = true }); !errors.Is(err, ErrTooMany) || committed {
			t.Errorf("update beyond the limit = %v, committed %v", err, committed)
		}
		var names []string
		for _, st := range s.List() {
			names = append(names, st.Spec.Name)
		}
		if want := []string{"a", "api", "b"}; !slices.Equal(names, want) {
			t.Errorf("sessions = %q, want %q", names, want)
		}
		if err := s.Replace(periodic("api", 20*time.Second)); err != nil {
			t.Errorf("Replace at the limit = %v", err)
		}
		if _, err := s.Update(specs("a", "c")); err != nil {
			t.Errorf("update to as many sessions at the limit = %v", err)
		}
		if err := s.Remove("api"); err != nil {
			t.Fatal(err)
		}
		if err := s.Add(periodic("more", 10*time.Second)); err != nil {
			t.Errorf("Add after Remove = %v", err)
		}
	})
}

// TestUpdateWith: commit runs before the first session stops or starts, and
// not at all when the update is refused.
func TestUpdateWith(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var steps []string
		step := func(s string) {
			mu.Lock()
			defer mu.Unlock()
			steps = append(steps, s)
		}
		s := New(Config{Runner: newFakeRunner(func(ctx context.Context, spec *SessionSpec, _ sender.Hooks, _ int) (sender.Summary, error) {
			step("start " + spec.Name)
			<-ctx.Done()
			step("stop " + spec.Name)
			return sender.Summary{}, ctx.Err()
		}), Logger: slog.New(slog.DiscardHandler)})
		commit := func() { step("commit") }
		for _, name := range []string{"a", "b"} {
			if _, err := s.UpdateWith([]SessionSpec{periodic(name, time.Hour)}, commit); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
		}
		s.Close()
		if _, err := s.UpdateWith(nil, commit); !errors.Is(err, ErrClosed) {
			t.Errorf("UpdateWith after Close = %v", err)
		}
		want := []string{"commit", "start a", "commit", "stop a", "start b", "stop b"}
		if !slices.Equal(steps, want) {
			t.Errorf("steps = %q, want %q", steps, want)
		}
	})
}

// TestEnded: Config.Ended is told of every session that was stopped, removed
// or redefined, after its run and before a session of the same operation
// starts, and of no other. Config.Removed is told of those that are gone.
func TestEnded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var steps []string
		step := func(s string) {
			mu.Lock()
			defer mu.Unlock()
			steps = append(steps, s)
		}
		s := New(Config{Runner: newFakeRunner(func(ctx context.Context, spec *SessionSpec, _ sender.Hooks, _ int) (sender.Summary, error) {
			step("start " + spec.Name)
			<-ctx.Done()
			step("stop " + spec.Name)
			return sender.Summary{}, ctx.Err()
		}), Ended: func(name string) { step("ended " + name) }, Removed: func(name string) { step("removed " + name) }, Logger: slog.New(slog.DiscardHandler)})
		for _, tc := range []struct {
			name string
			do   func() error
			want []string
		}{
			{"add", func() error { return s.Add(periodic("a", time.Hour)) }, []string{"start a"}},
			{"reload", func() error { _, err := s.Update([]SessionSpec{periodic("b", time.Hour)}); return err }, []string{"start b"}},
			{"reload without a change", func() error { _, err := s.Update([]SessionSpec{periodic("b", time.Hour)}); return err }, nil},
			{"reload with a change", func() error { _, err := s.Update([]SessionSpec{periodic("b", 2*time.Hour)}); return err }, []string{"stop b", "ended b", "start b"}},
			{"replace", func() error { return s.Replace(periodic("a", 2*time.Hour)) }, []string{"stop a", "ended a", "start a"}},
			{"stop", func() error { return s.Stop("a") }, []string{"stop a", "ended a"}},
			{"start", func() error { return s.Start("a") }, []string{"start a"}},
			{"remove", func() error { return s.Remove("a") }, []string{"stop a", "ended a", "removed a"}},
			{"reload without b", func() error { _, err := s.Update(nil); return err }, []string{"stop b", "ended b", "removed b"}},
		} {
			mu.Lock()
			steps = nil
			mu.Unlock()
			if err := tc.do(); err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			synctest.Wait()
			mu.Lock()
			if !slices.Equal(steps, tc.want) {
				t.Errorf("%s: %q, want %q", tc.name, steps, tc.want)
			}
			mu.Unlock()
		}
		s.Close()
	})
}

// TestRemovedHoldsUpItsName: while Config.Removed frees what a session leaves,
// an operation that gives its name to another one waits, and no other does:
// freeing the results of a database can take seconds.
func TestRemovedHoldsUpItsName(t *testing.T) {
	a, keep := periodic("a", time.Hour), periodic("keep", time.Hour)
	for _, tc := range []struct {
		name         string
		remove, give func(*Scheduler) error
	}{
		{
			"remove, then add",
			func(s *Scheduler) error { return s.Remove("a") },
			func(s *Scheduler) error { return s.Add(a) },
		},
		{
			"remove, then reload",
			func(s *Scheduler) error { return s.Remove("a") },
			func(s *Scheduler) error { _, err := s.Update([]SessionSpec{a}); return err },
		},
		{
			"reload, then add",
			func(s *Scheduler) error { _, err := s.Update(nil); return err },
			func(s *Scheduler) error { return s.Add(a) },
		},
	} {
		for _, closed := range []bool{false, true} {
			synctest.Test(t, func(t *testing.T) {
				freed := make(chan struct{})
				s := New(Config{Runner: newFakeRunner(lasting(time.Second)), Removed: func(string) { <-freed }, Logger: slog.New(slog.DiscardHandler)})
				defer s.Close()
				if _, err := s.Update([]SessionSpec{a}); err != nil {
					t.Fatal(err)
				}
				if err := s.Add(keep); err != nil {
					t.Fatal(err)
				}
				removed, given := make(chan error, 1), make(chan error, 1)
				go func() { removed <- tc.remove(s) }()
				synctest.Wait()
				if !s.op.TryLock() {
					close(freed)
					t.Fatalf("%s: every operation waits until a is freed", tc.name)
				}
				s.op.Unlock()
				go func() { given <- tc.give(s) }()
				synctest.Wait()
				if err := s.Stop("keep"); err != nil {
					t.Errorf("%s: stop of another session: %v", tc.name, err)
				}
				var want error
				if closed {
					s.Close()
					want = ErrClosed
				}
				select {
				case err := <-given:
					t.Errorf("%s: the name was given before it was freed (%v)", tc.name, err)
				case err := <-removed:
					t.Errorf("%s: removed before it was freed (%v)", tc.name, err)
				default:
				}
				close(freed)
				if err := <-removed; err != nil {
					t.Errorf("%s: %v", tc.name, err)
				}
				if err := <-given; !errors.Is(err, want) {
					t.Errorf("%s, closed %v: %v, want %v", tc.name, closed, err, want)
				}
			})
		}
	}
}

// TestForgetComesFirst: every session that an operation removed is forgotten
// before the first is freed, which may take long.
func TestForgetComesFirst(t *testing.T) {
	var calls []string
	s := New(Config{
		Runner:  newFakeRunner(lasting(time.Second)),
		Forget:  func(name string) { calls = append(calls, "forget "+name) },
		Removed: func(name string) { calls = append(calls, "remove "+name) },
		Logger:  slog.New(slog.DiscardHandler),
	})
	defer s.Close()
	if _, err := s.Update([]SessionSpec{periodic("a", time.Hour), periodic("b", time.Hour), periodic("c", time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove("c"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(nil); err != nil {
		t.Fatal(err)
	}
	want := []string{"forget c", "remove c", "forget a", "forget b", "remove a", "remove b"}
	if !slices.Equal(calls, want) {
		t.Errorf("%v, want %v", calls, want)
	}
}

// TestCloseDuringStop: Close ends every run at once, also while an operation
// waits for a run to end, and the operations that wait for that one fail.
func TestCloseDuringStop(t *testing.T) {
	started, ended, release := make(chan string, 2), make(chan string, 2), make(chan struct{})
	r := newFakeRunner(func(ctx context.Context, spec *SessionSpec, _ sender.Hooks, _ int) (sender.Summary, error) {
		started <- spec.Name
		<-ctx.Done()
		ended <- spec.Name
		if spec.Name == "slow" {
			<-release
		}
		return sender.Summary{}, ctx.Err()
	})
	s := New(Config{Runner: r, Logger: slog.New(slog.DiscardHandler)})
	if _, err := s.Update([]SessionSpec{periodic("slow", time.Hour), periodic("other", time.Hour)}); err != nil {
		t.Fatal(err)
	}
	<-started
	<-started
	stopped, queued, closed := make(chan error, 1), make(chan error, 1), make(chan struct{})
	go func() { stopped <- s.Stop("slow") }()
	if name := <-ended; name != "slow" {
		t.Fatalf("%s ended first", name)
	}
	go func() { s.Close(); close(closed) }()
	select {
	case <-ended:
	case <-time.After(2 * time.Second):
		t.Error("the run of the other session goes on during Close")
	}
	go func() { queued <- s.Remove("other") }()
	close(release)
	if err := <-stopped; err != nil {
		t.Errorf("the operation in progress: %v", err)
	}
	if err := <-queued; !errors.Is(err, ErrClosed) {
		t.Errorf("an operation after Close was called: %v, want ErrClosed", err)
	}
	<-closed
	// The sessions are still there to be seen.
	if st, err := s.Get("other"); err != nil || st.Running || st.RunsFailed != 0 || s.Len() != 2 || len(s.List()) != 2 {
		t.Errorf("after Close: %+v, %v, %d sessions", st, err, s.Len())
	}
}

// TestFailureAfterSummary: a run whose runner fails after reporting its
// summary counts once, as failed, and its summary is marked invalid.
func TestFailureAfterSummary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newFakeRunner(func(_ context.Context, _ *SessionSpec, hooks sender.Hooks, _ int) (sender.Summary, error) {
			s := sender.Summary{EndedAt: time.Now(), SID: wire.SID{1, 2}}
			hooks.Summary(s)
			return s, &StageError{Stage: "stop", Err: errors.New("stop-sessions failed")}
		})
		sink := &recordSink{}
		s := New(Config{Runner: r, Sink: sink})
		if err := s.Add(periodic("a", 10*time.Second)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Second)
		synctest.Wait()
		st, _ := s.Get("a")
		sums := sink.of(store.EventRunSummary)
		if st.RunsOK != 0 || st.RunsFailed != 1 || len(sums) != 1 || !sums[0].Summary.Invalid || len(sums[0].SID) != 16 ||
			sink.count(store.EventRunError) != 1 {
			t.Errorf("status %+v, summaries %+v", st, sums)
		}
		s.Close()
	})
}

// TestUpdateStopsTogether: the sessions a reload removes or changes wind
// their runs down at once, not one after another (maintenance review A).
func TestUpdateStopsTogether(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Each run takes a second to end once canceled, as a Full run
		// sending Stop-Sessions over a slow path might.
		r := newFakeRunner(func(ctx context.Context, _ *SessionSpec, _ sender.Hooks, _ int) (sender.Summary, error) {
			<-ctx.Done()
			time.Sleep(time.Second)
			return sender.Summary{}, ctx.Err()
		})
		s := New(Config{Runner: r})
		defer s.Close()
		specs := []SessionSpec{periodic("a", time.Hour), periodic("b", time.Hour), periodic("c", time.Hour)}
		if _, err := s.Update(specs); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		begin := time.Now()
		if _, err := s.Update(nil); err != nil {
			t.Fatal(err)
		}
		if d := time.Since(begin); d != time.Second {
			t.Errorf("removing 3 sessions took %v, want 1s", d)
		}
	})
}

// TestRunLogLines: a periodic run logs two lines, its start and its end
// with the summary; a failure after the summary adds its own line.
func TestRunLogLines(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var logs bytes.Buffer
		var failSecond atomic.Bool
		r := newFakeRunner(func(_ context.Context, _ *SessionSpec, hooks sender.Hooks, n int) (sender.Summary, error) {
			var s sender.Summary
			s.EndedAt, s.Sent, s.Received = time.Now(), 10, 10
			hooks.Summary(s)
			if n == 1 && failSecond.Load() {
				return s, &StageError{Stage: "stop", Err: errors.New("control connection lost")}
			}
			return s, nil
		})
		failSecond.Store(true)
		s := New(Config{Runner: r, Logger: slog.New(slog.NewTextHandler(&logs, nil))})
		if err := s.Add(periodic("a", 10*time.Second)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(15 * time.Second)
		synctest.Wait()
		s.Close()
		out := logs.String()
		if n := strings.Count(out, "msg=\"run started\""); n != 2 {
			t.Errorf("%d starts, want 2:\n%s", n, out)
		}
		if n := strings.Count(out, "msg=\"run ended\""); n != 1 || !strings.Contains(out, "sent=10") || strings.Contains(out, "msg=summary") {
			t.Errorf("want one end line carrying the summary:\n%s", out)
		}
		if !strings.Contains(out, "msg=\"run summary\"") || !strings.Contains(out, "msg=\"run failed\"") {
			t.Errorf("want the summary and the failure of the second run:\n%s", out)
		}
	})
}

// TestSendErrors: a run or window whose packets could not all be sent logs the
// count and the cause once. One in which none could be sent is a failure too.
func TestSendErrors(t *testing.T) {
	some := sender.Summary{SendError: "a filter refused it"}
	some.Sent, some.Received, some.SendErrors = 7, 7, 3
	none := sender.Summary{SendError: "no route"}
	none.SendErrors = 10
	for _, tc := range []struct {
		name string
		spec SessionSpec
		do   func(ctx context.Context, spec *SessionSpec, hooks sender.Hooks, n int) (sender.Summary, error)
		kind store.EventKind
	}{
		{"periodic", periodic("a", 10*time.Second), func(_ context.Context, _ *SessionSpec, hooks sender.Hooks, n int) (sender.Summary, error) {
			s := []sender.Summary{some, none}[n]
			s.EndedAt = time.Now()
			hooks.Summary(s)
			return s, s.NothingSent() // as testrun.Runner does
		}, store.EventRunSummary},
		{"continuous", SessionSpec{Name: "a", Schedule: Schedule{Type: Continuous, Window: time.Second}}, func(ctx context.Context, _ *SessionSpec, hooks sender.Hooks, _ int) (sender.Summary, error) {
			for _, s := range []sender.Summary{some, none} {
				time.Sleep(time.Second)
				s.EndedAt = time.Now()
				hooks.Summary(s)
			}
			<-ctx.Done()
			return sender.Summary{}, ctx.Err()
		}, store.EventWindowSummary},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var logs bytes.Buffer
				sink := &recordSink{}
				s := New(Config{Runner: newFakeRunner(tc.do), Sink: sink, Logger: slog.New(slog.NewTextHandler(&logs, nil))})
				if err := s.Add(tc.spec); err != nil {
					t.Fatal(err)
				}
				time.Sleep(15 * time.Second)
				synctest.Wait()
				st, _ := s.Get("a")
				s.Close()

				sums, errs := sink.of(tc.kind), sink.of(store.EventRunError)
				if len(sums) != 2 || sums[0].Summary.Invalid || !sums[1].Summary.Invalid {
					t.Errorf("summaries %+v", sums)
				}
				const cause = "no packet could be sent: no route"
				if len(errs) != 1 || errs[0].Error.Stage != "test" || errs[0].Error.Message != cause || errs[0].RunID != sums[1].RunID {
					t.Errorf("errors %+v", errs)
				}
				if st.RunsOK != 1 || st.RunsFailed != 1 || st.LastError != cause {
					t.Errorf("status %+v", st)
				}
				out := logs.String()
				const msg = `msg="packets could not be sent"`
				if strings.Count(out, msg) != 2 || !strings.Contains(out, `send_errors=3 error="a filter refused it"`) || !strings.Contains(out, `send_errors=10 error="no route"`) {
					t.Errorf("want the number and the cause for each:\n%s", out)
				}
				if strings.Count(out, "level=WARN") != 3 || !strings.Contains(out, `error="`+cause+`"`) {
					t.Errorf("want one failure:\n%s", out)
				}
			})
		})
	}
}
