package testrun

import (
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/control/server"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

func validTest() *gotwampv1.TestSpec {
	return &gotwampv1.TestSpec{Target: "192.0.2.10", Mode: gotwampv1.Mode_MODE_LIGHT, Count: proto.Uint32(5)}
}

// TestCheckRequest covers every field of an ad hoc request that has a range.
func TestCheckRequest(t *testing.T) {
	cfg := config.Default()
	mod := func(f func(*gotwampv1.TestSpec)) *gotwampv1.TestSpec {
		s := validTest()
		f(s)
		return s
	}
	cases := []struct {
		name string
		spec *gotwampv1.TestSpec
		want string // substring of the message
	}{
		{"nil", nil, "spec is required"},
		{"target empty", mod(func(s *gotwampv1.TestSpec) { s.Target = "" }), "target: is required"},
		{"target syntax", mod(func(s *gotwampv1.TestSpec) { s.Target = "a b" }), "neither an IP address nor a host name"},
		{"target too long", mod(func(s *gotwampv1.TestSpec) { s.Target = strings.Repeat("a", 300) }), "neither"},
		{"mode", mod(func(s *gotwampv1.TestSpec) { s.Mode = 9 }), "mode: unknown value 9"},
		{"ipv", mod(func(s *gotwampv1.TestSpec) { s.Ipv = 7 }), "ipv: unknown value 7"},
		{"interval distribution", mod(func(s *gotwampv1.TestSpec) { s.IntervalDistribution = 3 }), "interval_distribution: unknown"},
		{"padding fill", mod(func(s *gotwampv1.TestSpec) { s.PaddingFill = 8 }), "padding_fill: unknown"},
		{"timestamp format unknown", mod(func(s *gotwampv1.TestSpec) { s.TimestampFormat = 9 }), "timestamp_format: 9 is not a format to send"},
		{"timestamp format mixed", mod(func(s *gotwampv1.TestSpec) { s.TimestampFormat = gotwampv1.TimestampFormat_TIMESTAMP_FORMAT_MIXED }), "timestamp_format: TIMESTAMP_FORMAT_MIXED"},
		{"ptpv2 as an extension", mod(func(s *gotwampv1.TestSpec) {
			s.Mode, s.Extensions = gotwampv1.Mode_MODE_FULL, []gotwampv1.Extension{gotwampv1.Extension_EXTENSION_PTPV2_TIMESTAMP}
		}), "set timestamp_format"},
		{"security unknown", mod(func(s *gotwampv1.TestSpec) { s.Security = 77 }), "security: unknown"},
		{"start time", mod(func(s *gotwampv1.TestSpec) { s.Compat = &gotwampv1.CompatOptions{StartTime: 5} }), "start_time: unknown"},
		{"source", mod(func(s *gotwampv1.TestSpec) { s.SourceAddress = "nope" }), "source"},
		{"interface", mod(func(s *gotwampv1.TestSpec) { s.Interface = proto.String("a/b") }), `interface: "a/b" is not an interface name`},
		{"control port", mod(func(s *gotwampv1.TestSpec) { s.ControlPort = 70000 }), "control_port"},
		{"receiver port", mod(func(s *gotwampv1.TestSpec) { s.ReceiverPort = proto.Uint32(65536) }), "receiver_port"},
		{"sender port", mod(func(s *gotwampv1.TestSpec) { s.SenderPort = proto.Uint32(1 << 31) }), "sender_port"},
		{"port range", mod(func(s *gotwampv1.TestSpec) {
			s.Compat = &gotwampv1.CompatOptions{SenderPortRange: &gotwampv1.PortRange{First: 70000, Last: 70001}}
		}), "sender_port_range"},
		{"count 0", mod(func(s *gotwampv1.TestSpec) { s.Count = proto.Uint32(0) }), "count"},
		{"count over RunTest", mod(func(s *gotwampv1.TestSpec) { s.Count = proto.Uint32(100_001) }), "exceeds 100000"},
		{"count over schema", mod(func(s *gotwampv1.TestSpec) { s.Count = proto.Uint32(1 << 31) }), "count"},
		{"interval short", mod(func(s *gotwampv1.TestSpec) { s.Interval = durationpb.New(time.Microsecond) }), "interval"},
		{"interval long", mod(func(s *gotwampv1.TestSpec) { s.Interval = durationpb.New(2 * time.Hour) }), "interval"},
		{"interval malformed", mod(func(s *gotwampv1.TestSpec) { s.Interval = &durationpb.Duration{Seconds: 1, Nanos: -5} }), "interval:"},
		{"timeout zero", mod(func(s *gotwampv1.TestSpec) { s.Timeout = durationpb.New(0) }), "timeout"},
		{"timeout long", mod(func(s *gotwampv1.TestSpec) { s.Timeout = durationpb.New(2 * time.Hour) }), "timeout"},
		{"timeout malformed", mod(func(s *gotwampv1.TestSpec) { s.Timeout = &durationpb.Duration{Seconds: 1 << 62} }), "timeout:"},
		{"control timeout", mod(func(s *gotwampv1.TestSpec) { s.ControlTimeout = durationpb.New(-time.Second) }), "control_timeout"},
		{"end delay", mod(func(s *gotwampv1.TestSpec) {
			s.Compat = &gotwampv1.CompatOptions{EndDelay: durationpb.New(3 * time.Hour)}
		}), "end_delay"},
		{"padding", mod(func(s *gotwampv1.TestSpec) { s.Padding = proto.Uint32(9001) }), "padding"},
		{"dscp", mod(func(s *gotwampv1.TestSpec) { s.Dscp = proto.Uint32(64) }), "dscp"},
		{"control dscp", mod(func(s *gotwampv1.TestSpec) { s.Compat = &gotwampv1.CompatOptions{ControlDscp: proto.Uint32(99)} }), "dscp"},
		{"ttl", mod(func(s *gotwampv1.TestSpec) { s.Ttl = 256 }), "ttl"},
	}
	for _, tc := range cases {
		_, _, err := checkRequest(cfg, nil, tc.spec)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want an error with %q", tc.name, err, tc.want)
		}
	}
	if _, _, err := checkRequest(cfg, nil, validTest()); err != nil {
		t.Errorf("valid request: %v", err)
	}
}

// TestExtensionRequests: the extensions belong to Full, STAMP to Light.
func TestExtensionRequests(t *testing.T) {
	cfg := config.Default()
	cfg.Sender.Enabled = true
	for name, spec := range map[string]*gotwampv1.TestSpec{
		"light with an extension": {Target: "x", Mode: gotwampv1.Mode_MODE_LIGHT, Extensions: []gotwampv1.Extension{gotwampv1.Extension_EXTENSION_SYMMETRICAL_SIZE}},
		"full with stamp":         {Target: "x", Mode: gotwampv1.Mode_MODE_FULL, Stamp: proto.Bool(true)},
		"unknown extension":       {Target: "x", Mode: gotwampv1.Mode_MODE_FULL, Extensions: []gotwampv1.Extension{9}},
		"light requiring an extension": {
			Target: "x", Mode: gotwampv1.Mode_MODE_LIGHT, RequireExtensions: []gotwampv1.Extension{gotwampv1.Extension_EXTENSION_DSCP_ECN_MONITORING},
		},
		"unknown required extension": {Target: "x", Mode: gotwampv1.Mode_MODE_FULL, RequireExtensions: []gotwampv1.Extension{9}},
		"DSCP and ECN as an extension": {
			Target: "x", Mode: gotwampv1.Mode_MODE_FULL, Extensions: []gotwampv1.Extension{gotwampv1.Extension_EXTENSION_DSCP_ECN_MONITORING},
		},
		"ssid without stamp": {Target: "x", Mode: gotwampv1.Mode_MODE_LIGHT, Ssid: proto.Uint32(3)},
		"stamp tlv without stamp": {
			Target: "x", Mode: gotwampv1.Mode_MODE_LIGHT, StampTlvs: []gotwampv1.StampTlv{gotwampv1.StampTlv_STAMP_TLV_LOCATION},
		},
		"unknown stamp tlv": {Target: "x", Mode: gotwampv1.Mode_MODE_LIGHT, Stamp: proto.Bool(true), StampTlvs: []gotwampv1.StampTlv{0}},
		"stamp tlv twice": {
			Target: "x", Mode: gotwampv1.Mode_MODE_LIGHT, Stamp: proto.Bool(true),
			StampTlvs: []gotwampv1.StampTlv{gotwampv1.StampTlv_STAMP_TLV_LOCATION, gotwampv1.StampTlv_STAMP_TLV_LOCATION},
		},
		"reply dscp without its tlv": {Target: "x", Mode: gotwampv1.Mode_MODE_LIGHT, Stamp: proto.Bool(true), StampReplyDscp: proto.Uint32(10)},
	} {
		if _, _, err := checkRequest(cfg, nil, spec); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// A required extension is asked for too.
	plan, params, err := checkRequest(cfg, nil, &gotwampv1.TestSpec{
		Target: "x", Mode: gotwampv1.Mode_MODE_FULL, Extensions: []gotwampv1.Extension{gotwampv1.Extension_EXTENSION_INDIVIDUAL_SESSION_CONTROL},
		RequireExtensions: []gotwampv1.Extension{gotwampv1.Extension_EXTENSION_DSCP_ECN_MONITORING, gotwampv1.Extension_EXTENSION_SYMMETRICAL_SIZE},
	})
	if err != nil || !params.DSCPECNMonitoring || !plan.Test.DSCPECNMonitoring ||
		plan.fc.Features != wire.ModeIndividualSessionControl|wire.ModeSymmetricalSize || plan.fc.Required != wire.ModeDSCPECNMonitoring|wire.ModeSymmetricalSize {
		t.Errorf("required extensions: %v, %+v, plan %+v", err, params, plan.fc)
	}
	// The defaults' extensions do not reach a Light test.
	cfg.Sender.Defaults.Extensions = []string{"reflect_octets"}
	cfg.Sender.Defaults.RequireExtensions = []string{"symmetrical_size"}
	plan, params, err = checkRequest(cfg, nil, &gotwampv1.TestSpec{Target: "x", Mode: gotwampv1.Mode_MODE_LIGHT})
	if err != nil || len(params.Extensions) != 0 || len(params.RequireExtensions) != 0 || plan.fc.Features != 0 || plan.fc.Required != 0 {
		t.Errorf("light inheriting extensions: %v, %+v", err, params)
	}
	cfg.Sender.Defaults.RequireExtensions = nil
	// Either Reflect Octets field asks for the extension: the echo value
	// and the length of padding to reflect.
	plan, _, err = checkRequest(cfg, nil, &gotwampv1.TestSpec{Target: "x", Mode: gotwampv1.Mode_MODE_FULL, OctetsToReflect: proto.Uint32(4)})
	if err != nil || plan.fc.Features != wire.ModeReflectOctets || plan.fc.OctetsToReflect != 4 {
		t.Errorf("octets to reflect: %v, features %v", err, plan.fc.Features)
	}
	plan, _, err = checkRequest(cfg, nil, &gotwampv1.TestSpec{Target: "x", Mode: gotwampv1.Mode_MODE_FULL, PaddingToReflect: proto.Uint32(8), Padding: proto.Uint32(64)})
	if err != nil || plan.fc.Features != wire.ModeReflectOctets || plan.fc.PaddingToReflect != 8 || plan.fc.OctetsToReflect != 0 {
		t.Errorf("padding to reflect: %v, features %v", err, plan.fc.Features)
	}
	if m := FeatureModes([]string{"individual_session_control", "symmetrical_size"}, true); m != wire.ModeIndividualSessionControl|wire.ModeSymmetricalSize|wire.ModeReflectOctets {
		t.Errorf("FeatureModes = %v", m)
	}
	if m := FeatureModes(config.Default().Reflector.Control.Extensions, false); m != server.FeatureModes {
		t.Errorf("offered by default: %v, want every mode the server implements", m)
	}
}

// FuzzTestRequest: no RunTest request makes validation panic, and every
// accepted one plans a run inside the limits of SPEC §9.5.
func FuzzTestRequest(f *testing.F) {
	cfg := config.Default()
	for _, s := range []*gotwampv1.TestSpec{validTest(), {Target: "x", Count: proto.Uint32(0)}, {Target: "::1", Interval: &durationpb.Duration{Seconds: -3}}} {
		b, _ := proto.Marshal(s)
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		var s gotwampv1.TestSpec
		if proto.Unmarshal(b, &s) != nil {
			return
		}
		plan, params, err := checkRequest(cfg, nil, &s)
		if err != nil {
			return
		}
		if params.Count < 1 || params.Count > maxAdHocCount || plan.Test.Interval < time.Millisecond ||
			plan.Test.Interval > time.Hour || plan.Test.Timeout <= 0 || plan.Test.Padding > 9000 || plan.Test.DSCP > 63 ||
			plan.Test.TTL < 1 || plan.Test.TTL > 255 {
			t.Fatalf("accepted out-of-range request: %+v", params)
		}
	})
}
