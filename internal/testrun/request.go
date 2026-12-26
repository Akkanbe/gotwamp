package testrun

import (
	"errors"
	"fmt"

	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/control/keystore"
)

// maxAdHocCount is the most packets of an ad hoc test (SPEC §9.5).
const maxAdHocCount = 100_000

// CheckEnum rejects a value that the enum of e does not define.
func CheckEnum(field string, e protoreflect.Enum) error {
	if e.Descriptor().Values().ByNumber(e.Number()) == nil {
		return fmt.Errorf("%s: unknown value %d", field, e.Number())
	}
	return nil
}

// CheckDuration rejects a malformed Duration (out of range, or seconds and
// nanos of different signs); nil is fine.
func CheckDuration(field string, d *durationpb.Duration) error {
	if d == nil {
		return nil
	}
	if err := d.CheckValid(); err != nil {
		return fmt.Errorf("%s: %w", field, err)
	}
	return nil
}

// CheckSpec checks what the configuration schema cannot see: the
// enum values and the encoding of the durations of a TestSpec.
func CheckSpec(s *gotwampv1.TestSpec) error {
	enums := []struct {
		field string
		e     protoreflect.Enum
	}{
		{"mode", s.GetMode()},
		{"ipv", s.GetIpv()},
		{"padding_fill", s.GetPaddingFill()},
		{"security", s.GetSecurity()},
		{"compat.start_time", s.GetCompat().GetStartTime()},
		{"compat.reflector_sequence", s.GetCompat().GetReflectorSequence()},
	}
	for _, e := range enums {
		if err := CheckEnum(e.field, e.e); err != nil {
			return err
		}
	}
	// A Light test ignores the mode it would inherit from sender.defaults,
	// but one the request asks for is a mistake (RFC 5357 Appendix I).
	if s.GetMode() == gotwampv1.Mode_MODE_LIGHT && s.GetSecurity() > gotwampv1.SecurityMode_SECURITY_MODE_UNAUTHENTICATED {
		return errors.New("security: TWAMP Light is unauthenticated only")
	}
	for _, e := range s.GetExtensions() {
		if _, ok := extensionName(e); !ok {
			return fmt.Errorf("extensions: unknown value %d", e)
		}
	}
	durations := []struct {
		field string
		d     *durationpb.Duration
	}{
		{"interval", s.GetInterval()},
		{"timeout", s.GetTimeout()},
		{"control_timeout", s.GetControlTimeout()},
		{"compat.end_delay", s.GetCompat().GetEndDelay()},
	}
	for _, d := range durations {
		if err := CheckDuration(d.field, d.d); err != nil {
			return err
		}
	}
	return nil
}

// checkRequest validates an ad hoc test request against the sender defaults
// and settings of cfg and plans it, without touching the network: the target
// is resolved afterwards.
//
//declscope:shared // NewAdHoc checks its request with it
func checkRequest(cfg *config.Config, keys keystore.Store, spec *gotwampv1.TestSpec) (Plan, config.TestParams, error) {
	if spec == nil {
		return Plan{}, config.TestParams{}, errors.New("spec is required")
	}
	if err := CheckSpec(spec); err != nil {
		return Plan{}, config.TestParams{}, err
	}
	params := cfg.Sender.Defaults
	if err := Overlay(&params, spec); err != nil {
		return Plan{}, config.TestParams{}, err
	}
	params.Resolve(cfg.Sender.Defaults)
	target, ipv, source := spec.GetTarget(), IPVName(spec.GetIpv()), spec.GetSourceAddress()
	if err := config.ValidateTest(target, ipv, source, &params); err != nil {
		return Plan{}, config.TestParams{}, err
	}
	if params.Count > maxAdHocCount {
		return Plan{}, config.TestParams{}, fmt.Errorf("count %d exceeds %d, the limit of an ad hoc test", params.Count, maxAdHocCount)
	}
	plan, err := NewPlan(target, ipv, source, params, cfg.Daemon, keys)
	if err != nil {
		return Plan{}, config.TestParams{}, err
	}
	return plan, params, nil
}
