//go:build compat

package compat

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"
)

// apiPackets is the number of packets of each ping.
const apiPackets = 10

// testAPI runs the commands of gotwamp of either version against gotwampd of
// either version. Each pair has a daemon of its own and does the same with it,
// so what the daemons have to tell when two monitoring sessions have a result
// is alike too: the metrics, and the records in the JSON Lines file.
//
//declscope:shared // TestCompat runs it
func testAPI(t *testing.T, accepted *acceptedDifferences, base, head version) {
	ref := map[string]outcome{}
	var refMetrics metricSet
	var refRecords map[string]map[string][]byte
	pair := func(cli, d version, isRef bool) {
		t.Run("cli="+cli.name+"/daemon="+d.name, func(t *testing.T) {
			if !isRef {
				t.Parallel()
			}
			keys, _ := daemonKeys(t)
			gotwampd := startDaemon(t, d, daemonConfig{keys: keys, jsonl: true})
			r := caseRun{accepted: accepted, cli: cli, ref: ref, isRef: isRef}
			for _, format := range []string{"table", "json"} {
				before, after := apiCases(t, gotwampd, format)
				for _, c := range before {
					r.check(t, c.name, c)
				}
				sessions := []string{"light-" + format, "full-" + format}
				awaitAPIResults(t, cli, gotwampd, sessions...)
				if format == "json" { // Once: the outputs of the daemon do not depend on it.
					t.Run("metrics", func(t *testing.T) {
						if m := scrapeMetrics(t, gotwampd.metrics); isRef {
							refMetrics = m
						} else {
							compareMetrics(t, accepted, refMetrics, m)
						}
					})
					t.Run("records", func(t *testing.T) {
						records := apiRecords(t, gotwampd.records, sessions...)
						if isRef {
							refRecords = records
							return
						}
						for _, session := range sessions {
							for _, kind := range slices.Sorted(maps.Keys(refRecords[session])) {
								t.Run(session+"/"+kind, func(t *testing.T) {
									compareJSON(t, accepted, "export.jsonl "+kind, refRecords[session][kind], records[session][kind])
								})
							}
						}
					})
				}
				for _, c := range after {
					r.check(t, c.name, c)
				}
			}
		})
	}
	pair(base, base, true)
	pair(base, head, false)
	pair(head, base, false)
	pair(head, head, false)
}

// apiCases lists the commands to run with an output format. Between before and
// after the results of the sessions light-FORMAT and full-FORMAT are awaited.
// They run every minute, so there is one of each when the cases go on.
func apiCases(t *testing.T, d daemon, format string) (before, after []compatCase) {
	t.Helper()
	light, full := "light-"+format, "full-"+format
	// The Full reflector keeps a stopped session for its packet timeout
	// (SPEC §5.7). Keep it visible through both reflector queries even
	// when starting the intervening CLI processes takes over a second.
	file := filepath.Join(t.TempDir(), "session.yaml")
	if err := os.WriteFile(file, []byte(`name: `+full+`
target: 127.0.0.1
mode: full
control_port: `+d.control+`
count: 5
interval: 20ms
timeout: 30s
schedule: {type: periodic, frequency: 60s}
labels: {site: lab}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	session := []string{
		light, "--target", "127.0.0.1", "--light", "--port", d.light, "--count", "5", "--interval", "20ms",
		"--timeout", "1s", "--frequency", "60s", "--label", "site=lab",
	}

	// command is a case of the command that args begins with, a word or two.
	command := func(name, command string, args ...string) compatCase {
		return compatCase{
			name: format + "/" + name, command: command, json: format == "json",
			args: append(args, "--socket", d.socket, "--output", format),
		}
	}
	ping := func(name string, args ...string) compatCase {
		c := command(name, "ping", append([]string{
			"ping", "127.0.0.1", "--count", strconv.Itoa(apiPackets), "--interval", "20ms",
		}, args...)...)
		if c.json {
			c.measures = apiPackets
		}
		return c
	}
	before = []compatCase{
		command("version", "version", "version"),
		command("status", "status", "status"),
		command("capabilities", "capabilities", "capabilities"),
		ping("ping light", "--light", "--port", d.light),
		ping("ping full", "--control-port", d.control),
		ping("ping authenticated", "--control-port", d.control, "--security", "auth", "--key-id", daemonKeyID),
		ping("ping encrypted", "--control-port", d.control, "--security", "encrypted", "--key-id", daemonKeyID),
		command("ping dry run", "ping --dry-run", "ping", "127.0.0.1", "--light", "--dry-run"),
		command("session add", "session add", append([]string{"session", "add"}, session...)...),
		command("session add file", "session add", "session", "add", "-f", file),
	}
	after = []compatCase{
		command("stats light", "stats", "stats", light, "--last", "1"),
		command("stats full", "stats", "stats", full, "--last", "1"),
		command("session list", "session list", "session", "list"),
		command("session show", "session show", "session", "show", light),
		command("reflector status", "reflector status", "reflector", "status"),
		command("reflector sessions", "reflector sessions", "reflector", "sessions"),
		// Each session is between two runs when it is changed, and changed once:
		// that starts a run, and another change would interrupt it.
		command("session stop", "session stop", "session", "stop", full),
		command("session start", "session start", "session", "start", full),
		command("session update", "session update", append([]string{"session", "update"}, session...)...),
		command("session remove light", "session remove", "session", "remove", light),
		command("session remove full", "session remove", "session", "remove", full),
		command("config reload", "config reload", "config", "reload"),
	}
	return before, after
}

// awaitAPIResults waits until each session has the result of a run. Without
// one the cases that follow tell what is missing.
func awaitAPIResults(t *testing.T, cli version, d daemon, sessions ...string) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for _, s := range sessions {
		for {
			var stats struct {
				Summaries []json.RawMessage `json:"summaries"`
			}
			o := cli.run(t, "stats", s, "--last", "1", "--socket", d.socket, "--output", "json")
			if json.Unmarshal(o.stdout, &stats) == nil && len(stats.Summaries) > 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Logf("no result of the session %s: exit status %d\n%s%s", s, o.exit, o.stdout, o.stderr)
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
}

// apiRecords groups JSON Lines by session and type so a Full record
// cannot hide a field missing from a Light record, or vice versa. Wait for
// each summary because gotwampd exports it after storing the result.
func apiRecords(t *testing.T, file string, sessions ...string) map[string]map[string][]byte {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		records := map[string]map[string][]byte{}
		for _, name := range sessions {
			records[name] = map[string][]byte{}
		}
		results := 0
		for line := range bytes.Lines(b[:bytes.LastIndexByte(b, '\n')+1]) {
			var record struct {
				Type    string `json:"type"`
				Session string `json:"session"`
			}
			if err := json.Unmarshal(line, &record); err != nil {
				t.Fatalf("%v in %s", err, line)
			}
			byType := records[record.Session]
			if byType == nil {
				continue
			}
			if record.Type == "run_summary" && len(byType[record.Type]) == 0 {
				results++
			}
			byType[record.Type] = append(byType[record.Type], line...)
		}
		if results == len(sessions) {
			return records
		}
		if time.Now().After(deadline) {
			t.Fatalf("the file has the results of %d sessions, want %d", results, len(sessions))
		}
	}
}
