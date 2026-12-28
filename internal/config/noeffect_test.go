package config

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// TestNoEffect: what a session of the file gives itself without using it is a
// warning, and the file is valid. What it uses, what it inherits and what is
// the built-in default is none.
func TestNoEffect(t *testing.T) {
	const (
		periodic = "schedule: {frequency: 60s}"
		control  = "it belongs to TWAMP-Control"
		stamp    = "it belongs to STAMP"
	)
	for _, tc := range []struct {
		name, defaults, session string
		want                    []string // "key: part of the message"
	}{
		{"nothing", "", periodic, nil},

		{"key, unauthenticated", "", "key_id: alice, " + periodic, []string{"key_id: security unauthenticated uses no key"}},
		{"key, used", "", "key_id: alice, security: encrypted, " + periodic, nil},
		{"key, used with inherited security", "security: encrypted, key_id: alice", "key_id: bob, " + periodic, nil},
		{"key, inherited", "security: encrypted, key_id: alice", "security: unauthenticated, " + periodic, nil},
		{"key, given as inherited", "security: encrypted, key_id: alice", "key_id: alice, security: unauthenticated, " + periodic, []string{"key_id: uses no key"}},
		{"key, light", "security: encrypted, key_id: alice", "mode: light, key_id: alice, " + periodic, []string{"key_id: only with stamp_authenticated or stamp_hmac_tlv"}},
		{"key, light, inherited", "security: encrypted, key_id: alice", "mode: light, " + periodic, nil},
		{"key, stamp", "", "mode: light, stamp: true, stamp_authenticated: true, key_id: alice, " + periodic, nil},

		{
			"control, light", "",
			"mode: light, control_port: 8620, control_timeout: 5s, max_pbkdf2_count: 2048, control_dscp: 8, end_delay: 1s, zero_addresses: true, start_time: now, accept_alternate_port: false, " + periodic,
			[]string{
				"control_port: " + control, "control_timeout: " + control, "max_pbkdf2_count: " + control, "control_dscp: " + control,
				"end_delay: " + control, "zero_addresses: " + control, "start_time: " + control, "accept_alternate_port: " + control,
			},
		},
		{"control, full", "", "control_port: 8620, control_timeout: 5s, zero_addresses: true, start_time: now, " + periodic, nil},
		{"control, light, inherited", "control_timeout: 5s, zero_addresses: true, start_time: now", "mode: light, " + periodic, nil},
		{"control, light, built-in values", "", "mode: light, control_port: 862, control_timeout: 15s, zero_addresses: false, start_time: zero, " + periodic, nil},
		{"control, light by the profile", "", "profile: srlinux-stamp, control_timeout: 5s, " + periodic, []string{"control_timeout: " + control}},
		{"light only, given as inherited", "mode: light, stamp: true, ssid: 7", "mode: full, ssid: 7, " + periodic, []string{"ssid: " + stamp}},
		{"light only, inherited", "mode: light, stamp: true, ssid: 7", "mode: full, " + periodic, nil},
		{"full only, given as inherited", "octets_to_reflect: 48879, extensions: [reflect_octets]", "mode: light, octets_to_reflect: 48879, " + periodic, []string{"octets_to_reflect: " + control}},
		{"used by both", "", "mode: light, ttl: 64, timeout: 1s, dscp: ef, padding: 100, count: 5, tolerate_zero_multiplier: false, " + periodic, nil},

		{"frequency, continuous", "", "schedule: {type: continuous, frequency: 60s, window: 30s}", []string{"schedule.frequency: one run that does not end"}},
		{"jitter, continuous", "", "schedule: {type: continuous, jitter: 1s, window: 30s}", []string{"schedule.jitter: one run that does not end"}},
		{"window, continuous", "", "schedule: {type: continuous, window: 30s}", nil},
		{"count, continuous", "", "count: 5, schedule: {type: continuous, window: 30s}", []string{"count: one run that does not end"}},
		{"count, continuous, inherited", "count: 5", "schedule: {type: continuous, window: 30s}", nil},
		{"count, continuous, the built-in value", "", "count: 100, schedule: {type: continuous, window: 30s}", nil},
		{"window, periodic", "", "schedule: {frequency: 60s, window: 30s}", []string{"schedule.window: a summary for each run"}},
		{"jitter, periodic", "", "schedule: {frequency: 60s, jitter: 1s}", nil},

		{"min_samples", "", "min_samples: 5, " + periodic, []string{"min_samples: decides no outcome, as the test has no thresholds"}},
		{"min_samples, thresholds", "", `min_samples: 5, thresholds: "loss>1%", ` + periodic, nil},
		{"min_samples, inherited thresholds", `thresholds: "loss>1%"`, "min_samples: 5, " + periodic, nil},
		{"min_samples, inherited", "min_samples: 5", periodic, nil},
		{"min_samples, no thresholds of its own", `thresholds: "loss>1%", min_samples: 5`, `thresholds: "", ` + periodic, nil},

		{"labels", "", "labels: {__b: x, __a: x, _c: x}, " + periodic, []string{"labels.__a: Prometheus reserves", "labels.__b: Prometheus reserves"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := Parse(fmt.Appendf(nil, "sender:\n  enabled: true\n  keys_file: /keys\n  defaults: {%s}\n  sessions:\n    - {name: a, target: x, %s}\n", tc.defaults, tc.session))
			if err != nil {
				t.Fatal(err)
			}
			got := c.Warnings()
			ok := slices.EqualFunc(got, tc.want, func(p Problem, want string) bool {
				key, message, _ := strings.Cut(want, ": ")
				return p.Path == "sender.sessions[0]."+key && strings.Contains(p.Message, message)
			})
			if !ok {
				t.Errorf("warnings\n%v\nwant\n%v", got, tc.want)
			}
		})
	}
}

// TestNoEffectRules: a rule reads the setting that it is named after.
func TestNoEffectRules(t *testing.T) {
	seen := make(map[string]bool)
	for i := range noEffectRules {
		r := &noEffectRules[i]
		own := Default().Sender.Defaults
		if r.given(&own) || seen[r.key] {
			t.Errorf("%s: given by the built-in defaults, or twice in the list", r.key)
		}
		seen[r.key] = true
		switch v := schemaFieldNamed(reflect.ValueOf(&own).Elem(), r.key); v.Kind() {
		case reflect.String:
			v.SetString("other")
		case reflect.Bool:
			v.SetBool(!v.Bool())
		case reflect.Slice:
			v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		case reflect.Int, reflect.Int64:
			v.SetInt(v.Int() + 1)
		default:
			v.SetUint(v.Uint() + 1)
		}
		if !r.given(&own) || !MayWarn(&own) {
			t.Errorf("%s: a change of the setting is not seen", r.key)
		}
	}
	if own := Default().Sender.Defaults; MayWarn(&own) {
		t.Error("the built-in defaults may warn")
	}
}
