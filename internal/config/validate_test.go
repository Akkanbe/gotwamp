package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

func TestValidTarget(t *testing.T) {
	good := []string{"192.0.2.1", "2001:db8::1", "fe80::1%eth0", "reflector.example", "reflector.example.", "a", "r_1.example", strings.Repeat("a", 63) + ".example"}
	for _, s := range good {
		if !validTarget(s) {
			t.Errorf("validTarget(%q) = false", s)
		}
	}
	bad := []string{"", " ", "host name", "[::1]", "192.0.2.1:862", "-host", "host-", "a..b", ".", "host/x", "ho\\x00st", "höst", strings.Repeat("a", 64) + ".example", strings.Repeat("a.", 127) + "aa"}
	for _, s := range bad {
		if validTarget(s) {
			t.Errorf("validTarget(%q) = true", s)
		}
	}
}

func TestUpperBounds(t *testing.T) {
	_, err := Parse([]byte(`
daemon:
  limits: {max_concurrent_tests: 0, max_watchers: 5000, max_sessions: 100001}
sender:
  enabled: true
  defaults: {interval: 2h, timeout: 90m, control_timeout: 2h, end_delay: 2h, tx_timestamp_wait: 2s}
  sessions:
    - {name: a, target: "bad target", count: 1000000, schedule: {frequency: 48h, jitter: 25h}, labels: {site: "` + strings.Repeat("x", 300) + `"}}
    - {name: b, target: x, schedule: {type: continuous, window: 25h}}
`))
	want := []string{
		"daemon.limits.max_concurrent_tests:", "daemon.limits.max_watchers:",
		"daemon.limits.max_sessions: 100001 is out of range 1-100000",
		"sender.defaults.interval: 2h0m0s exceeds 1h0m0s", "sender.defaults.timeout:", "sender.defaults.control_timeout:",
		"sender.defaults.end_delay:", "sender.defaults.tx_timestamp_wait:",
		`sender.sessions[0].target: "bad target" is neither`, "sender.sessions[0].schedule.frequency: 48h0m0s exceeds",
		"sender.sessions[0].schedule.jitter:", "sender.sessions[0].labels.site: label value",
		"sender.sessions[1].schedule.window: 25h0m0s exceeds",
	}
	if err == nil {
		t.Fatal("accepted")
	}
	for _, w := range want {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("missing %q in:\n%v", w, err)
		}
	}
}

// TestReadBuffer: the receive buffers are sizes, 0 (the default) or from 4 KiB
// to 512 MiB.
func TestReadBuffer(t *testing.T) {
	if c := Default(); c.Sender.ReadBuffer != 0 || c.Reflector.ReadBuffer != 0 {
		t.Errorf("defaults = %d, %d; want 0", c.Sender.ReadBuffer, c.Reflector.ReadBuffer)
	}
	for _, tc := range []struct {
		value string
		want  Size // -1: refused
	}{
		{"0", 0},
		{"4095", -1},
		{"4KiB", 4096},
		{"8MiB", 8 << 20},
		{"512MiB", 512 << 20},
		{"536870913", -1},
	} {
		c, err := Parse([]byte("sender: {read_buffer: " + tc.value + "}\nreflector: {read_buffer: " + tc.value + "}\n"))
		if tc.want >= 0 {
			if err != nil || c.Sender.ReadBuffer != tc.want || c.Reflector.ReadBuffer != tc.want {
				t.Errorf("%s: %v, want %d for both", tc.value, err, tc.want)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), "sender.read_buffer: ") || !strings.Contains(err.Error(), "reflector.read_buffer: ") {
			t.Errorf("%s: error %v, want one for each key", tc.value, err)
		}
	}
}

func TestRunLengthSaturates(t *testing.T) {
	if got := runLength(3, time.Second, time.Second); got != 5*time.Second {
		t.Errorf("runLength = %v", got)
	}
	if got := runLength(1_000_000, 1<<62, time.Second); got <= 0 {
		t.Errorf("runLength overflowed to %v", got)
	}
	if got := runLength(-1, time.Second, 0); got != 0 {
		t.Errorf("runLength(negative) = %v", got)
	}
}

// TestExponentialFrequency: a periodic run with an exponential schedule takes
// count × interval on average only, and the frequency leaves it room.
func TestExponentialFrequency(t *testing.T) {
	const doc = `
sender:
  enabled: true
  defaults: {interval_distribution: %s}
  sessions:
    - {name: a, target: x, count: 100, interval: 100ms, timeout: 2s, schedule: {frequency: %s}}
`
	for _, tt := range []struct{ distribution, frequency, want string }{
		{"fixed", "13s", ""},
		{"exponential", "20800ms", ""},
		{"exponential", "20799ms", "20.799s is shorter than (count + 6√count + 18) × interval + timeout + 1s = 20.8s"},
		{"exponential", "13s", "13s is shorter than"},
	} {
		c, err := Parse(fmt.Appendf(nil, doc, tt.distribution, tt.frequency))
		switch {
		case tt.want == "" && err != nil:
			t.Errorf("%s every %s: %v", tt.distribution, tt.frequency, err)
		case tt.want == "" && c.Sender.Sessions[0].IntervalDistribution != tt.distribution:
			t.Errorf("the session did not inherit %s", tt.distribution)
		case tt.want != "" && (err == nil || !strings.Contains(err.Error(), "sender.sessions[0].schedule.frequency: "+tt.want)):
			t.Errorf("%s every %s: %v, want %q", tt.distribution, tt.frequency, err, tt.want)
		}
	}
}

func TestLoadWarnsWorldWritable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gotwampd.yaml")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o666); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if w := c.Warnings(); len(w) != 1 || !strings.Contains(w[0].String(), "writable by every user") {
		t.Errorf("warnings = %v", w)
	}
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	if c, _ := Load(path); len(c.Warnings()) != 0 {
		t.Errorf("warnings for 0640 = %v", c.Warnings())
	}
}

// FuzzParse: no document makes Parse panic, and whatever it accepts
// validates again and has a session list in step with its names.
func FuzzParse(f *testing.F) {
	f.Add([]byte("version: 1\nsender: {enabled: true}\n"))
	f.Add([]byte(""))
	f.Add([]byte("sender:\n  enabled: true\n  sessions:\n    - {name: a, target: x, schedule: {frequency: 60s}}\n"))
	f.Add([]byte("daemon: {api: {socket_mode: \"0777\"}, metrics: {rtt_buckets: [1ms, 1ms]}}\n"))
	f.Add([]byte("export: {jsonl: {rotate: {max_size: 99999999999GiB}}}\n"))
	f.Add([]byte("sender: {defaults: {dscp: af41, interval: -1s}}\nreflector: {light: {acl: [\"::/0\"]}}\n"))
	f.Fuzz(func(t *testing.T, b []byte) {
		c, err := Parse(b)
		if err != nil {
			return
		}
		if err := c.Validate(); err != nil {
			t.Fatalf("accepted a configuration that does not validate again: %v", err)
		}
	})
}

// TestControlServerValues: max_padding 0 and a pbkdf2_count that is no
// power of 2 are refused at load (B13, B14); every label name the exporter
// uses is reserved (B29).
func TestControlServerValues(t *testing.T) {
	_, err := Parse([]byte(`
reflector:
  control: {max_padding: 0, pbkdf2_count: 3000}
sender:
  enabled: true
  sessions:
    - {name: a, target: x, labels: {stage: s, kind: k, reason: r}}
`))
	if err == nil {
		t.Fatal("accepted")
	}
	for _, w := range []string{
		"reflector.control.max_padding: 0 is out of range", "reflector.control.pbkdf2_count: 3000 is not a power of 2",
		"sender.sessions[0].labels.stage: label name is reserved", "sender.sessions[0].labels.kind: label name is reserved",
		"sender.sessions[0].labels.reason: label name is reserved",
	} {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("missing %q in:\n%v", w, err)
		}
	}
}

// TestNewTestKeys: reflector_sequence takes stateful or copy_sender, and
// RFC 7750 monitoring in both modes.
func TestNewTestKeys(t *testing.T) {
	c, err := Parse([]byte(`
daemon: {clock: {kernel_error: 3us}}
sender:
  enabled: true
  defaults: {reflector_sequence: copy_sender}
  sessions:
    - {name: a, target: x, mode: light, dscp_ecn_monitoring: true, schedule: {frequency: 1m}}
    - {name: b, target: x, mode: full, dscp_ecn_monitoring: true, schedule: {frequency: 1m}}
`))
	if err != nil {
		t.Fatal(err)
	}
	if s := c.Sender.Sessions[1]; s.Mode != "full" || !s.DSCPECNMonitoring {
		t.Errorf("parsed %+v", s.TestParams)
	}
	if s := c.Sender.Sessions[0]; s.ReflectorSequence != "copy_sender" || !s.DSCPECNMonitoring || c.Daemon.Clock.KernelError != 3*time.Microsecond {
		t.Errorf("parsed %+v, kernel_error %v", s.TestParams, c.Daemon.Clock.KernelError)
	}
	_, err = Parse([]byte(`
sender:
  defaults: {reflector_sequence: counter}
  sessions:
    - {name: a, target: x, mode: full, extensions: [dscp_ecn_monitoring]}
`))
	for _, w := range []string{"sender.defaults.reflector_sequence:", `sender.sessions[0].extensions[0]: "dscp_ecn_monitoring" is not one of`} {
		if err == nil || !strings.Contains(err.Error(), w) {
			t.Errorf("missing %q in: %v", w, err)
		}
	}
}

// TestAPITCP: the API over TCP needs the three TLS files as absolute paths
// (ADR 0010); TLS settings without a listen address are only warned of.
func TestAPITCP(t *testing.T) {
	_, err := Parse([]byte(`
daemon:
  api: {tcp: {listen: "0.0.0.0:9443", ca: ca.pem, allowed_names: [""]}}
`))
	for _, w := range []string{
		"daemon.api.tcp.ca: \"ca.pem\" is not an absolute path", "daemon.api.tcp.cert: is required: the API is served over TCP with mutual TLS only",
		"daemon.api.tcp.key: is required", "daemon.api.tcp.allowed_names[0]: is empty",
	} {
		if err == nil || !strings.Contains(err.Error(), w) {
			t.Errorf("missing %q in: %v", w, err)
		}
	}
	if _, err := Parse([]byte(`daemon: {api: {tcp: {listen: "host:9443", ca: /a, cert: /b, key: /c}}}`)); err == nil ||
		!strings.Contains(err.Error(), "daemon.api.tcp.listen") {
		t.Errorf("host name listen: %v", err)
	}
	c, err := Parse([]byte(`daemon: {api: {tcp: {listen: "127.0.0.1:9443", ca: /a, cert: /b, key: /c}}}`))
	if err != nil || !hasWarning(c, "daemon.api.tcp.allowed_names") {
		t.Errorf("no allowed names: %v, warnings %v", err, c.Warnings())
	}
	c, err = Parse([]byte(`daemon: {api: {tcp: {ca: /a}}}`))
	if err != nil || !hasWarning(c, "daemon.api.tcp") {
		t.Errorf("TLS without listen: %v, warnings %v", err, c.Warnings())
	}
	const tcp = `daemon: {api: {tcp: {listen: "127.0.0.1:9443", ca: /a, cert: /b, key: /c, `
	c, err = Parse([]byte(tcp + `read_only_names: [viewer]}}}`))
	if err != nil || hasWarning(c, "daemon.api.tcp.allowed_names") {
		t.Errorf("read-only names only: %v, warnings %v", err, c.Warnings())
	}
	_, err = Parse([]byte(tcp + `allowed_names: [admin, Ops.example], read_only_names: [viewer, " ", ops.example]}}}`))
	for _, w := range []string{"daemon.api.tcp.read_only_names[1]: is empty", `daemon.api.tcp.read_only_names[2]: "ops.example" is in allowed_names too`} {
		if err == nil || !strings.Contains(err.Error(), w) {
			t.Errorf("missing %q in: %v", w, err)
		}
	}
}

// TestDelegation: the bounds of delegated tests have ranges, a name is in one
// list only, and what leaves delegated clients without tests, the bounds
// without an effect or the audit without records is warned of.
func TestDelegation(t *testing.T) {
	_, err := Parse([]byte(`
daemon:
  api: {tcp: {listen: "127.0.0.1:9443", ca: /a, cert: /b, key: /c, allowed_names: [admin], delegated_names: [Admin, agent], read_only_names: [agent]}}
  delegation:
    destinations: [reflector.example, "::ffff:192.0.2.0/120", "::ffff:192.0.2.1", 192.0.2.1]
    max_rate_pps: 1001
    max_packets: 0
    max_duration: 61m
    max_padding: 9001
    max_concurrent: 0
    max_concurrent_per_client: 1025
    budget_packets: 0
    budget_packets_per_client: -1
    control_ports: [0, 862]
    light_ports: [862, 8629-8620]
    sender_ports: []
    budget_period: 25h
`))
	for _, w := range []string{
		`daemon.api.tcp.delegated_names[0]: "Admin" is in allowed_names too`, `daemon.api.tcp.read_only_names[0]: "agent" is in delegated_names too`,
		`daemon.delegation.destinations[0]: "reflector.example"`, "daemon.delegation.destinations[1]: ", "daemon.delegation.destinations[2]: ",
		"daemon.delegation.max_rate_pps: ", "daemon.delegation.max_packets: ", "daemon.delegation.max_duration: ", "daemon.delegation.max_padding: ",
		"daemon.delegation.max_concurrent: ", "daemon.delegation.budget_packets: ", "daemon.delegation.budget_period: ",
		"daemon.delegation.max_concurrent_per_client: ", "daemon.delegation.budget_packets_per_client: ",
		`daemon.delegation.control_ports[0]: port range "0" is not a port or first-last`, "daemon.delegation.light_ports[1]: ", "daemon.delegation.sender_ports: is empty",
	} {
		if err == nil || !strings.Contains(err.Error(), w) {
			t.Errorf("missing %q in: %v", w, err)
		}
	}
	if err == nil || strings.Contains(err.Error(), "destinations[3]") || strings.Contains(err.Error(), "control_ports[1]") {
		t.Errorf("a single address or port is refused: %v", err)
	}
	const tcp = `daemon: {api: {tcp: {listen: "127.0.0.1:9443", ca: /a, cert: /b, key: /c, delegated_names: [agent]}}`
	for doc, path := range map[string]string{
		tcp + `}`: "daemon.delegation.destinations",
		tcp + `, delegation: {destinations: [192.0.2.0/24]}}`:                       "",
		tcp + `, delegation: {destinations: ["::/0"]}}`:                             "daemon.delegation.destinations[0]",
		tcp + `, delegation: {destinations: [192.0.2.0/24]}, log: {level: warn}}`:   "daemon.log.level",
		`daemon: {delegation: {destinations: [192.0.2.0/24]}, log: {level: debug}}`: "",
	} {
		c, err := Parse([]byte(doc))
		if err != nil {
			t.Errorf("%s: %v", doc, err)
			continue
		}
		if path == "" && len(c.Warnings()) > 0 || path != "" && !hasWarning(c, path) {
			t.Errorf("%s: warnings %v, want one of %q", doc, c.Warnings(), path)
		}
	}
}

// TestDelegationWarnings: gotwampd warns where one client can use up what all
// have, of ports that open more than reflectors, and where a delegated test
// that names no port is always refused.
func TestDelegationWarnings(t *testing.T) {
	const two = `daemon: {api: {tcp: {listen: "127.0.0.1:9443", ca: /a, cert: /b, key: /c, delegated_names: [agent, other]}}, delegation: {destinations: [192.0.2.0/24]`
	const one = `daemon: {delegation: {destinations: [192.0.2.0/24]`
	const on = "}}\nsender: {enabled: true, defaults: {"
	const path = "daemon.delegation."
	for doc, want := range map[string][]string{
		two + `}}`: {path + "max_concurrent_per_client", path + "budget_packets_per_client"},
		two + `, max_concurrent_per_client: 1, budget_packets_per_client: 10000}}`: nil,
		one + `, max_concurrent_per_client: 3, budget_packets_per_client: 10001}}`: {path + "max_concurrent_per_client", path + "budget_packets_per_client"},
		one + `, control_ports: [1-65535], light_ports: [1-861, 862-65535]}}`:      {path + "control_ports", path + "light_ports"},
		one + `, control_ports: [], light_ports: []}}`:                             nil,
		one + on + `}}`: nil,
		one + on + `control_port: 8620, receiver_port: 20000}}`:                                      {path + "control_ports"},
		one + `, control_ports: [862, 8620-8629]` + on + `control_port: 8620}}`:                      nil,
		one + on + `mode: light}}`:                                                                   nil,
		one + on + `mode: light, control_port: 8620, receiver_port: 20000}}`:                         {path + "light_ports"},
		one + `, light_ports: []` + on + `profile: srlinux-stamp}}`:                                  {path + "light_ports"},
		one + on + `sender_port: 53}}`:                                                               {path + "sender_ports"},
		one + on + `sender_port_range: 1000-2000}}`:                                                  {path + "sender_ports"},
		one + `, sender_ports: [20000-29999, 30000-40000]` + on + `sender_port_range: 25000-35000}}`: nil,
	} {
		c, err := Parse([]byte(doc))
		if err != nil {
			t.Errorf("%s: %v", doc, err)
			continue
		}
		var got []string
		for _, w := range c.Warnings() {
			got = append(got, w.Path)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: warnings %v, want %v", doc, c.Warnings(), want)
		}
	}
}

// TestRunLength: end_delay counts in Full only, and an exponential schedule
// has the bound of the validation.
func TestRunLength(t *testing.T) {
	p := TestParams{Mode: "full", Count: 10, Interval: time.Second, Timeout: 2 * time.Second, EndDelay: 3 * time.Second}
	if got := p.RunLength(); got != 16*time.Second {
		t.Errorf("full: %v", got)
	}
	p.Mode = "light"
	if got := p.RunLength(); got != 13*time.Second {
		t.Errorf("light: %v", got)
	}
	p.IntervalDistribution = "exponential"
	if got := p.RunLength(); got < 30*time.Second || got > 60*time.Second {
		t.Errorf("exponential: %v", got)
	}
}

// TestSecretFileModes: Load refuses a private key or a keys file others may
// read, and one that does not exist.
func TestSecretFileModes(t *testing.T) {
	dir := t.TempDir()
	secret := func(name string, mode os.FileMode) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x"), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, mode); err != nil { // past the umask
			t.Fatal(err)
		}
		return p
	}
	ok, open := secret("ok.key", 0o600), secret("open.key", 0o640)
	load := func(doc string) error {
		p := filepath.Join(dir, "gotwampd.yaml")
		if err := os.WriteFile(p, []byte(doc), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := Load(p)
		return err
	}
	if err := load("daemon: {api: {tcp: {listen: \"127.0.0.1:9443\", ca: " + ok + ", cert: " + ok + ", key: " + ok + "}}}\nreflector: {control: {keys_file: " + ok + "}}\n"); err != nil {
		t.Errorf("0600 files: %v", err)
	}
	err := load("daemon: {api: {tcp: {listen: \"127.0.0.1:9443\", ca: " + ok + ", cert: " + ok + ", key: " + open + "}}}\n" +
		"sender: {keys_file: " + filepath.Join(dir, "none") + "}\nreflector: {control: {keys_file: " + open + "}}\n")
	for _, w := range []string{"daemon.api.tcp.key: " + open + " has mode -rw-r-----", "sender.keys_file:", "reflector.control.keys_file: " + open} {
		if err == nil || !strings.Contains(err.Error(), w) {
			t.Errorf("missing %q in: %v", w, err)
		}
	}
}

// TestSecurityKeys: a mode other than unauthenticated needs a KeyID and
// sender.keys_file, and is warned of as not implemented yet.
func TestSecurityKeys(t *testing.T) {
	_, err := Parse([]byte(`
sender:
  enabled: true
  defaults: {security: authenticated, key_id: "` + strings.Repeat("k", 81) + `"}
  sessions:
    - {name: a, target: x, security: tls, schedule: {frequency: 1m}}
`))
	for _, w := range []string{
		"sender.defaults.key_id: is not UTF-8 of at most 80 octets", "sender.keys_file: is required with security authenticated",
		`sender.sessions[0].security: "tls" is not one of`,
	} {
		if err == nil || !strings.Contains(err.Error(), w) {
			t.Errorf("missing %q in: %v", w, err)
		}
	}
	_, err = Parse([]byte(`
sender:
  enabled: true
  keys_file: /etc/gotwamp/keys.pfs
  sessions:
    - {name: a, target: x, security: mixed, key_id: alice, schedule: {frequency: 1m}}
    - {name: b, target: x, security: encrypted, schedule: {frequency: 1m}}
`))
	if err == nil || !strings.Contains(err.Error(), "sender.sessions[1].key_id: is required with security encrypted") {
		t.Errorf("no key id: %v", err)
	}
	c, err := Parse([]byte(`
sender:
  enabled: true
  keys_file: /etc/gotwamp/keys.pfs
  sessions:
    - {name: a, target: x, security: mixed, key_id: alice, schedule: {frequency: 1m}}
`))
	if err != nil || len(c.Warnings()) != 0 {
		t.Errorf("mixed with a key: %v, warnings %v", err, c.Warnings())
	}
	// TWAMP Light is unauthenticated only: a Light session asking for a
	// mode is refused, one inheriting it from the defaults ignores it.
	_, err = Parse([]byte(`
sender:
  enabled: true
  keys_file: /etc/gotwamp/keys.pfs
  defaults: {security: authenticated, key_id: alice}
  sessions:
    - {name: a, target: x, mode: light, schedule: {frequency: 1m}}
    - {name: b, target: x, mode: light, security: encrypted, schedule: {frequency: 1m}}
`))
	if err == nil || strings.Contains(err.Error(), "sender.sessions[0]") || !strings.Contains(err.Error(), "sender.sessions[1].security: TWAMP Light is unauthenticated only") {
		t.Errorf("light with security: %v", err)
	}
	// The Light session that inherits a mode reports what it runs with; the
	// Full one next to it keeps what it inherits.
	c, err = Parse([]byte(`
sender:
  enabled: true
  keys_file: /etc/gotwamp/keys.pfs
  defaults: {security: authenticated, key_id: alice}
  sessions:
    - {name: a, target: x, mode: light, schedule: {frequency: 1m}}
    - {name: b, target: x, schedule: {frequency: 1m}}
`))
	if err != nil {
		t.Fatalf("light inheriting security: %v", err)
	}
	if a, b := c.Sender.Sessions[0], c.Sender.Sessions[1]; a.Security != "unauthenticated" || a.KeyID != "" || b.Security != "authenticated" || b.KeyID != "alice" {
		t.Errorf("security %q key %q (Light), %q key %q (Full)", a.Security, a.KeyID, b.Security, b.KeyID)
	}
	if _, err := Parse([]byte("sender: {keys_file: /k, defaults: {mode: light, security: mixed, key_id: a}}\n")); err == nil ||
		!strings.Contains(err.Error(), "sender.defaults.security: TWAMP Light") {
		t.Errorf("light defaults with security: %v", err)
	}
}

// TestControlModes: the modes the control server offers, and their keys.
func TestControlModes(t *testing.T) {
	for _, tc := range []struct {
		doc  string
		want []string
	}{
		{"reflector: {control: {}}", []string{"unauthenticated"}},
		{"reflector: {control: {keys_file: /k}}", []string{"unauthenticated", "authenticated", "encrypted", "mixed"}},
		{"reflector: {control: {keys_file: /k, modes: [encrypted]}}", []string{"encrypted"}},
	} {
		c, err := Parse([]byte(tc.doc))
		if err != nil || !slices.Equal(c.Reflector.Control.OfferedModes(), tc.want) {
			t.Errorf("%s: %v, %v", tc.doc, err, c)
		}
	}
	_, err := Parse([]byte("reflector: {control: {modes: [authenticated, tls, authenticated]}}"))
	for _, w := range []string{
		"modes[0]: authenticated needs reflector.control.keys_file", `modes[1]: "tls" is not one of`, `modes[2]: "authenticated" is listed twice`,
	} {
		if err == nil || !strings.Contains(err.Error(), w) {
			t.Errorf("missing %q in: %v", w, err)
		}
	}
	c, err := Parse([]byte("reflector: {control: {keys_file: /k, modes: [unauthenticated]}}"))
	if err != nil || !hasWarning(c, "reflector.control.keys_file") {
		t.Errorf("unused keys: %v, %v", err, c.Warnings())
	}
}

// TestHardwareKeys: daemon.hardware_interface and clock.hardware_error.
func TestHardwareKeys(t *testing.T) {
	c, err := Parse([]byte("daemon: {timestamping: hardware, hardware_interface: eth0, clock: {hardware_error: 2us}}"))
	if err != nil || c.Daemon.HardwareInterface != "eth0" || c.Daemon.Clock.HardwareError != 2*time.Microsecond || len(c.Warnings()) != 0 {
		t.Errorf("hardware: %v, %+v, %v", err, c, c.Warnings())
	}
	if Default().Daemon.Clock.HardwareError != time.Microsecond {
		t.Error("hardware_error default is not 1us")
	}
	c, err = Parse([]byte("daemon: {hardware_interface: eth0}"))
	if err != nil || !hasWarning(c, "daemon.hardware_interface") {
		t.Errorf("interface without hardware: %v, %v", err, c.Warnings())
	}
	if _, err := Parse([]byte("daemon: {timestamping: hardware, hardware_interface: \"a/b\", clock: {hardware_error: -1us}}")); err == nil ||
		!strings.Contains(err.Error(), "daemon.hardware_interface") || !strings.Contains(err.Error(), "daemon.clock.hardware_error") {
		t.Errorf("bad hardware keys: %v", err)
	}
	c, err = Parse([]byte("export: {jsonl: {enabled: true, rotate: {daily: true}}}"))
	if err != nil || !c.Export.JSONL.Rotate.Daily {
		t.Errorf("daily: %v", err)
	}
}

// TestInterfaceKeys: every interface key takes an interface name, a session
// inherits that of sender.defaults unless it names its own, "" included, and
// one address takes a Light listener per interface.
func TestInterfaceKeys(t *testing.T) {
	c, err := Parse([]byte(`
sender:
  enabled: true
  defaults: {interface: vrf-a}
  sessions:
    - {name: inherits, target: x, schedule: {frequency: 60s}}
    - {name: own, target: x, interface: eth0.100, schedule: {frequency: 60s}}
    - {name: none, target: x, interface: "", schedule: {frequency: 60s}}
reflector:
  control: {interface: fifteen-octets_}
  light:
    listeners:
      - {listen: "0.0.0.0:862", interface: vrf-a}
      - {listen: "0.0.0.0:862", interface: vrf-b}
      - {listen: "0.0.0.0:863"}
`))
	if err != nil || len(c.Warnings()) != 0 {
		t.Fatalf("%v, %v", err, c.Warnings())
	}
	for i, want := range []string{"vrf-a", "eth0.100", ""} {
		if s := c.Sender.Sessions[i]; s.Interface != want {
			t.Errorf("session %s has interface %q, want %q", s.Name, s.Interface, want)
		}
	}

	_, err = Parse([]byte(`
sender:
  enabled: true
  defaults: {interface: a/b}
  sessions:
    - {name: a, target: x, interface: "a b", schedule: {frequency: 60s}}
    - {name: b, target: x, interface: "a\0b", schedule: {frequency: 60s}}
reflector:
  control: {interface: sixteen-octets__}
  light:
    listeners:
      - {listen: "0.0.0.0:862", interface: vrf-a}
      - {listen: "0.0.0.0:862", interface: vrf-a}
      - {listen: "0.0.0.0:862"}
      - {listen: "0.0.0.0:863"}
      - {listen: "0.0.0.0:863", interface: vrf-a}
      - {listen: "0.0.0.0:864", interface: "a\tb"}
`))
	if err == nil {
		t.Fatal("Parse accepted bad interface keys")
	}
	for _, want := range []string{
		`sender.defaults.interface: "a/b" is not an interface name`,
		`sender.sessions[0].interface: "a b" is not an interface name`,
		`sender.sessions[1].interface: "a\x00b" is not an interface name`,
		`reflector.control.interface: "sixteen-octets__" is not an interface name`,
		"reflector.light.listeners[1]: 0.0.0.0:862 is listed twice",
		"reflector.light.listeners[2]: 0.0.0.0:862 is listed with and without an interface",
		"reflector.light.listeners[4]: 0.0.0.0:863 is listed with and without an interface",
		`reflector.light.listeners[5].interface: "a\tb" is not an interface name`,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in:\n%v", want, err)
		}
	}
}

func hasWarning(c *Config, path string) bool {
	if c == nil {
		return false
	}
	for _, w := range c.Warnings() {
		if w.Path == path {
			return true
		}
	}
	return false
}

// TestReflectorWithoutListeners: a reflector role with no address to listen
// on is accepted, with a warning, since it reflects nothing.
func TestReflectorWithoutListeners(t *testing.T) {
	c, err := Parse([]byte("reflector: {control: {listen: []}, light: {listeners: []}}\n"))
	if err != nil || !hasWarning(c, "reflector") {
		t.Errorf("no listeners: %v, warnings %v", err, c.Warnings())
	}
	if c, err := Parse([]byte("reflector: {control: {listen: []}}\n")); err != nil || hasWarning(c, "reflector") {
		t.Errorf("Light listeners only: %v, warnings %v", err, c.Warnings())
	}
}

// TestExtensionKeys: the TWAMP extensions of Full tests, STAMP of Light
// ones, and what the reflector offers.
func TestExtensionKeys(t *testing.T) {
	c, err := Parse([]byte(`
sender:
  enabled: true
  defaults: {extensions: [individual_session_control, symmetrical_size], octets_to_reflect: 2}
  sessions:
    - {name: full, target: x, schedule: {frequency: 1m}}
    - {name: light, target: x, mode: light, stamp: true, ssid: 7, stamp_tlvs: [location, class_of_service], dscp: ef, schedule: {frequency: 1m}}
reflector: {light: {stamp: true, stamp_location: false}}
`))
	if err != nil {
		t.Fatal(err)
	}
	full, light := c.Sender.Sessions[0], c.Sender.Sessions[1]
	if len(full.Extensions) != 2 || full.OctetsToReflect != 2 || len(light.Extensions) != 0 || light.OctetsToReflect != 0 ||
		!light.STAMP || light.SSID != 7 || !c.Reflector.Light.STAMP || c.Reflector.Light.STAMPLocation || !Default().Reflector.Light.STAMPLocation ||
		!slices.Equal(STAMPTLVs(light.STAMPTLVs), []wire.TLVType{wire.TLVLocation, wire.TLVClassOfService}) {
		t.Errorf("parsed: full %+v, light %+v", full.TestParams, light.TestParams)
	}
	// Required extensions are asked for too, in Full tests only, and leave
	// the defaults alone.
	c, err = Parse([]byte(`
sender:
  enabled: true
  defaults: {extensions: [reflect_octets], require_extensions: [reflect_octets, dscp_ecn_monitoring]}
  sessions:
    - {name: inherits, target: x, schedule: {frequency: 1m}}
    - {name: own, target: x, require_extensions: [symmetrical_size], schedule: {frequency: 1m}}
    - {name: light, target: x, mode: light, schedule: {frequency: 1m}}
`))
	if err != nil {
		t.Fatal(err)
	}
	inherits, own, light := c.Sender.Sessions[0], c.Sender.Sessions[1], c.Sender.Sessions[2]
	if !slices.Equal(inherits.Extensions, []string{"reflect_octets"}) || !inherits.DSCPECNMonitoring || len(inherits.RequireExtensions) != 2 ||
		!slices.Equal(own.Extensions, []string{"reflect_octets", "symmetrical_size"}) || own.DSCPECNMonitoring ||
		len(light.RequireExtensions) != 0 || light.DSCPECNMonitoring || len(c.Sender.Defaults.Extensions) != 1 {
		t.Errorf("required extensions: inherited %+v, own %+v, light %+v", inherits.TestParams, own.TestParams, light.TestParams)
	}
	if got := Default().Reflector.Control.Extensions; !slices.Equal(got, []string{"individual_session_control", "reflect_octets", "symmetrical_size", "dscp_ecn_monitoring", "ptpv2_timestamp"}) {
		t.Errorf("offered by default: %v", got)
	}
	_, err = Parse([]byte(`
sender:
  enabled: true
  defaults: {mode: light}
  sessions:
    - {name: a, target: x, mode: light, extensions: [reflect_octets], schedule: {frequency: 1m}}
    - {name: b, target: x, mode: full, stamp: true, schedule: {frequency: 1m}}
    - {name: c, target: x, mode: light, ssid: 9, stamp: false, schedule: {frequency: 1m}}
    - {name: d, target: x, mode: full, extensions: [tls, tls], octets_to_reflect: 70000, schedule: {frequency: 1m}}
    - {name: e, target: x, mode: light, stamp: true, padding: 2, schedule: {frequency: 1m}}
    - {name: f, target: x, mode: light, stamp: true, dscp_ecn_monitoring: true, schedule: {frequency: 1m}}
    - {name: g, target: x, mode: light, require_extensions: [symmetrical_size], schedule: {frequency: 1m}}
    - {name: h, target: x, mode: full, require_extensions: [stamp], schedule: {frequency: 1m}}
reflector: {control: {extensions: [stamp]}, light: {stamp: true, dscp_ecn_monitoring: true}}
`))
	for _, w := range []string{
		"sender.sessions[0].extensions: does not apply to light mode", "sender.sessions[1].stamp: does not apply to full mode",
		"sender.sessions[2].ssid: needs stamp", `sender.sessions[3].extensions[0]: "tls" is not one of`,
		`sender.sessions[3].extensions[1]: "tls" is listed twice`, "sender.sessions[3].octets_to_reflect: 70000 is out of range",
		"sender.sessions[4].padding: 2 is shorter than the 4-octet STAMP", "sender.sessions[5].stamp: excludes dscp_ecn_monitoring",
		"sender.sessions[6].require_extensions: does not apply to light mode", `sender.sessions[7].require_extensions[0]: "stamp" is not one of`,
		`reflector.control.extensions[0]: "stamp" is not one of`, "reflector.light.stamp: excludes dscp_ecn_monitoring",
	} {
		if err == nil || !strings.Contains(err.Error(), w) {
			t.Errorf("missing %q in: %v", w, err)
		}
	}
}

// TestSTAMPTLVs: the TLVs a STAMP test asks with (RFC 8972), and the DSCP of
// the replies that one of them carries.
func TestSTAMPTLVs(t *testing.T) {
	c, err := Parse([]byte(`
sender:
  enabled: true
  defaults: {mode: light, stamp: true, dscp: ef, stamp_tlvs: [class_of_service], stamp_reply_dscp: 10}
  sessions:
    - {name: inherits, target: x, schedule: {frequency: 1m}}
    - {name: follows, target: x, stamp_reply_dscp: "", schedule: {frequency: 1m}}
    - {name: named, target: x, stamp_reply_dscp: cs1, schedule: {frequency: 1m}}
    - {name: other, target: x, stamp_tlvs: [location], schedule: {frequency: 1m}}
    - {name: none, target: x, stamp_tlvs: [], schedule: {frequency: 1m}}
    - {name: full, target: x, mode: full, schedule: {frequency: 1m}}
    - {name: twamp, target: x, stamp: false, schedule: {frequency: 1m}}
`))
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []struct {
		tlvs  int
		dscp  DSCP
		asked bool
	}{{1, 10, true}, {1, 46, true}, {1, 8, true}, {1, 0, false}, {0, 0, false}, {0, 0, false}, {0, 0, false}} {
		p := c.Sender.Sessions[i].TestParams
		if d, ok := p.ReplyDSCP(); len(p.STAMPTLVs) != want.tlvs || d != want.dscp || ok != want.asked {
			t.Errorf("session %d: tlvs %v, reply dscp %d (%v), want %+v", i, p.STAMPTLVs, d, ok, want)
		}
	}
	// A test that turns STAMP off drops the TLVs and the reply DSCP it
	// inherits, which a request through the API could not clear.
	if p := c.Sender.Sessions[6].TestParams; p.STAMP || p.STAMPTLVs != nil || p.STAMPReplyDSCP != "" {
		t.Errorf("without stamp: tlvs %v, reply dscp %q", p.STAMPTLVs, p.STAMPReplyDSCP)
	}
	_, err = Parse([]byte(`
sender:
  enabled: true
  defaults: {mode: light}
  sessions:
    - {name: a, target: x, stamp_tlvs: [location], schedule: {frequency: 1m}}
    - {name: b, target: x, stamp: true, stamp_tlvs: [hmac, location, location], schedule: {frequency: 1m}}
    - {name: c, target: x, stamp: true, stamp_reply_dscp: 10, schedule: {frequency: 1m}}
    - {name: d, target: x, stamp: true, stamp_tlvs: [class_of_service], stamp_reply_dscp: "64", schedule: {frequency: 1m}}
    - {name: e, target: x, mode: full, stamp_tlvs: [location], schedule: {frequency: 1m}}
`))
	for _, w := range []string{
		"sender.sessions[0].stamp_tlvs: needs stamp", `sender.sessions[1].stamp_tlvs[0]: "hmac" is not one of`,
		`sender.sessions[1].stamp_tlvs[2]: "location" is listed twice`, "sender.sessions[2].stamp_tlvs: lacks class_of_service",
		"sender.sessions[3].stamp_reply_dscp: dscp 64 is out of range", "sender.sessions[4].stamp_tlvs: needs stamp",
	} {
		if err == nil || !strings.Contains(err.Error(), w) {
			t.Errorf("missing %q in: %v", w, err)
		}
	}
	// The TLVs count for the size of the packets: 44 + 60 + 1368 = 1472.
	size := func(padding int) []Problem {
		c, err := Parse(fmt.Appendf(nil, `
sender: {enabled: true, sessions: [{name: a, target: x, mode: light, stamp: true, stamp_tlvs: [location], padding: %d, schedule: {frequency: 1m}}]}
`, padding))
		if err != nil {
			t.Fatal(err)
		}
		return c.Warnings()
	}
	if fits, long := size(1368), size(1369); len(fits) != 0 || len(long) != 1 {
		t.Errorf("warnings %v and %v, want one for the longer packet", fits, long)
	}
}

// TestStoreKeys: the result store.
func TestStoreKeys(t *testing.T) {
	c, err := Parse([]byte("store: {backend: sqlite, sqlite: {path: /var/lib/x.db, retention: 0s, max_size: 1GiB, on_corrupt: fail}}"))
	if err != nil || c.Store.Backend != "sqlite" || c.Store.SQLite.Path != "/var/lib/x.db" || c.Store.SQLite.Retention != 0 ||
		c.Store.SQLite.MaxSize != 1<<30 || c.Store.SQLite.OnCorrupt != "fail" {
		t.Errorf("sqlite: %v, %+v", err, c.Store)
	}
	if d := Default().Store; d.Backend != "memory" || d.SQLite.Retention != 30*24*time.Hour || d.SQLite.OnCorrupt != "reset" {
		t.Errorf("defaults: %+v", d)
	}
	_, err = Parse([]byte("store: {backend: sqlite, sqlite: {path: x.db, retention: -1h, on_corrupt: ignore}}"))
	for _, w := range []string{"store.sqlite.path", "store.sqlite.retention", "store.sqlite.on_corrupt"} {
		if err == nil || !strings.Contains(err.Error(), w) {
			t.Errorf("missing %q in: %v", w, err)
		}
	}
	if _, err := Parse([]byte("store: {backend: redis}")); err == nil || !strings.Contains(err.Error(), "store.backend") {
		t.Errorf("unknown backend: %v", err)
	}
	// The daemon keeps the session definitions as JSON: they must come back.
	c, err = Parse([]byte(`
sender:
  enabled: true
  sessions:
    - {name: a, target: x, labels: {site: t}, extensions: [symmetrical_size], schedule: {frequency: 1m, jitter: 5s}}
`))
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(c.Sender.Sessions[0])
	if err != nil {
		t.Fatal(err)
	}
	var back Session
	if err := json.Unmarshal(b, &back); err != nil || !reflect.DeepEqual(back, c.Sender.Sessions[0]) {
		t.Errorf("JSON round trip: %v\n got %+v\nwant %+v", err, back, c.Sender.Sessions[0])
	}
}

// TestControlProtectionKeys: setup_timeout, max_connections_per_source,
// rate_limit_pps and sender_address have ranges, and defaults that keep earlier files valid.
func TestControlProtectionKeys(t *testing.T) {
	parse := func(control string) (*Config, error) {
		return Parse([]byte("reflector: {control: {" + control + "}}"))
	}
	c, err := parse("servwait: 10s") // below the default setup_timeout
	if err != nil {
		t.Fatal(err)
	}
	if s := c.Reflector.Control; s.SetupTimeout != 30*time.Second || s.MaxConnectionsPerSource != 0 || s.RateLimitPPS != 0 || s.SenderAddress != "any" {
		t.Errorf("defaults = %+v", s)
	}
	c, err = parse("setup_timeout: 1s, max_connections_per_source: 8, rate_limit_pps: 500, sender_address: peer")
	if err != nil {
		t.Fatal(err)
	}
	if s := c.Reflector.Control; s.SetupTimeout != time.Second || s.MaxConnectionsPerSource != 8 || s.RateLimitPPS != 500 || s.SenderAddress != "peer" {
		t.Errorf("values = %+v", s)
	}
	for in, want := range map[string]string{
		"setup_timeout: 0s":              "reflector.control.setup_timeout: 0s is out of range 1s-1h0m0s",
		"setup_timeout: 999ms":           "reflector.control.setup_timeout: 999ms is out of range",
		"setup_timeout: 61m":             "reflector.control.setup_timeout: 1h1m0s is out of range",
		"max_connections_per_source: -1": "reflector.control.max_connections_per_source: -1 is out of range",
		"rate_limit_pps: -1":             "reflector.control.rate_limit_pps: -1 is out of range 0-100000000",
		"rate_limit_pps: 100000001":      "reflector.control.rate_limit_pps: 100000001 is out of range",
		"sender_address: self":           `reflector.control.sender_address: "self" is not one of any, peer`,
	} {
		if _, err := parse(in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", in, err, want)
		}
	}
}

// TestReflectorSourceLimits: the limits per source of the reflector are off by
// default, have ranges, and count an IPv6 source by a /64 unless told otherwise.
func TestReflectorSourceLimits(t *testing.T) {
	parse := func(reflector string) (*Config, error) {
		return Parse([]byte("reflector: {" + reflector + "}"))
	}
	for in, want := range map[string][3]int{
		"":                                      {0, 0, 64},
		"control: {max_sessions_per_source: 0}": {0, 0, 64},
		"control: {max_sessions_per_source: 1000000}": {1_000_000, 0, 64},
		"light: {max_flows_per_source: 0}":            {0, 0, 64},
		"light: {max_flows_per_source: 100000000}":    {0, 100_000_000, 64},
		"ipv6_source_prefix: 32":                      {0, 0, 32},
		"ipv6_source_prefix: 128":                     {0, 0, 128},
	} {
		c, err := parse(in)
		if err != nil {
			t.Errorf("%s: %v", in, err)
			continue
		}
		r := c.Reflector
		if got := [3]int{r.Control.MaxSessionsPerSource, r.Light.MaxFlowsPerSource, r.IPv6SourcePrefix}; got != want {
			t.Errorf("%s: %v, want %v", in, got, want)
		}
	}
	for in, want := range map[string]string{
		"control: {max_sessions_per_source: -1}":      "reflector.control.max_sessions_per_source: -1 is out of range 0-1000000",
		"control: {max_sessions_per_source: 1000001}": "reflector.control.max_sessions_per_source: 1000001 is out of range",
		"light: {max_flows_per_source: -1}":           "reflector.light.max_flows_per_source: -1 is out of range 0-100000000",
		"light: {max_flows_per_source: 100000001}":    "reflector.light.max_flows_per_source: 100000001 is out of range",
		"ipv6_source_prefix: 0":                       "reflector.ipv6_source_prefix: 0 is out of range 32-128",
		"ipv6_source_prefix: 31":                      "reflector.ipv6_source_prefix: 31 is out of range",
		"ipv6_source_prefix: 129":                     "reflector.ipv6_source_prefix: 129 is out of range",
	} {
		if _, err := parse(in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", in, err, want)
		}
	}
}

// TestMaxPBKDF2Count: sessions inherit max_pbkdf2_count from sender.defaults,
// and it is bounded on both sides.
func TestMaxPBKDF2Count(t *testing.T) {
	parse := func(defaults, session string) (*Config, error) {
		return Parse([]byte("sender: {enabled: true, defaults: {" + defaults + "}, sessions: [{name: a, target: x, schedule: {frequency: 60s}" + session + "}]}"))
	}
	for _, tc := range []struct {
		defaults, session string
		want              int
	}{
		{"", "", 32768},
		{"max_pbkdf2_count: 65536", "", 65536},
		{"max_pbkdf2_count: 65536", ", max_pbkdf2_count: 1024", 1024},
		{"", ", max_pbkdf2_count: 4194304", 4194304},
	} {
		c, err := parse(tc.defaults, tc.session)
		if err != nil {
			t.Fatal(err)
		}
		if got := c.Sender.Sessions[0].MaxPBKDF2Count; got != tc.want {
			t.Errorf("defaults {%s}, session {%s}: %d, want %d", tc.defaults, tc.session, got, tc.want)
		}
	}
	for _, v := range []string{"0", "1023", "4194305"} {
		if _, err := parse("max_pbkdf2_count: "+v, ""); err == nil || !strings.Contains(err.Error(), "sender.defaults.max_pbkdf2_count: "+v+" is out of range 1024-4194304") {
			t.Errorf("max_pbkdf2_count %s: %v", v, err)
		}
	}
}

// TestFragmentationWarning checks that the warning counts the header of the
// session's mode before the padding.
func TestFragmentationWarning(t *testing.T) {
	for _, tc := range []struct {
		params string
		warns  bool
	}{
		{"padding: 1458", false},
		{"padding: 1459", true},
		{"padding: 1458, dont_fragment: true", false},
		{"padding: 1424, security: encrypted, key_id: k", false},
		{"padding: 1425, security: encrypted, key_id: k", true},
		{"padding: 1425, security: authenticated, key_id: k", true},
		{"padding: 1425, security: mixed, key_id: k", false},
		{"padding: 1428, mode: light, stamp: true", false},
		{"padding: 1429, mode: light, stamp: true", true},
	} {
		c, err := Parse([]byte("version: 1\nsender:\n  enabled: true\n  keys_file: /etc/gotwamp/keys.pfs\n  sessions:\n    - {name: s, target: 192.0.2.1, schedule: {type: continuous, window: 10s}, " + tc.params + "}\n"))
		if err != nil {
			t.Errorf("%s: %v", tc.params, err)
			continue
		}
		warned := false
		for _, w := range c.Warnings() {
			warned = warned || strings.Contains(w.String(), "fragments on a 1500-octet")
		}
		if warned != tc.warns {
			t.Errorf("%s: warned = %v, want %v (%v)", tc.params, warned, tc.warns, c.Warnings())
		}
	}
}

// TestFragmentationWarningDontFragment checks that the warning does not speak
// of fragments of a test packet that dont_fragment keeps whole, but still of
// those of a longer reply.
func TestFragmentationWarningDontFragment(t *testing.T) {
	for _, tc := range []struct{ params, want string }{
		{"padding: 1459, dont_fragment: true", "sessions[0].padding: 1459 makes the packet larger than 1472 octets, which with dont_fragment is lost on a 1500-octet IPv4 path, or not sent"},
		{"padding: 1458, padding_to_reflect: 1431, dscp_ecn_monitoring: true, extensions: [reflect_octets], dont_fragment: true", "fragments on a 1500-octet"},
	} {
		c, err := Parse([]byte("version: 1\nsender:\n  enabled: true\n  sessions:\n    - {name: s, target: 192.0.2.1, schedule: {type: continuous, window: 10s}, " + tc.params + "}\n"))
		if err != nil {
			t.Fatal(err)
		}
		if got := fmt.Sprint(c.Warnings()); !strings.Contains(got, tc.want) {
			t.Errorf("%s: %s", tc.params, got)
		}
	}
}

// TestMaxSessions: a file with more sessions than daemon.limits.max_sessions
// is refused; the default is 10,000.
func TestMaxSessions(t *testing.T) {
	if n := Default().Daemon.Limits.MaxSessions; n != 10_000 {
		t.Errorf("default = %d, want 10000", n)
	}
	const doc = `
daemon: {limits: {max_sessions: %d}}
sender:
  enabled: true
  sessions:
    - {name: a, target: 192.0.2.1, schedule: {frequency: 60s}}
    - {name: b, target: 192.0.2.2, schedule: {frequency: 60s}}
`
	if _, err := Parse(fmt.Appendf(nil, doc, 2)); err != nil {
		t.Errorf("2 sessions with a limit of 2: %v", err)
	}
	const want = "sender.sessions: 2 sessions exceed daemon.limits.max_sessions (1)"
	if _, err := Parse(fmt.Appendf(nil, doc, 1)); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("2 sessions with a limit of 1: %v, want %q", err, want)
	}
	// An invalid limit is one problem, not two.
	if _, err := Parse(fmt.Appendf(nil, doc, 0)); err == nil || strings.Contains(err.Error(), "exceed") {
		t.Errorf("a limit of 0: %v", err)
	}
}

// TestManyProblems: an error lists every problem of a file that a person
// wrote, and a bounded number of any other.
func TestManyProblems(t *testing.T) {
	for n, want := range map[int]int{maxProblems: maxProblems, maxProblems + 1: maxProblems + 1, 3 * maxProblems: maxProblems + 1} {
		c := Default()
		c.Reflector.Control.ACL = slices.Repeat([]string{"nowhere"}, n)
		var e *Error
		if err := c.Validate(); !errors.As(err, &e) || len(e.Problems) != want {
			t.Fatalf("%d problems are listed as %d, want %d", n, len(e.Problems), want)
		}
		if last := e.Problems[want-1].String(); strings.Contains(last, "not listed") != (n > maxProblems) {
			t.Errorf("%d problems end with %q", n, last)
		}
	}
}

// TestFragmentationWarningReply checks that the warning counts a reply that
// DSCP and ECN Monitoring makes longer than the test packet.
func TestFragmentationWarningReply(t *testing.T) {
	for _, tc := range []struct {
		params string
		warns  bool
	}{
		{"padding: 1458, padding_to_reflect: 1428, dscp_ecn_monitoring: true, extensions: [reflect_octets]", false},
		{"padding: 1458, padding_to_reflect: 1431, dscp_ecn_monitoring: true, extensions: [reflect_octets]", true},
		{"padding: 1458, padding_to_reflect: 1431, extensions: [reflect_octets]", false},
		{"padding: 1458, padding_to_reflect: 1431, dscp_ecn_monitoring: true, extensions: [reflect_octets, symmetrical_size]", false},
	} {
		c, err := Parse([]byte("version: 1\nsender:\n  enabled: true\n  sessions:\n    - {name: s, target: 192.0.2.1, schedule: {type: continuous, window: 10s}, " + tc.params + "}\n"))
		if err != nil {
			t.Errorf("%s: %v", tc.params, err)
			continue
		}
		warned := false
		for _, w := range c.Warnings() {
			warned = warned || strings.Contains(w.String(), "fragments on a 1500-octet")
		}
		if warned != tc.warns {
			t.Errorf("%s: warned = %v, want %v (%v)", tc.params, warned, tc.warns, c.Warnings())
		}
	}
}

// TestSenderAddressPeerWarning checks the warning for the one combination in
// which sender_address: peer protects nothing.
func TestSenderAddressPeerWarning(t *testing.T) {
	for _, tc := range []struct {
		control string
		warns   bool
	}{
		{"sender_address: peer, verify_sender: none", true},
		{"sender_address: peer", false},
		{"sender_address: peer, verify_sender: address_port", false},
		{"verify_sender: none", false},
	} {
		c, err := Parse([]byte("version: 1\nreflector:\n  enabled: true\n  control: {" + tc.control + "}\n"))
		if err != nil {
			t.Errorf("%s: %v", tc.control, err)
			continue
		}
		warned := false
		for _, w := range c.Warnings() {
			warned = warned || strings.Contains(w.String(), "peer gives no protection")
		}
		if warned != tc.warns {
			t.Errorf("%s: warned = %v, want %v (%v)", tc.control, warned, tc.warns, c.Warnings())
		}
	}
}

// TestControlCharacters: free text that ends up on terminals and in logs has
// no control characters, neither in the file nor in a request, and the error
// does not repeat them.
func TestControlCharacters(t *testing.T) {
	const session = "sender: {enabled: true, keys_file: /k, sessions: [{name: a, target: x, schedule: {frequency: 60s}, "
	for _, tc := range []struct{ doc, want string }{
		{session + `labels: {site: "a\e[31m"}}]}`, "sender.sessions[0].labels.site: holds the control character U+001B"},
		{session + `labels: {site: "a\0"}}]}`, "sender.sessions[0].labels.site: holds the control character U+0000"},
		{session + `labels: {site: "a\x1f"}}]}`, "U+001F"},
		{session + `labels: {site: "a\tb"}}]}`, "U+0009"},
		{session + `labels: {site: "a\x7f"}}]}`, "U+007F"},
		{session + `labels: {site: "a\x80"}}]}`, "U+0080"},
		{session + `labels: {site: "a\x9b31m"}}]}`, "U+009B"},
		{session + `labels: {site: "a\x9f"}}]}`, "U+009F"},
		{session + `labels: {site: "a\u202egnp"}}]}`, "sender.sessions[0].labels.site: holds the bidirectional control U+202E; remove it"},
		{session + `labels: {site: "a\u061c"}}]}`, "bidirectional control U+061C"},
		{session + `labels: {site: "a\u200e"}}]}`, "bidirectional control U+200E"},
		{session + `labels: {site: "a\u200f"}}]}`, "bidirectional control U+200F"},
		{session + `labels: {site: "a\u202a"}}]}`, "bidirectional control U+202A"},
		{session + `labels: {site: "a\u2066"}}]}`, "bidirectional control U+2066"},
		{session + `labels: {site: "a\u2069"}}]}`, "bidirectional control U+2069"},
		{session + `labels: {site: "a\u2028b"}}]}`, "sender.sessions[0].labels.site: holds the line separator U+2028; remove it"},
		{session + `labels: {site: "a\u2029b"}}]}`, "sender.sessions[0].labels.site: holds the paragraph separator U+2029; remove it"},
		{session + `security: encrypted, key_id: "a\u202e"}]}`, "sender.sessions[0].key_id: holds the bidirectional control U+202E"},
		{session + `interface: "e\u202e0"}]}`, `sender.sessions[0].interface: "e\u202e0" is not an interface name`},
		{`sender: {enabled: true, sessions: [{name: a, target: "fe80::1%e\u202e", schedule: {frequency: 60s}}]}`, `sender.sessions[0].target: "fe80::1%e\u202e" is neither`},
		{`export: {jsonl: {enabled: true, path: "/r\u2028"}}`, "export.jsonl.path: holds the line separator U+2028"},
		{`export: {otlp: {enabled: true, endpoint: "c:4317", resource_attributes: {"a\u202e": b}}}`, `export.otlp.resource_attributes."a\u202e": holds`},
		{session + `labels: {"a\e[31m": b}}]}`, `sender.sessions[0].labels."a\x1b[31m": label name does not match`},
		{session + `security: encrypted, key_id: "a\e"}]}`, "sender.sessions[0].key_id: holds the control character U+001B"},
		{session + `interface: "e\e0"}]}`, `sender.sessions[0].interface: "e\x1b0" is not an interface name`},
		{`sender: {enabled: true, sessions: [{name: a, target: "fe80::1%e\e0", schedule: {frequency: 60s}}]}`, `sender.sessions[0].target: "fe80::1%e\x1b0" is neither`},
		{`daemon: {api: {socket: "/s\e"}}`, "daemon.api.socket: holds"},
		{`daemon: {api: {socket_group: "g\n"}}`, "daemon.api.socket_group: holds"},
		{`daemon: {metrics: {listen: "\e:9862"}}`, "daemon.metrics.listen: holds"},
		{`daemon: {api: {tcp: {listen: "192.0.2.1:9443", ca: /ca, cert: /cert, key: "/key\e", allowed_names: [a]}}}`, "daemon.api.tcp.key: holds"},
		{`daemon: {api: {tcp: {listen: "192.0.2.1:9443", ca: /ca, cert: /cert, key: /key, allowed_names: ["a\e"]}}}`, "daemon.api.tcp.allowed_names[0]: holds"},
		{`daemon: {api: {tcp: {listen: "[fe80::1%\e]:9443", ca: /ca, cert: /cert, key: /key, allowed_names: [a]}}}`, `daemon.api.tcp.listen: "[fe80::1%\x1b]:9443" is not`},
		{`reflector: {control: {keys_file: "/k\e"}}`, "reflector.control.keys_file: holds"},
		{`export: {jsonl: {enabled: true, path: "/r\e"}}`, "export.jsonl.path: holds"},
		{`store: {backend: sqlite, sqlite: {path: "/r\e"}}`, "store.sqlite.path: holds"},
		{`export: {otlp: {enabled: true, endpoint: "c:4317", tls: {server_name: "c\e"}}}`, "export.otlp.tls.server_name: holds"},
		{`export: {otlp: {enabled: true, endpoint: "c:4317", headers: {"a\e": b}}}`, `export.otlp.headers."a\x1b": header name`},
		{`export: {otlp: {enabled: true, endpoint: "c:4317", resource_attributes: {"a\e": b}}}`, `export.otlp.resource_attributes."a\x1b": holds`},
		{`export: {otlp: {enabled: true, endpoint: "c:4317", resource_attributes: {a: "b\e"}}}`, "export.otlp.resource_attributes.a: holds"},
	} {
		_, err := Parse([]byte(tc.doc))
		if err == nil || !strings.Contains(err.Error(), "(1 problem)") || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s:\n got %v\nwant one problem %q", tc.doc, err, tc.want)
		} else if msg := strings.ReplaceAll(err.Error(), "\n", ""); hasNotText(msg) {
			t.Errorf("%s: the error has a control character: %q", tc.doc, msg)
		}
	}
	// The neighbors of the ranges, and other scripts, are text.
	if _, err := Parse([]byte(session + `labels: {site: " ~\u00a0東京\u061b\u061d\u200d\u2027\u202f\u2065\u206a مرحبا"}, security: encrypted, key_id: "東 京~"}]}`)); err != nil {
		t.Errorf("text without control characters: %v", err)
	}

	// Sessions and tests of the API have the same check.
	d := Default().Sender.Defaults
	d.Resolve(d)
	s := Session{Name: "a", Target: "x", Schedule: Schedule{Frequency: time.Minute}, Labels: map[string]string{"site": "a\x1b"}, TestParams: d}
	if err := ValidateSession(&s); err == nil || !strings.Contains(err.Error(), "session.labels.site: holds the control character U+001B") {
		t.Errorf("ValidateSession: %v", err)
	}
	d.Security, d.KeyID = "encrypted", "a\x1b"
	if err := ValidateTest("x", "", "", &d); err == nil || !strings.Contains(err.Error(), "test.key_id: holds the control character U+001B") {
		t.Errorf("ValidateTest: %v", err)
	}
}

// TestReservedLabelWarning: Prometheus keeps the names that begin with "__".
func TestReservedLabelWarning(t *testing.T) {
	c, err := Parse([]byte("sender: {enabled: true, sessions: [{name: a, target: x, schedule: {frequency: 60s}, labels: {__site: tokyo, _site: a, site__: b}}]}"))
	if err != nil {
		t.Fatal(err)
	}
	if w := c.Warnings(); len(w) != 1 || !strings.HasPrefix(w[0].String(), "sender.sessions[0].labels.__site: is missing from the Prometheus metrics") {
		t.Errorf("warnings = %v", w)
	}
}

// TestJSONLKeys: an empty list of records means the default, which a warning
// says, and max_files tells 0 from a missing key.
func TestJSONLKeys(t *testing.T) {
	for _, tc := range []struct {
		yaml     string
		maxFiles int
		warned   bool
	}{
		{"{enabled: true}", 10, false},
		{"{enabled: true, rotate: {max_size: 1MiB}}", 10, false},
		{"{enabled: true, rotate: {max_files: 0}}", 0, false},
		{"{enabled: true, rotate: {max_files: 1}}", 1, false},
		{"{enabled: true, records: []}", 10, true},
		{"{enabled: true, records: [packet]}", 10, false},
		{"{records: []}", 10, false},
	} {
		c, err := Parse([]byte("export: {jsonl: " + tc.yaml + "}"))
		if err != nil {
			t.Errorf("%s: %v", tc.yaml, err)
			continue
		}
		if got := c.Export.JSONL.Rotate.MaxFiles; got != tc.maxFiles {
			t.Errorf("%s: max_files %d, want %d", tc.yaml, got, tc.maxFiles)
		}
		w := c.Warnings()
		if warned := len(w) == 1 && strings.HasPrefix(w[0].String(), "export.jsonl.records: is empty, which means the default, run_summary, window_summary, run_error: remove the key"); warned != tc.warned || !warned && len(w) > 0 {
			t.Errorf("%s: warnings %v", tc.yaml, w)
		}
	}
}

// TestSecretFileOwnerWarning: Load accepts a secret of another user, and
// warns.
func TestSecretFileOwnerWarning(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root to give a file away")
	}
	dir := t.TempDir()
	keys, file := filepath.Join(dir, "keys.pfs"), filepath.Join(dir, "gotwampd.yaml")
	for path, content := range map[string]string{keys: "alice 00ff\n", file: "sender: {enabled: true, keys_file: " + keys + "}\n"} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for uid, want := range map[int]int{0: 0, 65534: 1} {
		if err := os.Chown(keys, uid, -1); err != nil {
			t.Skip(err)
		}
		c, err := Load(file)
		if err != nil {
			t.Fatal(err)
		}
		w := c.Warnings()
		if len(w) != want || want > 0 && !strings.HasPrefix(w[0].String(), "sender.keys_file: "+keys+" is owned by uid 65534") {
			t.Errorf("owner %d: warnings %v", uid, w)
		}
	}
}

// TestLinkLocalAddresses: a link-local address says nothing without its
// interface. A session with one is loaded, as it always was, with a warning; an
// ad hoc test from one is refused.
func TestLinkLocalAddresses(t *testing.T) {
	const need = " is a link-local address, which no run can "
	for _, tt := range []struct{ session, want string }{
		{`target: "fe80::9"`, "sender.sessions[0].target: fe80::9" + need + "reach without its interface: write that as a zone, as in fe80::9%eth0, or set interface"},
		{`target: "fe80::9%eth0"`, ""},
		{`target: "fe80::9", interface: eth0`, ""},
		{`target: 169.254.0.9`, ""},
		{`target: "fe80::9%eth0", source: "fe80::1"`, "sender.sessions[0].source: fe80::1" + need + "use without its interface: set interface"},
		{`target: "fe80::9%eth0", source: "fe80::1", interface: eth0`, ""},
	} {
		c, err := Parse([]byte("sender: {enabled: true, sessions: [{name: a, schedule: {frequency: 60s}, " + tt.session + "}]}"))
		if err != nil {
			t.Errorf("%s: %v", tt.session, err)
			continue
		}
		got := ""
		if w := c.Warnings(); len(w) > 0 {
			got = w[0].String()
		}
		if got != tt.want {
			t.Errorf("%s: warning %q, want %q", tt.session, got, tt.want)
		}
	}
	p := Default().Sender.Defaults
	for source, want := range map[string]string{
		"fe80::1":      "test.source: fe80::1" + need + "use without its interface: set interface",
		"fe80::1%eth0": `test.source: "fe80::1%eth0" has a zone, which a source address cannot have: write fe80::1, and set interface to its interface`,
		"2001:db8::1":  "",
		"eth0":         `test.source: "eth0" is not an IP address`,
	} {
		if err := ValidateTest("fe80::9%eth0", "", source, &p); (err == nil) != (want == "") || err != nil && !strings.HasSuffix(err.Error(), "\n  "+want) {
			t.Errorf("source %s: %v, want %q", source, err, want)
		}
	}
	p.Interface = "eth0"
	if err := ValidateTest("fe80::9", "", "fe80::1", &p); err != nil {
		t.Errorf("with an interface: %v", err)
	}
}
