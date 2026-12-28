package daemon

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
)

// controlSessionYAML is a continuous session of group lab with windows of
// 300 ms.
func controlSessionYAML(name string, port uint16, extra string) string {
	return fmt.Sprintf("    - {name: %s, target: 127.0.0.1, control_port: %d, control_group: lab, interval: 10ms, timeout: 100ms, schedule: {type: continuous, window: 300ms}%s}\n",
		name, port, extra)
}

// controlSender starts a gotwampd without a reflector whose sessions are
// body, and returns its configuration file too.
func controlSender(t *testing.T, body string) (*running, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "gotwampd.yaml")
	controlSenderFile(t, path, body)
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return start(t, cfg, Options{ConfigPath: path}), path
}

// controlSenderFile writes the configuration, with the socket next to it.
func controlSenderFile(t *testing.T, path, body string) {
	t.Helper()
	writeFile(t, path, fmt.Sprintf("version: 1\ndaemon:\n  api: {socket: %s}\n  clock: {sync: synced, max_error: 100us}\n  metrics: {listen: \"\"}\nreflector: {enabled: false}\nsender:\n  enabled: true\n  sessions:\n%s", path+".sock", body))
}

// controlReflector starts a gotwampd whose control server listens at port,
// 0 for any, with change made to its configuration.
func controlReflector(t *testing.T, port uint16, change func(*config.ControlServer)) *running {
	t.Helper()
	c := testConfig(t)
	c.Reflector.Control.Listen = []string{fmt.Sprintf("127.0.0.1:%d", port)}
	if change != nil {
		change(&c.Reflector.Control)
	}
	return start(t, c, Options{})
}

// controlConnections returns the control connections of the server.
//
//declscope:shared // sendersvc_test.go counts those of a comparison
func controlConnections(t *testing.T, r *running) (active, accepted int) {
	t.Helper()
	st, err := gotwampv1.NewReflectorServiceClient(r.conn).GetReflectorStatus(t.Context(), &gotwampv1.GetReflectorStatusRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return int(st.GetControlConnectionsActive()), int(st.GetControlConnectionsAccepted())
}

// controlSession returns the view of a session.
func controlSession(t *testing.T, r *running, name string) *gotwampv1.Session {
	t.Helper()
	resp, err := gotwampv1.NewSenderServiceClient(r.conn).GetSession(t.Context(), &gotwampv1.GetSessionRequest{Name: name})
	if err != nil {
		t.Fatal(err)
	}
	return resp.GetSession()
}

// controlReports waits for the session to complete a window that ends after
// now.
func controlReports(t *testing.T, r *running, names ...string) {
	t.Helper()
	now := time.Now()
	for _, name := range names {
		waitFor(t, name+" to report", func() bool {
			s := controlSession(t, r, name).GetLastSummary()
			return s.GetEndedAt().AsTime().After(now) && s.GetReceived() > 0 && !s.GetInvalid()
		})
	}
}

// TestControlGroupSessions runs three sessions on one control connection:
// stopping, reloading and deleting one leaves the others, and the loss of the
// connection ends the runs of all, which then share the next one.
func TestControlGroupSessions(t *testing.T) {
	t.Parallel()
	port := fixedPort(t) // the reflector comes back at it
	refl := controlReflector(t, port, nil)
	a, b := controlSessionYAML("a", port, ""), controlSessionYAML("b", port, ", dscp: ef")
	s, path := controlSender(t, a+b)
	defer s.stop(t)
	client := gotwampv1.NewSenderServiceClient(s.conn)
	c, err := client.CreateSession(t.Context(), &gotwampv1.CreateSessionRequest{Spec: &gotwampv1.SessionSpec{
		Name: "c", ControlGroup: "lab",
		Spec: &gotwampv1.TestSpec{
			Target: "127.0.0.1", ControlPort: uint32(port), Dscp: proto.Uint32(10),
			Interval: durationpb.New(10 * time.Millisecond), Timeout: durationpb.New(100 * time.Millisecond),
		},
		Schedule: &gotwampv1.Schedule{Type: gotwampv1.ScheduleType_SCHEDULE_TYPE_CONTINUOUS, Window: durationpb.New(300 * time.Millisecond)},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if g := c.GetSession(); g.GetSpec().GetControlGroup() != "lab" || !slices.Contains(g.GetSpec().GetSpec().GetExtensions(), gotwampv1.Extension_EXTENSION_INDIVIDUAL_SESSION_CONTROL) {
		t.Errorf("created %v", g)
	}
	controlReports(t, s, "a", "b", "c")
	if active, accepted := controlConnections(t, refl); active != 1 || accepted != 1 {
		t.Errorf("%d control connections, %d accepted; want 1", active, accepted)
	}
	cc := controlSession(t, s, "b").GetControl()
	if cc.GetSharing() != gotwampv1.ControlSharing_CONTROL_SHARING_SHARED || cc.GetGroup() != "lab" || !slices.Equal(cc.GetSessions(), []string{"a", "c"}) ||
		cc.GetSessionsTotal() != 2 || cc.GetLocal().GetPort() == 0 {
		t.Errorf("control of b: %v", cc)
	}

	// c stops: it is off the connection, and the others report.
	stopped, err := client.StopSession(t.Context(), &gotwampv1.StopSessionRequest{Name: "c"})
	if err != nil || stopped.GetSession().GetControl().GetSharing() != gotwampv1.ControlSharing_CONTROL_SHARING_NOT_CONNECTED {
		t.Errorf("stopped %v, %v", stopped, err)
	}
	controlReports(t, s, "a", "b")
	if _, err := client.StartSession(t.Context(), &gotwampv1.StartSessionRequest{Name: "c"}); err != nil {
		t.Fatal(err)
	}
	// A reload redefines b alone, still in the group.
	runs := func(name string) uint64 { return controlSession(t, s, name).GetRunsFailed() }
	controlSenderFile(t, path, a+controlSessionYAML("b", port, ", dscp: 12"))
	if _, err := gotwampv1.NewDaemonServiceClient(s.conn).ReloadConfig(t.Context(), &gotwampv1.ReloadConfigRequest{}); err != nil {
		t.Fatal(err)
	}
	controlReports(t, s, "a", "b", "c")
	if _, accepted := controlConnections(t, refl); accepted != 1 || runs("a") != 0 {
		t.Errorf("%d control connections accepted, %d failed runs of a", accepted, runs("a"))
	}

	// The reflector goes: every run fails for the lost connection.
	refl.stop(t)
	for _, name := range []string{"a", "b", "c"} {
		waitFor(t, name+" to fail", func() bool { return controlSession(t, s, name).GetLastError() != nil })
		if e := controlSession(t, s, name).GetLastError(); e.GetReason() != gotwampv1.RunErrorReason_RUN_ERROR_REASON_CONTROL_LOST {
			t.Errorf("%s: %v", name, e)
		}
	}
	// It is back: the sessions meet on one connection again.
	refl = controlReflector(t, port, nil)
	defer refl.stop(t)
	controlReports(t, s, "a", "b", "c")
	if active, accepted := controlConnections(t, refl); active != 1 || accepted != 1 {
		t.Errorf("after the restart: %d control connections, %d accepted; want 1", active, accepted)
	}
	// The last sessions of the group take the connection with them.
	if _, err := client.DeleteSession(t.Context(), &gotwampv1.DeleteSessionRequest{Name: "c"}); err != nil {
		t.Fatal(err)
	}
	controlReports(t, s, "a", "b")
	controlSenderFile(t, path, "    []\n")
	if _, err := gotwampv1.NewDaemonServiceClient(s.conn).ReloadConfig(t.Context(), &gotwampv1.ReloadConfigRequest{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the control connection to close", func() bool {
		active, _ := controlConnections(t, refl)
		return active == 0
	})
	// The client closes the connection and then says why, so the record can
	// come after the reflector has seen the connection go.
	waitFor(t, "the log to tell why the connection closed", func() bool {
		return strings.Contains(s.logs.String(), "no session uses it any more")
	})
}

// TestControlGroupRFC5938Server runs three sessions of a group against a
// server that shares no code with gotwamp's: they are on one connection, each
// starts and stops by its SID while the others run, and nothing the server
// receives breaks RFC 5938.
func TestControlGroupRFC5938Server(t *testing.T) {
	t.Parallel()
	srv := startRFC5938Server(t)
	s, _ := controlSender(t, controlSessionYAML("a", srv.port(), "")+controlSessionYAML("b", srv.port(), ", dscp: ef"))
	stopped := false
	defer func() {
		if !stopped {
			s.stop(t)
		}
	}()
	client := gotwampv1.NewSenderServiceClient(s.conn)
	controlReports(t, s, "a", "b")
	connections, sessions, commands := srv.seen(t)
	started := []int{}
	for _, c := range commands {
		if c.command != 7 {
			t.Errorf("command %+v before any session ended", c)
		}
		started = append(started, c.sessions...)
	}
	slices.Sort(started)
	if connections != 1 || sessions != 2 || !slices.Equal(started, []int{0, 1}) {
		t.Fatalf("%d connections, %d sessions, commands %+v; want both started on one connection", connections, sessions, commands)
	}

	// One stops and starts again while the other runs on: a Stop-N-Sessions
	// and a Start-N-Sessions for it alone.
	if _, err := client.StopSession(t.Context(), &gotwampv1.StopSessionRequest{Name: "b"}); err != nil {
		t.Fatal(err)
	}
	controlReports(t, s, "a")
	if _, err := client.StartSession(t.Context(), &gotwampv1.StartSessionRequest{Name: "b"}); err != nil {
		t.Fatal(err)
	}
	controlReports(t, s, "a", "b")
	connections, sessions, all := srv.seen(t)
	since := all[len(commands):]
	if connections != 1 || sessions != 3 || len(since) != 2 || since[0].command != 9 || len(since[0].sessions) != 1 ||
		since[1].command != 7 || !slices.Equal(since[1].sessions, []int{2}) {
		t.Fatalf("%d connections, %d sessions, commands %+v; want b stopped and started alone", connections, sessions, since)
	}
	b := since[0].sessions[0] // 0 or 1
	for _, name := range []string{"a", "b"} {
		if n := controlSession(t, s, name).GetRunsFailed(); n != 0 {
			t.Errorf("%d failed runs of %s: %v", n, name, controlSession(t, s, name).GetLastError())
		}
	}

	// A third session, and then the end of all: the stops that wait for the
	// first one go into one Stop-N-Sessions, or all three do.
	if _, err := client.CreateSession(t.Context(), &gotwampv1.CreateSessionRequest{Spec: &gotwampv1.SessionSpec{
		Name: "c", ControlGroup: "lab",
		Spec: &gotwampv1.TestSpec{
			Target: "127.0.0.1", ControlPort: uint32(srv.port()),
			Interval: durationpb.New(10 * time.Millisecond), Timeout: durationpb.New(100 * time.Millisecond),
		},
		Schedule: &gotwampv1.Schedule{Type: gotwampv1.ScheduleType_SCHEDULE_TYPE_CONTINUOUS, Window: durationpb.New(300 * time.Millisecond)},
	}}); err != nil {
		t.Fatal(err)
	}
	controlReports(t, s, "a", "b", "c")
	stopped = true
	s.stop(t)
	connections, sessions, last := srv.seen(t)
	since = last[len(all):]
	var ended []int
	for _, c := range since[min(1, len(since)):] {
		if c.command != 9 {
			t.Errorf("command %+v while gotwampd stops", c)
		}
		ended = append(ended, c.sessions...)
	}
	slices.Sort(ended)
	if connections != 1 || sessions != 4 || len(since) < 2 || len(since) > 3 || since[0].command != 7 ||
		!slices.Equal(ended, []int{1 - b, 2, 3}) {
		t.Errorf("%d connections, %d sessions, commands %+v; want c started, and the three stopped by at most two commands", connections, sessions, since)
	}
}

// TestControlGroupSeparate: without RFC 5938 on the server, and with settings
// that differ, the sessions measure over connections of their own, and say so.
func TestControlGroupSeparate(t *testing.T) {
	refl := controlReflector(t, 0, func(c *config.ControlServer) { c.Extensions = []string{"symmetrical_size"} })
	defer refl.stop(t)
	port := refl.d.ControlAddrs()[0].Port()
	s, _ := controlSender(t, controlSessionYAML("a", port, "")+controlSessionYAML("b", port, ", dscp: ef"))
	defer s.stop(t)
	controlReports(t, s, "a", "b")
	for _, name := range []string{"a", "b"} {
		cc := controlSession(t, s, name).GetControl()
		if cc.GetSharing() != gotwampv1.ControlSharing_CONTROL_SHARING_SEPARATE || cc.GetReason() != gotwampv1.ControlSeparateReason_CONTROL_SEPARATE_REASON_NO_INDIVIDUAL_SESSION_CONTROL {
			t.Errorf("%s: %v", name, cc)
		}
	}
	if active, _ := controlConnections(t, refl); active != 2 {
		t.Errorf("%d control connections, want 2", active)
	}

	isc := controlReflector(t, 0, nil)
	defer isc.stop(t)
	client := gotwampv1.NewSenderServiceClient(s.conn)
	create := func(ctx context.Context, name string, timeout time.Duration) {
		t.Helper()
		if _, err := client.CreateSession(ctx, &gotwampv1.CreateSessionRequest{Spec: &gotwampv1.SessionSpec{
			Name: name, ControlGroup: "api",
			Spec: &gotwampv1.TestSpec{
				Target: "127.0.0.1", ControlPort: uint32(isc.d.ControlAddrs()[0].Port()), ControlTimeout: durationpb.New(timeout),
				Interval: durationpb.New(10 * time.Millisecond), Timeout: durationpb.New(100 * time.Millisecond),
			},
			Schedule: &gotwampv1.Schedule{Type: gotwampv1.ScheduleType_SCHEDULE_TYPE_CONTINUOUS, Window: durationpb.New(300 * time.Millisecond)},
		}}); err != nil {
			t.Fatal(err)
		}
		controlReports(t, s, name)
	}
	create(t.Context(), "x", 5*time.Second)
	create(t.Context(), "y", 6*time.Second)
	cc := controlSession(t, s, "y").GetControl()
	if cc.GetReason() != gotwampv1.ControlSeparateReason_CONTROL_SEPARATE_REASON_MISMATCH || !strings.Contains(cc.GetDetail(), "control_timeout 6s instead of 5s") {
		t.Errorf("y: %v", cc)
	}
	if !strings.Contains(s.logs.String(), "session has a control connection of its own") {
		t.Error("the log does not tell of y")
	}
	if active, _ := controlConnections(t, isc); active != 2 {
		t.Errorf("%d control connections, want 2", active)
	}
}
