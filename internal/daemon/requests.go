package daemon

import (
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/control/keystore"
	"github.com/Akkanbe/gotwamp/internal/schedule"
	"github.com/Akkanbe/gotwamp/internal/testrun"
)

// Request limits besides those of the configuration schema (SPEC §9.5,
// §12.3).
const (
	maxRunIDLength = 64
	maxWatchNames  = 1024
)

// invalid is an InvalidArgument status.
//
//declscope:shared // RunTest refuses requests with it too
func invalid(format string, args ...any) error {
	return status.Errorf(codes.InvalidArgument, format, args...)
}

// checkSessionRequest validates a session definition of the API against
// the daemon's configuration and builds its scheduler definition.
//
//declscope:shared // CreateSession and UpdateSession validate requests with it
func checkSessionRequest(cfg *config.Config, keys keystore.Store, ps *gotwampv1.SessionSpec) (schedule.SessionSpec, error) {
	if ps == nil || ps.GetSpec() == nil {
		return schedule.SessionSpec{}, invalid("spec and spec.spec are required")
	}
	if err := checkSpecLists(ps.GetSpec()); err != nil {
		return schedule.SessionSpec{}, err
	}
	if err := testrun.CheckSpec(ps.GetSpec()); err != nil {
		return schedule.SessionSpec{}, invalid("%v", err)
	}
	if ps.GetSpec().GetCompare() != nil {
		return schedule.SessionSpec{}, invalid("compare: a monitoring session has no comparison; create a session for each value")
	}
	sc := ps.GetSchedule()
	if err := testrun.CheckEnum("schedule.type", sc.GetType()); err != nil {
		return schedule.SessionSpec{}, invalid("%v", err)
	}
	for field, d := range map[string]*durationpb.Duration{
		"schedule.frequency": sc.GetFrequency(), "schedule.jitter": sc.GetJitter(), "schedule.window": sc.GetWindow(),
	} {
		if err := testrun.CheckDuration(field, d); err != nil {
			return schedule.SessionSpec{}, invalid("%v", err)
		}
	}
	def, err := sessionFromProto(cfg.Sender.Defaults, ps)
	if err != nil {
		return schedule.SessionSpec{}, invalid("%v", err)
	}
	if err := config.ValidateSession(&def); err != nil {
		return schedule.SessionSpec{}, invalid("%v", err)
	}
	spec, err := sessionSpec(def, cfg.Daemon, keys)
	if err != nil {
		return schedule.SessionSpec{}, invalid("%v", err)
	}
	return spec, nil
}

// checkSpecLists refuses a list of s that has more entries than there are
// values to list, before anything converts them or reports them one by one: a
// request of 4 MiB has room for millions.
//
//declscope:shared // RunTest and ResolveTest check their request with it too
func checkSpecLists(s *gotwampv1.TestSpec) error {
	for _, l := range []struct {
		field   string
		entries int
		values  protoreflect.EnumValueDescriptors
	}{
		{"extensions", len(s.GetExtensions()), gotwampv1.Extension(0).Descriptor().Values()},
		{"require_extensions", len(s.GetRequireExtensions()), gotwampv1.Extension(0).Descriptor().Values()},
		{"stamp_tlvs", len(s.GetStampTlvs()), gotwampv1.StampTlv(0).Descriptor().Values()},
	} {
		if l.entries > l.values.Len() {
			return invalid("%s: %d entries, more than there are values to list", l.field, l.entries)
		}
	}
	return nil
}

// checkName validates the session name of a request.
//
//declscope:shared // every session RPC checks its name
func checkName(name string) error {
	if !config.ValidName(name) {
		return invalid("session name %q does not match [a-z0-9][a-z0-9_-]{0,62}", name)
	}
	return nil
}

// checkRunID validates the run ID of StopTest.
//
//declscope:shared // StopTest checks its run ID
func checkRunID(id string) error {
	if id == "" || len(id) > maxRunIDLength {
		return invalid("run_id must be 1-%d characters", maxRunIDLength)
	}
	return nil
}

// checkWatch validates a WatchResults request.
//
//declscope:shared // WatchResults checks its request
func checkWatch(req *gotwampv1.WatchResultsRequest) error {
	if n := len(req.GetSessions()); n > maxWatchNames {
		return invalid("%d sessions exceed the limit of %d", n, maxWatchNames)
	}
	for _, name := range req.GetSessions() {
		if err := checkName(name); err != nil {
			return err
		}
	}
	return nil
}

// checkSince validates the since field of GetSessionStats.
//
//declscope:shared // GetSessionStats checks its request
func checkSince(t *timestamppb.Timestamp) error {
	if t == nil {
		return nil
	}
	if err := t.CheckValid(); err != nil {
		return invalid("since: %v", err)
	}
	return nil
}

// checkReflectorKind validates the kind of ListReflectorSessions.
//
//declscope:shared // ListReflectorSessions checks its request
func checkReflectorKind(k gotwampv1.ReflectorKind) error {
	if err := testrun.CheckEnum("kind", k); err != nil {
		return invalid("%v", err)
	}
	return nil
}
