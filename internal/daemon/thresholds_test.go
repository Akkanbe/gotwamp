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
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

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

	// A summary reaches the watch before it reaches the collector, so
	// /metrics can lag the event by a moment.
	const last = `gotwamp_sender_last_run_thresholds{mode="light",result="breached",session="windows",target="127.0.0.1"} 1`
	var page string
	waitFor(t, "the thresholds of every session on /metrics", func() bool {
		page = httpGet(t, "http://"+r.d.MetricsAddr().String()+"/metrics")
		for _, session := range []string{"breached", "unknown", "passed", "windows"} {
			if !strings.Contains(page, `result="breached",session="`+session+`"`) {
				return false
			}
		}
		return strings.Contains(page, last+"\n")
	})
	for _, line := range []string{
		`gotwamp_sender_last_run_thresholds{mode="light",result="breached",session="breached",target="127.0.0.1"} 1`,
		`gotwamp_sender_last_run_thresholds{mode="light",result="not_evaluated",session="breached",target="127.0.0.1"} 1`,
		`gotwamp_sender_last_run_thresholds{mode="light",result="passed",session="breached",target="127.0.0.1"} 1`,
		`gotwamp_sender_last_run_thresholds{mode="full",result="not_evaluated",session="unknown",target="127.0.0.1"} 1`,
		`gotwamp_sender_last_run_thresholds{mode="full",result="breached",session="passed",target="127.0.0.1"} 0`,
		last,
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

// TestThresholdLogAfterRestart: the first result after a session starts is
// logged (SPEC §9.8), also where the session was stopped and started again
// with the outcome it had.
func TestThresholdLogAfterRestart(t *testing.T) {
	lp, cp := freePorts(t)
	body := fmt.Sprintf("sender:\n  enabled: true\n  sessions:\n"+
		"    - {name: windows, target: 127.0.0.1, mode: light, receiver_port: %d, interval: 10ms, timeout: 200ms, "+
		"thresholds: \"rtt.max>=0s\", schedule: {type: continuous, window: 200ms}}\n", lp)
	r, _ := sessionDaemonMetrics(t, "", body, lp, cp)
	client := gotwampv1.NewSenderServiceClient(r.conn)
	records := func() int { return strings.Count(r.logs.String(), "thresholds breached") }
	windows := func() int { return strings.Count(r.logs.String(), "window ended") }

	waitFor(t, "the record of the first window", func() bool { return records() == 1 })
	// The windows that follow have the same outcome and no record.
	seen := windows()
	waitFor(t, "more windows", func() bool { return windows() >= seen+3 })
	if n := records(); n != 1 {
		t.Fatalf("%d records for windows with one outcome, want 1", n)
	}
	if _, err := client.StopSession(t.Context(), &gotwampv1.StopSessionRequest{Name: "windows"}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.StartSession(t.Context(), &gotwampv1.StartSessionRequest{Name: "windows"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the record of the first window after the restart", func() bool { return records() == 2 })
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
	publish := func(edit func(*sender.Summary)) string {
		out.Reset()
		l := newThresholdLog(slog.New(slog.NewJSONHandler(&out, nil)))
		s := &sender.Summary{Summary: stats.Summary{Sent: 4, Lost: 4}, Window: 7}
		edit(s)
		l.Publish(store.Event{Kind: store.EventWindowSummary, Session: info, RunID: "r", Summary: s})
		return out.String()
	}
	if got, want := publish(func(*sender.Summary) {}),
		`"level":"WARN","msg":"thresholds breached","session":"a","run_id":"r","target":"192.0.2.1","window":7,"results":1,"breached":{"loss>1%":1},"not_evaluated":{"rtt.max>1s":["no_replies"]}}`; !strings.Contains(got, want) {
		t.Errorf("logged %s\nwant %s", got, want)
	}
	for name, edit := range map[string]func(*sender.Summary){
		"aborted": func(s *sender.Summary) { s.Aborted = true },
		"invalid": func(s *sender.Summary) { s.Invalid = true },
	} {
		if got := publish(edit); got != "" {
			t.Errorf("%s: logged %s", name, got)
		}
	}
	if got, want := publish(func(s *sender.Summary) { s.Lost, s.Received, s.RTT.Count = 0, 4, 4 }),
		`"level":"INFO","msg":"thresholds passed","session":"a","run_id":"r","target":"192.0.2.1","window":7,"results":1}`; !strings.Contains(got, want) {
		t.Errorf("logged %s\nwant %s", got, want)
	}
	out.Reset()
	l := newThresholdLog(slog.New(slog.NewJSONHandler(&out, nil)))
	l.Publish(store.Event{Kind: store.EventRunSkipped, Session: info})
	plain := &store.SessionInfo{Name: "plain"}
	l.Publish(store.Event{Kind: store.EventRunSummary, Session: plain, Summary: &sender.Summary{Summary: stats.Summary{Sent: 4, Lost: 4}}})
	if out.Len() > 0 {
		t.Errorf("skipped run, or session without thresholds: logged %s", out.String())
	}
}

// TestThresholdLogRepeats: a session logs its first outcome and every change,
// and an outcome that stays, unless it is passed, once per interval with the
// number of results since the record before.
func TestThresholdLogRepeats(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		thresholds, err := stats.ParseThresholds("loss>1%")
		if err != nil {
			t.Fatal(err)
		}
		session := func(name string) *store.SessionInfo {
			return &store.SessionInfo{Name: name, Criteria: stats.Criteria{Thresholds: thresholds}}
		}
		const window = 10 * time.Second
		perInterval := int(thresholdLogInterval / window)
		breached, passed := stats.Summary{Sent: 4, Lost: 4}, stats.Summary{Sent: 4, Received: 4}
		pending := stats.Summary{Sent: 4, Pending: 4} // not evaluated
		var out bytes.Buffer
		l := newThresholdLog(slog.New(slog.NewTextHandler(&out, nil)))
		// publish publishes n windows of info and compares what they logged
		// with want, a "msg results" for each record.
		publish := func(step string, info *store.SessionInfo, s stats.Summary, n int, want ...string) {
			t.Helper()
			out.Reset()
			for range n {
				l.Publish(store.Event{Kind: store.EventWindowSummary, Session: info, Summary: &sender.Summary{Summary: s}})
				time.Sleep(window)
			}
			var got []string
			for line := range strings.Lines(out.String()) {
				_, line, _ = strings.Cut(line, `msg="thresholds `)
				msg, rest, _ := strings.Cut(line, `"`)
				_, rest, _ = strings.Cut(rest, " results=")
				results, _, _ := strings.Cut(strings.TrimSpace(rest), " ")
				got = append(got, msg+" "+results)
			}
			if !slices.Equal(got, want) {
				t.Errorf("%s: logged %q, want %q", step, got, want)
			}
		}

		a, b := session("a"), session("b")
		hour := strconv.Itoa(perInterval)
		publish("first result", a, passed, 1, "passed 1")
		publish("still passed", a, passed, 3*perInterval)
		publish("breach", a, breached, 1, "breached 1")
		publish("still breached", a, breached, 2*perInterval+5, "breached "+hour, "breached "+hour)
		publish("another session", b, breached, 1, "breached 1")
		publish("not evaluated", a, pending, perInterval+1, "not evaluated 1", "not evaluated "+hour)
		publish("breach again", a, breached, 3, "breached 1")
		publish("back to passed", a, passed, 2, "passed 1")
		// A run that takes longer than the interval has a record each time.
		publish("breach before a pause", a, breached, 1, "breached 1")
		time.Sleep(thresholdLogInterval)
		publish("breach after a pause", a, breached, 1, "breached 1")
		// The state of a session ends with its definition.
		a = session("a")
		publish("redefined", a, breached, 2, "breached 1")
		l.forget("a")
		publish("deleted and created again", a, breached, 2, "breached 1")
		l.forget("a")
		l.forget("b")
		if n := len(l.sessions); n != 0 {
			t.Errorf("%d sessions kept after their deletion", n)
		}
	})
}
