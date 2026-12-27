package sender

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// This file is the sender's side of STAMP beyond the base packet (SPEC §6.7):
// the authenticated base packets, and what the replies say about the SSID and
// about the TLVs of RFC 8972.

// ErrSSIDNotReturned ends a run with Config.StopOnZeroSSID.
var ErrSSIDNotReturned = errors.New("sender: the reflector returned SSID 0: it does not support the SSID of RFC 8972")

// stampBase returns the length of the STAMP base packets of cfg.
//
//declscope:shared // the packet is built, sent and read behind it
func stampBase(cfg Config) int {
	if cfg.STAMPAuthenticated {
		return wire.STAMPAuthBaseSize
	}
	return wire.STAMPBaseSize
}

// replySSID returns the SSID of a reply to a packet of cfg.
//
//declscope:shared // the receiver tells the sessions apart with it
func replySSID(cfg Config, b []byte) uint16 {
	if cfg.STAMPAuthenticated {
		return wire.STAMPAuthSSID(b)
	}
	return wire.STAMPSSID(b)
}

// STAMPReply is what one reply says about the TLVs of its packet. A pointer
// is nil unless the reflector answered that TLV.
type STAMPReply struct {
	// TLVs are those of the test packet in its order: Config.STAMPTLVs, the
	// HMAC TLV and the padding.
	TLVs           []STAMPTLVStatus
	Location       *wire.Location
	Timestamps     *wire.TimestampInfo
	ClassOfService *wire.ClassOfService
	// DirectMeasurement holds the counters of both ends.
	DirectMeasurement *wire.DirectMeasurement
	// FollowUp is also nil when the reflector had nothing to report.
	FollowUp *STAMPFollowUp
}

// STAMPTLVStatus is what became of one TLV.
type STAMPTLVStatus struct {
	Type   wire.TLVType
	Status wire.TLVStatus
}

// STAMPFollowUp is the content of a Follow-Up Telemetry TLV.
type STAMPFollowUp struct {
	// ReflectorSeq is the Reflector Sequence Number of the last reply before
	// the one that carries the TLV.
	ReflectorSeq uint32
	// SentAt is when that reply was sent; zero when it could not be
	// converted.
	SentAt time.Time
	Method wire.TimestampMethod
}

// STAMPSummary is what the accepted replies of a run or window said about
// STAMP.
type STAMPSummary struct {
	// Authenticated is the authenticated mode of STAMP.
	Authenticated bool
	// TLVs are those of the test packets in their order: Config.STAMPTLVs,
	// the HMAC TLV and the padding.
	TLVs []STAMPTLVCount
	// SSIDNotReturned counts the replies with SSID 0 to packets with another:
	// a reflector that does not support it (RFC 8972 §3).
	SSIDNotReturned uint64
	// Location is that of the last reply that had one, and LocationChanges
	// counts how often it differed from the one before.
	Location        *wire.Location
	LocationChanges uint64
	// Timestamps are those of the last reply that had them.
	Timestamps *wire.TimestampInfo
	// ReplyDSCPRefused counts the replies whose reflector did not use the
	// DSCP asked for (RP is not 0), and ReplyDSCPRemarked those whose
	// reflector did and that arrived with another.
	ReplyDSCPRefused, ReplyDSCPRemarked uint64
	// ReplyCE counts the replies whose reflector used the DSCP asked for and
	// that arrived marked Congestion Experienced: "the Session-Sender will
	// save the DSCP and ECN values for analysis of the CoS in the reverse
	// direction" (RFC 8972 §4.4).
	ReplyCE uint64
	// DirectMeasurement and FollowUp are those of the last reply that had
	// them.
	DirectMeasurement *wire.DirectMeasurement
	FollowUp          *STAMPFollowUp
}

// STAMPTLVCount counts the accepted replies by what became of one TLV.
type STAMPTLVCount struct {
	Type                                                     wire.TLVType
	Answered, NotUnderstood, Malformed, NotVerified, Missing uint64
}

// checkSTAMPTLVs validates Config.STAMPTLVs.
//
//declscope:shared // normalize checks the configuration with it
func checkSTAMPTLVs(r wire.TLVRequest) error {
	for i, typ := range r.Types {
		if !slices.Contains(wire.RequestTLVs, typ) {
			return fmt.Errorf("sender: no request with the stamp tlv %v", typ)
		}
		if slices.Contains(r.Types[:i], typ) {
			return fmt.Errorf("sender: stamp tlv %v is listed twice", typ)
		}
	}
	if r.ReplyDSCP > 63 {
		return fmt.Errorf("sender: stamp reply dscp %d out of range 0-63", r.ReplyDSCP)
	}
	return nil
}

// stampTLVs is the state of a run that sends TLVs. The transmitter uses
// counter and transmitted, the receiver the rest.
//
//declscope:shared // a run has one
type stampTLVs struct {
	// sent is a copy of the TLVs of the packets, for their types and lengths.
	//
	//declscope:private
	sent []byte
	// counter is the Direct Measurement TLV of the packet, or nil, and
	// transmitted the packets sent so far.
	//
	//declscope:private
	counter     wire.TLV
	transmitted uint32
}

// newSTAMPTLVs returns the state for packets that hold the TLVs b, or nil when
// there are none. The padding is one of them, so that every TLV of a reply is
// validated (RFC 8972 §4).
//
//declscope:shared // runSession makes it from the packet
func newSTAMPTLVs(b []byte) *stampTLVs {
	if len(b) == 0 {
		return nil
	}
	s := &stampTLVs{sent: bytes.Clone(b)}
	for t, rest := wire.NextTLV(b); t != nil; t, rest = wire.NextTLV(rest) {
		if t.Type() == wire.TLVDirectMeasurement {
			s.counter = t
		}
	}
	return s
}

// count writes the number of packets transmitted, the one about to go
// included, into the packet: the in-profile packets of RFC 8972 §4.5 are the
// test packets of the run.
//
//declscope:shared // the transmitter calls it for every packet
func (s *stampTLVs) count() {
	if s != nil && s.counter != nil {
		s.counter.PutDirectMeasurement(wire.DirectMeasurement{SenderTx: s.transmitted + 1})
	}
}

// read reads b, the TLVs of the reply whose base packet is p, received at t4.
// auth verifies them where the test packets have an HMAC TLV.
//
//declscope:shared // the receiver calls it for every reply
func (s *stampTLVs) read(b []byte, auth *wire.STAMPAuth, p *wire.ReflectorPacket, f *windowFormat, t4 time.Time) *STAMPReply {
	r := &STAMPReply{TLVs: make([]STAMPTLVStatus, 0, len(wire.RequestTLVs)+2)}
	wire.ReadTLVs(s.sent, b, auth, p.Seq, func(typ wire.TLVType, status wire.TLVStatus, t wire.TLV) {
		r.TLVs = append(r.TLVs, STAMPTLVStatus{typ, status})
		if status != wire.TLVAnswered {
			return
		}
		switch typ {
		case wire.TLVLocation:
			r.Location = new(t.Location())
		case wire.TLVTimestampInformation:
			r.Timestamps = new(t.TimestampInfo())
		case wire.TLVClassOfService:
			r.ClassOfService = new(t.ClassOfService())
		case wire.TLVDirectMeasurement:
			r.DirectMeasurement = new(t.DirectMeasurement())
		case wire.TLVFollowUpTelemetry:
			// "it MUST zero the Sequence Number and Follow-Up Timestamp
			// fields" when it has nothing (RFC 8972 §4.7).
			if u := t.FollowUp(); u.Timestamp != 0 {
				r.FollowUp = &STAMPFollowUp{ReflectorSeq: u.Seq, Method: u.Method}
				if at, ok := f.reflectorTime(p.ErrorEstimate, u.Timestamp, t4); ok {
					r.FollowUp.SentAt = at
				}
			}
		}
	})
	return r
}

// newSTAMPSummary returns the summary of a window of cfg without a reply, or
// nil when it does not send STAMP packets.
//
//declscope:shared // every window starts with one
func newSTAMPSummary(cfg Config) *STAMPSummary {
	if !cfg.STAMP {
		return nil
	}
	s := &STAMPSummary{Authenticated: cfg.STAMPAuthenticated}
	for _, typ := range cfg.STAMPTLVs.Types {
		s.TLVs = append(s.TLVs, STAMPTLVCount{Type: typ})
	}
	if cfg.STAMPTLVs.HMAC {
		s.TLVs = append(s.TLVs, STAMPTLVCount{Type: wire.TLVHMAC})
	}
	if cfg.Padding > 0 {
		s.TLVs = append(s.TLVs, STAMPTLVCount{Type: wire.TLVExtraPadding})
	}
	return s
}

// add counts an accepted reply, which arrived with the TOS octet tos, -1 when
// it is not known. r is nil when the packets have no TLVs.
//
//declscope:shared // the receiver calls it for the accepted replies
func (s *STAMPSummary) add(r *STAMPReply, wantDSCP uint8, tos int) {
	if r == nil {
		return
	}
	for i, t := range r.TLVs {
		c := &s.TLVs[i]
		switch t.Status {
		case wire.TLVAnswered:
			c.Answered++
		case wire.TLVNotUnderstood:
			c.NotUnderstood++
		case wire.TLVRejected:
			c.Malformed++
		case wire.TLVNotVerified:
			c.NotVerified++
		default:
			c.Missing++
		}
	}
	if r.Location != nil {
		if s.Location != nil && !sameLocation(*s.Location, *r.Location) {
			s.LocationChanges++
		}
		s.Location = r.Location
	}
	if r.Timestamps != nil {
		s.Timestamps = r.Timestamps
	}
	if c := r.ClassOfService; c != nil {
		switch {
		case c.RP != 0:
			s.ReplyDSCPRefused++
		case tos >= 0 && tos>>2 != int(wantDSCP):
			s.ReplyDSCPRemarked++
		}
		if c.RP == 0 && tos >= 0 && tos&3 == 3 {
			s.ReplyCE++
		}
	}
	if r.DirectMeasurement != nil {
		s.DirectMeasurement = r.DirectMeasurement
	}
	if r.FollowUp != nil {
		s.FollowUp = r.FollowUp
	}
}

func sameLocation(a, b wire.Location) bool {
	return a.Destination == b.Destination && a.DestinationPort == b.DestinationPort &&
		a.Source == b.Source && a.SourcePort == b.SourcePort && bytes.Equal(a.SourceMAC, b.SourceMAC)
}
