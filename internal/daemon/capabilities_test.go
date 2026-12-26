package daemon

import (
	"path/filepath"
	"strings"
	"testing"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
)

// capabilitiesText lists what c says is enabled, offered or available.
func capabilitiesText(c *gotwampv1.Capabilities) string {
	var on []string
	add := func(ok bool, name string) {
		if ok {
			on = append(on, name)
		}
	}
	for _, r := range c.GetRoles() {
		add(r.GetEnabled(), strings.ToLower(strings.TrimPrefix(r.GetRole().String(), "TWAMP_ROLE_")))
	}
	for _, m := range c.GetSecurityModes() {
		add(m.GetOffered(), m.GetName())
	}
	for _, e := range c.GetExtensions() {
		add(e.GetOffered(), e.GetName())
	}
	for _, s := range c.GetStores() {
		add(s.GetEnabled(), s.GetName())
	}
	for _, x := range c.GetExporters() {
		add(x.GetEnabled(), x.GetName())
	}
	return strings.Join(on, " ")
}

// TestDaemonCapabilities: the report follows the configuration.
func TestDaemonCapabilities(t *testing.T) {
	const reflector = "server session_reflector unauthenticated individual_session_control reflect_octets symmetrical_size dscp_ecn_monitoring ptpv2_timestamp"
	for _, tc := range []struct {
		name string
		edit func(*config.Config)
		want string
	}{
		{"defaults", func(*config.Config) {}, reflector + " memory prometheus"},
		{"sender only", func(c *config.Config) { c.Sender.Enabled, c.Reflector.Enabled = true, false }, "control_client session_sender memory prometheus"},
		{"light only", func(c *config.Config) { c.Reflector.Control.Listen = nil }, "session_reflector memory prometheus"},
		{"some", func(c *config.Config) {
			c.Reflector.Control.Modes, c.Reflector.Control.KeysFile = []string{"encrypted"}, "/k"
			c.Reflector.Control.Extensions = []string{"symmetrical_size"}
			c.Store.Backend, c.Daemon.Metrics.Listen = "sqlite", ""
			c.Export.JSONL.Enabled, c.Export.OTLP.Enabled = true, true
		}, "server session_reflector encrypted symmetrical_size sqlite jsonl otlp"},
	} {
		cfg := config.Default()
		tc.edit(cfg)
		if got := capabilitiesText(daemonCapabilities(cfg, Options{}, tstamp.ModeKernel)); got != tc.want {
			t.Errorf("%s:\n%s\nwant\n%s", tc.name, got, tc.want)
		}
	}
	for mode, want := range map[tstamp.Mode]gotwampv1.Availability{
		tstamp.ModeKernel:   gotwampv1.Availability_AVAILABILITY_UNKNOWN,
		tstamp.ModeHardware: gotwampv1.Availability_AVAILABILITY_AVAILABLE,
	} {
		for _, c := range daemonCapabilities(config.Default(), Options{}, mode).GetTimestamping() {
			if c.GetMode() == gotwampv1.TimestampingMode_TIMESTAMPING_MODE_HARDWARE && c.GetAvailability() != want {
				t.Errorf("sockets on %v: %v, want %v", mode, c, want)
			}
		}
	}
}

// TestGetCapabilities: over the API, the exporters that run are those the
// report lists as enabled.
func TestGetCapabilities(t *testing.T) {
	c := testConfig(t)
	c.Export.JSONL.Enabled, c.Export.JSONL.Path = true, filepath.Join(t.TempDir(), "r.jsonl")
	r := start(t, c, Options{})
	defer r.stop(t)
	client := gotwampv1.NewDaemonServiceClient(r.conn)
	resp, err := client.GetCapabilities(t.Context(), &gotwampv1.GetCapabilitiesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	st, err := client.GetStatus(t.Context(), &gotwampv1.GetStatusRequest{})
	if err != nil {
		t.Fatal(err)
	}
	caps := resp.GetCapabilities()
	if caps.GetVersion() != st.GetVersion() || caps.GetCommit() != st.GetCommit() {
		t.Errorf("version %s (%s), GetStatus has %s (%s)", caps.GetVersion(), caps.GetCommit(), st.GetVersion(), st.GetCommit())
	}
	running := map[string]bool{"prometheus": r.d.MetricsAddr() != nil, "jsonl": st.GetJsonl() != nil, "otlp": st.GetOtlp() != nil}
	if len(caps.GetExporters()) != len(running) {
		t.Errorf("exporters %v", caps.GetExporters())
	}
	for _, x := range caps.GetExporters() {
		if on, ok := running[x.GetName()]; !ok || on != x.GetEnabled() {
			t.Errorf("exporter %v, runs: %v", x, on)
		}
	}
	for _, s := range caps.GetStores() {
		if s.GetEnabled() != (s.GetName() == st.GetStore().GetBackend()) {
			t.Errorf("store %v, the backend is %s", s, st.GetStore().GetBackend())
		}
	}
}
