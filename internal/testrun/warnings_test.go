package testrun

import (
	"slices"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/control/keystore"
)

// TestWarnings: a request is warned of what it sets itself and the test does
// not use, whatever sender.defaults set, and MayWarn says no only where there
// is nothing to warn of. The resolved test is the same request without it.
func TestWarnings(t *testing.T) {
	const (
		key     = "key_id has no effect: a TWAMP Full test with security unauthenticated uses no key"
		control = " has no effect: it belongs to TWAMP-Control, which a TWAMP Light test does without"
		samples = "min_samples decides no outcome, as the test has no thresholds: it only sets which metrics the results call usable"
	)
	light, unauthenticated := gotwampv1.Mode_MODE_LIGHT, gotwampv1.SecurityMode_SECURITY_MODE_UNAUTHENTICATED
	encrypted := func(p *config.TestParams) { p.Security, p.KeyID = "encrypted", "alice" }
	for _, tc := range []struct {
		name     string
		defaults func(*config.TestParams)
		spec     *gotwampv1.TestSpec
		want     []string
		may      bool
	}{
		{"nothing", nil, &gotwampv1.TestSpec{}, nil, false},
		{"key", nil, &gotwampv1.TestSpec{KeyId: "alice"}, []string{key}, true},
		{"key for inherited security", encrypted, &gotwampv1.TestSpec{KeyId: "alice"}, nil, true},
		{"inherited key", encrypted, &gotwampv1.TestSpec{Security: unauthenticated}, nil, false},
		{
			"control", nil,
			&gotwampv1.TestSpec{Mode: light, ControlTimeout: durationpb.New(5 * time.Second), Compat: &gotwampv1.CompatOptions{ZeroAddresses: proto.Bool(true)}},
			[]string{"control_timeout" + control, "zero_addresses" + control},
			true,
		},
		{
			"control, light by sender.defaults", func(p *config.TestParams) { p.Mode = "light" },
			&gotwampv1.TestSpec{ControlTimeout: durationpb.New(5 * time.Second)},
			[]string{"control_timeout" + control},
			true,
		},
		{"inherited control", func(p *config.TestParams) { p.ControlTimeout = 5 * time.Second }, &gotwampv1.TestSpec{Mode: light}, nil, false},
		// An ad hoc test does not inherit thresholds.
		{"min_samples", func(p *config.TestParams) { p.Thresholds = "loss>0" }, &gotwampv1.TestSpec{MinSamples: proto.Uint32(5)}, []string{samples}, true},
		{"min_samples, thresholds", nil, &gotwampv1.TestSpec{MinSamples: proto.Uint32(5), Thresholds: proto.String("loss>0")}, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.Default()
			if tc.defaults != nil {
				tc.defaults(&cfg.Sender.Defaults)
			}
			tc.spec.Target = "reflector.invalid"
			resp, err := Resolve(cfg, keystore.Map{"alice": []byte("secret")}, tc.spec)
			if err != nil {
				t.Fatal(err)
			}
			if got := resp.GetWarnings(); !slices.Equal(got, tc.want) {
				t.Errorf("warnings %q, want %q", got, tc.want)
			}
			if got := MayWarn(tc.spec); got != tc.may {
				t.Errorf("MayWarn = %v", got)
			}
		})
	}
}

// TestSessionWarnings: those of a session include its schedule, its labels and
// link-local addresses without their interface.
func TestSessionWarnings(t *testing.T) {
	s := &config.Session{TestParams: config.Default().Sender.Defaults, Labels: map[string]string{"__site": "a"}}
	s.Schedule.Type, s.Schedule.Window, s.KeyID = "periodic", time.Minute, "alice"
	s.Target, s.Source = "fe80::9", "fe80::1"
	want := []string{
		"key_id has no effect: a TWAMP Full test with security unauthenticated uses no key",
		"target fe80::9 is a link-local address, which no run can reach without its interface: write that as a zone, as in fe80::9%eth0, or set interface",
		"source fe80::1 is a link-local address, which no run can use without its interface: set interface",
		"schedule.window has no effect: a periodic session has a summary for each run",
		"labels.__site is missing from the Prometheus metrics: Prometheus reserves the label names that begin with __",
	}
	if got := SessionWarnings(s, &gotwampv1.TestSpec{KeyId: "alice"}); !slices.Equal(got, want) {
		t.Errorf("warnings %q, want %q", got, want)
	}
	// The key is inherited.
	if got := SessionWarnings(s, &gotwampv1.TestSpec{}); !slices.Equal(got, want[1:]) {
		t.Errorf("warnings %q, want %q", got, want[1:])
	}
}
