package daemon

import (
	"fmt"
	"maps"

	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/control/keystore"
	"github.com/Akkanbe/gotwamp/internal/schedule"
	"github.com/Akkanbe/gotwamp/internal/store"
	"github.com/Akkanbe/gotwamp/internal/testrun"
)

// sessionOptions are the schedule.SessionSpec Options of a monitoring
// session: its plan, and its definition for GetSession and ListSessions.
//
//declscope:shared // the runner and the sender service read it back from the scheduler
type sessionOptions struct {
	plan testrun.Plan
	def  config.Session
}

// sessionSpec turns a validated monitoring session into the scheduler's
// definition.
//
//declscope:shared // the sender service and reload build sessions with it
func sessionSpec(s config.Session, d config.Daemon, keys keystore.Store) (schedule.SessionSpec, error) {
	plan, err := testrun.NewPlan(s.Target, s.IPV, s.Source, s.TestParams, d, keys)
	if err != nil {
		return schedule.SessionSpec{}, fmt.Errorf("session %s: %w", s.Name, err)
	}
	plan.Share(s.Name, s.ControlGroup)
	criteria, err := s.Criteria()
	if err != nil {
		return schedule.SessionSpec{}, fmt.Errorf("session %s: %w", s.Name, err)
	}
	spec := schedule.SessionSpec{
		Name:     s.Name,
		Schedule: schedule.Schedule{Type: schedule.Periodic, Frequency: s.Schedule.Frequency, Jitter: s.Schedule.Jitter},
		Info: store.SessionInfo{
			Name:                 s.Name,
			Target:               s.Target,
			Mode:                 s.Mode,
			Labels:               maps.Clone(s.Labels),
			Count:                plan.Test.Count,
			Interval:             s.Interval,
			IntervalDistribution: s.IntervalDistribution,
			Padding:              s.Padding,
			DSCP:                 int(s.DSCP),
			Criteria:             criteria,
			// The results take their TestSpec from it (eventSpec).
			Definition: s,
		},
		Test:    plan.Test,
		Options: sessionOptions{plan: plan, def: s},
	}
	if s.Schedule.Type == "continuous" {
		spec.Schedule = schedule.Schedule{Type: schedule.Continuous, Window: s.Schedule.Window}
		spec.Info.Count = 0
	}
	if plan.Full {
		spec.Info.ControlPort = plan.ControlPort
	}
	return spec, nil
}

// configSessions returns the scheduler definitions of the sessions of cfg.
//
//declscope:shared // Start and reload hand them to the scheduler
func configSessions(cfg *config.Config, keys keystore.Store) ([]schedule.SessionSpec, error) {
	specs := make([]schedule.SessionSpec, 0, len(cfg.Sender.Sessions))
	for _, s := range cfg.Sender.Sessions {
		spec, err := sessionSpec(s, cfg.Daemon, keys)
		if err != nil {
			return nil, err
		}
		specs = append(specs, spec)
	}
	return specs, nil
}

// sessionFromProto reads a monitoring session of the API on top of the
// sender defaults.
//
//declscope:shared // the session RPCs read requests with it
func sessionFromProto(defaults config.TestParams, ps *gotwampv1.SessionSpec) (config.Session, error) {
	params, err := testrun.Params(defaults, ps.GetSpec())
	if err != nil {
		return config.Session{}, err
	}
	s := config.Session{
		Name:   ps.GetName(),
		Target: ps.GetSpec().GetTarget(),
		IPV:    testrun.IPVName(ps.GetSpec().GetIpv()),
		Source: ps.GetSpec().GetSourceAddress(),

		ControlGroup: ps.GetControlGroup(),

		Labels:     maps.Clone(ps.GetLabels()),
		TestParams: params,
	}
	s.ResolveGroup()
	sc := ps.GetSchedule()
	switch sc.GetType() {
	case gotwampv1.ScheduleType_SCHEDULE_TYPE_UNSPECIFIED, gotwampv1.ScheduleType_SCHEDULE_TYPE_PERIODIC:
		s.Schedule.Type = "periodic"
	case gotwampv1.ScheduleType_SCHEDULE_TYPE_CONTINUOUS:
		s.Schedule.Type = "continuous"
	default:
		return config.Session{}, fmt.Errorf("unknown schedule type %v", sc.GetType())
	}
	s.Schedule.Frequency = sc.GetFrequency().AsDuration()
	s.Schedule.Jitter = sc.GetJitter().AsDuration()
	s.Schedule.Window = sc.GetWindow().AsDuration()
	return s, nil
}

// sessionSpecProto reports a monitoring session definition.
//
//declscope:shared // the session RPCs report definitions with it
func sessionSpecProto(s config.Session) *gotwampv1.SessionSpec {
	sc := &gotwampv1.Schedule{Type: gotwampv1.ScheduleType_SCHEDULE_TYPE_PERIODIC}
	if s.Schedule.Type == "continuous" {
		sc.Type = gotwampv1.ScheduleType_SCHEDULE_TYPE_CONTINUOUS
		sc.Window = durationpb.New(s.Schedule.Window)
	} else {
		sc.Frequency = durationpb.New(s.Schedule.Frequency)
		sc.Jitter = durationpb.New(s.Schedule.Jitter)
	}
	return &gotwampv1.SessionSpec{
		Name:     s.Name,
		Spec:     testrun.SpecProto(s.Target, s.IPV, s.Source, s.TestParams),
		Schedule: sc,
		Labels:   maps.Clone(s.Labels),

		ControlGroup: s.ControlGroup,
	}
}
