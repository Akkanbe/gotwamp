package config

import (
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Akkanbe/gotwamp/internal/profile"
)

// profileSession is a configuration with one session and the given
// sender.defaults, both as YAML flow mappings without braces.
func profileSession(defaults, session string) string {
	return fmt.Sprintf(`
sender:
  enabled: true
  keys_file: /etc/gotwamp/keys
  defaults: {%s}
  sessions:
    - {name: a, target: 192.0.2.1, schedule: {type: periodic, frequency: 60s}, %s}
`, defaults, session)
}

// TestProfilesFitSchema: every shipped profile uses keys and values that the
// configuration has, and a test that only names it is valid.
func TestProfilesFitSchema(t *testing.T) {
	var params TestParams
	for _, pr := range profile.All() {
		if _, err := profileDefaults(&pr); err != nil {
			t.Error(err)
		}
		for _, c := range pr.Constraints {
			t.Logf("%s limits %s", pr.Name, c.Key) // a key that does not exist panics
			path, typ := "sender.defaults."+c.Key, schemaFieldNamed(reflect.ValueOf(&params).Elem(), c.Key).Type()
			if typ.Kind() == reflect.Slice {
				path, typ = path+"[]", typ.Elem()
			}
			rules := schemaRulesAt(path, typ)
			for _, v := range c.Allow {
				switch typ.Kind() {
				case reflect.String:
					if !slices.Contains(rules.enum, v) {
						t.Errorf("%s: %s allows %q, which is not one of %v", pr.Name, c.Key, v, rules.enum)
					}
				case reflect.Bool:
					if _, err := strconv.ParseBool(v); err != nil {
						t.Errorf("%s: %s: %v", pr.Name, c.Key, err)
					}
				case reflect.Int:
					first, last, isRange := strings.Cut(v, "-")
					if !isRange {
						last = first
					}
					lo, err1 := strconv.Atoi(first)
					hi, err2 := strconv.Atoi(last)
					if err1 != nil || err2 != nil || lo > hi || int64(lo) < *rules.min || int64(hi) > *rules.max {
						t.Errorf("%s: %s allows %q, outside %d-%d", pr.Name, c.Key, v, *rules.min, *rules.max)
					}
				default:
					t.Errorf("%s: %s has a type that no constraint is made for", pr.Name, c.Key)
				}
			}
		}
		for _, s := range pr.Reflector {
			doc := fmt.Sprint(s.Value)
			keys := strings.Split(s.Key, ".")
			for i := len(keys) - 1; i >= 0; i-- {
				doc = "{" + keys[i] + ": " + doc + "}"
			}
			if _, err := Parse([]byte(doc)); err != nil {
				t.Errorf("%s: %v", pr.Name, err)
			}
		}
		session := "profile: " + pr.Name
		if pr.Constraint("sender_port") != nil {
			session += ", sender_port: 50000"
		}
		c, err := Parse([]byte(profileSession("", session)))
		if err != nil {
			t.Errorf("%s: %v", pr.Name, err)
			continue
		}
		s := c.Sender.Sessions[0]
		if s.Profile != pr.Name || s.Mode != pr.Mode || s.Padding != defaultPadding || s.Count != 100 {
			t.Errorf("%s: %+v", pr.Name, s.TestParams)
		}
	}
}

// TestProfilePrecedence: a value of the session comes before that of the
// profile, and this before sender.defaults and the built-in default.
func TestProfilePrecedence(t *testing.T) {
	for _, tc := range []struct {
		name, defaults, session string
		want                    func(*TestParams) bool
	}{
		{"no profile", "", "", func(p *TestParams) bool {
			return p.Profile == "" && p.Mode == "full" && p.ReflectorSequence == "stateful"
		}},
		{"profile over built-in", "", "profile: twamp-light", func(p *TestParams) bool {
			return p.Mode == "light" && p.ReflectorSequence == "copy_sender" && p.Padding == 27
		}},
		{"profile over sender.defaults", "reflector_sequence: stateful, start_time: now, ttl: 9", "profile: srlinux", func(p *TestParams) bool {
			return p.StartTime == "zero" && p.TTL == 9
		}},
		{"session over profile", "start_time: now", "profile: twamp-light, reflector_sequence: stateful", func(p *TestParams) bool {
			return p.ReflectorSequence == "stateful" && p.Mode == "light"
		}},
		{"session over profile, back to the default", "", "profile: junos, control_timeout: 3s", func(p *TestParams) bool {
			return p.ControlTimeout == 3*time.Second
		}},
		{"inherited", "profile: twamp-light", "count: 5", func(p *TestParams) bool {
			return p.Profile == "twamp-light" && p.Mode == "light" && p.ReflectorSequence == "copy_sender" && p.Count == 5
		}},
		{"dropped", "profile: twamp-light", `profile: ""`, func(p *TestParams) bool {
			return p.Profile == "" && p.Mode == "full" && p.ReflectorSequence == "stateful"
		}},
		{"replaced", "profile: twamp-light", "profile: perfsonar", func(p *TestParams) bool {
			return p.Profile == "perfsonar" && p.Mode == "full" && p.ReflectorSequence == "stateful"
		}},
		{"the padding of the security mode", "", "profile: perfsonar, security: encrypted, key_id: alice", func(p *TestParams) bool {
			return p.Padding == 64 && p.Security == "encrypted"
		}},
		{"a value merged from an anchor is the session's own", "", "profile: twamp-light, <<: {reflector_sequence: stateful}", func(p *TestParams) bool {
			return p.ReflectorSequence == "stateful"
		}},
	} {
		c, err := Parse([]byte(profileSession(tc.defaults, tc.session)))
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
		} else if !tc.want(&c.Sender.Sessions[0].TestParams) {
			t.Errorf("%s: %+v", tc.name, c.Sender.Sessions[0].TestParams)
		}
	}
}

// TestProfileConflicts: a value that the peer does not take is an error,
// whether the test sets it or inherits it.
func TestProfileConflicts(t *testing.T) {
	const enc = "security: encrypted, key_id: alice"
	for _, tc := range []struct {
		name, defaults, session, want string // want empty: valid
	}{
		{"unknown", "", "profile: nobody", `sender.sessions[0].profile: "nobody" is not one of cisco-ios-xe, `},
		{"unknown in sender.defaults", "profile: nobody", `profile: ""`, `sender.defaults.profile: "nobody" is not one of`},
		{"mode", "", "profile: srlinux, mode: light", "sessions[0].mode: light conflicts with profile srlinux, which is for mode full"},

		{"port", "", "profile: srlinux, receiver_port: 5000", "sessions[0].receiver_port: 5000 conflicts with profile srlinux, which takes 862, 49152-65535: "},
		{"port allowed", "", "profile: srlinux, receiver_port: 862", ""},
		{"inherited port", "receiver_port: 5000", "profile: srlinux", "receiver_port: 5000 conflicts"},
		{"port of the sender port", "", "profile: srlinux, sender_port: 5000", "receiver_port: the port of sender_port, 5000, conflicts"},
		{"both ports", "", "profile: srlinux, sender_port: 5000, receiver_port: 50000", ""},
		{"range of ports", "", "profile: srlinux, sender_port_range: 40000-50000", "receiver_port: a port of sender_port_range, 40000-50000, conflicts"},
		{"port above the range", "", "profile: cisco-ios-xr, receiver_port: 57344", "receiver_port: 57344 conflicts"},
		{"default port of Light", "", "profile: srlinux-stamp", ""},
		{"port of Light", "", "profile: srlinux-stamp, receiver_port: 50000", "receiver_port: 50000 conflicts"},
		{"control port", "", "profile: junos-evolved, control_port: 8620", "control_port: 8620 conflicts"},
		{"a port has to be fixed", "", "profile: cisco-ios-xe-light", "sender_port: 0 conflicts"},
		{"padding", "", "profile: twamp-light, padding: 0", "padding: 0 conflicts with profile twamp-light, which takes 27-1458"},
		{"stamp", "stamp: true, mode: light", "profile: twamp-light", "stamp: true conflicts"},
		{"required extension", "", "profile: perfsonar, require_extensions: [symmetrical_size]", "require_extensions: symmetrical_size conflicts with profile perfsonar, which takes none"},
		{"one of the required extensions", "", "profile: srlinux, require_extensions: [symmetrical_size, dscp_ecn_monitoring]", "require_extensions: dscp_ecn_monitoring conflicts"},
		{"supported extension", "", "profile: srlinux, require_extensions: [symmetrical_size]", ""},

		{"security", "", "profile: srlinux, " + enc, "security: encrypted conflicts with profile srlinux, which takes unauthenticated"},
		{"inherited security", enc, "profile: srlinux", "security: encrypted conflicts with profile srlinux"},
		{"unauthenticated asked for", enc, "profile: srlinux, security: unauthenticated", ""},
		{"Light with security", "", "profile: twamp-light, " + enc, "security: encrypted does not exist in TWAMP Light, the mode of profile twamp-light"},
		{"Light with inherited security", enc, "profile: twamp-light", "security: encrypted does not exist in TWAMP Light"},
		{"Light asked for", enc, "profile: twamp-light, mode: light", ""},
		{"Light without security asked for", enc, "profile: twamp-light, security: unauthenticated", ""},
		{"Light with an inherited requirement", "require_extensions: [symmetrical_size]", "profile: twamp-light", "require_extensions: symmetrical_size does not exist in TWAMP Light"},
		{"Light asked for with an inherited requirement", "require_extensions: [symmetrical_size]", "profile: twamp-light, mode: light", ""},
		{"requirement dropped", "require_extensions: [symmetrical_size]", "profile: twamp-light, require_extensions: []", ""},
		{"in sender.defaults", "profile: srlinux, " + enc, `profile: ""`, "sender.defaults.security: encrypted conflicts"},
		{"Light in sender.defaults", "profile: twamp-light, " + enc, `profile: ""`, "sender.defaults.security: encrypted does not exist"},
	} {
		doc := profileSession(tc.defaults, tc.session)
		c, err := Parse([]byte(doc))
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: %v", tc.name, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%s: %v, want an error with %q", tc.name, err, tc.want)
		case err == nil && c.Sender.Sessions[0].lightLoses != nil:
			t.Errorf("%s: a valid session has %v", tc.name, c.Sender.Sessions[0].lightLoses)
		}
	}
}

// TestProfileWarning: a key of sender.defaults that the profile next to it
// replaces is reported, and no other.
func TestProfileWarning(t *testing.T) {
	c, err := Parse([]byte(profileSession("profile: twamp-light, reflector_sequence: stateful, ttl: 9", "reflector_sequence: stateful")))
	if err != nil {
		t.Fatal(err)
	}
	const want = "sender.defaults.reflector_sequence: has no effect: profile twamp-light sets"
	if w := c.Warnings(); len(w) != 1 || !strings.HasPrefix(w[0].String(), want) {
		t.Errorf("%v, want %q", w, want)
	}
}

func TestWrittenKeys(t *testing.T) {
	var n yaml.Node
	if err := yaml.Unmarshal([]byte("{b: 1, <<: {a: 2}, c: }"), &n); err != nil {
		t.Fatal(err)
	}
	if got := writtenKeys(n.Content[0]); !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Errorf("%v", got)
	}
	if got := writtenKeys(&yaml.Node{}); len(got) != 0 {
		t.Errorf("no mapping: %v", got)
	}
}

// TestDefaultsWithTheirProfile: what sender.defaults are together counts with
// the values of the profile they name, which every test starts from.
func TestDefaultsWithTheirProfile(t *testing.T) {
	for _, tt := range []struct {
		defaults, want string // want is empty for a valid file
	}{
		{"profile: srlinux-stamp, ssid: 7, stamp_tlvs: [class_of_service], stamp_reply_dscp: ef, stamp_zero_ssid: stop", ""},
		{"profile: srlinux-stamp, stamp_authenticated: true, key_id: alice", ""},
		{"profile: srlinux-stamp, stamp_authenticated: true", "sender.defaults.key_id: is required with stamp_authenticated"},
		{"profile: srlinux-stamp, padding: 2", "sender.defaults.padding: 2 is shorter than the 4-octet STAMP"},
		{"profile: srlinux-stamp, dscp_ecn_monitoring: true", "sender.defaults.stamp: excludes dscp_ecn_monitoring"},
		{"ssid: 7", "sender.defaults.ssid: needs stamp"},
		// For the tests of the other mode.
		{"profile: twamp-light, extensions: [reflect_octets]", ""},
		{"profile: perfsonar, mode: light, stamp: true, ssid: 7", ""},
	} {
		_, err := Parse([]byte("sender: {enabled: true, keys_file: /keys, defaults: {" + tt.defaults + "}}"))
		if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
			t.Errorf("{%s}: %v, want %q", tt.defaults, err, tt.want)
		}
	}
}
