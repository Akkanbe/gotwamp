package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/stats"
	"github.com/Akkanbe/gotwamp/internal/store"
	"github.com/Akkanbe/gotwamp/internal/store/sqlite"
)

// everyExtension are the extensions of the API.
var everyExtension = []gotwampv1.Extension{
	gotwampv1.Extension_EXTENSION_INDIVIDUAL_SESSION_CONTROL, gotwampv1.Extension_EXTENSION_REFLECT_OCTETS,
	gotwampv1.Extension_EXTENSION_SYMMETRICAL_SIZE, gotwampv1.Extension_EXTENSION_DSCP_ECN_MONITORING,
	gotwampv1.Extension_EXTENSION_PTPV2_TIMESTAMP,
}

// extensionPeer starts a daemon that keeps its results in a database and in
// a JSON Lines file, whose control server offers extensions.
func extensionPeer(t *testing.T, extensions []string) (r *running, records string) {
	t.Helper()
	dir := t.TempDir()
	c := testConfig(t)
	c.Reflector.Control.Extensions = extensions
	c.Store.Backend, c.Store.SQLite.Path = "sqlite", filepath.Join(dir, "results.db")
	records = filepath.Join(dir, "results.jsonl")
	c.Export.JSONL.Enabled, c.Export.JSONL.Path = true, records
	return start(t, c, Options{}), records
}

// extensionSpec is a Full test that asks for every extension.
func extensionSpec(r *running) *gotwampv1.TestSpec {
	return &gotwampv1.TestSpec{
		Target: "127.0.0.1", Mode: gotwampv1.Mode_MODE_FULL, ControlPort: uint32(r.d.ControlAddrs()[0].Port()),
		Count: proto.Uint32(3), Interval: durationpb.New(10 * time.Millisecond), Timeout: durationpb.New(300 * time.Millisecond),
		Extensions: everyExtension[:3], DscpEcnMonitoring: proto.Bool(true),
		TimestampFormat: gotwampv1.TimestampFormat_TIMESTAMP_FORMAT_PTPV2,
	}
}

// adHoc runs spec with RunTest and returns its events.
func adHoc(t *testing.T, r *running, spec *gotwampv1.TestSpec) []*gotwampv1.TestEvent {
	t.Helper()
	stream, err := gotwampv1.NewSenderServiceClient(r.conn).RunTest(t.Context(), &gotwampv1.RunTestRequest{Spec: spec})
	if err != nil {
		t.Fatal(err)
	}
	return collect(t, stream)
}

// firstResult creates a monitoring session of spec and returns it with its
// first result.
func firstResult(t *testing.T, r *running, name string, spec *gotwampv1.TestSpec, sched *gotwampv1.Schedule) *gotwampv1.Session {
	t.Helper()
	client := gotwampv1.NewSenderServiceClient(r.conn)
	if _, err := client.CreateSession(t.Context(), &gotwampv1.CreateSessionRequest{Spec: &gotwampv1.SessionSpec{Name: name, Spec: spec, Schedule: sched}}); err != nil {
		t.Fatal(err)
	}
	var s *gotwampv1.Session
	waitFor(t, "a result of "+name, func() bool {
		resp, err := client.GetSession(t.Context(), &gotwampv1.GetSessionRequest{Name: name})
		if err != nil {
			t.Fatal(err)
		}
		s = resp.GetSession()
		// A failure shows as last_error a moment before it is counted.
		return s.GetLastSummary() != nil || s.GetLastError() != nil && s.GetRunsFailed() > 0
	})
	return s
}

// record returns the JSON Lines record of type typ of session.
func record(t *testing.T, path, typ, session string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(b)) {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatal(err)
		}
		if rec["type"] == typ && rec["session"] == session {
			return rec
		}
	}
	t.Errorf("no %s of session %s in %s", typ, session, b)
	return nil
}

// TestNegotiationReported: an ad hoc test, a periodic session and a window
// of a continuous one report the same negotiation, over gRPC and in JSON
// Lines, whether the server offers the extensions or not (I-17).
func TestNegotiationReported(t *testing.T) {
	t.Parallel()
	hourly := &gotwampv1.Schedule{Type: gotwampv1.ScheduleType_SCHEDULE_TYPE_PERIODIC, Frequency: durationpb.New(time.Hour)}
	for name, tc := range map[string]struct {
		offered       []string
		used, skipped []gotwampv1.Extension
		modes         uint32
	}{
		"none offered": {nil, nil, everyExtension, 1},
		"all offered":  {config.Default().Reflector.Control.Extensions, everyExtension, nil, 0x371},
	} {
		t.Run(name, func(t *testing.T) {
			r, records := extensionPeer(t, tc.offered)
			want := &gotwampv1.Negotiation{
				State: gotwampv1.NegotiationState_NEGOTIATION_STATE_NEGOTIATED, OfferedModes: proto.Uint32(tc.modes),
				OfferedSecurityModes: []gotwampv1.SecurityMode{gotwampv1.SecurityMode_SECURITY_MODE_UNAUTHENTICATED},
				OfferedExtensions:    tc.used, Security: gotwampv1.SecurityMode_SECURITY_MODE_UNAUTHENTICATED,
				Extensions: tc.used, Skipped: tc.skipped,
			}
			timestamps := gotwampv1.TimestampFormat_TIMESTAMP_FORMAT_NTP
			if tc.used != nil {
				timestamps = gotwampv1.TimestampFormat_TIMESTAMP_FORMAT_PTPV2
			}
			// The observed replies are apart from what was negotiated.
			check := func(what string, sum *gotwampv1.RunSummary) {
				t.Helper()
				if !proto.Equal(sum.GetNegotiation(), want) || sum.GetReceived() == 0 || (sum.GetDscpReflected() != nil) != (tc.used != nil) ||
					!slices.Equal(sum.GetSpec().GetExtensions(), everyExtension[:3]) || !sum.GetSpec().GetDscpEcnMonitoring() ||
					sum.GetTimestamps().GetSender() != timestamps || sum.GetTimestamps().GetReflector() != timestamps {
					t.Errorf("%s: %v\nwant negotiation %v", what, sum, want)
				}
			}
			evs := adHoc(t, r, extensionSpec(r))
			if n := evs[0].GetStarted().GetNegotiation(); !proto.Equal(n, want) {
				t.Errorf("start event: %v, want %v", n, want)
			}
			check("ad hoc", evs[len(evs)-1].GetSummary())
			check("periodic", firstResult(t, r, "periodic", extensionSpec(r), hourly).GetLastSummary())
			window := extensionSpec(r)
			window.Count, window.Interval = nil, durationpb.New(50*time.Millisecond)
			check("window", firstResult(t, r, "window", window, &gotwampv1.Schedule{
				Type: gotwampv1.ScheduleType_SCHEDULE_TYPE_CONTINUOUS, Window: durationpb.New(time.Second),
			}).GetLastSummary())
			stats, err := gotwampv1.NewSenderServiceClient(r.conn).GetSessionStats(t.Context(), &gotwampv1.GetSessionStatsRequest{Name: "periodic"})
			if err != nil || len(stats.GetSummaries()) != 1 {
				t.Fatalf("%v, %v", stats, err)
			}
			check("stats", stats.GetSummaries()[0])

			light := lightSpec(r.d.LightAddrs()[0], 3)
			evs = adHoc(t, r, light)
			configured := &gotwampv1.Negotiation{State: gotwampv1.NegotiationState_NEGOTIATION_STATE_CONFIGURED}
			if n := evs[0].GetStarted().GetNegotiation(); !proto.Equal(n, configured) {
				t.Errorf("Light start event: %v", n)
			}
			if n := evs[len(evs)-1].GetSummary().GetNegotiation(); !proto.Equal(n, configured) {
				t.Errorf("Light summary: %v", n)
			}

			r.stop(t) // writes the records out
			for typ, session := range map[string]string{"run_summary": "periodic", "window_summary": "window"} {
				n, _ := record(t, records, typ, session)["negotiation"].(map[string]any)
				used, _ := n["extensions"].([]any)
				skipped, _ := n["skipped"].([]any)
				if n["state"] != "negotiated" || n["offered_modes"] != float64(tc.modes) || len(used) != len(tc.used) || len(skipped) != len(tc.skipped) {
					t.Errorf("%s: negotiation %v", typ, n)
				}
			}
		})
	}
}

// TestRequiredExtension: each extension the server does not offer fails the
// run it is required for, with one reason everywhere and before any test
// packet; offered, it is in use (I-17).
func TestRequiredExtension(t *testing.T) {
	const reason = gotwampv1.RunErrorReason_RUN_ERROR_REASON_EXTENSION_NOT_OFFERED
	bare, records := extensionPeer(t, nil)
	all, _ := extensionPeer(t, config.Default().Reflector.Control.Extensions)
	defer all.stop(t)
	hourly := &gotwampv1.Schedule{Type: gotwampv1.ScheduleType_SCHEDULE_TYPE_PERIODIC, Frequency: durationpb.New(time.Hour)}
	for i, e := range everyExtension {
		only := func(r *running) *gotwampv1.TestSpec {
			spec := extensionSpec(r)
			spec.Extensions, spec.DscpEcnMonitoring, spec.TimestampFormat, spec.RequireExtensions = nil, nil, 0, []gotwampv1.Extension{e}
			return spec
		}
		evs := adHoc(t, bare, only(bare))
		got := evs[0].GetError()
		if len(evs) != 1 || got.GetReason() != reason || got.GetStage() != gotwampv1.RunStage_RUN_STAGE_GREETING {
			t.Errorf("%v not offered: %v", e, evs)
		}
		name := []string{"isc", "octets", "size", "dscp", "ptpv2"}[i]
		s := firstResult(t, bare, name, only(bare), hourly)
		if last := s.GetLastError(); last.GetReason() != reason || last.GetStage() != got.GetStage() || last.GetMessage() != got.GetMessage() || s.GetLastSummary() != nil || s.GetRunsFailed() != 1 {
			t.Errorf("%v not offered, session: %v; want error %v", e, s, got)
		}

		evs = adHoc(t, all, only(all))
		if n := evs[len(evs)-1].GetSummary().GetNegotiation(); !slices.Equal(n.GetExtensions(), []gotwampv1.Extension{e}) || len(n.GetSkipped()) != 0 {
			t.Errorf("%v offered: %v", e, evs[len(evs)-1])
		}
	}
	st, err := gotwampv1.NewReflectorServiceClient(bare.conn).GetReflectorStatus(t.Context(), &gotwampv1.GetReflectorStatusRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range st.GetCounters() {
		if c.GetPacketsReceived() != 0 {
			t.Errorf("the reflector got test packets: %v", c)
		}
	}
	bare.stop(t)
	if rec := record(t, records, "run_error", "isc"); rec["reason"] != "extension_not_offered" || rec["stage"] != "greeting" {
		t.Errorf("run_error record %v", rec)
	}
}

// TestLegacyResults: results stored before gotwamp kept the negotiation and
// the reason say that they are not known.
func TestLegacyResults(t *testing.T) {
	c := testConfig(t)
	c.Store.Backend, c.Store.SQLite.Path = "sqlite", filepath.Join(t.TempDir(), "results.db")
	db, err := sqlite.Open(sqlite.Config{Path: c.Store.SQLite.Path})
	if err != nil {
		t.Fatal(err)
	}
	// Without the new fields the rows are those of an older gotwampd (see
	// TestCompactUnknown in the store).
	info := &store.SessionInfo{Name: "old", Target: "192.0.2.10", Mode: "full"}
	db.Publish(store.Event{Kind: store.EventRunSummary, Time: time.Now(), Session: info, RunID: "r", Summary: &sender.Summary{Summary: stats.Summary{Sent: 3, Received: 3}}})
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	r := start(t, c, Options{})
	defer r.stop(t)
	resp, err := gotwampv1.NewSenderServiceClient(r.conn).GetSessionStats(t.Context(), &gotwampv1.GetSessionStatsRequest{Name: "old"})
	if err != nil || len(resp.GetSummaries()) != 1 {
		t.Fatalf("%v, %v", resp, err)
	}
	if s := resp.GetSummaries()[0]; s.GetReceived() != 3 || s.Negotiation != nil {
		t.Errorf("summary %v, want no negotiation", s)
	}
	old := storeEvent(store.Event{Kind: store.EventRunError, Session: info, Error: &store.RunError{Stage: "request", Accept: 5}})
	if e := old.GetError(); e.GetReason() != gotwampv1.RunErrorReason_RUN_ERROR_REASON_UNSPECIFIED || e.GetAccept() != 5 {
		t.Errorf("error %v, want an unspecified reason", e)
	}
}

// TestMaxPBKDF2Count: the limit on the Count of a Server Greeting comes from
// sender.defaults, or from the request, and ends a run at the greeting (RFC
// 5357 §6). The daemon's own server sends 2048.
func TestMaxPBKDF2Count(t *testing.T) {
	c := testConfig(t)
	c.Sender.Defaults.MaxPBKDF2Count = 1024
	r := start(t, c, Options{})
	defer r.stop(t)
	spec := &gotwampv1.TestSpec{Target: "127.0.0.1", Mode: gotwampv1.Mode_MODE_FULL, ControlPort: uint32(r.d.ControlAddrs()[0].Port()), Count: proto.Uint32(1)}
	evs := adHoc(t, r, spec)
	if len(evs) != 1 || evs[0].GetError().GetStage() != gotwampv1.RunStage_RUN_STAGE_GREETING ||
		evs[0].GetError().GetReason() != gotwampv1.RunErrorReason_RUN_ERROR_REASON_GREETING_COUNT {
		t.Errorf("events = %v; want a greeting error for the count", evs)
	}
	spec.MaxPbkdf2Count = 2048
	evs = adHoc(t, r, spec)
	if sum := evs[len(evs)-1].GetSummary(); sum.GetReceived() != 1 || evs[0].GetStarted().GetSpec().GetMaxPbkdf2Count() != 2048 {
		t.Errorf("events = %v; want a run with the limit of the request", evs)
	}
}
