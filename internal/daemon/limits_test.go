//declscope:namespace sendersvc // tests of the limits of daemon.limits

package daemon

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
)

// TestConcurrencyLimits: daemon.limits.max_concurrent_tests and
// max_watchers refuse the request beyond them, and free the slot when a
// test or a watch ends.
func TestConcurrencyLimits(t *testing.T) {
	c := testConfig(t)
	c.Daemon.Limits.MaxConcurrentTests, c.Daemon.Limits.MaxWatchers = 1, 1
	r := start(t, c, Options{})
	defer r.stop(t)
	client := gotwampv1.NewSenderServiceClient(r.conn)
	spec := lightSpec(r.d.LightAddrs()[0], 100_000)

	first, err := client.RunTest(t.Context(), &gotwampv1.RunTestRequest{Spec: spec})
	if err != nil {
		t.Fatal(err)
	}
	started, err := first.Recv()
	if err != nil {
		t.Fatal(err)
	}
	second, err := client.RunTest(t.Context(), &gotwampv1.RunTestRequest{Spec: spec})
	if err == nil {
		_, err = second.Recv()
	}
	if status.Code(err) != codes.ResourceExhausted {
		t.Errorf("second RunTest = %v, want ResourceExhausted", err)
	}
	if _, err := client.StopTest(t.Context(), &gotwampv1.StopTestRequest{RunId: started.GetRunId()}); err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := first.Recv(); err != nil {
			break
		}
	}
	short := lightSpec(r.d.LightAddrs()[0], 1)
	short.Count = proto.Uint32(1)
	short.Interval = durationpb.New(time.Millisecond)
	if evs := collect(t, mustRunTest(t, client, short)); len(evs) == 0 {
		t.Error("RunTest after the first ended got no events")
	}

	// The first result of a watch shows that the daemon admitted it. A session
	// that never stops gives every watch one, so that none needs a deadline.
	window := lightSpec(r.d.LightAddrs()[0], 0)
	window.Count = nil
	if _, err := client.CreateSession(t.Context(), &gotwampv1.CreateSessionRequest{Spec: &gotwampv1.SessionSpec{
		Name: "windows", Spec: window,
		Schedule: &gotwampv1.Schedule{Type: gotwampv1.ScheduleType_SCHEDULE_TYPE_CONTINUOUS, Window: durationpb.New(200 * time.Millisecond)},
	}}); err != nil {
		t.Fatal(err)
	}
	watch := func(ctx context.Context) error {
		w, err := client.WatchResults(ctx, &gotwampv1.WatchResultsRequest{})
		if err == nil {
			_, err = w.Recv()
		}
		return err
	}
	ctx, endWatch := context.WithCancel(t.Context())
	defer endWatch()
	if err := watch(ctx); err != nil {
		t.Fatalf("first WatchResults: %v", err)
	}
	if err := watch(t.Context()); status.Code(err) != codes.ResourceExhausted {
		t.Errorf("second WatchResults = %v, want ResourceExhausted", err)
	}
	endWatch() // the daemon learns of it a moment later
	waitFor(t, "a WatchResults after the first ended", func() bool {
		err := watch(t.Context())
		if err != nil && status.Code(err) != codes.ResourceExhausted {
			t.Fatalf("WatchResults after the first ended: %v", err)
		}
		return err == nil
	})
}

func mustRunTest(t *testing.T, client gotwampv1.SenderServiceClient, spec *gotwampv1.TestSpec) gotwampv1.SenderService_RunTestClient {
	t.Helper()
	s, err := client.RunTest(t.Context(), &gotwampv1.RunTestRequest{Spec: spec})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TestReloadResponseSize: the answer to a reload that replaces every session
// of the default daemon.limits.max_sessions stays below the 4 MiB that gRPC
// clients accept, with the longest names and a warning for each session.
func TestReloadResponseSize(t *testing.T) {
	slow(t, "the names of 20,000 sessions")
	t.Parallel()
	name := func(prefix string, i int) string { return fmt.Sprintf("%s%08d", strings.Repeat(prefix, 55), i) }
	var b strings.Builder
	b.WriteString("sender:\n  enabled: true\n  sessions:\n")
	for i := range config.Default().Daemon.Limits.MaxSessions {
		fmt.Fprintf(&b, "    - {name: %s, target: 192.0.2.1, padding: 9000, schedule: {frequency: 60s}}\n", name("n", i))
	}
	next, err := config.Parse([]byte(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	current := *next // with other names; parsing takes most of the time
	current.Sender.Sessions = slices.Clone(next.Sender.Sessions)
	for i := range current.Sender.Sessions {
		current.Sender.Sessions[i].Name = name("c", i)
	}
	diff := config.Diff(&current, next)
	resp := &gotwampv1.ReloadConfigResponse{SessionsAdded: diff.SessionsAdded, SessionsRemoved: diff.SessionsRemoved}
	for _, w := range next.Warnings() {
		resp.Warnings = append(resp.Warnings, w.String())
	}
	n := len(next.Sender.Sessions)
	if len(resp.GetSessionsAdded()) != n || len(resp.GetSessionsRemoved()) != n || len(resp.GetWarnings()) < n {
		t.Fatalf("%d sessions added, %d removed, %d warnings, want %d of each", len(resp.GetSessionsAdded()), len(resp.GetSessionsRemoved()), len(resp.GetWarnings()), n)
	}
	if size := proto.Size(resp); size > maxPageOctets {
		t.Errorf("the response takes %d octets, want at most %d", size, maxPageOctets)
	} else {
		t.Logf("the response takes %d octets", size)
	}
}

// TestMaxSessions: daemon.limits.max_sessions covers the configured and the
// API sessions together. CreateSession beyond it gets ResourceExhausted; a
// reload beyond it is refused and changes nothing, whether the file breaks its
// own limit or the sessions of the API are too many.
func TestMaxSessions(t *testing.T) {
	socket := testConfig(t).Daemon.API.Socket
	path := filepath.Join(t.TempDir(), "gotwampd.yaml")
	write := func(limit int, padding int, names ...string) {
		body := fmt.Sprintf(`daemon:
  api: {socket: %s}
  metrics: {listen: ""}
  limits: {max_sessions: %d}
reflector: {enabled: false}
sender:
  enabled: true
  defaults: {mode: light, padding: %d}
  sessions:
`, socket, limit, padding)
		for _, n := range names {
			body += "    - {name: " + n + ", target: 192.0.2.1, schedule: {frequency: 24h, jitter: 24h}}\n"
		}
		writeFile(t, path, body)
	}
	write(2, 30, "a")
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	r := start(t, cfg, Options{ConfigPath: path})
	defer r.stop(t)
	client := gotwampv1.NewSenderServiceClient(r.conn)
	create := func(name string) error {
		_, err := client.CreateSession(t.Context(), &gotwampv1.CreateSessionRequest{Spec: &gotwampv1.SessionSpec{
			Name: name, Spec: &gotwampv1.TestSpec{Target: "192.0.2.1", Mode: gotwampv1.Mode_MODE_LIGHT},
			Schedule: &gotwampv1.Schedule{Frequency: durationpb.New(24 * time.Hour), Jitter: durationpb.New(24 * time.Hour)},
		}})
		return err
	}
	// sessions lists the sessions as name and padding.
	sessions := func() string {
		l, err := client.ListSessions(t.Context(), &gotwampv1.ListSessionsRequest{})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, s := range l.GetSessions() {
			out = append(out, fmt.Sprintf("%s:%d", s.GetSpec().GetName(), s.GetSpec().GetSpec().GetPadding()))
		}
		return strings.Join(out, " ")
	}

	if err := create("api"); err != nil {
		t.Fatal(err)
	}
	if err := create("more"); status.Code(err) != codes.ResourceExhausted || !strings.Contains(err.Error(), "daemon.limits.max_sessions") {
		t.Errorf("CreateSession beyond the limit = %v, want ResourceExhausted naming the key", err)
	}
	if err := create("api"); status.Code(err) != codes.AlreadyExists {
		t.Errorf("CreateSession of an existing name at the limit = %v, want AlreadyExists", err)
	}

	before := sessions()
	for _, tc := range []struct {
		name  string
		limit int
		names []string
		want  string
	}{
		{"the file exceeds its own limit", 2, []string{"a", "b", "c"}, "sender.sessions: 3 sessions exceed daemon.limits.max_sessions (2)"},
		{"the API sessions count", 2, []string{"a", "b"}, "2 configured and 1 created through the API exceed the limit of 2"},
		{"a higher limit takes a restart", 5, []string{"a", "b"}, "a new value takes a restart"},
	} {
		// The new default padding would change every session it applied to.
		write(tc.limit, 60, tc.names...)
		_, err := gotwampv1.NewDaemonServiceClient(r.conn).ReloadConfig(t.Context(), &gotwampv1.ReloadConfigRequest{})
		if status.Code(err) != codes.InvalidArgument || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: reload = %v, want %q", tc.name, err, tc.want)
		}
		if after := sessions(); after != before {
			t.Errorf("%s: sessions %q, were %q", tc.name, after, before)
		}
	}

	// Without the API session the reload fits.
	if _, err := client.DeleteSession(t.Context(), &gotwampv1.DeleteSessionRequest{Name: "api"}); err != nil {
		t.Fatal(err)
	}
	write(2, 60, "a", "b")
	if _, err := gotwampv1.NewDaemonServiceClient(r.conn).ReloadConfig(t.Context(), &gotwampv1.ReloadConfigRequest{}); err != nil {
		t.Fatal(err)
	}
	if got, want := sessions(), "a:60 b:60"; got != want {
		t.Errorf("sessions after the reload = %q, want %q", got, want)
	}
}
