package config

import (
	"strings"
	"testing"
)

// TestTimestampFormatKeys: the timestamp format of the sender applies to Full
// and Light alike, requiring the extension asks for it, and what the keys
// refuse.
func TestTimestampFormatKeys(t *testing.T) {
	c, err := Parse([]byte(`
daemon: {clock: {tai_offset: 37s}}
reflector: {light: {timestamp_format: ntp}}
sender:
  enabled: true
  defaults: {timestamp_format: ptpv2}
  sessions:
    - {name: full, target: x, schedule: {frequency: 1m}}
    - {name: stamp, target: x, mode: light, stamp: true, schedule: {frequency: 1m}}
    - {name: ntp, target: x, mode: light, timestamp_format: ntp, schedule: {frequency: 1m}}
    - {name: required, target: x, timestamp_format: ntp, require_extensions: [ptpv2_timestamp], schedule: {frequency: 1m}}
`))
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"ptpv2", "ptpv2", "ntp", "ptpv2"} {
		s := c.Sender.Sessions[i]
		if s.TimestampFormat != want || len(s.Extensions) != 0 {
			t.Errorf("%s: %q, extensions %v; want %q", s.Name, s.TimestampFormat, s.Extensions, want)
		}
	}
	if d := Default(); d.Sender.Defaults.TimestampFormat != "ntp" || d.Reflector.Light.TimestampFormat != "match_sender" || d.Daemon.Clock.TAIOffset != "auto" {
		t.Errorf("defaults: %q, %q, %q", d.Sender.Defaults.TimestampFormat, d.Reflector.Light.TimestampFormat, d.Daemon.Clock.TAIOffset)
	}

	for doc, path := range map[string]string{
		"daemon: {clock: {tai_offset: 1500ms}}":                "daemon.clock.tai_offset",
		"daemon: {clock: {tai_offset: 101s}}":                  "daemon.clock.tai_offset",
		"daemon: {clock: {tai_offset: ''}}":                    "daemon.clock.tai_offset",
		"reflector: {light: {timestamp_format: ptp}}":          "reflector.light.timestamp_format",
		"sender: {defaults: {timestamp_format: match_sender}}": "sender.defaults.timestamp_format",
		"sender: {defaults: {extensions: [ptpv2_timestamp]}}":  "sender.defaults.extensions",
	} {
		if _, err := Parse([]byte(doc)); err == nil || !strings.Contains(err.Error(), path) {
			t.Errorf("%s: %v, want a problem of %s", doc, err, path)
		}
	}
}
