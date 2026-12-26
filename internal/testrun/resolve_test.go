package testrun

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/control/keystore"
)

// sourcesText lists sources as "parameter=origin", without target and mode,
// which every request sets.
func sourcesText(resp *gotwampv1.ResolveTestResponse) string {
	var list []string
	for _, s := range resp.GetSources() {
		if s.GetParameter() == "target" || s.GetParameter() == "mode" {
			continue
		}
		list = append(list, s.GetParameter()+"="+strings.ToLower(strings.TrimPrefix(s.GetOrigin().String(), "PARAMETER_ORIGIN_")))
	}
	return strings.Join(list, " ")
}

// TestResolveSources: a parameter comes from the request, follows from it, or
// comes from sender.defaults; one with its built-in default is not listed.
func TestResolveSources(t *testing.T) {
	full := gotwampv1.Mode_MODE_FULL
	isc, sym := gotwampv1.Extension_EXTENSION_INDIVIDUAL_SESSION_CONTROL, gotwampv1.Extension_EXTENSION_SYMMETRICAL_SIZE
	dscpECN := gotwampv1.Extension_EXTENSION_DSCP_ECN_MONITORING
	keys := keystore.Map{"alice": []byte("secret")}
	for _, tc := range []struct {
		name     string
		defaults func(*config.TestParams)
		spec     *gotwampv1.TestSpec
		want     string
		padding  uint32
	}{
		{"nothing set", nil, &gotwampv1.TestSpec{}, "", 27},
		{
			"request", nil,
			&gotwampv1.TestSpec{Count: proto.Uint32(100), Dscp: proto.Uint32(0), Interval: durationpb.New(time.Second), Compat: &gotwampv1.CompatOptions{ZeroAddresses: proto.Bool(true)}},
			"count=request interval=request dscp=request compat.zero_addresses=request", 27,
		},
		{
			"derived", nil,
			&gotwampv1.TestSpec{Security: gotwampv1.SecurityMode_SECURITY_MODE_AUTHENTICATED, KeyId: "alice", RequireExtensions: []gotwampv1.Extension{isc, dscpECN}, DscpEcnMonitoring: proto.Bool(false)},
			"padding=derived security=request dscp_ecn_monitoring=derived key_id=request extensions=derived require_extensions=request", 64,
		},
		{"lists are sets", nil, &gotwampv1.TestSpec{Extensions: []gotwampv1.Extension{sym, isc}}, "extensions=request", 27},
		{
			"sender.defaults",
			func(p *config.TestParams) {
				p.Security, p.KeyID, p.TTL, p.EndDelay = "encrypted", "alice", 64, time.Second
				p.Interval, p.Extensions = 20*time.Millisecond, []string{"symmetrical_size"}
			},
			&gotwampv1.TestSpec{Interval: durationpb.New(time.Second)},
			"interval=request padding=sender_defaults ttl=sender_defaults security=sender_defaults compat.end_delay=sender_defaults key_id=sender_defaults extensions=sender_defaults", 64,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.Default()
			if tc.defaults != nil {
				tc.defaults(&cfg.Sender.Defaults)
			}
			// A name that nobody can resolve is no obstacle.
			tc.spec.Target, tc.spec.Mode = "reflector.invalid", full
			resp, err := Resolve(cfg, keys, tc.spec)
			if err != nil {
				t.Fatal(err)
			}
			if got := sourcesText(resp); got != tc.want {
				t.Errorf("sources\n%s\nwant\n%s", got, tc.want)
			}
			if got := resp.GetSpec().GetPadding(); got != tc.padding {
				t.Errorf("padding %d, want %d", got, tc.padding)
			}
			// It is the test that a run would start.
			run, err := NewAdHoc(cfg, keys, tc.spec)
			if err != nil {
				t.Fatal(err)
			}
			if !proto.Equal(run.spec, resp.GetSpec()) {
				t.Errorf("resolved %v\nthe run has %v", resp.GetSpec(), run.spec)
			}
		})
	}
}

// TestResolveRefuses: what NewAdHoc refuses, Resolve refuses with the same
// words.
func TestResolveRefuses(t *testing.T) {
	for _, spec := range []*gotwampv1.TestSpec{
		nil,
		{},
		{Target: "h", Count: proto.Uint32(200_000)},
		{Target: "h", Security: gotwampv1.SecurityMode_SECURITY_MODE_MIXED, KeyId: "nobody"},
	} {
		_, want := NewAdHoc(config.Default(), nil, spec)
		if _, err := Resolve(config.Default(), nil, spec); err == nil || fmt.Sprint(err) != fmt.Sprint(want) {
			t.Errorf("%v: %v, want %v", spec, err, want)
		}
	}
}
