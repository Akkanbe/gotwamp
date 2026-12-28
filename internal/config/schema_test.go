package config

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var updateSchema = flag.Bool("update", false, "rewrite docs/ops/gotwampd.schema.json")

// TestSchemaIsCurrent: the copy of the schema in the documentation is the one
// the program generates.
func TestSchemaIsCurrent(t *testing.T) {
	const path = "../../docs/ops/gotwampd.schema.json"
	want, err := Schema()
	if err != nil {
		t.Fatal(err)
	}
	if *updateSchema {
		if err := os.WriteFile(path, want, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s is stale; run: go test ./internal/config -run TestSchemaIsCurrent -update", path)
	}
}

// TestSchemaRules: each kind of rule reaches the schema. The messages of
// Validate are where they come from: one that is worded in another way would
// drop its rule from the schema.
func TestSchemaRules(t *testing.T) {
	root, err := generatedSchema()
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ path, keyword, want string }{
		{"version", "enum", `[1]`},
		{"daemon.log.level", "enum", `["debug","info","warn","error"]`},
		{"daemon.log.level", "default", `"info"`},
		{"daemon.api.socket", "pattern", `"^/"`},
		{"daemon.api.socket", "maxLength", `107`},
		{"daemon.api.tcp.ca", "pattern", `"^(?:/|$)"`},
		{"daemon.api.tcp.listen", "description", `"Must be an IP address and port, or empty."`},
		{"daemon.api.tcp.allowed_names[]", "minLength", `1`},
		{"daemon.clock.userspace_error", "default", `"50us"`},
		{"daemon.clock.max_error", "description", `"A duration such as 100ms, 2s or 15m. Must not be negative."`},
		{"daemon.limits.max_sessions", "minimum", `1`},
		{"daemon.limits.max_sessions", "maximum", `100000`},
		{"sender.read_buffer", "description", `"A number of bytes with an optional unit, such as 100MiB. Must be 0 (the default, 1MiB) or 4KiB-512MiB."`},
		{"sender.defaults.interval", "description", `"A duration such as 100ms, 2s or 15m. At least 1ms. At most 1h."`},
		{"sender.defaults.interval", "default", `"100ms"`},
		{"sender.defaults.padding", "maximum", `9000`},
		{"sender.defaults.padding", "default", `null`}, // depends on the security mode
		{"sender.defaults.key_id", "maxLength", `80`},
		{"sender.defaults.control_port", "default", `862`},
		{"sender.sessions[]", "required", `["name","target","schedule"]`},
		{"sender.sessions[].name", "pattern", `"^[a-z0-9][a-z0-9_-]{0,62}$"`},
		{"sender.sessions[].ipv", "enum", `["auto","4","6","",4,6]`}, // empty is auto
		{"sender.sessions[].labels", "maxProperties", `8`},
		{"sender.sessions[].labels", "propertyNames", `{"pattern":"^[a-zA-Z_][a-zA-Z0-9_]*$"}`},
		{"sender.sessions[].interval", "default", `null`}, // inherited
		{"sender.sessions[].ttl", "description", `"Inherited from sender.defaults when left out."`},
		{"sender.sessions[].schedule.window", "description", `"A duration such as 100ms, 2s or 15m. Must be positive. At most 24h."`},
		{"reflector.control.setup_timeout", "description", `"A duration such as 100ms, 2s or 15m. At least 1s. At most 1h."`},
		{"reflector.control.pbkdf2_count", "description", `"Must be a power of 2."`},
		{"reflector.control.listen", "uniqueItems", `true`},
		{"reflector.control.listen", "default", `["0.0.0.0:862","[::]:862"]`},
		{"reflector.control.extensions", "uniqueItems", `true`},
		{"reflector.light.listeners", "default", `[{"interface":"","listen":"0.0.0.0:862"},{"interface":"","listen":"[::]:862"}]`},
		{"reflector.light.listeners[]", "required", `["listen"]`},
		{"export.jsonl.rotate.max_size", "default", `"100MiB"`},
		{"export.otlp.url_path", "description", `"Must begin with /."`},
		{"export.otlp.endpoint", "description", `"Must be host:port. Required when export.otlp.enabled is true."`},
	} {
		n := root
		for part := range strings.SplitSeq(tt.path, ".") {
			name, list := strings.CutSuffix(part, "[]")
			n, _ = n["properties"].(map[string]any)[name].(map[string]any)
			if list {
				n, _ = n["items"].(map[string]any)
			}
			if n == nil {
				t.Fatalf("%s: not in the schema", tt.path)
			}
		}
		if got, err := json.Marshal(n[tt.keyword]); err != nil || string(got) != tt.want {
			t.Errorf("%s: %s is %s, want %s", tt.path, tt.keyword, got, tt.want)
		}
	}
}

// TestSchemaDefaults: the defaults of the schema, written out as a file, are
// valid and give the default configuration.
func TestSchemaDefaults(t *testing.T) {
	doc := schemaValue(reflect.ValueOf(Default()).Elem()).(map[string]any)
	delete(doc["sender"].(map[string]any)["defaults"].(map[string]any), "padding")
	b, err := yaml.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if bad := schemaViolations(t, string(b)); len(bad) > 0 {
		t.Errorf("the schema refuses its defaults:\n%s", strings.Join(bad, "\n"))
	}
	c, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	again := schemaValue(reflect.ValueOf(c).Elem()).(map[string]any)
	delete(again["sender"].(map[string]any)["defaults"].(map[string]any), "padding")
	if !reflect.DeepEqual(again, doc) {
		t.Errorf("the defaults of the schema are read as %v, want %v", again, doc)
	}
}

// TestSchemaExamples: the configuration files of the tree fit the schema.
func TestSchemaExamples(t *testing.T) {
	var files []string
	for _, pattern := range []string{
		"deploy/config/*.yaml", "deploy/docker/*.yaml", "deploy/staging/config/*.yaml", "deploy/containerlab/configs/gotwampd*.yaml",
	} {
		found, err := filepath.Glob(filepath.Join("../..", pattern))
		if err != nil || len(found) == 0 {
			t.Fatalf("no file matches %s (%v)", pattern, err)
		}
		files = append(files, found...)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if bad := schemaViolations(t, string(b)); len(bad) > 0 {
			t.Errorf("%s:\n%s", f, strings.Join(bad, "\n"))
		}
		if _, err := Parse(b); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
}

// TestSchemaAgreesWithParse: the schema and Parse give the same answer about
// a document, except where the comment of Schema says they differ.
func TestSchemaAgreesWithParse(t *testing.T) {
	const session = "sender: {enabled: true, sessions: [{name: a, target: h, schedule: {frequency: 1m}, "
	for _, tt := range []struct {
		doc           string
		schema, parse bool // whether each accepts it
	}{
		// Both accept.
		{"", true, true},
		{"version: 1", true, true},
		{"daemon:\nsender:\n  sessions:\n", true, true},
		{"daemon: {api: {socket_mode: 0660, socket_group: 1000}}", true, true},
		{"daemon: {metrics: {listen: '', rtt_buckets: [1ms, 1.5s]}}", true, true},
		{"sender: {defaults: {dscp: EF, control_dscp: 46, padding: 0, interval: 1h}}", true, true},
		{session + "ipv: 4, labels: {site: 12, active: true}, key_id: 7}]}", true, true},
		{session + "ipv: '6', extensions: [symmetrical_size], sender_port_range: 5000}]}", true, true},
		{"sender: {enabled: true, sessions: [{name: 2024, target: h, schedule: {frequency: 1m}}]}", true, true},
		{"reflector: {read_buffer: 4 MiB, control: {acl: [192.0.2.0/24], extensions: []}}", true, true},
		{"store: {backend: sqlite, sqlite: {max_size: 0, retention: 0s}}", true, true},

		// Both refuse: unknown keys.
		{"sendr: {}", false, false},
		{"sender: {default: {}}", false, false},
		{session + "intervall: 1s}]}", false, false},
		{"reflector: {light: {listeners: [{address: '0.0.0.0:862'}]}}", false, false},
		// Wrong types.
		{"sender: []", false, false},
		{"sender: {enabled: 1}", false, false},
		{"sender: {defaults: {count: many}}", false, false},
		{"sender: {defaults: {count: '100'}}", false, false},
		{"sender: {defaults: {interval: 100}}", false, false},
		{"sender: {defaults: {interval: 0}}", false, false},
		{"sender: {defaults: {interval: 100 ms}}", false, false},
		{"sender: {defaults: {mode: [full]}}", false, false},
		{"daemon: {api: {socket: {path: /x}}}", false, false},
		{"reflector: {control: {acl: 192.0.2.0/24}}", false, false},
		{"reflector: {read_buffer: 4MB/s}", false, false},
		{session + "labels: [a]}]}", false, false},
		{"sender: {enabled: true, sessions: [null]}", false, false},
		// Values out of an enumeration, a range or a pattern.
		{"version: 2", false, false},
		{"sender: {defaults: {mode: fast}}", false, false},
		{"sender: {defaults: {dscp: 64}}", false, false},
		{"sender: {defaults: {dscp: af44}}", false, false},
		{"sender: {defaults: {ttl: 0}}", false, false},
		{"sender: {defaults: {end_delay: -1s}}", false, false},
		{"sender: {defaults: {extensions: [dscp_ecn_monitoring]}}", false, false},
		{"reflector: {control: {extensions: [reflect_octets, reflect_octets]}}", false, false},
		{"reflector: {control: {max_connections: 0}}", false, false},
		{"daemon: {api: {socket: gotwampd.sock}}", false, false},
		{session + "ipv: 5}]}", false, false},
		{session + "labels: {a-b: c}}]}", false, false},
		{"sender: {enabled: true, sessions: [{name: A, target: h, schedule: {frequency: 1m}}]}", false, false},
		// Keys that are missing.
		{"sender: {enabled: true, sessions: [{name: a, schedule: {frequency: 1m}}]}", false, false},
		{"sender: {enabled: true, sessions: [{name: a, target: h}]}", false, false},

		// Only Parse refuses: rules between keys, and values that the
		// schema describes in words.
		{"reflector: {enabled: false}", true, false},
		{"sender: {defaults: {interval: 1h30m}}", true, false}, // over the 1h of the description
		{session + "ssid: 1}]}", true, false},
		{"sender: {enabled: true, sessions: [{name: a, target: h, schedule: {frequency: 1s}}]}", true, false},
		{"reflector: {control: {pbkdf2_count: 1025}}", true, false},
		{"reflector: {control: {listen: [localhost]}}", true, false},
		{session + "labels: {mode: x}}]}", true, false},

		// Only the schema refuses: keys that Parse does not look at, and
		// forms the reference does not describe.
		{"export: {otlp: {enabled: false, protocol: smtp}}", false, true},
		{"sender: {enabled: true, sessions: [{name: a, target: h, count: 0, schedule: {type: continuous, window: 1m}}]}", false, true},
		{"sender: {enabled: yes}", false, true},
		{"sender: {defaults: {ttl: }}", false, true},
	} {
		if bad := schemaViolations(t, tt.doc); (len(bad) == 0) != tt.schema {
			t.Errorf("%s\n\tschema accepts: %v, want %v (%s)", tt.doc, len(bad) == 0, tt.schema, strings.Join(bad, "; "))
		}
		if _, err := Parse([]byte(tt.doc)); (err == nil) != tt.parse {
			t.Errorf("%s\n\tParse accepts: %v, want %v (%v)", tt.doc, err == nil, tt.parse, err)
		}
	}
}

// TestSchemaFormats: the patterns of durations, sizes and DSCPs take what
// their parsers take.
func TestSchemaFormats(t *testing.T) {
	for _, tt := range []struct {
		doc    string
		values []string
	}{
		{"daemon: {clock: {max_error: %}}", []string{
			"0", "+0", "1s", "1.5s", ".5s", "1.s", "1h2m3s", "1ns", "1us", "1µs", "1μs", "1ms", "-1s", "", "s", "1", ".s", "1 s", "1S", "1d", "1s ",
		}},
		{"store: {sqlite: {max_size: %}}", []string{
			"0", "1", "1B", "1KiB", "1 MiB", "1GiB", "1KB", "1MB", "1GB", "-1", "1.5MiB", "", "B", "1kb", "1TiB", "1M",
		}},
		{"sender: {defaults: {dscp: %}}", []string{
			"0", "9", "10", "010", "63", "64", "100", "-1", "0x0", "0X2e", "0x3F", "0x40", "0x", "", "be", "Default", "ef", "EF", "va",
			"cs0", "CS7", "cs8", "cs", "af11", "aF43", "af44", "af51", "af10", "af1", "le",
		}},
	} {
		taken := 0
		for _, v := range tt.values {
			doc := strings.Replace(tt.doc, "%", "'"+v+"'", 1)
			_, err := Parse([]byte(doc))
			if bad := schemaViolations(t, doc); (len(bad) == 0) != (err == nil) {
				t.Errorf("%s: schema %v, Parse %v", doc, bad, err)
			}
			if err == nil {
				taken++
			}
		}
		if taken == 0 || taken == len(tt.values) {
			t.Errorf("%s: Parse takes %d of %d values, want some and not all", tt.doc, taken, len(tt.values))
		}
	}
}

// TestSchemaUnknownType: a configuration type the generator does not know is
// an error rather than a key that takes anything.
func TestSchemaUnknownType(t *testing.T) {
	for _, v := range []any{
		struct {
			F float64 `yaml:"f"`
		}{},
		struct {
			F struct {
				N *yamlSelf `yaml:"n"`
			} `yaml:"f"`
		}{},
	} {
		if n, err := schemaOf(reflect.TypeOf(v), "", reflect.ValueOf(v)); err == nil || !strings.HasPrefix(err.Error(), "f") {
			t.Errorf("%T: %v, %v; want an error that names the key", v, n, err)
		}
	}
}

// yamlSelf is a type that reads its YAML itself.
type yamlSelf struct{}

func (*yamlSelf) UnmarshalYAML(*yaml.Node) error { return nil }
