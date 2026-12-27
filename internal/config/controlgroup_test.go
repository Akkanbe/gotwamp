package config

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// groupConfig is a file with two sessions, of which b has the extra keys.
func groupConfig(a, b string) string {
	const head = "version: 1\nsender:\n  enabled: true\n  sessions:\n"
	const session = "    - {name: %s, target: 192.0.2.10, schedule: {frequency: 60s}%s}\n"
	return head + fmt.Sprintf(session, "a", a) + fmt.Sprintf(session, "b", b)
}

// TestControlGroup: sessions of a group agree on what belongs to the control
// connection, and ask for Individual Session Control.
func TestControlGroup(t *testing.T) {
	const g = ", control_group: g"
	for _, tc := range []struct {
		name, a, b, want string
	}{
		{"same", g, g, ""},
		{"session settings differ", g, g + ", dscp: ef, padding: 100, count: 5, timeout: 1s, receiver_port: 5000, end_delay: 1s, accept_alternate_port: false", ""},
		{"other groups", g + ", control_port: 863", ", control_group: h", ""},
		{"no group", g + ", control_port: 863", "", ""},
		{"order of the extensions", g + ", extensions: [symmetrical_size, reflect_octets]", g + ", extensions: [reflect_octets, symmetrical_size, individual_session_control]", ""},
		{"one address written twice", g + ", source: 192.0.2.1", g + ", source: \"::ffff:192.0.2.1\"", ""},
		{"port", g, g + ", control_port: 863", "sender.sessions[1].control_port: 863 differs from 862 of sender.sessions[0]: the sessions of control_group \"g\" share one control connection"},
		{"source", g, g + ", source: 192.0.2.1", "sender.sessions[1].source"},
		{"interface", g, g + ", interface: eth0", `sender.sessions[1].interface: "eth0" differs from ""`},
		{"timeout", g, g + ", control_timeout: 5s", "sender.sessions[1].control_timeout: 5s differs from 15s"},
		{"count", g, g + ", max_pbkdf2_count: 2048", "sender.sessions[1].max_pbkdf2_count"},
		{"control dscp", g, g + ", control_dscp: 10", "sender.sessions[1].control_dscp"},
		{"monitoring", g, g + ", dscp_ecn_monitoring: true", "sender.sessions[1].dscp_ecn_monitoring"},
		{"format", g, g + ", timestamp_format: ptpv2", "sender.sessions[1].timestamp_format"},
		{"extensions", g, g + ", octets_to_reflect: 7", "sender.sessions[1].extensions: [individual_session_control reflect_octets] differs"},
		{"required", g, g + ", require_extensions: [individual_session_control]", "sender.sessions[1].require_extensions"},
		{"light", g, g + ", mode: light", "sender.sessions[1].control_group: does not apply to light mode"},
		{"name", ", control_group: No", "", `sender.sessions[0].control_group: "No" does not match`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := Parse([]byte(groupConfig(tc.a, tc.b)))
			if tc.want != "" {
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Errorf("err = %v, want %q", err, tc.want)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range c.Sender.Sessions {
				if asks := slices.Contains(s.Extensions, "individual_session_control"); asks != (s.ControlGroup != "") {
					t.Errorf("%s: extensions %v", s.Name, s.Extensions)
				}
			}
		})
	}
	other := strings.Replace(groupConfig(g, g), "name: b, target: 192.0.2.10", "name: b, target: 192.0.2.11", 1)
	if _, err := Parse([]byte(other)); err == nil || !strings.Contains(err.Error(), "sender.sessions[1].target: 192.0.2.11 differs from 192.0.2.10") {
		t.Errorf("two addresses: %v", err)
	}
	host := strings.Replace(other, "192.0.2.11", "reflector.example", 1)
	if _, err := Parse([]byte(host)); err != nil {
		t.Errorf("a host name: %v", err)
	}
	if _, err := Parse([]byte("version: 1\nsender: {defaults: {control_group: g}}\n")); err == nil {
		t.Error("sender.defaults takes a control_group")
	}
}
