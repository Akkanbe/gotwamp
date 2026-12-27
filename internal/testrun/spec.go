package testrun

import (
	"fmt"
	"strconv"

	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
)

// overlay applies the fields a request sets onto p, which holds the
// defaults. Unset fields keep them (ADR 0005). The profile is not one of
// them: p holds its defaults already (Params).
//
//declscope:shared // Params (request.go) puts the request over the defaults
func overlay(p *config.TestParams, s *gotwampv1.TestSpec) error {
	switch s.GetMode() {
	case gotwampv1.Mode_MODE_FULL:
		p.Mode = "full"
	case gotwampv1.Mode_MODE_LIGHT:
		p.Mode = "light"
	}
	switch s.GetSecurity() {
	case gotwampv1.SecurityMode_SECURITY_MODE_UNSPECIFIED:
	case gotwampv1.SecurityMode_SECURITY_MODE_UNAUTHENTICATED:
		p.Security = "unauthenticated"
	case gotwampv1.SecurityMode_SECURITY_MODE_AUTHENTICATED:
		p.Security = "authenticated"
	case gotwampv1.SecurityMode_SECURITY_MODE_ENCRYPTED:
		p.Security = "encrypted"
	case gotwampv1.SecurityMode_SECURITY_MODE_MIXED:
		p.Security = "mixed"
	}
	if s.GetKeyId() != "" {
		p.KeyID = s.GetKeyId()
	}
	if v := s.GetControlPort(); v != 0 {
		p.ControlPort = int(v)
	}
	if s.ReceiverPort != nil {
		p.ReceiverPort = int(s.GetReceiverPort())
	}
	if s.SenderPort != nil {
		p.SenderPort = int(s.GetSenderPort())
	}
	if s.Interface != nil {
		p.Interface = s.GetInterface()
	}
	if s.Count != nil {
		p.Count = int(s.GetCount())
	}
	if s.Interval != nil {
		p.Interval = s.GetInterval().AsDuration()
	}
	switch s.GetIntervalDistribution() {
	case gotwampv1.IntervalDistribution_INTERVAL_DISTRIBUTION_UNSPECIFIED:
	case gotwampv1.IntervalDistribution_INTERVAL_DISTRIBUTION_FIXED:
		p.IntervalDistribution = "fixed"
	case gotwampv1.IntervalDistribution_INTERVAL_DISTRIBUTION_EXPONENTIAL:
		p.IntervalDistribution = "exponential"
	default:
		return fmt.Errorf("unknown interval distribution %v", s.GetIntervalDistribution())
	}
	if s.Timeout != nil {
		p.Timeout = s.GetTimeout().AsDuration()
	}
	if s.Padding != nil {
		p.Padding = int(s.GetPadding())
	}
	switch s.GetPaddingFill() {
	case gotwampv1.PaddingFill_PADDING_FILL_UNSPECIFIED:
	case gotwampv1.PaddingFill_PADDING_FILL_AUTO:
		p.PaddingFill = "auto"
	case gotwampv1.PaddingFill_PADDING_FILL_RANDOM:
		p.PaddingFill = "random"
	case gotwampv1.PaddingFill_PADDING_FILL_ZERO:
		p.PaddingFill = "zero"
	default:
		return fmt.Errorf("unknown padding fill %v", s.GetPaddingFill())
	}
	if s.Dscp != nil {
		d, err := dscp(s.GetDscp())
		if err != nil {
			return err
		}
		p.DSCP = d
	}
	if v := s.GetTtl(); v != 0 {
		p.TTL = int(v)
	}
	if s.DontFragment != nil {
		p.DontFragment = s.GetDontFragment()
	}
	if s.ControlTimeout != nil {
		p.ControlTimeout = s.GetControlTimeout().AsDuration()
	}
	if v := s.GetMaxPbkdf2Count(); v != 0 {
		p.MaxPBKDF2Count = int(v)
	}
	if s.DscpEcnMonitoring != nil {
		p.DSCPECNMonitoring = s.GetDscpEcnMonitoring()
	}
	if err := overlayExtensions(&p.Extensions, s.GetExtensions()); err != nil {
		return err
	}
	if err := overlayExtensions(&p.RequireExtensions, s.GetRequireExtensions()); err != nil {
		return err
	}
	if s.OctetsToReflect != nil {
		p.OctetsToReflect = int(s.GetOctetsToReflect())
	}
	if s.PaddingToReflect != nil {
		p.PaddingToReflect = int(s.GetPaddingToReflect())
	}
	if s.Stamp != nil {
		p.STAMP = s.GetStamp()
	}
	if s.Ssid != nil {
		p.SSID = int(s.GetSsid())
	}
	tlvs, err := stampTLVNames(s.GetStampTlvs())
	if err != nil {
		return err
	}
	if len(tlvs) > 0 {
		p.STAMPTLVs = tlvs
	}
	if s.StampReplyDscp != nil {
		d, err := dscp(s.GetStampReplyDscp())
		if err != nil {
			return fmt.Errorf("stamp reply %w", err)
		}
		p.STAMPReplyDSCP = strconv.Itoa(int(d))
	}
	if s.StampAuthenticated != nil {
		p.STAMPAuthenticated = s.GetStampAuthenticated()
	}
	if s.StampHmacTlv != nil {
		p.STAMPHMACTLV = s.GetStampHmacTlv()
	}
	switch s.GetStampZeroSsid() {
	case gotwampv1.StampZeroSsid_STAMP_ZERO_SSID_UNSPECIFIED:
	case gotwampv1.StampZeroSsid_STAMP_ZERO_SSID_CONTINUE:
		p.STAMPZeroSSID = "continue"
	case gotwampv1.StampZeroSsid_STAMP_ZERO_SSID_STOP:
		p.STAMPZeroSSID = "stop"
	default:
		return fmt.Errorf("stamp_zero_ssid: unknown value %d", s.GetStampZeroSsid())
	}
	format, err := timestampFormatName(s.GetTimestampFormat())
	if err != nil {
		return err
	}
	if format != "" {
		p.TimestampFormat = format
	}
	if s.Thresholds != nil {
		p.Thresholds = s.GetThresholds()
	}
	if s.MinSamples != nil {
		p.MinSamples = int(s.GetMinSamples())
	}
	if s.AccuracyBudget != nil {
		p.AccuracyBudget = s.GetAccuracyBudget().AsDuration()
	}
	return overlayCompat(p, s.GetCompat())
}

func overlayCompat(p *config.TestParams, c *gotwampv1.CompatOptions) error {
	if c == nil {
		return nil
	}
	if c.ZeroAddresses != nil {
		p.ZeroAddresses = c.GetZeroAddresses()
	}
	switch c.GetStartTime() {
	case gotwampv1.StartTime_START_TIME_ZERO:
		p.StartTime = "zero"
	case gotwampv1.StartTime_START_TIME_NOW:
		p.StartTime = "now"
	}
	if c.AcceptAlternatePort != nil {
		p.AcceptAlternatePort = c.GetAcceptAlternatePort()
	}
	if c.TolerateZeroMultiplier != nil {
		p.TolerateZeroMultiplier = c.GetTolerateZeroMultiplier()
	}
	if c.ControlDscp != nil {
		d, err := dscp(c.GetControlDscp())
		if err != nil {
			return fmt.Errorf("control %w", err)
		}
		p.ControlDSCP = d
	}
	if c.EndDelay != nil {
		p.EndDelay = c.GetEndDelay().AsDuration()
	}
	if r := c.GetSenderPortRange(); r != nil {
		p.SenderPortRange = fmt.Sprintf("%d-%d", r.GetFirst(), r.GetLast())
	}
	switch c.GetReflectorSequence() {
	case gotwampv1.ReflectorSequence_REFLECTOR_SEQUENCE_UNSPECIFIED:
	case gotwampv1.ReflectorSequence_REFLECTOR_SEQUENCE_STATEFUL:
		p.ReflectorSequence = "stateful"
	case gotwampv1.ReflectorSequence_REFLECTOR_SEQUENCE_COPY_SENDER:
		p.ReflectorSequence = "copy_sender"
	default:
		return fmt.Errorf("unknown reflector sequence %v", c.GetReflectorSequence())
	}
	return nil
}

//declscope:shared // the rows of a comparison have one each
func dscp(v uint32) (config.DSCP, error) {
	if v > 63 {
		return 0, fmt.Errorf("dscp %d is out of range 0-63", v)
	}
	return config.DSCP(v), nil
}

// IPVName converts an address family to its configuration name.
func IPVName(f gotwampv1.AddressFamily) string {
	switch f {
	case gotwampv1.AddressFamily_ADDRESS_FAMILY_IPV4:
		return "4"
	case gotwampv1.AddressFamily_ADDRESS_FAMILY_IPV6:
		return "6"
	case gotwampv1.AddressFamily_ADDRESS_FAMILY_AUTO:
		return "auto"
	default:
		return ""
	}
}

// SpecProto reports a resolved test definition.
func SpecProto(target, ipv, source string, p config.TestParams) *gotwampv1.TestSpec {
	fam := gotwampv1.AddressFamily_ADDRESS_FAMILY_AUTO
	switch ipv {
	case "4":
		fam = gotwampv1.AddressFamily_ADDRESS_FAMILY_IPV4
	case "6":
		fam = gotwampv1.AddressFamily_ADDRESS_FAMILY_IPV6
	}
	mode := gotwampv1.Mode_MODE_FULL
	if p.Mode == "light" {
		mode = gotwampv1.Mode_MODE_LIGHT
	}
	fill := gotwampv1.PaddingFill_PADDING_FILL_AUTO
	switch p.PaddingFill {
	case "random":
		fill = gotwampv1.PaddingFill_PADDING_FILL_RANDOM
	case "zero":
		fill = gotwampv1.PaddingFill_PADDING_FILL_ZERO
	}
	start := gotwampv1.StartTime_START_TIME_ZERO
	if p.StartTime == "now" {
		start = gotwampv1.StartTime_START_TIME_NOW
	}
	seq := gotwampv1.ReflectorSequence_REFLECTOR_SEQUENCE_STATEFUL
	if p.ReflectorSequence == "copy_sender" {
		seq = gotwampv1.ReflectorSequence_REFLECTOR_SEQUENCE_COPY_SENDER
	}
	var portRange *gotwampv1.PortRange
	if r, err := config.ParsePortRange(p.SenderPortRange); err == nil {
		portRange = &gotwampv1.PortRange{First: uint32(r.First), Last: uint32(r.Last)}
	}
	spec := &gotwampv1.TestSpec{
		Target:             target,
		Mode:               mode,
		Profile:            ptr(p.Profile),
		Ipv:                fam,
		SourceAddress:      source,
		Interface:          ptr(p.Interface),
		ControlPort:        u32(p.ControlPort),
		ReceiverPort:       ptr(u32(p.ReceiverPort)),
		SenderPort:         ptr(u32(p.SenderPort)),
		Count:              ptr(u32(p.Count)),
		Interval:           durationpb.New(p.Interval),
		Timeout:            durationpb.New(p.Timeout),
		Padding:            ptr(u32(p.Padding)),
		PaddingFill:        fill,
		Dscp:               ptr(uint32(p.DSCP)),
		Ttl:                u32(p.TTL),
		DontFragment:       ptr(p.DontFragment),
		Security:           protoSecurity(p.Security),
		KeyId:              p.KeyID,
		ControlTimeout:     durationpb.New(p.ControlTimeout),
		MaxPbkdf2Count:     u32(p.MaxPBKDF2Count),
		DscpEcnMonitoring:  ptr(p.DSCPECNMonitoring),
		Extensions:         extensionsProto(FeatureModes(p.Extensions, false)),
		RequireExtensions:  extensionsProto(FeatureModes(p.RequireExtensions, false)),
		OctetsToReflect:    ptr(u32(p.OctetsToReflect)),
		PaddingToReflect:   ptr(u32(p.PaddingToReflect)),
		Stamp:              ptr(p.STAMP),
		Ssid:               ptr(u32(p.SSID)),
		StampTlvs:          STAMPTLVsProto(config.STAMPTLVs(p.STAMPTLVs)),
		StampReplyDscp:     stampReplyDSCPProto(&p),
		StampAuthenticated: ptr(p.STAMPAuthenticated),
		StampHmacTlv:       ptr(p.STAMPHMACTLV),
		StampZeroSsid:      stampZeroSSIDProto(p.STAMPZeroSSID),
		TimestampFormat:    timestampFormatProto(p.TimestampFormat),
		Thresholds:         ptr(p.Thresholds),
		MinSamples:         ptr(u32(max(p.MinSamples, 1))), // 0 in a session stored before there was one
		AccuracyBudget:     durationpb.New(p.AccuracyBudget),
		Compat: &gotwampv1.CompatOptions{
			ZeroAddresses:          ptr(p.ZeroAddresses),
			StartTime:              start,
			AcceptAlternatePort:    ptr(p.AcceptAlternatePort),
			TolerateZeroMultiplier: ptr(p.TolerateZeroMultiplier),
			ControlDscp:            ptr(uint32(p.ControlDSCP)),
			EndDelay:               durationpb.New(p.EndDelay),
			SenderPortRange:        portRange,
			ReflectorSequence:      seq,
		},
	}
	spec.IntervalDistribution = gotwampv1.IntervalDistribution_INTERVAL_DISTRIBUTION_FIXED
	if p.IntervalDistribution == "exponential" {
		spec.IntervalDistribution = gotwampv1.IntervalDistribution_INTERVAL_DISTRIBUTION_EXPONENTIAL
	}
	return spec
}

// protoSecurity converts a security mode of the configuration.
func protoSecurity(s string) gotwampv1.SecurityMode {
	switch s {
	case "authenticated":
		return gotwampv1.SecurityMode_SECURITY_MODE_AUTHENTICATED
	case "encrypted":
		return gotwampv1.SecurityMode_SECURITY_MODE_ENCRYPTED
	case "mixed":
		return gotwampv1.SecurityMode_SECURITY_MODE_MIXED
	default:
		return gotwampv1.SecurityMode_SECURITY_MODE_UNAUTHENTICATED
	}
}

// u32 converts a non-negative number.
//
//declscope:shared // events report counts with it
func u32(v int) uint32 { return uint32(min(max(v, 0), 1<<32-1)) } //nolint:gosec // G115: clamped

// ptr returns the address of a copy of v.
//
//declscope:shared // the outcome of the thresholds has optional values too
func ptr[T any](v T) *T { return &v }
