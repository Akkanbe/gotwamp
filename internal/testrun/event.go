package testrun

import (
	"math"
	"net/netip"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/stats"
	"github.com/Akkanbe/gotwamp/internal/store"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
	"github.com/Akkanbe/gotwamp/internal/twamp/errest"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// PacketEvent converts a reply into a TestEvent. Strays and late replies,
// which belong to no outstanding packet, yield nil.
func PacketEvent(r sender.PacketResult) *gotwampv1.TestEvent {
	var kind gotwampv1.DuplicateKind
	switch r.Result.Kind {
	case stats.KindAccepted:
	case stats.KindDupForward:
		kind = gotwampv1.DuplicateKind_DUPLICATE_KIND_FORWARD
	case stats.KindDupReverse:
		kind = gotwampv1.DuplicateKind_DUPLICATE_KIND_REVERSE
	default:
		return nil
	}
	rec, m := r.Record, r.Result.Metrics
	pr := &gotwampv1.PacketResult{
		Seq:                  rec.SenderSeq,
		ReflectorSeq:         rec.ReflectorSeq,
		T1:                   timestamppb.New(rec.T1),
		T2:                   timestamppb.New(rec.T2),
		T3:                   timestamppb.New(rec.T3),
		T4:                   timestamppb.New(rec.T4),
		OwdValid:             m.OWDValid,
		SenderTtlAtReflector: uint32(rec.SenderTTL),
		ReflectorTtlReceived: uint32(rec.ReplyTTL),
		Duplicate:            kind != gotwampv1.DuplicateKind_DUPLICATE_KIND_UNSPECIFIED,
		DuplicateKind:        kind,
		Reordered:            r.Result.Reordered,
		SenderErrest:         protoErrest(r.SenderErrorEstimate),
		ReflectorErrest:      protoErrest(r.ReflectorErrorEstimate),
		T1FromKernel:         r.T1FromKernel,
	}
	if r.TOS >= 0 {
		pr.DscpReceived = uint32(r.TOS >> 2)    //nolint:gosec // G115: TOS is 0-255
		pr.EcnReceived = ptr(uint32(r.TOS & 3)) //nolint:gosec // G115: 0-3
	}
	if m.DelayUsable {
		pr.Rtt = durationpb.New(m.RTT)
		pr.RttRaw = durationpb.New(m.RTTRaw)
		pr.FwdDelay = durationpb.New(m.Forward)
		pr.RevDelay = durationpb.New(m.Reverse)
		pr.ReflectorDelay = durationpb.New(m.ReflectorDelay)
		pr.ClockOffsetHint = durationpb.New(m.ClockOffset)
	}
	if rec.HasDSCPECN {
		dscp, ecn := uint32(rec.DSCPECN>>2), uint32(rec.DSCPECN&3)
		pr.DscpReflected, pr.EcnReflected = &dscp, &ecn
	}
	pr.Stamp = stampReplyProto(r.STAMP)
	return &gotwampv1.TestEvent{Event: &gotwampv1.TestEvent_Packet{Packet: pr}}
}

func protoErrest(e errest.Estimate) *gotwampv1.ErrorEstimate {
	pe := &gotwampv1.ErrorEstimate{
		Synchronized: e.Synchronized(),
		PtpFormat:    e.PTP(),
		Scale:        uint32(e.Scale()),
		Multiplier:   uint32(e.Multiplier()),
	}
	if e.Valid() {
		pe.Error = durationpb.New(e.Duration())
	}
	return pe
}

// discardsProto converts what arrived at the sender and was not measured.
func discardsProto(s sender.Summary) *gotwampv1.RepliesDiscarded {
	return &gotwampv1.RepliesDiscarded{Malformed: s.Malformed, Auth: s.AuthFailed, Late: s.Late, Stray: s.Stray, ForeignSource: s.ForeignSource}
}

// SummaryProto converts the summary of a run or window. session is empty for
// an ad-hoc test; sid is nil for Light.
func SummaryProto(s sender.Summary, session, runID string, spec *gotwampv1.TestSpec, sid []byte, kind gotwampv1.SummaryKind) *gotwampv1.RunSummary {
	p := summaryFields(s, session, runID, spec, sid, kind)
	p.Quality, p.Thresholds = verdictProto(s, spec)
	return p
}

// summaryFields converts the measurements before the caller judges them.
//
//declscope:shared // a comparison judges each row with its baseline
func summaryFields(s sender.Summary, session, runID string, spec *gotwampv1.TestSpec, sid []byte, kind gotwampv1.SummaryKind) *gotwampv1.RunSummary {
	j := s.Jitter
	if sid == nil && s.SID != (wire.SID{}) {
		sid = s.SID[:]
	}
	var dscp *gotwampv1.DscpReflected
	if d := s.DSCPReflected; d.Count > 0 {
		dscp = &gotwampv1.DscpReflected{Count: d.Count, Mode: uint32(d.Mode), Remarked: d.Remarked, Ce: d.CE}
	}
	return &gotwampv1.RunSummary{
		Session:          session,
		RunId:            runID,
		Spec:             spec,
		Sid:              sid,
		Local:            Endpoint(s.Local),
		Remote:           remoteEndpoint(s.Remote, spec),
		StartedAt:        timestamppb.New(s.StartedAt),
		EndedAt:          timestamppb.New(s.EndedAt),
		Sent:             clamp32(s.Sent),
		Received:         clamp32(s.Received),
		Lost:             clamp32(s.Lost),
		LossRatio:        s.LossRatio,
		SendErrors:       clamp32(s.SendErrors),
		NotSentTooLarge:  clamp32(s.NotSentTooLarge),
		NotSentMtu:       u32(s.NotSentMTU),
		RepliesDiscarded: discardsProto(s),
		DupForward:       clamp32(s.DupForward),
		DupReverse:       clamp32(s.DupReverse),
		Reordered:        clamp32(s.Reordered),
		ReorderedReverse: clamp32(s.ReorderedReverse),
		LostForwardEst:   clamp63(s.LostForward),
		LostReverseEst:   clamp63(s.LostReverse),
		LossSplitValid:   s.LossSplitValid,
		Rtt:              delayStats(s.RTT),
		FwdDelay:         delayStats(s.Forward),
		RevDelay:         delayStats(s.Reverse),
		ReflectorDelay:   delayStats(s.ReflectorDelay),
		OwdValid:         s.OWDValid,
		Jitter: &gotwampv1.JitterStats{
			IpdvRttMean:   optDuration(j.IPDVRTT.Count, j.IPDVRTT.Mean),
			IpdvRttMax:    optDuration(j.IPDVRTT.Count, j.IPDVRTT.Max),
			IpdvRttP95:    optDuration(j.IPDVRTT.Count, j.IPDVRTT.P95),
			IpdvFwdMean:   optDuration(j.IPDVForward.Count, j.IPDVForward.Mean),
			IpdvFwdMax:    optDuration(j.IPDVForward.Count, j.IPDVForward.Max),
			IpdvFwdP95:    optDuration(j.IPDVForward.Count, j.IPDVForward.P95),
			IpdvRevMean:   optDuration(j.IPDVReverse.Count, j.IPDVReverse.Mean),
			IpdvRevMax:    optDuration(j.IPDVReverse.Count, j.IPDVReverse.Max),
			IpdvRevP95:    optDuration(j.IPDVReverse.Count, j.IPDVReverse.P95),
			PdvRttP95:     optDuration(j.PDV.Count, j.PDV.P95),
			PdvRttP99:     optDuration(j.PDV.Count, j.PDV.P99),
			PdvRttP999:    optDuration(j.PDV.Count, j.PDV.P999),
			JitterRfc3550: optDuration(max(s.RTT.Count, 1)-1, j.RFC3550), // n replies have n − 1 differences
			RttStddev:     optDuration(s.RTT.Count, s.RTT.StdDev),
			JitterP95P50:  optDuration(s.RTT.Count, j.P95P50),
		},
		Hops: hopStats(s.ForwardHops, s.ReverseHops),
		Clock: &gotwampv1.ClockInfo{
			SenderSynced:     s.SenderSynced,
			ReflectorSynced:  s.ReflectorSynced,
			MaxClockError:    durationpb.New(s.MaxClockError),
			TimestampingMode: TimestampingProto(s.Timestamping),
			// A Multiplier of 0 makes the sum no bound (SPEC §8.4).
			MaxClockErrorUnknown: s.MaxClockErrorUnknown,
			TxTimestamps:         s.TxTimestamps,
		},
		Aborted:                    s.Aborted,
		Invalid:                    s.Invalid,
		Kind:                       kind,
		NegativeOwd:                s.NegativeOWD,
		InvalidRtt:                 s.InvalidRTT,
		TxTimestampMissing:         s.TxMissing,
		TxTimestampInvalid:         s.TxInvalid,
		DscpReflected:              dscp,
		Stamp:                      stampSummaryProto(s.STAMP),
		UnsupportedTimestampFormat: s.Unsupported,
		ReflectedMismatch:          s.ReflectedMismatch,
		Negotiation:                negotiationProto(s.Negotiation),
		Timestamps:                 timestampInfoProto(s.Timestamps),
	}
}

// delayStats converts a distribution; statistics of an empty one are unset.
func delayStats(d stats.Distribution) *gotwampv1.DelayStats {
	if d.Count == 0 {
		return &gotwampv1.DelayStats{}
	}
	return &gotwampv1.DelayStats{
		Min:     durationpb.New(d.Min),
		Mean:    durationpb.New(d.Mean),
		Median:  durationpb.New(d.Median),
		Max:     durationpb.New(d.Max),
		P95:     durationpb.New(d.P95),
		P99:     durationpb.New(d.P99),
		Stddev:  durationpb.New(d.StdDev),
		Samples: clamp32(d.Count),
	}
}

func optDuration(n uint64, d time.Duration) *durationpb.Duration {
	if n == 0 {
		return nil
	}
	return durationpb.New(d)
}

//declscope:shared // the quality reports sample counts too
func clamp32(v uint64) uint32 { return uint32(min(v, math.MaxUint32)) }

// LostEvent converts a lost packet into a TestEvent.
func LostEvent(l sender.LostPacket) *gotwampv1.TestEvent {
	return &gotwampv1.TestEvent{Event: &gotwampv1.TestEvent_Lost{Lost: &gotwampv1.PacketLost{Seq: l.Seq, T1: timestamppb.New(l.T1)}}}
}

// ErrorEvent converts a run failure.
func ErrorEvent(e store.RunError) *gotwampv1.TestEvent {
	return &gotwampv1.TestEvent{Event: &gotwampv1.TestEvent_Error{Error: &gotwampv1.RunError{
		Stage:   gotwampv1.RunStage(gotwampv1.RunStage_value["RUN_STAGE_"+strings.ToUpper(e.Stage)]),
		Message: e.Message,
		Accept:  u32(e.Accept),
		Reason:  reasonProto(e.Reason),
	}}}
}

// TimestampingProto converts a socket's timestamping mode.
func TimestampingProto(m tstamp.Mode) gotwampv1.TimestampingMode {
	switch m {
	case tstamp.ModeKernel:
		return gotwampv1.TimestampingMode_TIMESTAMPING_MODE_KERNEL
	case tstamp.ModeUserspace:
		return gotwampv1.TimestampingMode_TIMESTAMPING_MODE_USERSPACE
	case tstamp.ModeHardware:
		return gotwampv1.TimestampingMode_TIMESTAMPING_MODE_HARDWARE
	default:
		return gotwampv1.TimestampingMode_TIMESTAMPING_MODE_UNSPECIFIED
	}
}

func clamp63(v uint64) int64 { return int64(min(v, math.MaxInt64)) }

// hopStats converts the hop counts; those of a direction without any are unset.
func hopStats(forward, reverse stats.Hops) *gotwampv1.HopStats {
	hop := func(v int) *uint32 { return ptr(uint32(min(max(v, 0), 255))) } //nolint:gosec // G115: clamped to 0-255
	h := &gotwampv1.HopStats{}
	if forward.Count > 0 {
		h.FwdMin, h.FwdMax, h.Fwd = hop(forward.Min), hop(forward.Max), hop(forward.Mode)
	}
	if reverse.Count > 0 {
		h.RevMin, h.RevMax, h.Rev = hop(reverse.Min), hop(reverse.Max), hop(reverse.Mode)
	}
	return h
}

// Endpoint converts an address and UDP port.
func Endpoint(ap netip.AddrPort) *gotwampv1.Endpoint {
	return &gotwampv1.Endpoint{Address: ap.Addr().String(), Port: uint32(ap.Port())}
}

// remoteEndpoint is the reflector of a test of the resolved spec, with the
// TWAMP-Control port of its Server.
//
//declscope:shared // the started event has it too
func remoteEndpoint(ap netip.AddrPort, spec *gotwampv1.TestSpec) *gotwampv1.Endpoint {
	e := Endpoint(ap)
	if spec.GetMode() == gotwampv1.Mode_MODE_FULL {
		e.ControlPort = spec.GetControlPort()
	}
	return e
}
