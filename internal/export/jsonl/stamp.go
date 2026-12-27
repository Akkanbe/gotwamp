package jsonl

import (
	"net"
	"net/netip"
	"time"

	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// stampRecord is what the accepted replies of a run said about STAMP (SPEC
// §6.7, §9.7).
//
//declscope:shared // the summary record holds it
type stampRecord struct {
	Authenticated   bool             `json:"authenticated"`
	SSIDNotReturned uint64           `json:"ssid_not_returned"`
	TLVs            []stampTLVRecord `json:"tlvs"`
	stampValues
	LocationChanges   uint64 `json:"location_changes"`
	ReplyDSCPRefused  uint64 `json:"reply_dscp_refused"`
	ReplyDSCPRemarked uint64 `json:"reply_dscp_remarked"`
	ReplyCE           uint64 `json:"reply_ce"`
}

type stampTLVRecord struct {
	TLV           string `json:"tlv"`
	Answered      uint64 `json:"answered"`
	NotUnderstood uint64 `json:"not_understood"`
	Malformed     uint64 `json:"malformed"`
	NotVerified   uint64 `json:"not_verified"`
	Missing       uint64 `json:"missing"`
}

// stampReplyRecord is what one reply said about the TLVs.
//
//declscope:shared // the packet record holds it
type stampReplyRecord struct {
	// TLVs holds the status of each TLV by its name.
	TLVs map[string]string `json:"tlvs"`
	stampValues
	ReplyDSCPRefused *bool `json:"reply_dscp_refused"`
}

// stampValues are the contents of the TLVs, each null without an answer.
type stampValues struct {
	Location   *stampLocation   `json:"location"`
	Timestamps *stampTimestamps `json:"timestamp_information"`
	Counters   *stampCounters   `json:"direct_measurement"`
	FollowUp   *stampFollowUp   `json:"follow_up_telemetry"`
}

// stampLocation has null for what the reflector left zero.
type stampLocation struct {
	Source          *string `json:"source"`
	SourcePort      *uint16 `json:"source_port"`
	Destination     *string `json:"destination"`
	DestinationPort *uint16 `json:"destination_port"`
	SourceMAC       *string `json:"source_mac"`
}

type stampTimestamps struct {
	SyncSourceIn  string `json:"sync_source_in"`
	TimestampIn   string `json:"timestamp_in"`
	SyncSourceOut string `json:"sync_source_out"`
	TimestampOut  string `json:"timestamp_out"`
}

type stampCounters struct {
	SenderTx    uint32 `json:"sender_tx"`
	ReflectorRx uint32 `json:"reflector_rx"`
	ReflectorTx uint32 `json:"reflector_tx"`
}

type stampFollowUp struct {
	ReflectorSeq uint32  `json:"reflector_seq"`
	SentAt       *string `json:"sent_at"`
	Method       string  `json:"method"`
}

// stampSummary returns the record of s, or nil without STAMP.
//
//declscope:shared // summary calls it
func stampSummary(s *sender.STAMPSummary, loc *time.Location) *stampRecord {
	if s == nil {
		return nil
	}
	r := &stampRecord{
		Authenticated: s.Authenticated, SSIDNotReturned: s.SSIDNotReturned, TLVs: []stampTLVRecord{}, LocationChanges: s.LocationChanges,
		ReplyDSCPRefused: s.ReplyDSCPRefused, ReplyDSCPRemarked: s.ReplyDSCPRemarked, ReplyCE: s.ReplyCE,
		stampValues: newSTAMPValues(s.Location, s.Timestamps, s.DirectMeasurement, s.FollowUp, loc),
	}
	for _, t := range s.TLVs {
		r.TLVs = append(r.TLVs, stampTLVRecord{
			TLV: t.Type.String(), Answered: t.Answered, NotUnderstood: t.NotUnderstood,
			Malformed: t.Malformed, NotVerified: t.NotVerified, Missing: t.Missing,
		})
	}
	return r
}

// stampReply returns the record of r, or nil when the test sent no TLVs.
//
//declscope:shared // packet calls it
func stampReply(r *sender.STAMPReply, loc *time.Location) *stampReplyRecord {
	if r == nil {
		return nil
	}
	rec := &stampReplyRecord{
		TLVs:        make(map[string]string, len(r.TLVs)),
		stampValues: newSTAMPValues(r.Location, r.Timestamps, r.DirectMeasurement, r.FollowUp, loc),
	}
	for _, t := range r.TLVs {
		rec.TLVs[t.Type.String()] = t.Status.String()
	}
	if r.ClassOfService != nil {
		refused := r.ClassOfService.RP != 0
		rec.ReplyDSCPRefused = &refused
	}
	return rec
}

func newSTAMPValues(l *wire.Location, i *wire.TimestampInfo, d *wire.DirectMeasurement, u *sender.STAMPFollowUp, loc *time.Location) stampValues {
	var v stampValues
	if l != nil {
		v.Location = &stampLocation{
			Source: address(l.Source), SourcePort: port(l.SourcePort),
			Destination: address(l.Destination), DestinationPort: port(l.DestinationPort),
		}
		if len(l.SourceMAC) > 0 {
			mac := net.HardwareAddr(l.SourceMAC).String()
			v.Location.SourceMAC = &mac
		}
	}
	if i != nil {
		v.Timestamps = &stampTimestamps{
			SyncSourceIn: i.SyncIn.String(), TimestampIn: i.MethodIn.String(),
			SyncSourceOut: i.SyncOut.String(), TimestampOut: i.MethodOut.String(),
		}
	}
	if d != nil {
		v.Counters = &stampCounters{SenderTx: d.SenderTx, ReflectorRx: d.ReflectorRx, ReflectorTx: d.ReflectorTx}
	}
	if u != nil {
		v.FollowUp = &stampFollowUp{ReflectorSeq: u.ReflectorSeq, Method: u.Method.String()}
		if !u.SentAt.IsZero() {
			at := stamp(u.SentAt, loc)
			v.FollowUp.SentAt = &at
		}
	}
	return v
}

func address(a netip.Addr) *string {
	if !a.IsValid() {
		return nil
	}
	s := a.String()
	return &s
}

func port(p uint16) *uint16 {
	if p == 0 {
		return nil
	}
	return &p
}
