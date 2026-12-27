package testrun

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"

	"google.golang.org/protobuf/types/known/timestamppb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// The values of the enums StampTlv, StampSyncSource and StampTimestampMethod
// are those on the wire.

// STAMPTLVsProto converts TLV types.
func STAMPTLVsProto(types []wire.TLVType) []gotwampv1.StampTlv {
	var tlvs []gotwampv1.StampTlv
	for _, t := range types {
		tlvs = append(tlvs, gotwampv1.StampTlv(t))
	}
	return tlvs
}

// STAMPHeaderSize returns the octets of a STAMP test packet of spec before
// its padding: the base packet, the TLVs of stamp_tlvs and the HMAC TLV.
func STAMPHeaderSize(spec *gotwampv1.TestSpec) int {
	var r wire.TLVRequest
	for _, t := range wire.RequestTLVs {
		if slices.Contains(spec.GetStampTlvs(), gotwampv1.StampTlv(t)) {
			r.Types = append(r.Types, t)
		}
	}
	r.HMAC = spec.GetStampHmacTlv() || spec.GetStampAuthenticated() && len(r.Types) > 0
	if spec.GetStampAuthenticated() {
		return wire.STAMPAuthBaseSize + r.Size()
	}
	return wire.STAMPBaseSize + r.Size()
}

// stampTLVNames converts the stamp_tlvs of a request to the names of the
// configuration.
//
//declscope:shared // requests are checked and applied with it
func stampTLVNames(tlvs []gotwampv1.StampTlv) ([]string, error) {
	var names []string
	for _, t := range tlvs {
		i := slices.IndexFunc(wire.RequestTLVs, func(typ wire.TLVType) bool { return gotwampv1.StampTlv(typ) == t })
		switch {
		case t == gotwampv1.StampTlv_STAMP_TLV_EXTRA_PADDING:
			return nil, errors.New("stamp_tlvs: set padding to ask for the Extra Padding TLV")
		case t == gotwampv1.StampTlv_STAMP_TLV_HMAC:
			return nil, errors.New("stamp_tlvs: set stamp_hmac_tlv to ask for the HMAC TLV")
		case i < 0:
			return nil, fmt.Errorf("stamp_tlvs: unknown value %d", t)
		}
		names = append(names, wire.RequestTLVs[i].String())
	}
	return names, nil
}

// stampRequest converts the STAMP parameters of a test to those of the
// sender.
//
//declscope:shared // NewPlan configures the sender with it
func stampRequest(p *config.TestParams) wire.TLVRequest {
	dscp, _ := p.ReplyDSCP()
	return wire.TLVRequest{Types: config.STAMPTLVs(p.STAMPTLVs), ReplyDSCP: uint8(dscp), HMAC: p.STAMPHMAC()}
}

// stampZeroSSIDProto converts a stamp_zero_ssid of the configuration; empty,
// in a session stored before there was one, is the default.
//
//declscope:shared // SpecProto reports it
func stampZeroSSIDProto(s string) gotwampv1.StampZeroSsid {
	if s == "stop" {
		return gotwampv1.StampZeroSsid_STAMP_ZERO_SSID_STOP
	}
	return gotwampv1.StampZeroSsid_STAMP_ZERO_SSID_CONTINUE
}

// stampReplyDSCPProto reports the DSCP asked for; nil when none is.
//
//declscope:shared // SpecProto reports it
func stampReplyDSCPProto(p *config.TestParams) *uint32 {
	if d, ok := p.ReplyDSCP(); ok {
		return new(uint32(d))
	}
	return nil
}

// stampReplyProto converts what a reply says about its TLVs.
//
//declscope:shared // the packet events carry it
func stampReplyProto(r *sender.STAMPReply) *gotwampv1.StampReply {
	if r == nil {
		return nil
	}
	pr := &gotwampv1.StampReply{
		Location:             stampLocationProto(r.Location),
		TimestampInformation: stampTimestampsProto(r.Timestamps),
		DirectMeasurement:    stampCountersProto(r.DirectMeasurement),
		FollowUpTelemetry:    stampFollowUpProto(r.FollowUp),
	}
	for _, t := range r.TLVs {
		pr.Tlvs = append(pr.Tlvs, &gotwampv1.StampReply_Tlv{Tlv: gotwampv1.StampTlv(t.Type), Status: stampStatusProto(t.Status)})
	}
	if r.ClassOfService != nil {
		pr.ReplyDscpRefused = new(r.ClassOfService.RP != 0)
	}
	return pr
}

func stampStatusProto(s wire.TLVStatus) gotwampv1.StampTlvStatus {
	switch s {
	case wire.TLVAnswered:
		return gotwampv1.StampTlvStatus_STAMP_TLV_STATUS_ANSWERED
	case wire.TLVNotUnderstood:
		return gotwampv1.StampTlvStatus_STAMP_TLV_STATUS_NOT_UNDERSTOOD
	case wire.TLVRejected:
		return gotwampv1.StampTlvStatus_STAMP_TLV_STATUS_MALFORMED
	case wire.TLVNotVerified:
		return gotwampv1.StampTlvStatus_STAMP_TLV_STATUS_NOT_VERIFIED
	default:
		return gotwampv1.StampTlvStatus_STAMP_TLV_STATUS_MISSING
	}
}

// stampSummaryProto converts what the replies of a run said about STAMP.
//
//declscope:shared // the summaries carry it
func stampSummaryProto(s *sender.STAMPSummary) *gotwampv1.StampSummary {
	if s == nil {
		return nil
	}
	ps := &gotwampv1.StampSummary{
		Authenticated:        s.Authenticated,
		SsidNotReturned:      s.SSIDNotReturned,
		Location:             stampLocationProto(s.Location),
		LocationChanges:      s.LocationChanges,
		TimestampInformation: stampTimestampsProto(s.Timestamps),
		ReplyDscpRefused:     s.ReplyDSCPRefused,
		ReplyDscpRemarked:    s.ReplyDSCPRemarked,
		ReplyCe:              s.ReplyCE,
		DirectMeasurement:    stampCountersProto(s.DirectMeasurement),
		FollowUpTelemetry:    stampFollowUpProto(s.FollowUp),
	}
	for _, t := range s.TLVs {
		ps.Tlvs = append(ps.Tlvs, &gotwampv1.StampSummary_Tlv{
			Tlv: gotwampv1.StampTlv(t.Type), Answered: t.Answered, NotUnderstood: t.NotUnderstood,
			Malformed: t.Malformed, NotVerified: t.NotVerified, Missing: t.Missing,
		})
	}
	return ps
}

func stampLocationProto(l *wire.Location) *gotwampv1.StampLocation {
	if l == nil {
		return nil
	}
	end := func(a netip.Addr, port uint16) *gotwampv1.Endpoint {
		switch {
		case a.IsValid():
			return Endpoint(netip.AddrPortFrom(a, port))
		case port != 0:
			return &gotwampv1.Endpoint{Port: uint32(port)}
		default:
			return nil
		}
	}
	return &gotwampv1.StampLocation{
		Destination: end(l.Destination, l.DestinationPort), Source: end(l.Source, l.SourcePort), SourceMac: l.SourceMAC,
	}
}

func stampTimestampsProto(t *wire.TimestampInfo) *gotwampv1.StampTimestampInformation {
	if t == nil {
		return nil
	}
	return &gotwampv1.StampTimestampInformation{
		SyncSourceIn: gotwampv1.StampSyncSource(t.SyncIn), TimestampIn: gotwampv1.StampTimestampMethod(t.MethodIn),
		SyncSourceOut: gotwampv1.StampSyncSource(t.SyncOut), TimestampOut: gotwampv1.StampTimestampMethod(t.MethodOut),
	}
}

func stampCountersProto(d *wire.DirectMeasurement) *gotwampv1.StampDirectMeasurement {
	if d == nil {
		return nil
	}
	return &gotwampv1.StampDirectMeasurement{SenderTx: d.SenderTx, ReflectorRx: d.ReflectorRx, ReflectorTx: d.ReflectorTx}
}

func stampFollowUpProto(u *sender.STAMPFollowUp) *gotwampv1.StampFollowUp {
	if u == nil {
		return nil
	}
	pu := &gotwampv1.StampFollowUp{ReflectorSeq: u.ReflectorSeq, Method: gotwampv1.StampTimestampMethod(u.Method)}
	if !u.SentAt.IsZero() {
		pu.SentAt = timestamppb.New(u.SentAt)
	}
	return pu
}
