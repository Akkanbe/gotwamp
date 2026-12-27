package testrun

import (
	"errors"
	"fmt"
	"strings"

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
		{"interval_distribution", s.GetIntervalDistribution()},
		{"padding_fill", s.GetPaddingFill()},
		{"security", s.GetSecurity()},
		{"stamp_zero_ssid", s.GetStampZeroSsid()},
		{"compare.dimension", s.GetCompare().GetDimension()},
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
		return errors.New("security: TWAMP Light is unauthenticated only; stamp_authenticated asks for the authenticated mode of STAMP")
	}
	for _, e := range s.GetExtensions() {
		if _, ok := extensionName(e); !ok {
			return fmt.Errorf("extensions: unknown value %d", e)
		}
		switch e {
		case gotwampv1.Extension_EXTENSION_DSCP_ECN_MONITORING:
			return errors.New("extensions: set dscp_ecn_monitoring to ask for DSCP and ECN Monitoring")
		case gotwampv1.Extension_EXTENSION_PTPV2_TIMESTAMP:
			return errors.New("extensions: set timestamp_format to ask for PTPv2 timestamps")
		}
	}
	for _, e := range s.GetRequireExtensions() {
		if _, ok := extensionName(e); !ok {
			return fmt.Errorf("require_extensions: unknown value %d", e)
		}
	}
	if _, err := stampTLVNames(s.GetStampTlvs()); err != nil {
		return err
	}
	if _, err := timestampFormatName(s.GetTimestampFormat()); err != nil {
		return err
	}
	durations := []struct {
		field string
		d     *durationpb.Duration
	}{
		{"interval", s.GetInterval()},
		{"timeout", s.GetTimeout()},
		{"control_timeout", s.GetControlTimeout()},
		{"accuracy_budget", s.GetAccuracyBudget()},
		{"compat.end_delay", s.GetCompat().GetEndDelay()},
	}
	for _, d := range durations {
		if err := CheckDuration(d.field, d.d); err != nil {
			return err
		}
	}
	return nil
}

// Params returns the parameters of a request with every default resolved: what
// the request sets, then its peer profile, then defaults, which are the
// sender.defaults. It does not validate them, but for what only the request
// can tell: whether it sets a parameter of the mode that the test does not
// have (checkOpenMode).
func Params(defaults config.TestParams, spec *gotwampv1.TestSpec) (config.TestParams, error) {
	p, err := resolveParams(defaults, spec)
	if err != nil {
		return config.TestParams{}, err
	}
	if err := checkOpenMode(spec, &p); err != nil {
		return config.TestParams{}, err
	}
	return p, nil
}

// resolveParams is Params without the check of the mode.
//
//declscope:shared // Resolve (resolve.go) compares the test with the built-in defaults, which can have another mode
func resolveParams(defaults config.TestParams, spec *gotwampv1.TestSpec) (config.TestParams, error) {
	name := defaults.Profile
	if spec.Profile != nil {
		name = spec.GetProfile()
	}
	start := defaults.WithProfile(name)
	p := start
	if err := overlay(&p, spec); err != nil {
		return config.TestParams{}, err
	}
	p.Resolve(start)
	return p, nil
}

// checkOpenMode refuses a request that leaves the mode open and asks for
// something that the mode it then gets, that of p, does not have. The sender
// would ignore it: a control port in Light, for example, with the packets
// going to 862. Values that ask for nothing (0, false, unauthenticated) pass.
//
// A request that names its mode is left to CheckSpec and the validation. It
// may be a resolved TestSpec, which holds the parameters of both modes.
func checkOpenMode(spec *gotwampv1.TestSpec, p *config.TestParams) error {
	if spec.GetMode() != gotwampv1.Mode_MODE_UNSPECIFIED {
		return nil
	}
	if p.Profile != "" && len(config.ProfileKeys(p.Profile)) == 0 {
		return nil // an unknown profile, which the validation refuses
	}
	protected := spec.GetSecurity() > gotwampv1.SecurityMode_SECURITY_MODE_UNAUTHENTICATED
	type parameter struct {
		name string
		set  bool
	}
	mode, other, params := "Light", "Full", []parameter{
		{"control_port", spec.GetControlPort() != 0},
		{"security", protected},
		{"key_id", spec.GetKeyId() != "" && !p.STAMPProtected()},
		{"max_pbkdf2_count", spec.GetMaxPbkdf2Count() != 0},
		{"extensions", len(spec.GetExtensions()) > 0},
		{"require_extensions", len(spec.GetRequireExtensions()) > 0},
		{"octets_to_reflect", spec.GetOctetsToReflect() != 0},
		{"padding_to_reflect", spec.GetPaddingToReflect() != 0},
	}
	if p.Mode == "full" {
		mode, other, params = "Full", "Light", []parameter{
			{"stamp", spec.GetStamp()},
			{"ssid", spec.GetSsid() != 0},
			{"stamp_tlvs", len(spec.GetStampTlvs()) > 0},
			{"stamp_reply_dscp", spec.StampReplyDscp != nil},
			{"stamp_authenticated", spec.GetStampAuthenticated()},
			{"stamp_hmac_tlv", spec.GetStampHmacTlv()},
			{"stamp_zero_ssid", spec.GetStampZeroSsid() == gotwampv1.StampZeroSsid_STAMP_ZERO_SSID_STOP},
		}
	}
	var names []string
	for _, f := range params {
		if f.set {
			names = append(names, f.name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	reason := ""
	if mode == "Light" && protected {
		reason = ", as TWAMP Light is unauthenticated only"
	}
	origin, remedy := "the defaults make", fmt.Sprintf("set mode %s (--%[1]s)", strings.ToLower(other))
	if p.Profile != "" {
		origin, remedy = "profile "+p.Profile+" makes", fmt.Sprintf(`set mode %s and no profile (--%[1]s --profile "")`, strings.ToLower(other))
	}
	if mode == "Light" && spec.GetControlPort() != 0 {
		remedy += ", or give the port of a TWAMP Light reflector as receiver_port (--port)"
	}
	return fmt.Errorf("%s: applies to TWAMP %s only%s; the test sets no mode, and %s it TWAMP %s: %s",
		strings.Join(names, ", "), other, reason, origin, mode, remedy)
}

// checkRequest validates an ad hoc test request against the sender defaults
// and settings of cfg and plans it, without touching the network: the target
// is resolved afterwards. It does not look at compare (newComparison).
//
//declscope:shared // NewAdHoc checks its request with it
func checkRequest(cfg *config.Config, keys keystore.Store, spec *gotwampv1.TestSpec) (Plan, config.TestParams, error) {
	params, err := requestParams(cfg, spec)
	if err != nil {
		return Plan{}, config.TestParams{}, err
	}
	plan, err := planRequest(cfg, keys, spec, &params)
	if err != nil {
		return Plan{}, config.TestParams{}, err
	}
	return plan, params, nil
}

// requestParams returns the parameters of an ad hoc test request over the
// sender defaults of cfg. They are not validated yet (planRequest).
//
//declscope:shared // a comparison derives those of its rows
func requestParams(cfg *config.Config, spec *gotwampv1.TestSpec) (config.TestParams, error) {
	if spec == nil {
		return config.TestParams{}, errors.New("spec is required")
	}
	if err := CheckSpec(spec); err != nil {
		return config.TestParams{}, err
	}
	// The thresholds of sender.defaults are for the monitoring sessions: they
	// must not change the exit status of a ping that asks for none (ADR 0023).
	defaults := cfg.Sender.Defaults
	defaults.Thresholds = ""
	return Params(defaults, spec)
}

// planRequest validates an ad hoc test of spec with the parameters params and
// plans it, without touching the network.
//
//declscope:shared // a comparison plans each row with it
func planRequest(cfg *config.Config, keys keystore.Store, spec *gotwampv1.TestSpec, params *config.TestParams) (Plan, error) {
	target, ipv, source := spec.GetTarget(), IPVName(spec.GetIpv()), spec.GetSourceAddress()
	if err := config.ValidateTest(target, ipv, source, params); err != nil {
		return Plan{}, err
	}
	if params.Count > maxAdHocCount {
		return Plan{}, fmt.Errorf("count %d exceeds %d, the limit of an ad hoc test", params.Count, maxAdHocCount)
	}
	return NewPlan(target, ipv, source, *params, cfg.Daemon, keys)
}
