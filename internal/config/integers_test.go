package config

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestIntegerKeys: a number that is no integer is refused with its path and
// value, wherever the file has it, and not cut.
func TestIntegerKeys(t *testing.T) {
	for _, tc := range []struct {
		doc  string
		want []string // the paths and values refused; none: accepted
	}{
		{"sender: {defaults: {count: 99.9}}", []string{"sender.defaults.count: 99.9"}},
		{"sender: {defaults: {count: 99}}", nil},
		// The decoder calls them floats too: a whole one makes no exception.
		{"sender: {defaults: {count: 10.0}}", []string{"sender.defaults.count: 10.0"}},
		{"sender: {defaults: {count: 1e3}}", []string{"sender.defaults.count: 1e3"}},
		{"version: 1.0", []string{"version: 1.0"}},
		{"reflector: {ttl: -.inf}", []string{"reflector.ttl: -.inf"}},
		// These are integers in YAML.
		{"sender: {defaults: {count: 1_000}}", nil},
		{"sender: {defaults: {count: 0x10}}", nil},
		{"sender: {defaults: {count: 0o17}}", nil},
		{"sender: {defaults: {count: +5}}", nil},
		{
			"sender: {enabled: true, sessions: [{name: a, target: x, schedule: {frequency: 60s}, padding: 27.5}, {name: b, target: x, schedule: {frequency: 60s}, ttl: 64.5, ssid: 1.5}]}",
			[]string{"sender.sessions[0].padding: 27.5", "sender.sessions[1].ttl: 64.5", "sender.sessions[1].ssid: 1.5"},
		},
		{"sender:\n  keys_file: &c count\n  defaults:\n    *c : 3.5\n    !!binary dHRs: 64.5\n", []string{"sender.defaults.count: 3.5", "sender.defaults.ttl: 64.5"}},
		{"daemon: {limits: &l {max_watchers: 3.5}}", []string{"daemon.limits.max_watchers: 3.5"}},
		{
			"sender:\n  enabled: true\n  sessions:\n    - &a {name: a, target: x, schedule: {frequency: 60s}, count: &n 5.5}\n    - {<<: *a, name: b, count: 5}\n    - {<<: [*a], name: c, ttl: *n}\n",
			[]string{"sender.sessions[0].count: 5.5", "sender.sessions[1].count: 5.5", "sender.sessions[2].count: 5.5", "sender.sessions[2].ttl: 5.5"},
		},
		// Durations, sizes, text and labels are no integers.
		{"sender: {enabled: true, defaults: {interval: 1.5ms}, sessions: [{name: a, target: x, schedule: {frequency: 60s}, labels: {version: 1.5}}]}", nil},
		{"export: {jsonl: {rotate: {max_size: 1000000}}}", nil},
		{"", nil},
		{"version: 1\n---\nversion: 1.5\n", nil}, // not read
	} {
		_, err := Parse([]byte(tc.doc))
		var got []string
		if verr, ok := errors.AsType[*Error](err); ok {
			for _, p := range verr.Problems {
				got = append(got, strings.TrimSuffix(p.String(), " is not an integer: write it without a fraction or an exponent"))
			}
		} else if err != nil {
			t.Errorf("%s: %v", tc.doc, err)
			continue
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s:\n got %q\nwant %q", tc.doc, got, tc.want)
		}
	}
}

// TestIntegerKeysComplete: every key of the file that is an integer is
// checked, a new one too.
func TestIntegerKeysComplete(t *testing.T) {
	var keys int
	var walk func(path string, rt reflect.Type, wrap func(any) any)
	walk = func(path string, rt reflect.Type, wrap func(any) any) {
		for i := range rt.NumField() {
			ft := rt.Field(i).Type
			name, options, _ := strings.Cut(rt.Field(i).Tag.Get("yaml"), ",")
			if options == "inline" {
				walk(path, ft, wrap)
				continue
			}
			if name == "" || name == "-" {
				continue
			}
			at := strings.TrimPrefix(path+"."+name, ".")
			in := func(v any) any { return wrap(map[string]any{name: v}) }
			if ft.Kind() == reflect.Slice && ft.Elem().Kind() == reflect.Struct {
				walk(at+"[0]", ft.Elem(), func(v any) any { return in([]any{v}) })
				continue
			}
			if ft.Kind() == reflect.Struct {
				walk(at, ft, in)
				continue
			}
			if ft.Kind() != reflect.Int {
				continue
			}
			keys++
			doc, err := yaml.Marshal(in(1.5))
			if err != nil {
				t.Fatal(err)
			}
			if err := CheckIntegers(doc, Config{}); err == nil || !strings.Contains(err.Error(), "  "+at+": 1.5 is not an integer") {
				t.Errorf("%s: %v", at, err)
			}
		}
	}
	walk("", reflect.TypeFor[Config](), func(v any) any { return v })
	if keys < 40 {
		t.Errorf("%d integer keys found", keys)
	}
}

// TestCheckIntegersPointers: the unsigned keys behind pointers of a session
// file (gotwamp session add -f) are checked as well.
func TestCheckIntegersPointers(t *testing.T) {
	var f struct {
		Count *uint32 `yaml:"count"`
		DSCP  *DSCP   `yaml:"dscp"`
	}
	if err := CheckIntegers([]byte("{count: 9.5, dscp: 46}"), &f); err == nil || !strings.Contains(err.Error(), "  count: 9.5 is not an integer") {
		t.Errorf("9.5: %v", err)
	}
	if err := CheckIntegers([]byte("{count: 9, dscp: ef}"), &f); err != nil {
		t.Error(err)
	}
	// Keys that the type does not have are the decoder's to refuse.
	if err := CheckIntegers([]byte("{other: 9.5, [count]: 9.5}"), &f); err != nil {
		t.Error(err)
	}
	if err := CheckIntegers([]byte("count: ["), &f); err == nil {
		t.Error("no YAML accepted")
	}
}
