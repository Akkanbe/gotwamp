package testrun

import (
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
)

// TestSpecRoundTrip: a request that sets every field survives overlay and
// SpecProto, so that no field is dropped or crossed with another on the way
// to a run and back into its results.
func TestSpecRoundTrip(t *testing.T) {
	for _, security := range []gotwampv1.SecurityMode{
		gotwampv1.SecurityMode_SECURITY_MODE_UNAUTHENTICATED, gotwampv1.SecurityMode_SECURITY_MODE_AUTHENTICATED,
		gotwampv1.SecurityMode_SECURITY_MODE_ENCRYPTED, gotwampv1.SecurityMode_SECURITY_MODE_MIXED,
	} {
		for _, fill := range []gotwampv1.PaddingFill{
			gotwampv1.PaddingFill_PADDING_FILL_AUTO, gotwampv1.PaddingFill_PADDING_FILL_RANDOM, gotwampv1.PaddingFill_PADDING_FILL_ZERO,
		} {
			for _, family := range []gotwampv1.AddressFamily{
				gotwampv1.AddressFamily_ADDRESS_FAMILY_AUTO, gotwampv1.AddressFamily_ADDRESS_FAMILY_IPV4, gotwampv1.AddressFamily_ADDRESS_FAMILY_IPV6,
			} {
				roundTrip(t, everyField(gotwampv1.Mode_MODE_FULL, security, fill, family))
			}
		}
	}
	light := everyField(gotwampv1.Mode_MODE_LIGHT, gotwampv1.SecurityMode_SECURITY_MODE_UNAUTHENTICATED,
		gotwampv1.PaddingFill_PADDING_FILL_AUTO, gotwampv1.AddressFamily_ADDRESS_FAMILY_AUTO)
	light.IntervalDistribution = gotwampv1.IntervalDistribution_INTERVAL_DISTRIBUTION_FIXED
	light.Compat.StartTime = gotwampv1.StartTime_START_TIME_ZERO
	light.Compat.ReflectorSequence = gotwampv1.ReflectorSequence_REFLECTOR_SEQUENCE_STATEFUL
	roundTrip(t, light)
}

// everyField is a request with every field set, each number to a value of
// its own.
func everyField(mode gotwampv1.Mode, security gotwampv1.SecurityMode, fill gotwampv1.PaddingFill, family gotwampv1.AddressFamily) *gotwampv1.TestSpec {
	return &gotwampv1.TestSpec{
		Target: "reflector.example", Mode: mode, Profile: proto.String("perfsonar"), Ipv: family, SourceAddress: "192.0.2.1", Interface: proto.String("vrf-a"),
		ControlPort: 8620, ReceiverPort: proto.Uint32(20001), SenderPort: proto.Uint32(50001),
		Count: proto.Uint32(7), Interval: durationpb.New(20 * time.Millisecond),
		IntervalDistribution: gotwampv1.IntervalDistribution_INTERVAL_DISTRIBUTION_EXPONENTIAL, Timeout: durationpb.New(3 * time.Second),
		Padding: proto.Uint32(128), PaddingFill: fill, Dscp: proto.Uint32(46), Ttl: 64, DontFragment: proto.Bool(true),
		Security: security, KeyId: "alice", ControlTimeout: durationpb.New(4 * time.Second), MaxPbkdf2Count: 65536, DscpEcnMonitoring: proto.Bool(true),
		Extensions: []gotwampv1.Extension{
			gotwampv1.Extension_EXTENSION_INDIVIDUAL_SESSION_CONTROL, gotwampv1.Extension_EXTENSION_REFLECT_OCTETS, gotwampv1.Extension_EXTENSION_SYMMETRICAL_SIZE,
		},
		RequireExtensions: []gotwampv1.Extension{
			gotwampv1.Extension_EXTENSION_SYMMETRICAL_SIZE, gotwampv1.Extension_EXTENSION_DSCP_ECN_MONITORING,
		},
		OctetsToReflect: proto.Uint32(11), PaddingToReflect: proto.Uint32(12), Stamp: proto.Bool(true), Ssid: proto.Uint32(13),
		StampTlvs: []gotwampv1.StampTlv{gotwampv1.StampTlv_STAMP_TLV_FOLLOW_UP_TELEMETRY, gotwampv1.StampTlv_STAMP_TLV_CLASS_OF_SERVICE}, StampReplyDscp: proto.Uint32(14),
		StampAuthenticated: proto.Bool(true), StampHmacTlv: proto.Bool(true), StampZeroSsid: gotwampv1.StampZeroSsid_STAMP_ZERO_SSID_STOP,
		TimestampFormat: gotwampv1.TimestampFormat_TIMESTAMP_FORMAT_PTPV2,
		Thresholds:      proto.String("loss>1%"), MinSamples: proto.Uint32(5), AccuracyBudget: durationpb.New(time.Millisecond),
		Compat: &gotwampv1.CompatOptions{
			ZeroAddresses: proto.Bool(true), StartTime: gotwampv1.StartTime_START_TIME_NOW,
			AcceptAlternatePort: proto.Bool(false), TolerateZeroMultiplier: proto.Bool(false),
			ControlDscp: proto.Uint32(48), EndDelay: durationpb.New(5 * time.Second),
			SenderPortRange:   &gotwampv1.PortRange{First: 50000, Last: 50010},
			ReflectorSequence: gotwampv1.ReflectorSequence_REFLECTOR_SEQUENCE_COPY_SENDER,
		},
	}
}

func roundTrip(t *testing.T, want *gotwampv1.TestSpec) {
	t.Helper()
	// A field added to TestSpec belongs into everyField.
	for _, m := range []proto.Message{want, want.GetCompat()} {
		r := m.ProtoReflect()
		for i := range r.Descriptor().Fields().Len() {
			// compare is no parameter of a run: it makes several
			// (TestComparisonResolved).
			if f := r.Descriptor().Fields().Get(i); !r.Has(f) && f.Name() != "compare" {
				t.Errorf("the request does not set %s", f.FullName())
			}
		}
	}
	params := config.Default().Sender.Defaults.WithProfile(want.GetProfile())
	if err := overlay(&params, want); err != nil {
		t.Fatal(err)
	}
	if got := SpecProto(want.GetTarget(), IPVName(want.GetIpv()), want.GetSourceAddress(), params); !proto.Equal(got, want) {
		t.Errorf("after the round trip\n%v\nwant\n%v", got, want)
	}
}

// TestOverlayErrors: overlay itself refuses the values it cannot convert,
// for callers that did not go through CheckSpec.
func TestOverlayErrors(t *testing.T) {
	for _, tc := range []struct {
		spec *gotwampv1.TestSpec
		want string
	}{
		{&gotwampv1.TestSpec{IntervalDistribution: 9}, "unknown interval distribution"},
		{&gotwampv1.TestSpec{PaddingFill: 9}, "unknown padding fill"},
		{&gotwampv1.TestSpec{Dscp: proto.Uint32(64)}, "dscp 64 is out of range"},
		{&gotwampv1.TestSpec{Extensions: []gotwampv1.Extension{9}}, "unknown extension"},
		{&gotwampv1.TestSpec{RequireExtensions: []gotwampv1.Extension{0}}, "unknown extension"},
		{&gotwampv1.TestSpec{StampTlvs: []gotwampv1.StampTlv{gotwampv1.StampTlv_STAMP_TLV_EXTRA_PADDING}}, "set padding"},
		{&gotwampv1.TestSpec{StampTlvs: []gotwampv1.StampTlv{6}}, "stamp_tlvs: unknown value 6"},
		{&gotwampv1.TestSpec{StampTlvs: []gotwampv1.StampTlv{gotwampv1.StampTlv_STAMP_TLV_HMAC}}, "set stamp_hmac_tlv"},
		{&gotwampv1.TestSpec{StampZeroSsid: 3}, "stamp_zero_ssid: unknown value 3"},
		{&gotwampv1.TestSpec{StampReplyDscp: proto.Uint32(64)}, "stamp reply dscp 64 is out of range"},
		{&gotwampv1.TestSpec{Compat: &gotwampv1.CompatOptions{ControlDscp: proto.Uint32(64)}}, "control dscp 64 is out of range"},
		{&gotwampv1.TestSpec{Compat: &gotwampv1.CompatOptions{ReflectorSequence: 9}}, "unknown reflector sequence"},
	} {
		params := config.Default().Sender.Defaults
		if err := overlay(&params, tc.spec); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("overlay(%v) = %v, want an error with %q", tc.spec, err, tc.want)
		}
	}
}
