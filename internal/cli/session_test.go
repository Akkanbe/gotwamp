package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

func TestSessionList(t *testing.T) {
	h := newHarness(t)
	code, out, errs := h.run(t.Context(), "session", "list")
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, errs)
	}
	for _, want := range []string{
		"NAME   TARGET      MODE  SCHEDULE    STATE    SOURCE  LAST RESULT",
		"tokyo  192.0.2.10  full  every 1m0s  running  api     10/10 received, loss 0.000%, rtt median 2.00 ms",
		"osaka  192.0.2.10  full  every 1m0s  running  api     error in request: accept-session accept=5",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if code, out, _ := h.run(t.Context(), "session", "list", "--json"); code != ExitOK || !strings.Contains(compact(t, out), `"name":"osaka"`) {
		t.Errorf("--json: %d\n%s", code, out)
	}
}

// TestSessionListPages: gotwamp session list follows the pages of gotwampd and
// shows every session once, as one table or one JSON document.
func TestSessionListPages(t *testing.T) {
	t.Parallel()
	sessions := 10_000
	if testing.Short() {
		sessions = 401 // one more than the fake daemon returns in a page
	}
	h := newHarness(t)
	h.fake.sessions = sessions
	t.Run("table", func(t *testing.T) {
		t.Parallel()
		code, out, errs := h.run(t.Context(), "session", "list")
		lines := strings.Split(strings.TrimSpace(out), "\n")
		if code != ExitOK || errs != "" || len(lines) != sessions+1 {
			t.Fatalf("exit %d (%s), %d lines, want a header and %d sessions", code, errs, len(lines), sessions)
		}
		for i, l := range lines[1:] {
			if want := fmt.Sprintf("session-%05d ", i); !strings.HasPrefix(l, want) {
				t.Fatalf("line %d is %q, want %s", i+1, l, want)
			}
		}
	})
	t.Run("jsonl", func(t *testing.T) {
		t.Parallel()
		code, out, errs := h.run(t.Context(), "session", "list", "--output", "jsonl")
		var resp gotwampv1.ListSessionsResponse
		if err := protojson.Unmarshal([]byte(out), &resp); code != ExitOK || err != nil {
			t.Fatalf("exit %d (%s), %v", code, errs, err)
		}
		if len(resp.GetSessions()) != sessions || int(resp.GetSessionsTotal()) != sessions || resp.GetNextPageToken() != "" {
			t.Errorf("JSON of %d sessions, total %d, next page %q", len(resp.GetSessions()), resp.GetSessionsTotal(), resp.GetNextPageToken())
		}
	})
}

func TestSessionShow(t *testing.T) {
	h := newHarness(t)
	code, out, _ := h.run(t.Context(), "session", "show", "tokyo")
	for _, want := range []string{
		"name       tokyo", "target     192.0.2.10 (full)", "schedule   every 1m0s", "state      running (api)",
		"runs       3 ok, 0 failed, 0 skipped", "labels     site=tokyo", "--- 192.0.2.10 TWAMP statistics ---",
	} {
		if code != ExitOK || !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if code, _, _ := h.run(t.Context(), "session", "get", "nope"); code != ExitFailure {
		t.Errorf("show missing: exit %d", code)
	}
}

func TestSessionAddWithFlags(t *testing.T) {
	h := newHarness(t)
	code, _, errs := h.run(t.Context(), "session", "add", "lab", "--target", "192.0.2.20", "--light", "-c", "50", "-D", "ef",
		"--frequency", "30s", "--jitter", "2s", "--label", "site=lab", "--label", "link=backup")
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, errs)
	}
	req := h.fake.last("CreateSession").(*gotwampv1.CreateSessionRequest).GetSpec()
	s := req.GetSpec()
	if req.GetName() != "lab" || s.GetTarget() != "192.0.2.20" || s.GetMode() != gotwampv1.Mode_MODE_LIGHT || s.GetCount() != 50 ||
		s.GetDscp() != 46 || s.Padding != nil || s.Interval != nil ||
		req.GetSchedule().GetFrequency().AsDuration() != 30*time.Second || req.GetSchedule().GetJitter().AsDuration() != 2*time.Second ||
		req.GetLabels()["link"] != "backup" {
		t.Errorf("CreateSession = %v", req)
	}

	code, _, _ = h.run(t.Context(), "session", "update", "lab", "--target", "192.0.2.20", "--continuous", "--window", "10s")
	if req := h.fake.last("UpdateSession").(*gotwampv1.UpdateSessionRequest).GetSpec(); code != ExitOK ||
		req.GetSchedule().GetType() != gotwampv1.ScheduleType_SCHEDULE_TYPE_CONTINUOUS || req.GetSchedule().GetWindow().AsDuration() != 10*time.Second ||
		req.GetSpec().Count != nil {
		t.Errorf("UpdateSession: exit %d, %v", code, req)
	}
	for _, args := range [][]string{{"session", "add"}, {"session", "add", "--target", "x"}, {"session", "add", "a", "b"}} {
		if code, _, _ := h.run(t.Context(), args...); code != ExitUsage {
			t.Errorf("%v: exit %d, want %d", args, code, ExitUsage)
		}
	}
}

// TestSessionLabels: --label takes a value as it is, whatever is in it.
func TestSessionLabels(t *testing.T) {
	h := newHarness(t)
	for _, tc := range []struct {
		flags []string
		want  map[string]string
	}{
		{[]string{"site=lab", "link=backup"}, map[string]string{"site": "lab", "link": "backup"}},
		{[]string{`note="hi"`}, map[string]string{"note": `"hi"`}},
		{[]string{"q=a,b=c"}, map[string]string{"q": "a,b=c"}},
		{[]string{`q="x=y", z`}, map[string]string{"q": `"x=y", z`}},
		{[]string{"empty="}, map[string]string{"empty": ""}},
	} {
		args := []string{"session", "add", "lab", "--target", "192.0.2.20"}
		for _, l := range tc.flags {
			args = append(args, "--label", l)
		}
		code, _, errs := h.run(t.Context(), args...)
		if code != ExitOK {
			t.Errorf("%q: exit %d: %s", tc.flags, code, errs)
			continue
		}
		if got := h.fake.last("CreateSession").(*gotwampv1.CreateSessionRequest).GetSpec().GetLabels(); !maps.Equal(got, tc.want) {
			t.Errorf("%q: labels %q, want %q", tc.flags, got, tc.want)
		}
	}
	if code, _, errs := h.run(t.Context(), "session", "add", "lab", "--target", "192.0.2.20", "--label", "site"); code != ExitUsage || !strings.Contains(errs, `--label "site" is not KEY=VALUE`) {
		t.Errorf("a label without a value: exit %d: %s", code, errs)
	}
}

func TestSessionAddFromFile(t *testing.T) {
	h := newHarness(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "s.yaml")
	body := `name: osaka
target: 2001:db8::10
ipv: "6"
mode: light
receiver_port: 862
padding: 0
dscp: af41
sender_port_range: "50000-50010"
max_pbkdf2_count: 65536
interface: vrf-a
start_time: now
tolerate_zero_multiplier: false
schedule: {type: continuous, window: 60s}
labels: {site: osaka}
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := h.run(t.Context(), "session", "add", "-f", path); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errs)
	}
	req := h.fake.last("CreateSession").(*gotwampv1.CreateSessionRequest).GetSpec()
	s, c := req.GetSpec(), req.GetSpec().GetCompat()
	if req.GetName() != "osaka" || s.GetIpv() != gotwampv1.AddressFamily_ADDRESS_FAMILY_IPV6 || s.GetMode() != gotwampv1.Mode_MODE_LIGHT ||
		s.GetReceiverPort() != 862 || s.Padding == nil || s.GetPadding() != 0 || s.GetDscp() != 34 || s.Count != nil || s.Interval != nil ||
		c.GetSenderPortRange().GetFirst() != 50000 || s.GetInterface() != "vrf-a" || s.GetMaxPbkdf2Count() != 65536 || c.GetStartTime() != gotwampv1.StartTime_START_TIME_NOW || c.TolerateZeroMultiplier == nil ||
		c.GetTolerateZeroMultiplier() || c.AcceptAlternatePort != nil || req.GetSchedule().GetType() != gotwampv1.ScheduleType_SCHEDULE_TYPE_CONTINUOUS {
		t.Errorf("CreateSession = %v", req)
	}

	// NAME may restate the file's name, not contradict it.
	if code, _, _ := h.run(t.Context(), "session", "update", "osaka", "-f", path); code != ExitOK {
		t.Errorf("update with the same name: %d", code)
	}
	if code, _, errs := h.run(t.Context(), "session", "update", "kyoto", "-f", path); code != ExitUsage || !strings.Contains(errs, "differs") {
		t.Errorf("update with another name: %d %q", code, errs)
	}
}

// TestSessionFileExcludesFlags: the file describes the whole session, so every
// flag that describes one is refused next to it; the others work.
func TestSessionFileExcludesFlags(t *testing.T) {
	h := newHarness(t)
	path := filepath.Join(t.TempDir(), "s.yaml")
	if err := os.WriteFile(path, []byte("{name: osaka, target: 192.0.2.10, count: 10, schedule: {frequency: 60s}}"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, verb := range []string{"add", "update"} {
		_, help, _ := h.run(t.Context(), "session", verb, "--help")
		local, _, _ := strings.Cut(help, "Global Flags:")
		flags := regexp.MustCompile(`(?m)^ +(?:-\w, )?--([a-z0-9-]+)(\[=true\|false\])?`).FindAllStringSubmatch(local, -1)
		if len(flags) < 40 {
			t.Fatalf("%d flags in the help of session %s:\n%s", len(flags), verb, help)
		}
		for _, m := range flags {
			name := m[1]
			if name == "file" || name == "help" {
				continue
			}
			value := "1"
			switch {
			case m[2] != "":
				value = "true"
			case name == "label":
				value = "a=b"
			case name == "frequency" || name == "jitter" || name == "window":
				value = "1s"
			}
			if code, _, errs := h.run(t.Context(), "session", verb, "-f", path, "--"+name+"="+value); code != ExitUsage || !strings.Contains(errs, "-f excludes --"+name+": ") {
				t.Errorf("session %s -f with --%s: exit %d: %s", verb, name, code, errs)
			}
		}
		if req := h.fake.last(map[string]string{"add": "CreateSession", "update": "UpdateSession"}[verb]); req != nil {
			t.Errorf("session %s sent %v", verb, req)
		}
		if _, _, errs := h.run(t.Context(), "session", verb, "-f", path, "-c", "5", "--target", "x"); !strings.Contains(errs, "-f excludes --count, --target: ") {
			t.Errorf("session %s with two flags: %s", verb, errs)
		}
		if code, _, errs := h.run(t.Context(), "session", verb, "osaka", "-f", path, "--rpc-timeout", "5s", "--json", "--no-color"); code != ExitOK {
			t.Errorf("session %s -f with global flags: exit %d: %s", verb, code, errs)
		}
	}
}

// TestSessionScheduleFlags: the flags of the schedule that a session does not
// have are refused, whether their value is the default or not.
func TestSessionScheduleFlags(t *testing.T) {
	h := newHarness(t)
	for _, tc := range []struct {
		args []string
		code int
		errs string
	}{
		{[]string{"--continuous", "--frequency", "60s"}, ExitUsage, "--continuous excludes --frequency"},
		{[]string{"--continuous", "--jitter", "0s"}, ExitUsage, "--continuous excludes --jitter"},
		{[]string{"--continuous", "-c", "5"}, ExitUsage, "--continuous excludes --count"},
		{[]string{"--window", "60s"}, ExitUsage, "--window applies to a --continuous session"},
		{[]string{"--continuous=false", "--window", "10s"}, ExitUsage, "--window applies to a --continuous session"},
		{[]string{"--continuous", "--window", "10s", "-i", "50ms"}, ExitOK, ""},
		{[]string{"--continuous"}, ExitOK, ""},
		{[]string{"--frequency", "60s", "--jitter", "5s", "-c", "5"}, ExitOK, ""},
		{[]string{"--continuous=false", "--frequency", "60s"}, ExitOK, ""},
	} {
		for _, verb := range []string{"add", "update"} {
			if code, _, errs := h.run(t.Context(), append([]string{"session", verb, "lab", "--target", "192.0.2.20"}, tc.args...)...); code != tc.code || !strings.Contains(errs, tc.errs) {
				t.Errorf("session %s %v: exit %d, want %d: %s", verb, tc.args, code, tc.code, errs)
			}
		}
	}
}

func TestParseSessionFile(t *testing.T) {
	bad := map[string]string{
		"unknown key":   "name: a\ntargett: x\n",
		"empty":         "",
		"mode":          "mode: half\n",
		"ipv":           "ipv: 5\n",
		"fill":          "padding_fill: ones\n",
		"start time":    "start_time: later\n",
		"schedule":      "schedule: {type: sometimes}\n",
		"port range":    "sender_port_range: 9-1\n",
		"dscp":          "dscp: af99\n",
		"duration type": "interval: 5\n",
		"distribution":  "interval_distribution: poisson\n",
		"unspecified":   "mode: unspecified\n",
		"sequence":      "reflector_sequence: stateless\n",
		"security":      "security: open\n",
		"tx wait":       "tx_timestamp_wait: 2ms\n",
		"extension":     "extensions: [stamp]\n",
		"dscp and ecn":  "extensions: [dscp_ecn_monitoring]\n",
		"ptpv2":         "extensions: [ptpv2_timestamp]\n",
		"format":        "timestamp_format: mixed\n",
		"required":      "require_extensions: [stamp]\n",
		"pbkdf2 count":  "max_pbkdf2_count: 0\n",
		"control port":  "control_port: 0\n",
		"ttl":           "ttl: 0\n",
		"fraction":      "count: 99.9\n",
		"exponent":      "ttl: 1e1\n",
		"stamp tlv":     "stamp_tlvs: [hmac]\n",
		"padding tlv":   "stamp_tlvs: [extra_padding]\n",
		"reply dscp":    "stamp_reply_dscp: 64\n",
	}
	for name, doc := range bad {
		if _, err := parseSessionFile([]byte(doc)); err == nil {
			t.Errorf("%s: accepted %q", name, doc)
		}
	}
	// What the file says and the request to gotwampd cannot: an empty list,
	// which would become that of sender.defaults, and a second session.
	for doc, want := range map[string]string{
		"extensions: []\n":                              "extensions: the API cannot ask for an empty list",
		"mode: full\nextensions: []\n":                  "extensions: the API cannot ask for an empty list",
		"mode: light\nstamp_tlvs: []\n":                 "stamp_tlvs: the API cannot ask for an empty list",
		"require_extensions: []\n":                      "require_extensions: the API cannot ask for an empty list",
		"stamp_tlvs: []\n":                              "stamp_tlvs: the API cannot ask for an empty list",
		"name: a\ntarget: x\n---\nname: b\ntarget: x\n": "the file has more than one YAML document",
		"name: a\ntarget: x\n---\n---\nname: b\n":       "the file has more than one YAML document",
		"name: a\ntarget: x\n---\n}\n":                  "the file has more than one YAML document",
	} {
		if _, err := parseSessionFile([]byte(doc)); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%q: %v, want %q", doc, err, want)
		}
	}
	for _, doc := range []string{
		"name: a\ntarget: x\nextensions:\n",
		// Those of the other mode are not taken from sender.defaults.
		"name: a\ntarget: x\nmode: light\nextensions: []\nrequire_extensions: []\n",
		"name: a\ntarget: x\nmode: full\nstamp_tlvs: []\n",
		"name: a\ntarget: x\nstamp: false\nstamp_tlvs: []\n",
		"---\nname: a\ntarget: x\n---\n", "name: a\ntarget: x\n...\n",
	} {
		if s, err := parseSessionFile([]byte(doc)); err != nil || s.GetName() != "a" {
			t.Errorf("%q: %v, %v", doc, s, err)
		}
	}
	s, err := parseSessionFile([]byte("name: a\ntarget: x\ncontrol_port: 8620\nttl: 64\ninterval: 1s\ncontrol_dscp: cs6\nzero_addresses: true\nend_delay: 1s\nmode: full\npadding_fill: random\n"))
	if err != nil {
		t.Fatal(err)
	}
	if ts := s.GetSpec(); ts.GetControlPort() != 8620 || ts.GetTtl() != 64 || ts.GetInterval().AsDuration() != time.Second ||
		ts.GetCompat().GetControlDscp() != 48 || !ts.GetCompat().GetZeroAddresses() || ts.GetCompat().GetEndDelay().AsDuration() != time.Second ||
		ts.GetMode() != gotwampv1.Mode_MODE_FULL || ts.GetPaddingFill() != gotwampv1.PaddingFill_PADDING_FILL_RANDOM ||
		s.GetSchedule().GetType() != gotwampv1.ScheduleType_SCHEDULE_TYPE_PERIODIC {
		t.Errorf("parsed = %v", s)
	}
	// Every test key of sender.sessions[] that the API takes is read, so
	// that a session copied from gotwampd.yaml is accepted.
	s, err = parseSessionFile([]byte("name: a\ntarget: x\nmode: light\nreflector_sequence: copy_sender\ndscp_ecn_monitoring: true\ninterval_distribution: exponential\n" +
		"security: authenticated\nkey_id: alice\nextensions: [reflect_octets]\nrequire_extensions: [dscp_ecn_monitoring]\noctets_to_reflect: 4\nstamp: true\nssid: 9\nstamp_tlvs: [class_of_service, location]\nstamp_reply_dscp: af11\ntimestamp_format: ptpv2\n" +
		"thresholds: loss>1%\nmin_samples: 5\naccuracy_budget: 1ms\ndont_fragment: true\n"))
	if err != nil {
		t.Fatal(err)
	}
	if ts := s.GetSpec(); ts.GetCompat().GetReflectorSequence() != gotwampv1.ReflectorSequence_REFLECTOR_SEQUENCE_COPY_SENDER ||
		!ts.GetDscpEcnMonitoring() || ts.GetSecurity() != gotwampv1.SecurityMode_SECURITY_MODE_AUTHENTICATED || ts.GetKeyId() != "alice" ||
		len(ts.GetExtensions()) != 1 || ts.GetExtensions()[0] != gotwampv1.Extension_EXTENSION_REFLECT_OCTETS || ts.GetOctetsToReflect() != 4 ||
		len(ts.GetRequireExtensions()) != 1 || ts.GetRequireExtensions()[0] != gotwampv1.Extension_EXTENSION_DSCP_ECN_MONITORING ||
		!ts.GetStamp() || ts.GetSsid() != 9 || ts.GetIntervalDistribution() != gotwampv1.IntervalDistribution_INTERVAL_DISTRIBUTION_EXPONENTIAL ||
		!slices.Equal(ts.GetStampTlvs(), []gotwampv1.StampTlv{gotwampv1.StampTlv_STAMP_TLV_CLASS_OF_SERVICE, gotwampv1.StampTlv_STAMP_TLV_LOCATION}) || ts.GetStampReplyDscp() != 10 ||
		ts.GetTimestampFormat() != gotwampv1.TimestampFormat_TIMESTAMP_FORMAT_PTPV2 ||
		!ts.GetDontFragment() || ts.GetThresholds() != "loss>1%" || ts.GetMinSamples() != 5 || ts.GetAccuracyBudget().AsDuration() != time.Millisecond {
		t.Errorf("parsed = %v", s)
	}
}

func TestSessionStateAndRemove(t *testing.T) {
	h := newHarness(t)
	for _, tc := range []struct{ verb, want string }{{"stop", "session tokyo stopped"}, {"start", "session tokyo running"}, {"remove", "session tokyo removed"}} {
		if code, out, _ := h.run(t.Context(), "session", tc.verb, "tokyo"); code != ExitOK || !strings.Contains(out, tc.want) {
			t.Errorf("%s: %d %q", tc.verb, code, out)
		}
	}
	if code, out, _ := h.run(t.Context(), "session", "stop", "tokyo", "--json"); code != ExitOK || !strings.Contains(out, "SESSION_STATE_STOPPED") {
		t.Errorf("stop --json: %d %q", code, out)
	}
	if code, out, _ := h.run(t.Context(), "session", "rm", "tokyo", "--json"); code != ExitOK || strings.TrimSpace(out) != "{}" {
		t.Errorf("rm --json: %d %q", code, out)
	}
}

func TestStatsAndWatch(t *testing.T) {
	h := newHarness(t)
	code, out, _ := h.run(t.Context(), "stats", "tokyo", "--last", "2", "--since", "1h")
	if code != ExitOK || !strings.Contains(out, "2026-10-04 12:00:00  100   5     5.000%  1.00/2.00/3.00") {
		t.Errorf("stats: %d\n%s", code, out)
	}
	req := h.fake.last("GetSessionStats").(*gotwampv1.GetSessionStatsRequest)
	if req.GetLast() != 2 || time.Since(req.GetSince().AsTime()) < 59*time.Minute {
		t.Errorf("GetSessionStats request = %v", req)
	}
	// --since alone asks for the whole range; without it, the latest 10.
	if _, _, _ = h.run(t.Context(), "stats", "tokyo", "--since", "24h"); h.fake.last("GetSessionStats").(*gotwampv1.GetSessionStatsRequest).GetLast() != 0 {
		t.Errorf("--since alone: %v", h.fake.last("GetSessionStats"))
	}
	if _, _, _ = h.run(t.Context(), "stats", "tokyo"); h.fake.last("GetSessionStats").(*gotwampv1.GetSessionStatsRequest).GetLast() != 10 {
		t.Errorf("no --since: %v", h.fake.last("GetSessionStats"))
	}

	if code, out, errs := h.run(t.Context(), "stats", "tokyo", "--since=-1h"); code != ExitUsage || out != "" || !strings.Contains(errs, "--since -1h0m0s is negative") {
		t.Errorf("negative --since: %d %q %q", code, out, errs)
	}

	h.fake.watch = []*gotwampv1.TestEvent{
		{Session: "tokyo", Event: &gotwampv1.TestEvent_Summary{Summary: &gotwampv1.RunSummary{Sent: 3, Received: 3, Kind: gotwampv1.SummaryKind_SUMMARY_KIND_WINDOW}}},
		{Session: "tokyo", Event: &gotwampv1.TestEvent_Error{Error: &gotwampv1.RunError{Stage: gotwampv1.RunStage_RUN_STAGE_CONNECT, Message: "refused"}}},
		{Session: "tokyo", Event: &gotwampv1.TestEvent_Lost{Lost: &gotwampv1.PacketLost{Seq: 4}}},
		{Event: &gotwampv1.TestEvent_Dropped{Dropped: &gotwampv1.EventsDropped{Count: 7}}},
	}
	// The fake ends the stream after its events, as gotwampd does when it
	// stops. A watch has no end of its own.
	const ended = "gotwamp: the watch ended: gotwampd has stopped\n"
	code, out, errs := h.run(t.Context(), "watch", "tokyo", "--packets")
	if code != ExitUnavailable || errs != ended {
		t.Errorf("watch of a gotwampd that stops: exit %d, want %d: %q", code, ExitUnavailable, errs)
	}
	for _, want := range []string{"tokyo            window 3/3 received", "error in connect: refused", "seq=4   *LOST*", "(7 events dropped"} {
		if !strings.Contains(out, want) {
			t.Errorf("watch lacks %q:\n%s", want, out)
		}
	}
	if req := h.fake.last("WatchResults").(*gotwampv1.WatchResultsRequest); !req.GetPackets() || req.GetSessions()[0] != "tokyo" {
		t.Errorf("WatchResults request = %v", req)
	}
	code, out, errs = h.run(t.Context(), "watch", "--json")
	if lines := strings.Split(strings.TrimSpace(out), "\n"); code != ExitUnavailable || errs != ended || len(lines) != 4 || !json.Valid([]byte(lines[0])) {
		t.Errorf("watch --json: %d\n%s", code, out)
	}
}

func TestReflectorAndReload(t *testing.T) {
	h := newHarness(t)
	code, out, _ := h.run(t.Context(), "reflector", "status")
	for _, want := range []string{
		"KIND   LISTENER     INTERFACE  RECEIVED  REFLECTED", "light  0.0.0.0:862  vrf-a      7         6", "full   0.0.0.0:862  -          -         -", "control connections: 1 open, 4 accepted, 0 rejected",
		"light flows: 2", "light  7         6          acl 1, auth 2",
	} {
		if code != ExitOK || !strings.Contains(out, want) {
			t.Errorf("reflector status lacks %q:\n%s", want, out)
		}
	}
	code, out, _ = h.run(t.Context(), "reflector", "sessions")
	for _, want := range []string{"c0000205010203040506070809", "192.0.2.1:40000", "encrypted", "active", "[2001:db8::1]:64374", "vrf-b"} {
		if code != ExitOK || !strings.Contains(out, want) {
			t.Errorf("reflector sessions lacks %q:\n%s", want, out)
		}
	}
	if code, out, _ := h.run(t.Context(), "reflector", "status", "--json"); code != ExitOK || !strings.Contains(compact(t, out), `"enabled":true`) {
		t.Errorf("reflector status --json: %d", code)
	}
	code, out, _ = h.run(t.Context(), "config", "reload")
	if code != ExitOK || !strings.Contains(out, "sessions added:   new") || !strings.Contains(out, "sessions unchanged: 2") ||
		!strings.Contains(out, "warning: restart gotwampd") {
		t.Errorf("config reload: %d\n%s", code, out)
	}
}

// compact removes the insignificant whitespace of JSON, which protojson
// varies on purpose.
func compact(t *testing.T, s string) string {
	t.Helper()
	var b bytes.Buffer
	if err := json.Compact(&b, []byte(s)); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, s)
	}
	return b.String()
}

// TestListPageTimeout: the commands that follow the pages of a list give each
// page --rpc-timeout, as gotwamp stats does. A list that takes longer in all
// is shown; a page that does not come ends the command.
func TestListPageTimeout(t *testing.T) {
	slow(t, "the pages take longer than a time limit of a second")
	const pause, timeout = 300 * time.Millisecond, time.Second
	for _, tc := range []struct {
		args  []string
		lines int
	}{
		{[]string{"session", "list"}, 2000 + 1},                         // 5 pages of 400
		{[]string{"reflector", "sessions", "--limit", "0"}, 50_000 + 1}, // 5 pages of 10,000
	} {
		h := newHarness(t)
		h.fake.sessions, h.fake.lightFlows, h.fake.pagePause = 2000, 50_000, pause
		begin := time.Now()
		code, out, errs := h.run(t.Context(), append(tc.args, "--rpc-timeout", timeout.String())...)
		if took := time.Since(begin); code != ExitOK || strings.Count(out, "\n") < tc.lines || took <= timeout {
			t.Errorf("%v: exit %d after %v, %d lines: %s", tc.args, code, took, strings.Count(out, "\n"), errs)
		}

		h.fake.pagePause = time.Second
		code, out, errs = h.run(t.Context(), append(tc.args, "--rpc-timeout", "200ms")...)
		if code != ExitFailure || out != "" || !strings.Contains(errs, "gotwampd did not answer within --rpc-timeout 200ms") {
			t.Errorf("%v, a page that does not come: exit %d, %q, %s", tc.args, code, out, errs)
		}
	}
}
