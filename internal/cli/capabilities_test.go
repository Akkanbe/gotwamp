package cli

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// report runs capabilities --json and decodes its two Capabilities messages.
func report(t *testing.T, args ...string) (r capabilityReport, local, daemon *gotwampv1.Capabilities) {
	t.Helper()
	o := gotwamp(t.Context(), nil, nil, append([]string{"capabilities", "--json"}, args...)...)
	if o.code != ExitOK || o.stderr != "" {
		t.Fatalf("exit %d: %s", o.code, o.stderr)
	}
	if err := json.Unmarshal([]byte(o.stdout), &r); err != nil {
		t.Fatalf("%v in %s", err, o.stdout)
	}
	local = &gotwampv1.Capabilities{}
	if err := protojson.Unmarshal(r.Local, local); err != nil {
		t.Fatal(err)
	}
	if r.Daemon.Capabilities != nil {
		daemon = &gotwampv1.Capabilities{}
		if err := protojson.Unmarshal(r.Daemon.Capabilities, daemon); err != nil {
			t.Fatal(err)
		}
	}
	return r, local, daemon
}

// TestCapabilitiesWithoutDaemon: the local part needs no gotwampd, whose part
// is then not known.
func TestCapabilitiesWithoutDaemon(t *testing.T) {
	none := filepath.Join(t.TempDir(), "none.sock")
	r, local, daemon := report(t, "--socket", none)
	if len(local.GetRoles()) != 2 || len(local.GetStores())+len(local.GetExporters()) != 0 {
		t.Errorf("local %v", local)
	}
	for _, m := range local.GetTimestamping() {
		if m.GetMode() == gotwampv1.TimestampingMode_TIMESTAMPING_MODE_HARDWARE && m.GetAvailability() != gotwampv1.Availability_AVAILABILITY_UNAVAILABLE {
			t.Errorf("%v, but --direct refuses it", m)
		}
	}
	if daemon != nil || r.Daemon.State != "not_known" || !strings.Contains(r.Daemon.Error, "cannot connect to gotwampd at "+none) {
		t.Errorf("gotwampd %+v", r.Daemon)
	}
	if r.Peers.State != "not_known" {
		t.Errorf("peers %+v", r.Peers)
	}
	o := gotwamp(t.Context(), nil, nil, "capabilities", "--socket", none)
	if o.code != ExitOK || !strings.Contains(o.stdout, "not known     cannot connect to gotwampd") {
		t.Errorf("table: exit %d\n%s%s", o.code, o.stdout, o.stderr)
	}
}

// TestCapabilitiesOfDaemon: a gotwampd that answers adds its part; an older
// one that does not know the RPC leaves it unknown; wrong flags are an error.
func TestCapabilitiesOfDaemon(t *testing.T) {
	p := startPeer(t, nil)
	r, _, daemon := report(t, "--socket", p.socket)
	if r.Daemon.State != "known" || r.Daemon.Error != "" || len(daemon.GetRoles()) != 4 || len(daemon.GetStores()) != 2 {
		t.Errorf("gotwampd %+v %v", r.Daemon, daemon)
	}
	o := gotwamp(t.Context(), nil, nil, "capabilities", "--socket", p.socket)
	for _, want := range []string{"server (full), session_reflector (full, light)", "stores        memory, sqlite (off)", "exporters     prometheus (off), jsonl (off), otlp (off)"} {
		if !strings.Contains(o.stdout, want) {
			t.Errorf("no %q in\n%s", want, o.stdout)
		}
	}

	code, out, _ := newHarness(t).run(t.Context(), "capabilities")
	if code != ExitOK || !strings.Contains(out, "too old") {
		t.Errorf("older gotwampd: exit %d\n%s", code, out)
	}
	if o := gotwamp(t.Context(), nil, nil, "capabilities", "--server", "h:1"); o.code != ExitUsage {
		t.Errorf("--server without certificates: exit %d", o.code)
	}
}

// TestCapabilitiesLists: the commands, the formats and the exit statuses are
// those of the program and of the specification.
func TestCapabilitiesLists(t *testing.T) {
	r, _, _ := report(t, "--socket", filepath.Join(t.TempDir(), "none.sock"))
	var commands []string
	for _, c := range r.Commands {
		commands = append(commands, c.Command)
		if c.Summary == "" {
			t.Errorf("%s has no summary", c.Command)
		}
		if o := gotwamp(t.Context(), nil, nil, append(strings.Fields(c.Command)[1:], "--help")...); o.code != ExitOK || !strings.Contains(o.stdout, "Usage:\n  "+c.Command) {
			t.Errorf("%s --help: exit %d", c.Command, o.code)
		}
	}
	for _, want := range []string{"gotwamp ping", "gotwamp session list", "gotwamp capabilities", "gotwamp config resolve", "gotwamp profile list", "gotwamp profile show"} {
		if !slices.Contains(commands, want) {
			t.Errorf("no %q among %q", want, commands)
		}
	}
	if !slices.Contains(r.Profiles, "perfsonar") {
		t.Errorf("profiles %v", r.Profiles)
	}
	for _, f := range r.OutputFormats {
		if o := gotwamp(t.Context(), nil, nil, "version", "--output", f); o.code != ExitOK {
			t.Errorf("--output %s: exit %d", f, o.code)
		}
	}

	// Every Exit constant is listed, and SPEC §10.4 has the same codes.
	file, err := parser.ParseFile(token.NewFileSet(), "cli.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	constants := 0
	ast.Inspect(file, func(n ast.Node) bool {
		if v, ok := n.(*ast.ValueSpec); ok && strings.HasPrefix(v.Names[0].Name, "Exit") {
			constants++
		}
		return true
	})
	spec, err := os.ReadFile("../../docs/SPEC.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, _ := strings.Cut(string(spec), "### 10.4 Exit Codes")
	section, _, _ = strings.Cut(section, "\n### ")
	var documented, listed []string
	for _, m := range regexp.MustCompile(`(?m)^\| (\d+) \|`).FindAllStringSubmatch(section, -1) {
		documented = append(documented, m[1])
	}
	for _, s := range exitStatuses {
		listed = append(listed, fmt.Sprint(s.Code))
		if s.Code == ExitUnavailable && !strings.Contains(s.Meaning, "stopped during a watch") {
			t.Errorf("%d is %q, without the watch of SPEC §10.4", s.Code, s.Meaning)
		}
	}
	if constants != len(listed) || !slices.Equal(documented, listed) {
		t.Errorf("exit statuses %v, %d constants, SPEC §10.4 has %v", listed, constants, documented)
	}
}
