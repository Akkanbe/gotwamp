package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"
	"gopkg.in/yaml.v3"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
)

// sessionFile is one session in YAML, with the schema of sender.sessions[].
// Pointers tell keys left out, which gotwampd fills from sender.defaults.
type sessionFile struct {
	Name                   string         `yaml:"name"`
	Target                 string         `yaml:"target"`
	IPV                    string         `yaml:"ipv"`
	Source                 string         `yaml:"source"`
	ControlGroup           string         `yaml:"control_group"`
	Profile                *string        `yaml:"profile"`
	Mode                   *string        `yaml:"mode"`
	ControlPort            *uint32        `yaml:"control_port"`
	ReceiverPort           *uint32        `yaml:"receiver_port"`
	SenderPort             *uint32        `yaml:"sender_port"`
	SenderPortRange        *string        `yaml:"sender_port_range"`
	Interface              *string        `yaml:"interface"`
	Count                  *uint32        `yaml:"count"`
	Interval               *time.Duration `yaml:"interval"`
	IntervalDistribution   *string        `yaml:"interval_distribution"`
	Timeout                *time.Duration `yaml:"timeout"`
	Padding                *uint32        `yaml:"padding"`
	PaddingFill            *string        `yaml:"padding_fill"`
	DSCP                   *config.DSCP   `yaml:"dscp"`
	TTL                    *uint32        `yaml:"ttl"`
	DontFragment           *bool          `yaml:"dont_fragment"`
	ControlTimeout         *time.Duration `yaml:"control_timeout"`
	MaxPBKDF2Count         *uint32        `yaml:"max_pbkdf2_count"`
	ControlDSCP            *config.DSCP   `yaml:"control_dscp"`
	EndDelay               *time.Duration `yaml:"end_delay"`
	ZeroAddresses          *bool          `yaml:"zero_addresses"`
	StartTime              *string        `yaml:"start_time"`
	AcceptAlternatePort    *bool          `yaml:"accept_alternate_port"`
	TolerateZeroMultiplier *bool          `yaml:"tolerate_zero_multiplier"`
	ReflectorSequence      *string        `yaml:"reflector_sequence"`
	DSCPECNMonitoring      *bool          `yaml:"dscp_ecn_monitoring"`
	Security               *string        `yaml:"security"`
	KeyID                  *string        `yaml:"key_id"`
	Extensions             []string       `yaml:"extensions"`
	RequireExtensions      []string       `yaml:"require_extensions"`
	OctetsToReflect        *uint32        `yaml:"octets_to_reflect"`
	PaddingToReflect       *uint32        `yaml:"padding_to_reflect"`
	STAMP                  *bool          `yaml:"stamp"`
	SSID                   *uint32        `yaml:"ssid"`
	STAMPTLVs              []string       `yaml:"stamp_tlvs"`
	STAMPReplyDSCP         *config.DSCP   `yaml:"stamp_reply_dscp"`
	STAMPAuthenticated     *bool          `yaml:"stamp_authenticated"`
	STAMPHMACTLV           *bool          `yaml:"stamp_hmac_tlv"`
	STAMPZeroSSID          *string        `yaml:"stamp_zero_ssid"`
	TimestampFormat        *string        `yaml:"timestamp_format"`
	Thresholds             *string        `yaml:"thresholds"`
	MinSamples             *uint32        `yaml:"min_samples"`
	AccuracyBudget         *time.Duration `yaml:"accuracy_budget"`
	// TxTimestampWait is a key of sender.sessions[] that the API does not
	// take; it is read only to say so.
	TxTimestampWait *time.Duration    `yaml:"tx_timestamp_wait"`
	Labels          map[string]string `yaml:"labels"`
	Schedule        struct {
		Type      string        `yaml:"type"`
		Frequency time.Duration `yaml:"frequency"`
		Jitter    time.Duration `yaml:"jitter"`
		Window    time.Duration `yaml:"window"`
	} `yaml:"schedule"`
}

// parseSessionFile reads one session. Unknown keys are errors; gotwampd
// validates the values.
//
//declscope:shared // session add and update read files with it
func parseSessionFile(b []byte) (*gotwampv1.SessionSpec, error) {
	var f sessionFile
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("the file is empty")
		}
		return nil, err // which begins with "yaml: "
	}
	if err := onlyDocument(dec); err != nil {
		return nil, err
	}
	if err := config.CheckIntegers(b, &f); err != nil {
		return nil, err
	}
	t := &gotwampv1.TestSpec{
		Target:        f.Target,
		SourceAddress: f.Source,
		Profile:       f.Profile,
		ReceiverPort:  f.ReceiverPort,
		SenderPort:    f.SenderPort,
		Interface:     f.Interface,
		Count:         f.Count,
		Padding:       f.Padding,
	}
	switch f.IPV {
	case "", "auto":
	case "4":
		t.Ipv = gotwampv1.AddressFamily_ADDRESS_FAMILY_IPV4
	case "6":
		t.Ipv = gotwampv1.AddressFamily_ADDRESS_FAMILY_IPV6
	default:
		return nil, fmt.Errorf("ipv %q is not auto, 4 or 6", f.IPV)
	}
	if f.Mode != nil {
		m, ok := enumValue(gotwampv1.Mode_value, "MODE_", *f.Mode)
		if !ok {
			return nil, fmt.Errorf("mode %q is not full or light", *f.Mode)
		}
		t.Mode = gotwampv1.Mode(m)
	}
	// The API would take an empty list for the one of sender.defaults, which
	// a test leaves aside if it asks for the other mode itself.
	light, noSTAMP := t.Mode == gotwampv1.Mode_MODE_LIGHT, t.Mode == gotwampv1.Mode_MODE_FULL || f.STAMP != nil && !*f.STAMP
	for _, l := range []struct {
		key    string
		names  []string
		unused bool
	}{{"extensions", f.Extensions, light}, {"require_extensions", f.RequireExtensions, light}, {"stamp_tlvs", f.STAMPTLVs, noSTAMP}} {
		if l.names != nil && len(l.names) == 0 && !l.unused {
			return nil, fmt.Errorf("%s: the API cannot ask for an empty list, which stands for the one of sender.defaults. Leave the key out, or define the session in the configuration file of gotwampd", l.key)
		}
	}
	if f.ControlPort != nil {
		if *f.ControlPort == 0 { // the API would take it for the default
			return nil, errors.New("control_port 0 is not in 1-65535")
		}
		t.ControlPort = *f.ControlPort
	}
	t.Interval, t.Timeout, t.ControlTimeout = optDuration(f.Interval), optDuration(f.Timeout), optDuration(f.ControlTimeout)
	if f.MaxPBKDF2Count != nil {
		if *f.MaxPBKDF2Count == 0 { // the API would take it for the default
			return nil, errors.New("max_pbkdf2_count 0 is not in 1024-4194304")
		}
		t.MaxPbkdf2Count = *f.MaxPBKDF2Count
	}
	if f.IntervalDistribution != nil {
		v, ok := enumValue(gotwampv1.IntervalDistribution_value, "INTERVAL_DISTRIBUTION_", *f.IntervalDistribution)
		if !ok {
			return nil, fmt.Errorf("interval_distribution %q is not fixed or exponential", *f.IntervalDistribution)
		}
		t.IntervalDistribution = gotwampv1.IntervalDistribution(v)
	}
	if f.PaddingFill != nil {
		v, ok := enumValue(gotwampv1.PaddingFill_value, "PADDING_FILL_", *f.PaddingFill)
		if !ok {
			return nil, fmt.Errorf("padding_fill %q is not auto, random or zero", *f.PaddingFill)
		}
		t.PaddingFill = gotwampv1.PaddingFill(v)
	}
	if f.DSCP != nil {
		v := uint32(*f.DSCP)
		t.Dscp = &v
	}
	if f.TTL != nil {
		if *f.TTL == 0 { // the API would take it for the default
			return nil, errors.New("ttl 0 is not in 1-255")
		}
		t.Ttl = *f.TTL
	}
	t.DontFragment = f.DontFragment
	t.DscpEcnMonitoring = f.DSCPECNMonitoring
	if f.Security != nil {
		v, ok := enumValue(gotwampv1.SecurityMode_value, "SECURITY_MODE_", *f.Security)
		if !ok {
			return nil, fmt.Errorf("security %q is not unauthenticated, authenticated, encrypted or mixed", *f.Security)
		}
		t.Security = gotwampv1.SecurityMode(v)
	}
	if f.KeyID != nil {
		t.KeyId = *f.KeyID
	}
	var err error
	if t.Extensions, err = parseExtensions(f.Extensions); err != nil {
		return nil, fmt.Errorf("extensions: %w", err)
	}
	if slices.Contains(t.Extensions, gotwampv1.Extension_EXTENSION_DSCP_ECN_MONITORING) {
		return nil, errors.New("extensions: DSCP and ECN Monitoring has a key of its own, dscp_ecn_monitoring")
	}
	if slices.Contains(t.Extensions, gotwampv1.Extension_EXTENSION_PTPV2_TIMESTAMP) {
		return nil, errors.New("extensions: PTPv2 Timestamp has a key of its own, timestamp_format")
	}
	if t.RequireExtensions, err = parseExtensions(f.RequireExtensions); err != nil {
		return nil, fmt.Errorf("require_extensions: %w", err)
	}
	t.OctetsToReflect, t.PaddingToReflect, t.Stamp, t.Ssid = f.OctetsToReflect, f.PaddingToReflect, f.STAMP, f.SSID
	if t.StampTlvs, err = parseStampTLVs(f.STAMPTLVs); err != nil {
		return nil, fmt.Errorf("stamp_tlvs: %w", err)
	}
	if f.STAMPReplyDSCP != nil {
		v := uint32(*f.STAMPReplyDSCP)
		t.StampReplyDscp = &v
	}
	t.StampAuthenticated, t.StampHmacTlv = f.STAMPAuthenticated, f.STAMPHMACTLV
	if f.STAMPZeroSSID != nil {
		if t.StampZeroSsid, err = parseStampZeroSSID(*f.STAMPZeroSSID); err != nil {
			return nil, fmt.Errorf("stamp_zero_ssid: %w", err)
		}
	}
	if f.TimestampFormat != nil {
		if t.TimestampFormat, err = parseTimestampFormat(*f.TimestampFormat); err != nil {
			return nil, fmt.Errorf("timestamp_format: %w", err)
		}
	}
	t.Thresholds, t.MinSamples, t.AccuracyBudget = f.Thresholds, f.MinSamples, optDuration(f.AccuracyBudget)
	if f.TxTimestampWait != nil {
		return nil, errors.New("tx_timestamp_wait cannot be set for a session created through the API; it comes from sender.defaults")
	}
	c := &gotwampv1.CompatOptions{
		ZeroAddresses:          f.ZeroAddresses,
		AcceptAlternatePort:    f.AcceptAlternatePort,
		TolerateZeroMultiplier: f.TolerateZeroMultiplier,
		EndDelay:               optDuration(f.EndDelay),
	}
	if f.ControlDSCP != nil {
		v := uint32(*f.ControlDSCP)
		c.ControlDscp = &v
	}
	if f.StartTime != nil {
		v, ok := enumValue(gotwampv1.StartTime_value, "START_TIME_", *f.StartTime)
		if !ok {
			return nil, fmt.Errorf("start_time %q is not zero or now", *f.StartTime)
		}
		c.StartTime = gotwampv1.StartTime(v)
	}
	if f.ReflectorSequence != nil {
		v, ok := enumValue(gotwampv1.ReflectorSequence_value, "REFLECTOR_SEQUENCE_", *f.ReflectorSequence)
		if !ok {
			return nil, fmt.Errorf("reflector_sequence %q is not stateful or copy_sender", *f.ReflectorSequence)
		}
		c.ReflectorSequence = gotwampv1.ReflectorSequence(v)
	}
	if f.SenderPortRange != nil {
		r, err := config.ParsePortRange(*f.SenderPortRange)
		if err != nil {
			return nil, err
		}
		c.SenderPortRange = &gotwampv1.PortRange{First: uint32(r.First), Last: uint32(r.Last)}
	}
	t.Compat = c

	s := &gotwampv1.Schedule{
		Frequency: durationpb.New(f.Schedule.Frequency),
		Jitter:    durationpb.New(f.Schedule.Jitter),
		Window:    durationpb.New(f.Schedule.Window),
	}
	switch f.Schedule.Type {
	case "", "periodic":
		s.Type = gotwampv1.ScheduleType_SCHEDULE_TYPE_PERIODIC
	case "continuous":
		s.Type = gotwampv1.ScheduleType_SCHEDULE_TYPE_CONTINUOUS
	default:
		return nil, fmt.Errorf("schedule.type %q is not periodic or continuous", f.Schedule.Type)
	}
	return &gotwampv1.SessionSpec{Name: f.Name, Spec: t, Schedule: s, Labels: f.Labels, ControlGroup: f.ControlGroup}, nil
}

// onlyDocument returns an error if dec has anything after the document it has
// read: the file has one session, and another would go unnoticed. A "---" with
// nothing behind it does not count.
func onlyDocument(dec *yaml.Decoder) error {
	for {
		var more any
		switch err := dec.Decode(&more); {
		case errors.Is(err, io.EOF):
			return nil
		case err != nil || more != nil:
			return errors.New("the file has more than one YAML document (after \"---\"): give one session per file")
		}
	}
}

func optDuration(d *time.Duration) *durationpb.Duration {
	if d == nil {
		return nil
	}
	return durationpb.New(*d)
}

// parseExtensions converts the configuration names of TWAMP extensions.
//
//declscope:shared // --require-extension takes the same names
func parseExtensions(names []string) ([]gotwampv1.Extension, error) {
	var exts []gotwampv1.Extension
	for _, name := range names {
		v, ok := enumValue(gotwampv1.Extension_value, "EXTENSION_", name)
		if !ok {
			return nil, fmt.Errorf("%q is not individual_session_control, reflect_octets, symmetrical_size, dscp_ecn_monitoring or ptpv2_timestamp", name)
		}
		exts = append(exts, gotwampv1.Extension(v))
	}
	return exts, nil
}

// parseStampZeroSSID converts the values of stamp_zero_ssid.
//
//declscope:shared // --stamp-zero-ssid takes the same values
func parseStampZeroSSID(s string) (gotwampv1.StampZeroSsid, error) {
	v, ok := enumValue(gotwampv1.StampZeroSsid_value, "STAMP_ZERO_SSID_", s)
	if !ok {
		return 0, fmt.Errorf("%q is not continue or stop", s)
	}
	return gotwampv1.StampZeroSsid(v), nil
}

// parseStampTLVs converts the configuration names of STAMP TLVs.
//
//declscope:shared // --stamp-tlv takes the same names
func parseStampTLVs(names []string) ([]gotwampv1.StampTlv, error) {
	var tlvs []gotwampv1.StampTlv
	for _, name := range names {
		v, ok := enumValue(gotwampv1.StampTlv_value, "STAMP_TLV_", name)
		switch t := gotwampv1.StampTlv(v); {
		case !ok, t == gotwampv1.StampTlv_STAMP_TLV_EXTRA_PADDING, t == gotwampv1.StampTlv_STAMP_TLV_HMAC:
			return nil, fmt.Errorf("%q is not location, timestamp_information, class_of_service, direct_measurement or follow_up_telemetry", name)
		}
		tlvs = append(tlvs, gotwampv1.StampTlv(v))
	}
	return tlvs, nil
}

// enumValue looks the configuration name s (such as "copy_sender") up in
// the values of a proto enum whose names begin with prefix. The empty name
// and "unspecified" are not values.
func enumValue(values map[string]int32, prefix, s string) (int32, bool) {
	if s == "" || strings.EqualFold(s, "unspecified") {
		return 0, false
	}
	v, ok := values[prefix+strings.ToUpper(s)]
	return v, ok
}
