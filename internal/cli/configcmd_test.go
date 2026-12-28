package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/grpc"

	"github.com/Akkanbe/gotwamp/internal/config"
)

func TestConfigValidate(t *testing.T) {
	h := newHarness(t)
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	good := write("good.yaml", "sender: {defaults: {padding: 1500}}\n")
	bad := write("bad.yaml", "version: 2\nreflector: {ttl: 0}\n")
	broken := write("broken.yaml", "daemon: [\n")
	one := write("one.yaml", "reflector: {ttl: 0}\n")

	code, out, _ := h.run(t.Context(), "config", "validate", "-f", good)
	if code != ExitOK || !strings.Contains(out, "warning: sender.defaults.padding") || !strings.Contains(out, "configuration is valid") {
		t.Errorf("good: %d %q", code, out)
	}
	code, _, errs := h.run(t.Context(), "config", "validate", "-f", bad)
	if code != ExitUsage || !strings.Contains(errs, "error: version:") || !strings.Contains(errs, "error: reflector.ttl:") ||
		!strings.Contains(errs, "(2 problems)") {
		t.Errorf("bad: %d %q", code, errs)
	}
	if code, _, errs := h.run(t.Context(), "config", "validate", "-f", one); code != ExitUsage || !strings.Contains(errs, "(1 problem)") {
		t.Errorf("one problem: %d %q", code, errs)
	}
	code, out, _ = h.run(t.Context(), "config", "validate", "-f", bad, "--json")
	var v validation
	if code != ExitUsage || json.Unmarshal([]byte(out), &v) != nil || v.Valid || len(v.Problems) != 2 {
		t.Errorf("bad --json: %d %q", code, out)
	}
	if code, _, errs := h.run(t.Context(), "config", "validate", "-f", broken); code != ExitUsage || !strings.Contains(errs, "yaml") {
		t.Errorf("broken: %d %q", code, errs)
	}
	if code, _, _ := h.run(t.Context(), "config", "validate", "-f", filepath.Join(dir, "missing.yaml")); code != ExitUsage {
		t.Errorf("missing: %d", code)
	}
}

// TestConfigSchema: the schema needs no gotwampd, is the one the
// documentation holds, and takes one line with jsonl.
func TestConfigSchema(t *testing.T) {
	want, err := os.ReadFile("../../docs/ops/gotwampd.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	schema := func(output string) string {
		t.Helper()
		var out, errs bytes.Buffer
		code := Main(t.Context(), []string{"--output", output, "config", "schema"}, BuildInfo{}, Env{
			Stdout: &out, Stderr: &errs,
			Dial: func(string) (*grpc.ClientConn, error) {
				t.Error("config schema connects to gotwampd")
				return nil, errors.New("no gotwampd")
			},
		})
		if code != ExitOK || errs.Len() > 0 {
			t.Errorf("--output %s: %d, %s", output, code, errs.String())
		}
		return out.String()
	}
	for _, output := range []string{"table", "json"} {
		if got := schema(output); got != string(want) {
			t.Errorf("--output %s: %d octets that differ from the documentation (%d)", output, len(got), len(want))
		}
	}
	if got := schema("jsonl"); strings.Count(got, "\n") != 1 || !json.Valid([]byte(got)) {
		t.Errorf("--output jsonl: %d lines, valid JSON: %v", strings.Count(got, "\n"), json.Valid([]byte(got)))
	}
}

// TestConfigHostileText: the texts of a configuration that a terminal would act
// on are escaped in every output, and read back as they are.
func TestConfigHostileText(t *testing.T) {
	const label = "a\u202eb\u2028c \u2066" + "東京 d: \"e\" \\ #f"
	dir := t.TempDir()
	file := filepath.Join(dir, "x\u009b\u202e.yaml")
	body := `sender: {enabled: true, sessions: [{name: tokyo, target: 192.0.2.1, schedule: {type: periodic, frequency: 60s}, labels: {site: "` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(label+strings.Repeat(" "+label, 5)) + `"}}]}`
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	want, err := config.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	if got := want.Sender.Sessions[0].Labels["site"]; !strings.HasPrefix(got, label) {
		t.Fatalf("the label is %q", got)
	}
	raw := func(r rune) bool { return actsOnTerminal(r) && r != '\n' }
	for _, output := range outputFormats {
		o := gotwamp(t.Context(), nil, nil, "config", "resolve", "-f", file, "--output", output)
		if o.code != ExitOK || strings.ContainsFunc(o.stdout+o.stderr, raw) {
			t.Errorf("resolve %s: exit %d\n%q%q", output, o.code, o.stdout, o.stderr)
		}
		resolved := filepath.Join(dir, "resolved.yaml")
		if err := os.WriteFile(resolved, []byte(o.stdout), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := config.Load(resolved); err != nil || !maps.Equal(got.Sender.Sessions[0].Labels, want.Sender.Sessions[0].Labels) {
			t.Errorf("resolve %s does not read back: %v\n%q", output, err, o.stdout)
		}

		o = gotwamp(t.Context(), nil, nil, "config", "validate", "-f", file, "--output", output)
		if o.code != ExitOK || strings.ContainsFunc(o.stdout+o.stderr, raw) || !strings.Contains(o.stdout, `x\u009b\u202e.yaml`) {
			t.Errorf("validate %s: exit %d\n%q%q", output, o.code, o.stdout, o.stderr)
		}
		if output != "table" {
			var v validation
			if err := json.Unmarshal([]byte(o.stdout), &v); err != nil || v.File != file {
				t.Errorf("validate %s: %v, file %q", output, err, v.File)
			}
		}
	}
}

// TestConfigResolve: the resolved configuration needs no gotwampd, holds the
// defaults and what sessions inherit but no secret, and is valid itself.
func TestConfigResolve(t *testing.T) {
	dir := t.TempDir()
	keys, file := filepath.Join(dir, "keys.pfs"), filepath.Join(dir, "gotwampd.yaml")
	for name, body := range map[string]string{
		keys: "alice 736563726574\n",
		file: `
sender:
  enabled: true
  keys_file: ` + keys + `
  defaults: {dscp: ef, padding: 1500}
  sessions: [{name: tokyo, target: 192.0.2.1, schedule: {type: periodic, frequency: 60s}}]
export:
  otlp: {enabled: true, endpoint: "127.0.0.1:4317", headers: {authorization: hunter2}}
`,
	} {
		if err := os.WriteFile(name, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, output := range outputFormats {
		o := gotwamp(t.Context(), nil, nil, "config", "resolve", "-f", file, "--output", output)
		if o.code != ExitOK || !strings.Contains(o.stderr, "warning: sender.defaults.padding") {
			t.Fatalf("%s: exit %d, %s", output, o.code, o.stderr)
		}
		if all := o.stdout + o.stderr; strings.Contains(all, "hunter2") || strings.Contains(all, "736563726574") || !strings.Contains(all, keys) {
			t.Errorf("%s: a secret, or no %s, in\n%s", output, keys, all)
		}
		if output != "table" {
			var c struct {
				Sender struct{ Sessions []map[string]any }
			}
			if err := json.Unmarshal([]byte(o.stdout), &c); err != nil {
				t.Fatalf("%s: %v", output, err)
			}
			if s := c.Sender.Sessions; len(s) != 1 || s[0]["dscp"] != 46.0 || s[0]["interval"] != "100ms" {
				t.Errorf("%s: sessions %v", output, s)
			}
			if lines := strings.Count(o.stdout, "\n"); (lines == 1) != (output == "jsonl") {
				t.Errorf("%s: %d lines", output, lines)
			}
		}
		// JSON is YAML too: gotwampd would read either.
		resolved := filepath.Join(dir, "resolved.yaml")
		if err := os.WriteFile(resolved, []byte(o.stdout), 0o600); err != nil {
			t.Fatal(err)
		}
		if v := gotwamp(t.Context(), nil, nil, "config", "validate", "-f", resolved); v.code != ExitOK {
			t.Errorf("%s: the output is not valid: %s", output, v.stderr)
		}
	}

	if err := os.WriteFile(file, []byte("reflector: {ttl: 0}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if o := gotwamp(t.Context(), nil, nil, "config", "resolve", "-f", file); o.code != ExitUsage || o.stdout != "" || !strings.Contains(o.stderr, "error: reflector.ttl:") || !strings.Contains(o.stderr, "(1 problem)") {
		t.Errorf("invalid: %+v", o)
	}
	if o := gotwamp(t.Context(), nil, nil, "config", "resolve", "-f", filepath.Join(dir, "none.yaml")); o.code != ExitUsage || o.stdout != "" {
		t.Errorf("missing: %+v", o)
	}
	if _, err := os.Stat(config.DefaultPath); err == nil {
		t.Skip("this host has a configuration of its own")
	}
	if o := gotwamp(t.Context(), nil, nil, "config", "resolve"); o.code != ExitOK || !strings.Contains(o.stderr, "built-in defaults") || !strings.Contains(o.stdout, "test_port_range: 20000-29999") {
		t.Errorf("no file at the default path: %+v", o)
	}
}

// FuzzParseSessionFile: no session file makes the parser panic.
func FuzzParseSessionFile(f *testing.F) {
	f.Add([]byte("name: a\ntarget: x\nmode: light\ndscp: ef\nschedule: {type: continuous, window: 60s}\n"))
	f.Add([]byte("sender_port_range: 1-2\ninterval: 1s\nlabels: {a: b}\n"))
	f.Add([]byte("&a [*a, *a]"))
	f.Fuzz(func(_ *testing.T, b []byte) {
		_, _ = parseSessionFile(b)
	})
}
