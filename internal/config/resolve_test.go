package config

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// resolvedText is the resolved form of c, as a file.
func resolvedText(t *testing.T, c *Config) string {
	t.Helper()
	n, err := c.Resolved()
	if err != nil {
		t.Fatal(err)
	}
	b, err := yaml.Marshal(n)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestResolvedReadsBack: the resolved form of a configuration is the same
// configuration, whatever its sessions inherit.
func TestResolvedReadsBack(t *testing.T) {
	files, err := filepath.Glob("../../deploy/*/*.yaml")
	if err != nil || len(files) == 0 {
		t.Fatalf("no example files: %v", err)
	}
	docs := map[string]string{"empty": "", "inheritance": `
sender:
  enabled: true
  keys_file: /etc/gotwamp/keys
  defaults: {security: authenticated, key_id: alice, extensions: [symmetrical_size], octets_to_reflect: 7, dscp: ef, tx_timestamp_wait: 0s}
  sessions:
    - {name: full, target: 192.0.2.1, schedule: {type: periodic, frequency: 60s}, require_extensions: [dscp_ecn_monitoring, reflect_octets]}
    - {name: profile, target: 192.0.2.3, profile: perfsonar, schedule: {type: periodic, frequency: 60s}, start_time: now}
    - {name: light, target: 192.0.2.2, mode: light, stamp: true, ssid: 9, stamp_tlvs: [class_of_service, location], stamp_reply_dscp: 10, padding: 0, schedule: {type: continuous, window: 60s}, labels: {site: "010"}}
`}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "version: 1") && !strings.Contains(string(b), "services:") {
			docs[f] = string(b)
		}
	}
	if len(docs) < 3 {
		t.Errorf("only %d documents: none of %v is a configuration", len(docs), files)
	}
	for name, doc := range docs {
		c, err := Parse([]byte(doc))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		text := resolvedText(t, c)
		if bad := schemaViolations(t, text); len(bad) > 0 {
			t.Errorf("%s: the schema refuses the resolved form:\n%s", name, strings.Join(bad, "\n"))
		}
		back, err := Parse([]byte(text))
		if err != nil {
			t.Errorf("%s: %v\n%s", name, err, text)
			continue
		}
		if got, want := back.Reflector.Control.Modes, c.Reflector.Control.OfferedModes(); !slices.Equal(got, want) {
			t.Errorf("%s: modes %v, want those offered: %v", name, got, want)
		}
		back.Reflector.Control.Modes, back.warnings = c.Reflector.Control.Modes, c.warnings
		back.fromProfile = c.fromProfile // the resolved form states every value
		normalizeEmpty(reflect.ValueOf(back).Elem())
		normalizeEmpty(reflect.ValueOf(c).Elem())
		if !reflect.DeepEqual(back, c) {
			t.Errorf("%s: read back as\n%+v\nwant\n%+v", name, back, c)
		}
	}
}

// TestResolvedProfile: the resolved form marks the values of the profile, not
// those of the session.
func TestResolvedProfile(t *testing.T) {
	c, err := Parse([]byte(`
sender:
  enabled: true
  defaults: {profile: junos}
  sessions:
    - {name: a, target: 192.0.2.1, schedule: {type: periodic, frequency: 60s}, profile: srlinux-stamp, reflector_sequence: copy_sender}
`))
	if err != nil {
		t.Fatal(err)
	}
	text := resolvedText(t, c)
	for line, want := range map[string]int{
		"profile: junos # a test takes these from the profile: mode, control_timeout\n": 1,
		"      profile: srlinux-stamp\n":                                                1,
		" mode: light # profile srlinux-stamp\n":                                        1,
		" stamp: true # profile srlinux-stamp\n":                                        1,
		" reflector_sequence: copy_sender\n":                                            1,
		"control_timeout: 15s # profile":                                                0,
		"# profile srlinux-stamp":                                                       2,
		"# padding is not set: a test then takes 27,":                                   1,
	} {
		if n := strings.Count(text, line); n != want {
			t.Errorf("%q occurs %d times, want %d:\n%s", line, n, want, text)
		}
	}
}

// normalizeEmpty turns the empty lists and maps of v into nil ones, which
// mean the same.
func normalizeEmpty(v reflect.Value) {
	switch v.Kind() {
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				normalizeEmpty(v.Field(i))
			}
		}
	case reflect.Slice, reflect.Map:
		if v.Len() == 0 {
			v.SetZero()
		} else if v.Kind() == reflect.Slice {
			for i := range v.Len() {
				normalizeEmpty(v.Index(i))
			}
		}
	}
}

// TestResolvedSecrets: no secret of the file is in the resolved form, and the
// configuration itself keeps them.
func TestResolvedSecrets(t *testing.T) {
	c, err := Parse([]byte(`
export:
  otlp: {enabled: true, endpoint: "collector:4317", headers: {Authorization: Bearer hunter2, x-tenant: acme-corp}, headers_file: /etc/gotwamp/otlp.headers}
`))
	if err != nil {
		t.Fatal(err)
	}
	text := resolvedText(t, c)
	for _, secret := range []string{"hunter2", "acme-corp"} {
		if strings.Contains(text, secret) {
			t.Errorf("%q in\n%s", secret, text)
		}
	}
	for _, want := range []string{"Authorization: (redacted)", "x-tenant: (redacted)", "headers_file: /etc/gotwamp/otlp.headers", "# padding is not set"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
	if c.Export.OTLP.Headers["Authorization"] != "Bearer hunter2" {
		t.Error("the configuration lost its header")
	}
}

// TestResolvedPadding: a padding that the file sets is in the defaults, and
// every session has one.
func TestResolvedPadding(t *testing.T) {
	c, err := Parse([]byte("sender: {enabled: true, defaults: {padding: 0}, sessions: [{name: a, target: h, schedule: {type: periodic, frequency: 60s}}]}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if text := resolvedText(t, c); strings.Count(text, " padding: 0\n") != 2 || strings.Contains(text, "not set") {
		t.Errorf("padding of the defaults and the session:\n%s", text)
	}
}
