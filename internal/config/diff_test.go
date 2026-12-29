package config

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestDiff(t *testing.T) {
	parse := func(doc string) *Config {
		t.Helper()
		c, err := Parse([]byte(doc))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	old := parse(`
sender:
  enabled: true
  sessions:
    - {name: keep, target: 192.0.2.1, schedule: {frequency: 60s}}
    - {name: change, target: 192.0.2.2, schedule: {frequency: 60s}}
    - {name: drop, target: 192.0.2.3, schedule: {frequency: 60s}}
    - {name: inherit, target: 192.0.2.4, schedule: {frequency: 60s}}
`)
	same := Diff(old, old)
	if len(same.SessionsUnchanged) != 4 || same.SessionsAdded != nil || same.SessionsChanged != nil || same.Applied != nil || same.Restart != nil {
		t.Errorf("Diff(old, old) = %+v", same)
	}

	// The defaults change "inherit" through inheritance; "keep" sets its
	// own padding and stays the same.
	updated := parse(`
daemon:
  log: {level: debug}
  metrics: {listen: "127.0.0.1:9999"}
sender:
  enabled: true
  defaults: {padding: 64}
  sessions:
    - {name: keep, target: 192.0.2.1, padding: 27, schedule: {frequency: 60s}}
    - {name: change, target: 192.0.2.22, schedule: {frequency: 60s}}
    - {name: inherit, target: 192.0.2.4, schedule: {frequency: 60s}}
    - {name: new, target: 192.0.2.5, schedule: {frequency: 60s}}
reflector:
  ttl: 64
`)
	want := Changes{
		SessionsAdded:     []string{"new"},
		SessionsRemoved:   []string{"drop"},
		SessionsChanged:   []string{"change", "inherit"},
		SessionsUnchanged: []string{"keep"},
		Applied:           []string{"daemon.log.level", "sender.defaults"},
		Restart:           []string{"daemon.metrics", "reflector"},
	}
	if got := Diff(old, updated); !reflect.DeepEqual(got, want) {
		t.Errorf("Diff = %+v\nwant %+v", got, want)
	}
}

// TestDiffDefaultPadding: writing out the padding a session had by default
// changes neither it nor what runs; enforce_start_time takes a restart (ADR
// 0008).
func TestDiffDefaultPadding(t *testing.T) {
	const doc = `
sender:
  enabled: true
  keys_file: /k
  sessions:
    - {name: a, target: x, security: encrypted, key_id: k, schedule: {frequency: 1m}%s}
reflector: {control: {enforce_start_time: %t}}
`
	parse := func(padding string, enforce bool) *Config {
		t.Helper()
		c, err := Parse(fmt.Appendf(nil, doc, padding, enforce))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	old := parse("", false)
	next := parse(", padding: 64", true)
	if old.Reflector.Control.EnforceStartTime || !next.Reflector.Control.EnforceStartTime {
		t.Error("enforce_start_time was not read")
	}
	want := Changes{SessionsUnchanged: []string{"a"}, Restart: []string{"reflector"}}
	if got := Diff(old, next); !reflect.DeepEqual(got, want) {
		t.Errorf("Diff = %+v\nwant %+v", got, want)
	}
}

// TestDiffInterface: a session whose interface changes is another
// measurement, also when it inherits the interface; the listeners are bound at
// startup, so changing theirs takes a restart.
func TestDiffInterface(t *testing.T) {
	doc := func(def, control, light string) *Config {
		t.Helper()
		c, err := Parse([]byte(`
sender:
  enabled: true
  defaults: {interface: "` + def + `"}
  sessions:
    - {name: a, target: x, schedule: {frequency: 60s}}
    - {name: b, target: x, interface: eth0, schedule: {frequency: 60s}}
reflector:
  control: {interface: "` + control + `"}
  light: {listeners: [{listen: "0.0.0.0:862", interface: "` + light + `"}]}
`))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	d := Diff(doc("", "", ""), doc("vrf-a", "", ""))
	if !slices.Equal(d.SessionsChanged, []string{"a"}) || len(d.Restart) != 0 {
		t.Errorf("sender.defaults.interface: %+v", d)
	}
	for _, next := range []*Config{doc("", "vrf-a", ""), doc("", "", "vrf-a")} {
		if d := Diff(doc("", "", ""), next); len(d.SessionsChanged) != 0 || !slices.Equal(d.Restart, []string{"reflector"}) {
			t.Errorf("a reflector interface: %+v", d)
		}
	}
}

// TestDiffReadBuffer: a changed sender.read_buffer applies at once, without
// touching the sessions; reflector.read_buffer takes a restart (ADR 0008).
func TestDiffReadBuffer(t *testing.T) {
	parse := func(sender, reflector string) *Config {
		t.Helper()
		c, err := Parse(fmt.Appendf(nil, `
sender:
  enabled: true
  read_buffer: %s
  sessions: [{name: a, target: x, schedule: {frequency: 1m}}]
reflector: {read_buffer: %s}
`, sender, reflector))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	want := Changes{SessionsUnchanged: []string{"a"}, Applied: []string{"sender.read_buffer"}, Restart: []string{"reflector"}}
	if got := Diff(parse("0", "0"), parse("4MiB", "8MiB")); !reflect.DeepEqual(got, want) {
		t.Errorf("Diff = %+v\nwant %+v", got, want)
	}
}

func TestValidateSessionAndTest(t *testing.T) {
	s := Session{Name: "Bad", TestParams: Default().Sender.Defaults, Schedule: Schedule{Frequency: 60e9}}
	err := ValidateSession(&s)
	if err == nil || err.Error() != "invalid configuration (2 problems):\n  session.name: \"Bad\" does not match ^[a-z0-9][a-z0-9_-]{0,62}$\n  session.target: is required" {
		t.Errorf("ValidateSession = %v", err)
	}
	s.Name = "ok"
	if err := ValidateSession(&s); err == nil || err.Error() != "invalid configuration (1 problem):\n  session.target: is required" {
		t.Errorf("ValidateSession(one problem) = %v", err)
	}
	s.Target = "192.0.2.1"
	if err := ValidateSession(&s); err != nil {
		t.Errorf("ValidateSession(valid) = %v", err)
	}
	p := Default().Sender.Defaults
	if err := ValidateTest("192.0.2.1", "", "", &p); err != nil {
		t.Errorf("ValidateTest(valid) = %v", err)
	}
	p.Count = 0
	if err := ValidateTest("", "7", "x", &p); err == nil || len(err.(*Error).Problems) != 4 {
		t.Errorf("ValidateTest(invalid) = %v", err)
	}
}

// TestDiffControlProtection: the control server reads its limits at startup,
// so changing them takes a restart like every reflector key.
func TestDiffControlProtection(t *testing.T) {
	for _, key := range []string{"setup_timeout: 5s", "max_connections_per_source: 8", "rate_limit_pps: 100", "sender_address: peer"} {
		next, err := Parse([]byte("reflector: {control: {" + key + "}}"))
		if err != nil {
			t.Fatal(err)
		}
		if got, want := Diff(Default(), next), (Changes{Restart: []string{"reflector"}}); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: Diff = %+v, want %+v", key, got, want)
		}
	}
}

// TestDiffReflectorSourceLimits: the reflectors read their limits per source at
// startup, so changing them takes a restart.
func TestDiffReflectorSourceLimits(t *testing.T) {
	for _, key := range []string{"control: {max_sessions_per_source: 8}", "light: {max_flows_per_source: 8}", "ipv6_source_prefix: 128"} {
		next, err := Parse([]byte("reflector: {" + key + "}"))
		if err != nil {
			t.Fatal(err)
		}
		if got, want := Diff(Default(), next), (Changes{Restart: []string{"reflector"}}); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: Diff = %+v, want %+v", key, got, want)
		}
	}
}

// TestDiffMaxSessions: the scheduler takes its limit at startup, so changing
// it takes a restart like the other daemon.limits.
func TestDiffMaxSessions(t *testing.T) {
	next, err := Parse([]byte("daemon: {limits: {max_sessions: 5}}"))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := Diff(Default(), next), (Changes{Restart: []string{"daemon.limits"}}); !reflect.DeepEqual(got, want) {
		t.Errorf("Diff = %+v, want %+v", got, want)
	}
}

// TestDiffDelegation: the bounds of delegated tests are taken at startup.
func TestDiffDelegation(t *testing.T) {
	next, err := Parse([]byte("daemon: {delegation: {destinations: [192.0.2.0/24]}}"))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := Diff(Default(), next), (Changes{Restart: []string{"daemon.delegation"}}); !reflect.DeepEqual(got, want) {
		t.Errorf("Diff = %+v, want %+v", got, want)
	}
}

// TestDiffEveryKey changes each key of the configuration in turn: Diff has
// to report it, or a reload would ignore it in silence.
func TestDiffEveryKey(t *testing.T) {
	base := func() *Config {
		c := Default()
		c.Sender.Sessions = []Session{{Name: "a", Target: "192.0.2.1"}}
		return c
	}
	keys := 0
	var visit func(path string, index []int, typ reflect.Type)
	visit = func(path string, index []int, typ reflect.Type) {
		nested := false
		for i := range typ.NumField() {
			f := typ.Field(i)
			name, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
			if !f.IsExported() || f.Tag.Get("yaml") == "" || name == "-" {
				continue
			}
			nested = true
			if name == "version" {
				continue // 1 is its only value
			}
			at := append(slices.Clone(index), i)
			if f.Type.Kind() == reflect.Struct && f.Type.NumField() > 0 && f.Type.Field(0).IsExported() {
				visit(path+"."+name, at, f.Type)
				continue
			}
			keys++
			next := base()
			change(t, path+"."+name, reflect.ValueOf(next).Elem().FieldByIndex(at))
			ch := Diff(base(), next)
			if len(ch.Applied)+len(ch.Restart)+len(ch.SessionsAdded)+len(ch.SessionsRemoved)+len(ch.SessionsChanged) == 0 {
				t.Errorf("%s changed, and Diff reports nothing", path+"."+name)
			}
		}
		if !nested {
			t.Errorf("%s: no keys in %v", path, typ)
		}
	}
	visit("", nil, reflect.TypeFor[Config]())
	if keys < 100 {
		t.Errorf("only %d keys visited", keys)
	}
}

// change sets v to another value.
func change(t *testing.T, path string, v reflect.Value) {
	t.Helper()
	switch v.Kind() {
	case reflect.Bool:
		v.SetBool(!v.Bool())
	case reflect.String:
		v.SetString(v.String() + "x")
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(v.Int() + 1)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(v.Uint() + 1)
	case reflect.Float32, reflect.Float64:
		v.SetFloat(v.Float() + 1)
	case reflect.Slice:
		v.Set(reflect.Append(v, reflect.Zero(v.Type().Elem())))
	case reflect.Map:
		v.Set(reflect.MakeMap(v.Type()))
		v.SetMapIndex(reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem())
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
	default:
		t.Errorf("%s: cannot change a %v", path, v.Type())
	}
}

// TestDiffOfOneMeaning: a value that a key has without being written changes
// nothing when it is written, and nor does the resolved form of the file.
func TestDiffOfOneMeaning(t *testing.T) {
	parse := func(doc string) *Config {
		t.Helper()
		c, err := Parse([]byte(doc))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	const doc = `
sender:
  enabled: true
  defaults: {mode: light, stamp: true}
  sessions:
    - {name: a, target: 192.0.2.1, schedule: {%s frequency: 60s} %s}
`
	plain := parse(fmt.Sprintf(doc, "", ""))
	for name, c := range map[string]*Config{
		"written out": parse(fmt.Sprintf(doc, "type: periodic,", ", labels: {}, ipv: auto, stamp_tlvs: [], extensions: []") +
			"reflector: {control: {modes: [unauthenticated]}}\nexport: {otlp: {headers: {}}}\ndaemon: {delegation: {destinations: []}, api: {tcp: {read_only_names: []}}}\n"),
		"empty type and ipv": parse(fmt.Sprintf(doc, `type: "",`, `, ipv: ""`)),
		"resolved":           parse(resolvedText(t, plain)),
	} {
		if ch := Diff(plain, c); len(ch.SessionsUnchanged) != 1 || len(ch.Applied)+len(ch.Restart) != 0 {
			t.Errorf("%s: %+v", name, ch)
		}
	}
	// gotwampd without a file runs on Default.
	if ch := Diff(Default(), parse("")); len(ch.Applied)+len(ch.Restart) != 0 {
		t.Errorf("an empty file: %+v", ch)
	}
}
