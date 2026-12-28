package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"gopkg.in/yaml.v3"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/daemon"
)

var updateOutputDoc = flag.Bool("update", false, "record the examples of docs/ops/output.md whose shape differs again")

const outputDocPath = "../../docs/ops/output.md"

// documented is an example block of the document: a marker, a paragraph that
// tells the exit status, and the JSON.
var documented = regexp.MustCompile("(?s)<!-- example: ([a-z-]+) -->\n([^\n]*)\n\n```json\n(.*?)```\n")

// recording is what a command printed, cut down to what the document shows.
type recording struct {
	code int
	docs []*yaml.Node // YAML nodes keep the order of the keys
	// as decodes a document strictly.
	as func([]byte) error
}

// TestOutputDocument runs the commands of docs/ops/output.md against real
// daemons on loopback. The examples must decode into the types they are said
// to be, and have the shape and the exit status of the real output.
//
// After an intended change of the output:
//
//	go test ./internal/cli -run TestOutputDocument -update
func TestOutputDocument(t *testing.T) {
	recorded := recordExamples(t)
	doc, err := os.ReadFile(outputDocPath)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	updated := documented.ReplaceAllStringFunc(string(doc), func(block string) string {
		m := documented.FindStringSubmatch(block)
		name, intro, example := m[1], m[2], m[3]
		r, ok := recorded[name]
		if !ok || seen[name] {
			t.Errorf("%s: a second example of that name, or nothing records it", name)
			return block
		}
		seen[name] = true
		if want := fmt.Sprintf("exit status %d", r.code); !regexp.MustCompile(want + `\b`).MatchString(intro) {
			t.Errorf("%s: %q, but the command ends with %s", name, intro, want)
		}
		live := exampleText(t, r.docs)
		problem := checkExample(r, example, live)
		if problem == nil {
			return block
		}
		if !*updateOutputDoc {
			t.Errorf("%s: %v\nIf the change is intended: go test ./internal/cli -run TestOutputDocument -update", name, problem)
			return block
		}
		return strings.Replace(block, "```json\n"+example, "```json\n"+live, 1)
	})
	for name := range recorded {
		if !seen[name] {
			t.Errorf("%s is recorded, but not in the document", name)
		}
	}
	if *updateOutputDoc && updated != string(doc) {
		if err := os.WriteFile(outputDocPath, []byte(updated), 0o644); err != nil { //nolint:gosec // G306: a document
			t.Fatal(err)
		}
	}
}

// checkExample tells how an example of the document differs from what the
// command printed now.
func checkExample(r recording, example, live string) error {
	want, err := splitDocs(live)
	if err != nil {
		return err
	}
	got, err := splitDocs(example)
	if err != nil {
		return fmt.Errorf("the example is not JSON: %w", err)
	}
	for _, d := range slices.Concat(want, got) {
		if err := r.as(d); err != nil {
			return fmt.Errorf("%w in %s", err, d)
		}
	}
	if g, w := docShapes(got), docShapes(want); g != w {
		return fmt.Errorf("the document has the shape\n%s\nthe command prints\n%s", g, w)
	}
	return nil
}

func splitDocs(s string) ([]json.RawMessage, error) {
	var docs []json.RawMessage
	dec := json.NewDecoder(strings.NewReader(s))
	for {
		var d json.RawMessage
		if err := dec.Decode(&d); errors.Is(err, io.EOF) {
			return docs, nil
		} else if err != nil {
			return nil, err
		}
		docs = append(docs, d)
	}
}

func docShapes(docs []json.RawMessage) string {
	var b strings.Builder
	for _, d := range docs {
		var v any
		_ = json.Unmarshal(d, &v) // it is valid JSON already
		s, _ := json.MarshalIndent(maskedShape("", v), "", " ")
		fmt.Fprintf(&b, "%s\n", s)
	}
	return b.String()
}

var (
	jsonDuration = regexp.MustCompile(`^-?\d+(\.\d+)?s$`)
	jsonTime     = regexp.MustCompile(`^\d{4}-\d\d-\d\dT[\d:.]+Z$`)
	jsonInt64    = regexp.MustCompile(`^-?\d+$`)
	jsonWord     = regexp.MustCompile(`^([a-z_]+|[A-Z][A-Z0-9_]+)$`)
)

// maskedShape is v without what differs between two runs or two machines: it
// keeps names, enum values, words and flags, and the kinds of the other
// values. Of a list it keeps the different shapes of the items.
func maskedShape(key string, v any) any {
	switch v := v.(type) {
	case map[string]any:
		m := make(map[string]any, len(v))
		for k, x := range v {
			m[k] = maskedShape(k, x)
		}
		return m
	case []any:
		items := []string{}
		for _, x := range v {
			s, _ := json.Marshal(maskedShape(key, x))
			items = append(items, string(s))
		}
		slices.Sort(items)
		return slices.Compact(items)
	case float64:
		return "<number>"
	case bool:
		if key == "t1_from_kernel" || key == "tx_timestamps" {
			return "<bool>" // depends on the kernel and the load
		}
		return v
	case string:
		switch {
		case key == "timestamping_mode" || key == "availability":
			return "<enum>" // depends on the kernel
		case jsonDuration.MatchString(v):
			return "<duration>"
		case jsonTime.MatchString(v):
			return "<time>"
		case jsonInt64.MatchString(v):
			return "<int64>"
		case jsonWord.MatchString(v):
			return v
		}
		return "<string>"
	default:
		return v
	}
}

var testDir = regexp.MustCompile(regexp.QuoteMeta(filepath.Clean(os.TempDir())) + `/Test[^/" ]*/\d+`)

// exampleText renders documents for the document.
func exampleText(t *testing.T, docs []*yaml.Node) string {
	t.Helper()
	var out bytes.Buffer
	for _, d := range docs {
		b, err := nodeJSON(d)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Indent(&out, b, "", "  "); err != nil {
			t.Fatal(err)
		}
		out.WriteByte('\n')
	}
	return testDir.ReplaceAllString(out.String(), "/tmp/example")
}

// message decodes strictly into a message of m's type.
func message(m proto.Message) func([]byte) error {
	return func(b []byte) error { return protojson.Unmarshal(b, m.ProtoReflect().New().Interface()) }
}

// structure decodes strictly into a T.
func structure[T any](b []byte) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	return dec.Decode(new(T))
}

func eventList(b []byte) error {
	var r struct {
		Events []json.RawMessage `json:"events"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return err
	}
	for _, e := range r.Events {
		if err := message(&gotwampv1.TestEvent{})(e); err != nil {
			return err
		}
	}
	return nil
}

func capabilityDocument(b []byte) error {
	var r capabilityReport
	if err := structure[capabilityReport](b); err != nil {
		return err
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return err
	}
	return errors.Join(message(&gotwampv1.Capabilities{})(r.Local), message(&gotwampv1.Capabilities{})(r.Daemon.Capabilities))
}

// child is the value of key in a mapping, or the item with that number in a
// list.
func child(n *yaml.Node, key string) *yaml.Node {
	if n.Kind == yaml.SequenceNode {
		if i, err := strconv.Atoi(key); err == nil && i < len(n.Content) {
			return n.Content[i]
		}
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

// at takes the value at a path like "events.0.started".
func at(t *testing.T, path string) func(*yaml.Node) *yaml.Node {
	return func(n *yaml.Node) *yaml.Node {
		t.Helper()
		for key := range strings.SplitSeq(path, ".") {
			if n = child(n, key); n == nil {
				t.Fatalf("no %s in the output", path)
			}
		}
		return n
	}
}

// keep drops all but the given keys of the mapping at path, or at the top
// when path is empty.
func keep(t *testing.T, path string, keys ...string) func(*yaml.Node) *yaml.Node {
	return func(n *yaml.Node) *yaml.Node {
		t.Helper()
		m := n
		if path != "" {
			m = at(t, path)(n)
		}
		var kept []*yaml.Node
		for i := 0; i+1 < len(m.Content); i += 2 {
			if slices.Contains(keys, m.Content[i].Value) {
				kept = append(kept, m.Content[i], m.Content[i+1])
			}
		}
		m.Content = kept
		return n
	}
}

// firstItems shortens every list to its first item.
func firstItems(n *yaml.Node) *yaml.Node {
	if n.Kind == yaml.SequenceNode && len(n.Content) > 1 {
		n.Content = n.Content[:1]
	}
	for _, c := range n.Content {
		firstItems(c)
	}
	return n
}

// firstWrite ends a command that would go on once it has printed something.
type firstWrite struct {
	bytes.Buffer
	done func()
}

func (w *firstWrite) Write(p []byte) (int, error) {
	w.done()
	return w.Buffer.Write(p)
}

// recordExamples runs every command that the document shows. The tests are
// short, so the numbers of the examples are.
func recordExamples(t *testing.T) map[string]recording {
	recorded := map[string]recording{}
	// record runs a command and keeps what the cuts leave of each document.
	record := func(name string, as func([]byte) error, args []string, cuts ...func(*yaml.Node) *yaml.Node) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		var stdout io.Writer
		var out, errb bytes.Buffer
		stdout = &out
		var first *firstWrite
		if args[0] == "watch" {
			first = &firstWrite{done: cancel}
			stdout = first
		}
		code := Main(ctx, args, BuildInfo{Version: "v0.9.0", Commit: "5d15731"}, Env{
			Stdout: stdout, Stderr: &errb, Getenv: func(string) string { return "" },
		})
		text := out.String()
		if first != nil {
			text = first.String()
		}
		raw, err := splitDocs(text)
		if err != nil || len(raw) == 0 {
			t.Fatalf("%q: exit %d, %v in %q\n%s", args, code, err, text, errb.String())
		}
		r := recording{code: code, as: as}
		for _, d := range raw {
			var n yaml.Node
			if err := yaml.Unmarshal(d, &n); err != nil {
				t.Fatal(err)
			}
			node := n.Content[0]
			for _, cut := range cuts {
				if node = cut(node); node == nil {
					break
				}
			}
			if node != nil {
				r.docs = append(r.docs, node)
			}
		}
		recorded[name] = r
	}
	// run runs a command that is not in the document.
	run := func(args ...string) {
		t.Helper()
		if o := gotwamp(t.Context(), nil, nil, args...); o.code != ExitOK {
			t.Fatalf("%q: exit %d %s", args, o.code, o.stderr)
		}
	}
	event, negotiation := message(&gotwampv1.TestEvent{}), message(&gotwampv1.Negotiation{})

	version := daemon.Options{Version: "v0.9.0", Commit: "5d15731"}
	synced := func(c *config.Config) {
		c.Daemon.Clock.Sync, c.Daemon.Clock.MaxError = "synced", 100*time.Microsecond
	}
	p := startPeerAs(t, version, func(c *config.Config) {
		synced(c)
		c.Reflector.Light.DSCPECNMonitoring = true
	})
	other := startPeerAs(t, version, func(c *config.Config) { // no extensions, defaults of its own
		synced(c)
		c.Reflector.Control.Extensions = []string{}
		c.Sender.Defaults.TTL = 64
		c.Reflector.Light.STAMP = true
	})
	socket, control, light := []string{"--socket", p.socket}, fmt.Sprint(p.control.Port()), fmt.Sprint(p.light.Port())
	short := []string{"-c", "2", "-i", "10ms", "-L", "1s", "127.0.0.1"}
	command := func(args ...[]string) []string { return slices.Concat(args...) }

	record("version", structure[map[string]string], []string{"version", "--json"})

	ping := command([]string{"ping", "--json"}, socket, short)
	record("ping", eventList, command(ping, []string{"-p", control}), func(n *yaml.Node) *yaml.Node {
		events := child(n, "events")
		if len(events.Content) != 4 {
			t.Fatalf("%d events", len(events.Content))
		}
		events.Content = slices.Delete(events.Content, 2, 3)
		return n
	})
	record("ping-lost", event, command([]string{"ping", "--output", "jsonl", "--light", "-r", fmt.Sprint(oddLoss(t, p.light).Port())}, socket, short),
		func(n *yaml.Node) *yaml.Node {
			if child(n, "lost") == nil {
				return nil
			}
			return n
		})
	record("ping-no-reply", message(&gotwampv1.DelayStats{}), command(ping, []string{"-q", "--light", "-r", fmt.Sprint(silent(t).Port()), "-L", "100ms"}),
		at(t, "events.1.summary.rtt"))
	record("ping-thresholds", message(&gotwampv1.ThresholdVerdict{}),
		command(ping, []string{"-p", control, "--fail-on", "loss>1%,rtt.max>1ns,fwd_delay.p95>5ms", "--accuracy-budget", "1ns"}), at(t, "events.3.summary.thresholds"))
	large := lossy(t, p.light, func(b []byte) bool { return len(b) > 1000 })
	kept := []string{"sent", "received", "lost", "loss_ratio", "rtt", "thresholds"}
	record("ping-comparison", event, command([]string{
		"ping", "--output", "jsonl", "-q", "--light", "-r", fmt.Sprint(large.Port()), "--compare", "padding=0,1400", "--fail-on", "loss>1%,rtt.p95>baseline+5ms",
	}, socket, short, []string{"-c", "6", "-L", "300ms"}), func(n *yaml.Node) *yaml.Node {
		if child(n, "comparison") == nil {
			return nil
		}
		keep(t, "comparison", "rows", "sent", "received", "lost", "aborted", "outcome", "control_connections", "control_separate")(n)
		keep(t, "comparison.rows.0.summary", kept...)(n)
		return keep(t, "comparison.rows.1.summary", kept...)(n)
	})
	noExtensions := []string{"-p", fmt.Sprint(other.control.Port())}
	record("ping-fallback", negotiation, command(ping, noExtensions, []string{"--isc", "--symmetrical"}), at(t, "events.0.started.negotiation"))
	record("ping-required", eventList, command(ping, noExtensions, []string{"--require-extension", "symmetrical_size"}))
	record("ping-light", negotiation, command(ping, []string{"--light", "-r", light, "--dscp-ecn"}), at(t, "events.0.started.negotiation"))
	record("ping-stamp", message(&gotwampv1.StampSummary{}), command(ping, []string{"-q", "--light", "-r", fmt.Sprint(other.light.Port())}, []string{
		"--stamp", "--ssid", "7", "--stamp-tlv", "location,timestamp_information,class_of_service,direct_measurement,follow_up_telemetry",
	}), at(t, "events.1.summary.stamp"))
	record("ping-refused", eventList, command(ping, []string{"-p", refused(t)}))
	record("ping-dry-run", message(&gotwampv1.ResolveTestResponse{}),
		[]string{"ping", "--json", "--socket", other.socket, "--dry-run", "--require-extension", "symmetrical_size", "-c", "5", "192.0.2.10"},
		keep(t, "", "sources"))

	// A session with results, one without, and one that fails.
	session := func(name string, args ...string) {
		t.Helper()
		run(command([]string{"session", "add", name, "--target", "127.0.0.1", "-i", "10ms", "-L", "100ms"}, args, socket)...)
	}
	session("tokyo", "-p", control, "-c", "2", "--frequency", "1h", "--jitter", "0s")
	session("osaka", "-p", refused(t), "-c", "2", "--frequency", "2s", "--jitter", "0s")
	waitForSession(t, p.socket, "tokyo", func(s *gotwampv1.Session) bool { return s.GetLastSummary() != nil })
	waitForSession(t, p.socket, "osaka", func(s *gotwampv1.Session) bool { return s.GetLastError() != nil })
	record("session-show", message(&gotwampv1.Session{}), command([]string{"session", "show", "--json", "osaka"}, socket))
	record("stats", message(&gotwampv1.GetSessionStatsResponse{}), command([]string{"stats", "--json", "tokyo"}, socket),
		keep(t, "summaries.0", "session", "run_id", "started_at", "ended_at", "sent", "received", "lost", "loss_ratio", "kind"))
	record("watch", event, command([]string{"watch", "--json", "osaka"}, socket))
	record("session-remove", message(&gotwampv1.DeleteSessionResponse{}), command([]string{"session", "remove", "--json", "osaka"}, socket))
	run(command([]string{"session", "remove", "tokyo"}, socket)...)

	// A continuous session keeps a session of the reflector open.
	session("tokyo", "-p", control, "--continuous", "--window", "1h")
	waitForSession(t, p.socket, "tokyo", func(s *gotwampv1.Session) bool { return s.GetRunning() })
	waitForReflector(t, p.socket)
	record("session-list", message(&gotwampv1.ListSessionsResponse{}), command([]string{"session", "list", "--json"}, socket),
		keep(t, "sessions.0.spec.spec", "target"))
	record("status", message(&gotwampv1.GetStatusResponse{}), command([]string{"status", "--json"}, socket))
	record("reflector-status", message(&gotwampv1.GetReflectorStatusResponse{}), command([]string{"reflector", "status", "--json"}, socket), firstItems)
	record("reflector-sessions", message(&gotwampv1.ListReflectorSessionsResponse{}), command([]string{"reflector", "sessions", "--json"}, socket), firstItems)
	record("capabilities", capabilityDocument, command([]string{"capabilities", "--json"}, socket), firstItems)
	record("capabilities-daemon-unknown", structure[daemonReport],
		[]string{"capabilities", "--json", "--socket", filepath.Join(t.TempDir(), "gotwampd.sock")}, at(t, "daemon"))

	record("profile-list", structure[profileList], []string{"profile", "list", "--json"}, func(n *yaml.Node) *yaml.Node {
		// The first of them is not the one of the other example.
		child(n, "profiles").Content = slices.DeleteFunc(child(n, "profiles").Content, func(p *yaml.Node) bool { return child(p, "name").Value != "twamp-light" })
		return n
	})
	record("profile-show", structure[profileDetails], []string{"profile", "show", "--json", "twamp-light"}, firstItems)

	recordConfigExamples(t, record)
	return recorded
}

// recordConfigExamples records the commands that need a configuration file.
func recordConfigExamples(t *testing.T, record func(string, func([]byte) error, []string, ...func(*yaml.Node) *yaml.Node)) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "gotwampd.yaml")
	write := func(format string, args ...any) {
		t.Helper()
		if err := os.WriteFile(file, fmt.Appendf(nil, format, args...), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const body = `
daemon: {api: {socket: %s, socket_group: ""}, metrics: {listen: ""}}
reflector: {control: {listen: ["127.0.0.1:0"]}, light: {listeners: [{listen: "127.0.0.1:0"}]}}
sender:
  enabled: true
  sessions:
    - {name: tokyo, target: 192.0.2.10, schedule: {type: periodic, frequency: 60s, jitter: 30s}}
`
	p := startPeerAs(t, daemon.Options{ConfigPath: file}, func(c *config.Config) {
		write(body, c.Daemon.API.Socket)
		loaded, err := config.Load(file)
		if err != nil {
			t.Fatal(err)
		}
		*c = *loaded
	})
	write(body+"    - {name: osaka, target: 192.0.2.11, schedule: {type: periodic, frequency: 60s, jitter: 30s}}\n", p.socket)
	record("config-reload", message(&gotwampv1.ReloadConfigResponse{}), []string{"config", "reload", "--json", "--socket", p.socket})
	record("config-valid", structure[validation], []string{"config", "validate", "--json", "-f", file})
	record("config-resolve", structure[map[string]any], []string{"config", "resolve", "--json", "-f", file}, at(t, "sender.sessions.0"))
	write("reflector: {ttl: 0}\n")
	record("config-invalid", structure[validation], []string{"config", "validate", "--json", "-f", file})
}

func waitForSession(t *testing.T, socket, name string, done func(*gotwampv1.Session) bool) {
	t.Helper()
	waitForOutput(t, &gotwampv1.Session{}, done, "session", "show", name, "--json", "--socket", socket)
}

func waitForReflector(t *testing.T, socket string) {
	t.Helper()
	waitForOutput(t, &gotwampv1.ListReflectorSessionsResponse{}, func(r *gotwampv1.ListReflectorSessionsResponse) bool {
		for _, s := range r.GetFullSessions() {
			if s.GetState() == gotwampv1.FullSessionState_FULL_SESSION_STATE_ACTIVE && s.GetLastReceivedAt() != nil {
				return len(r.GetFullSessions()) == 1 && len(r.GetLightFlows()) > 0
			}
		}
		return false
	}, "reflector", "sessions", "--json", "--socket", socket)
}

// waitForOutput repeats a command until what it prints satisfies done.
func waitForOutput[M proto.Message](t *testing.T, m M, done func(M) bool, args ...string) {
	t.Helper()
	var o outcome
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		o = gotwamp(t.Context(), nil, nil, args...)
		if o.code != ExitOK {
			break
		}
		if err := protojson.Unmarshal([]byte(o.stdout), m); err != nil {
			t.Fatal(err)
		}
		if done(m) {
			return
		}
	}
	t.Fatalf("%q: exit %d\n%s%s", args, o.code, o.stdout, o.stderr)
}

// TestOutputDocumentCommands: the table of commands has every command, and
// every message that the document names exists.
func TestOutputDocumentCommands(t *testing.T) {
	doc, err := os.ReadFile(outputDocPath)
	if err != nil {
		t.Fatal(err)
	}
	var rows, commands []string
	for _, m := range regexp.MustCompile("(?m)^\\| `(gotwamp [a-z -]+)` \\|").FindAllSubmatch(doc, -1) {
		rows = append(rows, string(m[1]))
	}
	var report capabilityReport
	o := gotwamp(t.Context(), nil, nil, "capabilities", "--json", "--socket", filepath.Join(t.TempDir(), "none.sock"))
	if err := json.Unmarshal([]byte(o.stdout), &report); err != nil {
		t.Fatal(err)
	}
	for _, c := range report.Commands {
		commands = append(commands, c.Command)
	}
	slices.Sort(rows)
	slices.Sort(commands)
	if !slices.Equal(rows, commands) {
		t.Errorf("the table under Commands has\n%q\ngotwamp has\n%q", rows, commands)
	}
	for _, m := range regexp.MustCompile(`\bgotwamp\.v1\.[A-Z]\w+`).FindAll(doc, -1) {
		if _, err := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName(m)); err != nil {
			t.Errorf("%s: %v", m, err)
		}
	}
}

// alwaysPresent are the message fields that gotwampd and gotwamp set in every
// output, though the API allows them to be absent.
var alwaysPresent = []string{
	"RunStarted.spec", "RunStarted.local", "RunStarted.remote", "RunStarted.started_at",
	"PacketResult.t1", "PacketResult.t2", "PacketResult.t3", "PacketResult.t4", "PacketResult.sender_errest", "PacketResult.reflector_errest",
	"PacketLost.t1",
	"RunSummary.spec", "RunSummary.local", "RunSummary.remote", "RunSummary.started_at", "RunSummary.ended_at",
	"RunSummary.rtt", "RunSummary.fwd_delay", "RunSummary.rev_delay", "RunSummary.reflector_delay", "RunSummary.jitter", "RunSummary.hops", "RunSummary.clock",
	"ResultQuality.loss", "ResultQuality.loss_split", "ResultQuality.dup", "ResultQuality.reordered",
	"ResultQuality.rtt", "ResultQuality.fwd_delay", "ResultQuality.rev_delay", "ResultQuality.reflector_delay",
	"ResultQuality.ipdv_rtt", "ResultQuality.ipdv_fwd", "ResultQuality.ipdv_rev", "ResultQuality.rtt_variation", "ResultQuality.one_way",
	"ClockInfo.max_clock_error",
	"Session.spec", "SessionSpec.spec", "SessionSpec.schedule",
	"GetStatusResponse.started_at", "GetStatusResponse.uptime", "GetStatusResponse.clock", "GetStatusResponse.store", "ClockStatus.max_error",
	"DelegationStatus.max_duration", "DelegationStatus.budget_period",
	"FullReflectorSession.control_peer", "FullReflectorSession.sender", "FullReflectorSession.reflector", "FullReflectorSession.timeout", "FullReflectorSession.accepted_at",
	"LightFlow.source", "LightFlow.destination", "LightFlow.first_received_at", "LightFlow.last_received_at",
	"ResolveTestResponse.spec", "ComparisonSummary.spec", "Capabilities.stamp",
}

// TestOutputDocumentAbsentFields: the document tells for every field that can
// be absent when it is.
func TestOutputDocumentAbsentFields(t *testing.T) {
	doc, err := os.ReadFile(outputDocPath)
	if err != nil {
		t.Fatal(err)
	}
	_, table, _ := strings.Cut(string(doc), "\n## Fields that can be absent\n")
	listed := slices.Clone(alwaysPresent)
	for _, row := range regexp.MustCompile("(?m)^\\| `(\\w+)` \\| ([^|]+) \\|").FindAllStringSubmatch(table, -1) {
		for _, f := range regexp.MustCompile("`(\\w+)`").FindAllStringSubmatch(row[2], -1) {
			listed = append(listed, row[1]+"."+f[1])
		}
	}
	var optional []string
	seen := map[protoreflect.FullName]bool{}
	var walk func(protoreflect.MessageDescriptor)
	walk = func(m protoreflect.MessageDescriptor) {
		// A spec in the output has every field: maskedShape compares them.
		if seen[m.FullName()] || m.Name() == "TestSpec" || !strings.HasPrefix(string(m.FullName()), "gotwamp.v1.") {
			return
		}
		seen[m.FullName()] = true
		for i := range m.Fields().Len() {
			f := m.Fields().Get(i)
			if o := f.ContainingOneof(); f.HasPresence() && (o == nil || o.IsSynthetic()) {
				optional = append(optional, string(m.Name()+"."+f.Name()))
			}
			if f.Message() != nil {
				walk(f.Message())
			}
		}
	}
	for _, m := range []proto.Message{
		&gotwampv1.TestEvent{}, &gotwampv1.ResolveTestResponse{}, &gotwampv1.ListSessionsResponse{}, &gotwampv1.GetSessionStatsResponse{},
		&gotwampv1.GetStatusResponse{}, &gotwampv1.GetReflectorStatusResponse{}, &gotwampv1.ListReflectorSessionsResponse{},
		&gotwampv1.ReloadConfigResponse{}, &gotwampv1.Capabilities{},
	} {
		walk(m.ProtoReflect().Descriptor())
	}
	slices.Sort(listed)
	slices.Sort(optional)
	for _, f := range optional {
		if !slices.Contains(listed, f) {
			t.Errorf("%s can be absent, and neither the document tells when nor alwaysPresent has it", f)
		}
	}
	for i, f := range listed {
		if !slices.Contains(optional, f) || i > 0 && listed[i-1] == f {
			t.Errorf("%s is listed twice, or is no optional field of the output", f)
		}
	}
}
