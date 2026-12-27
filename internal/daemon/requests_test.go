package daemon

import (
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
)

func validTest() *gotwampv1.TestSpec {
	return &gotwampv1.TestSpec{Target: "192.0.2.10", Mode: gotwampv1.Mode_MODE_LIGHT, Count: proto.Uint32(5)}
}

func TestCheckSessionRequest(t *testing.T) {
	cfg := config.Default()
	ok := func() *gotwampv1.SessionSpec {
		return &gotwampv1.SessionSpec{Name: "s1", Spec: validTest(), Schedule: &gotwampv1.Schedule{Frequency: durationpb.New(time.Minute)}}
	}
	mod := func(f func(*gotwampv1.SessionSpec)) *gotwampv1.SessionSpec {
		s := ok()
		f(s)
		return s
	}
	cases := []struct {
		name string
		spec *gotwampv1.SessionSpec
		want string
	}{
		{"nil", nil, "required"},
		{"no test", &gotwampv1.SessionSpec{Name: "a"}, "required"},
		{"name", mod(func(s *gotwampv1.SessionSpec) { s.Name = "Bad/Name" }), "session.name"},
		{"name long", mod(func(s *gotwampv1.SessionSpec) { s.Name = strings.Repeat("a", 64) }), "session.name"},
		{"schedule type", mod(func(s *gotwampv1.SessionSpec) { s.Schedule.Type = 9 }), "schedule.type: unknown"},
		{"frequency malformed", mod(func(s *gotwampv1.SessionSpec) { s.Schedule.Frequency = &durationpb.Duration{Seconds: -1, Nanos: 1} }), "schedule.frequency:"},
		{"frequency long", mod(func(s *gotwampv1.SessionSpec) { s.Schedule.Frequency = durationpb.New(48 * time.Hour) }), "frequency"},
		{"frequency short", mod(func(s *gotwampv1.SessionSpec) { s.Schedule.Frequency = durationpb.New(time.Second) }), "frequency"},
		{"window", mod(func(s *gotwampv1.SessionSpec) {
			s.Schedule = &gotwampv1.Schedule{Type: gotwampv1.ScheduleType_SCHEDULE_TYPE_CONTINUOUS, Window: durationpb.New(time.Millisecond)}
		}), "window"},
		{"labels", mod(func(s *gotwampv1.SessionSpec) { s.Labels = map[string]string{"session": "x"} }), "reserved"},
		{"label value", mod(func(s *gotwampv1.SessionSpec) { s.Labels = map[string]string{"site": "\xff"} }), "UTF-8"},
		{"profile", mod(func(s *gotwampv1.SessionSpec) { s.Spec.Profile = proto.String("nobody") }), "profile"},
		{"profile port", mod(func(s *gotwampv1.SessionSpec) {
			s.Spec.Profile, s.Spec.ReceiverPort = proto.String("srlinux-stamp"), proto.Uint32(5000)
		}), "receiver_port: 5000 conflicts with profile srlinux-stamp"},
		{"comparison", mod(func(s *gotwampv1.SessionSpec) {
			s.Spec.Compare = &gotwampv1.TestComparison{Dimension: gotwampv1.ComparisonDimension_COMPARISON_DIMENSION_DSCP, Values: []uint32{0, 46}}
		}), "a monitoring session has no comparison"},
		{"test field", mod(func(s *gotwampv1.SessionSpec) { s.Spec.Ttl = 300 }), "ttl"},
	}
	for _, tc := range cases {
		_, err := checkSessionRequest(cfg, nil, tc.spec)
		if status.Code(err) != codes.InvalidArgument || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want InvalidArgument with %q", tc.name, err, tc.want)
		}
	}
	if _, err := checkSessionRequest(cfg, nil, ok()); err != nil {
		t.Errorf("valid request: %v", err)
	}
	s, err := checkSessionRequest(cfg, nil, mod(func(s *gotwampv1.SessionSpec) { s.Spec.Profile = proto.String("srlinux-stamp") }))
	if def, _ := s.Info.Definition.(config.Session); err != nil || def.Profile != "srlinux-stamp" || !def.STAMP {
		t.Errorf("session with a profile: %+v, %v", def, err)
	}
}

func TestCheckSmallRequests(t *testing.T) {
	for _, err := range []error{
		checkName(""), checkName("UPPER"), checkName(strings.Repeat("x", 64)),
		checkRunID(""), checkRunID(strings.Repeat("x", 65)),
		checkWatch(&gotwampv1.WatchResultsRequest{Sessions: []string{"ok", "Not OK"}}),
		checkWatch(&gotwampv1.WatchResultsRequest{Sessions: make([]string, maxWatchNames+1)}),
		checkSince(&timestamppb.Timestamp{Seconds: 1 << 62}),
		checkReflectorKind(9),
	} {
		if status.Code(err) != codes.InvalidArgument {
			t.Errorf("%v, want InvalidArgument", err)
		}
	}
	for _, err := range []error{
		checkName("tokyo-osaka_1"), checkRunID("01J0000000000000000000000"), checkWatch(&gotwampv1.WatchResultsRequest{}),
		checkSince(nil), checkSince(timestamppb.Now()), checkReflectorKind(gotwampv1.ReflectorKind_REFLECTOR_KIND_FULL),
	} {
		if err != nil {
			t.Errorf("valid input: %v", err)
		}
	}
}

// FuzzSessionRequest: no session definition makes validation panic.
func FuzzSessionRequest(f *testing.F) {
	cfg := config.Default()
	b, _ := proto.Marshal(&gotwampv1.SessionSpec{Name: "s", Spec: validTest(), Schedule: &gotwampv1.Schedule{Frequency: durationpb.New(time.Minute)}})
	f.Add(b)
	f.Fuzz(func(t *testing.T, b []byte) {
		var s gotwampv1.SessionSpec
		if proto.Unmarshal(b, &s) != nil {
			return
		}
		if _, err := checkSessionRequest(cfg, nil, &s); err != nil && status.Code(err) != codes.InvalidArgument {
			t.Fatalf("error %v is not InvalidArgument", err)
		}
	})
}
