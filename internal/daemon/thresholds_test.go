package daemon

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/stats"
	"github.com/Akkanbe/gotwamp/internal/store"
)

// TestSessionThresholds: a run or window that breaches a threshold of its
// session shows in the metrics, the events of WatchResults, the JSON Lines
// file and the log. A session without thresholds has none of it.
func TestSessionThresholds(t *testing.T) {
	lp, cp := freePorts(t)
	path := filepath.Join(t.TempDir(), "results.jsonl")
	windows := fmt.Sprintf("    - {name: windows, target: 127.0.0.1, mode: light, receiver_port: %d, interval: 10ms, timeout: 200ms, "+
		"thresholds: \"rtt.max>=0s\", schedule: {type: continuous, window: 200ms}}\n", lp)
	body := "sender:\n  enabled: true\n  sessions:\n" +
		sessionYAML("breached", "light", lp, `, thresholds: "loss>1%,rtt.max>=0s,fwd_delay.max>5s", accuracy_budget: 1ns`) +
		sessionYAML("unknown", "full", cp, `, thresholds: "fwd_delay.max>5s", accuracy_budget: 1ns`) +
		sessionYAML("passed", "full", cp, `, thresholds: "loss>1%"`) +
		sessionYAML("plain", "light", lp, "") + windows +
		"export:\n  jsonl: {enabled: true, path: " + path + "}\n"
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	metricsAddr := ln.Addr().String()
	_ = ln.Close()
	r, _ := sessionDaemonMetrics(t, metricsAddr, body, lp, cp)

	want := map[string]string{"breached": "BREACHED", "unknown": "NOT_EVALUATED", "passed": "PASSED", "windows": "BREACHED", "plain": "UNSPECIFIED"}
	watch, err := gotwampv1.NewSenderServiceClient(r.conn).WatchResults(t.Context(), &gotwampv1.WatchResultsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for seen := map[string]bool{}; len(seen) < len(want); {
		ev, err := watch.Recv()
		if err != nil {
			t.Fatal(err)
		}
		s := ev.GetSummary()
		if s == nil || seen[s.GetSession()] {
			continue
		}
		seen[s.GetSession()] = true
		if got := strings.TrimPrefix(s.GetThresholds().GetOutcome().String(), "THRESHOLD_OUTCOME_"); got != want[s.GetSession()] {
			t.Errorf("event of %s: %s, want %s", s.GetSession(), got, want[s.GetSession()])
		}
		if (s.Thresholds == nil) != (s.GetSession() == "plain") || s.GetQuality() == nil {
			t.Errorf("event of %s: thresholds %v, quality %v", s.GetSession(), s.GetThresholds(), s.GetQuality())
		}
	}

	page := httpGet(t, "http://"+r.d.MetricsAddr().String()+"/metrics")
	for _, line := range []string{
		`gotwamp_sender_last_run_thresholds{mode="light",result="breached",session="breached",target="127.0.0.1"} 1`,
		`gotwamp_sender_last_run_thresholds{mode="light",result="not_evaluated",session="breached",target="127.0.0.1"} 1`,
		`gotwamp_sender_last_run_thresholds{mode="light",result="passed",session="breached",target="127.0.0.1"} 1`,
		`gotwamp_sender_last_run_thresholds{mode="full",result="not_evaluated",session="unknown",target="127.0.0.1"} 1`,
		`gotwamp_sender_last_run_thresholds{mode="full",result="breached",session="passed",target="127.0.0.1"} 0`,
		`gotwamp_sender_last_run_thresholds{mode="light",result="breached",session="windows",target="127.0.0.1"} 1`,
	} {
		if !strings.Contains(page, line+"\n") {
			t.Errorf("/metrics lacks %s", line)
		}
	}
	if v := promValue(t, page, `gotwamp_sender_threshold_results_total{mode="light",result="breached",session="windows",target="127.0.0.1"} `); v < 1 {
		t.Errorf("breached windows = %v", v)
	}
	if strings.Contains(page, `result="breached",session="plain"`) {
		t.Error("/metrics has thresholds of a session without any")
	}

	r.stop(t) // flushes the JSON Lines file
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	recorded := map[string]string{}
	for line := range strings.Lines(string(b)) {
		var rec struct {
			Session    string
			Aborted    bool
			Thresholds *struct{ Outcome string }
			Quality    *struct{ RTT struct{ Usable bool } }
		}
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("%v in %s", err, line)
		}
		if rec.Quality == nil || rec.Aborted || recorded[rec.Session] != "" {
			continue
		}
		recorded[rec.Session] = "UNSPECIFIED"
		if rec.Thresholds != nil {
			recorded[rec.Session] = strings.ToUpper(rec.Thresholds.Outcome)
		}
	}
	if fmt.Sprint(recorded) != fmt.Sprint(want) {
		t.Errorf("JSON Lines %v, want %v", recorded, want)
	}

	for session, msg := range map[string]string{"breached": "thresholds breached", "unknown": "thresholds not evaluated", "windows": "thresholds breached", "passed": "", "plain": ""} {
		logged := slices.ContainsFunc(strings.Split(r.logs.String(), "\n"), func(l string) bool {
			return strings.Contains(l, "level=WARN") && strings.Contains(l, " session="+session+" ") && strings.Contains(l, `msg="thresholds `) &&
				(msg == "" || strings.Contains(l, `msg="`+msg+`"`))
		})
		if logged != (msg != "") {
			t.Errorf("log of %s: %v, want %q in\n%s", session, logged, msg, r.logs.String())
		}
	}
}

// TestThresholdLog: a record names the conditions with their values and
// reasons. Runs cut short or failed are left to their own records.
func TestThresholdLog(t *testing.T) {
	thresholds, err := stats.ParseThresholds("loss>1%,rtt.max>1s")
	if err != nil {
		t.Fatal(err)
	}
	info := &store.SessionInfo{Name: "a", Target: "192.0.2.1", Criteria: stats.Criteria{Thresholds: thresholds}}
	var out bytes.Buffer
	l := thresholdLog{slog.New(slog.NewJSONHandler(&out, nil))}
	publish := func(edit func(*sender.Summary)) string {
		out.Reset()
		s := &sender.Summary{Summary: stats.Summary{Sent: 4, Lost: 4}, Window: 7}
		edit(s)
		l.Publish(store.Event{Kind: store.EventWindowSummary, Session: info, RunID: "r", Summary: s})
		return out.String()
	}
	if got, want := publish(func(*sender.Summary) {}),
		`"level":"WARN","msg":"thresholds breached","session":"a","run_id":"r","target":"192.0.2.1","window":7,"breached":{"loss>1%":1},"not_evaluated":{"rtt.max>1s":["no_replies"]}}`; !strings.Contains(got, want) {
		t.Errorf("logged %s\nwant %s", got, want)
	}
	for name, edit := range map[string]func(*sender.Summary){
		"aborted": func(s *sender.Summary) { s.Aborted = true },
		"invalid": func(s *sender.Summary) { s.Invalid = true },
		"passed":  func(s *sender.Summary) { s.Lost, s.Received, s.RTT.Count = 0, 4, 4 },
	} {
		if got := publish(edit); got != "" {
			t.Errorf("%s: logged %s", name, got)
		}
	}
	out.Reset()
	l.Publish(store.Event{Kind: store.EventRunSkipped, Session: info})
	if out.Len() > 0 {
		t.Errorf("skipped run: logged %s", out.String())
	}
}
