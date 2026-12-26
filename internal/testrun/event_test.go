package testrun

import (
	"testing"
	"time"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/stats"
	"github.com/Akkanbe/gotwamp/internal/store"
	"github.com/Akkanbe/gotwamp/internal/twamp/errest"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

func TestRunSummaryInvalid(t *testing.T) {
	var s sender.Summary
	s.Invalid, s.Aborted = true, true
	if p := SummaryProto(s, "", "r", nil, nil, gotwampv1.SummaryKind_SUMMARY_KIND_RUN); !p.GetInvalid() || !p.GetAborted() {
		t.Errorf("SummaryProto dropped Invalid: %v", p)
	}
}

// TestRunSummaryCounters: the counters and flags of sender.Summary reach
// the RunSummary (B21).
func TestRunSummaryCounters(t *testing.T) {
	var s sender.Summary
	s.SID = wire.SID{1}
	s.NegativeOWD, s.InvalidRTT, s.TxMissing, s.TxInvalid, s.Unsupported = 1, 2, 3, 4, 5
	s.Malformed, s.AuthFailed, s.Late, s.Stray, s.ForeignSource = 6, 7, 8, 9, 10
	s.MaxClockErrorUnknown, s.TxTimestamps = true, true
	s.Jitter.IPDVForward = stats.Distribution{Count: 2, Max: 3 * time.Millisecond, P95: 2 * time.Millisecond}
	s.Jitter.IPDVReverse = stats.Distribution{Count: 2, Max: 5 * time.Millisecond, P95: 4 * time.Millisecond}
	p := SummaryProto(s, "", "r", nil, nil, gotwampv1.SummaryKind_SUMMARY_KIND_RUN)
	j := p.GetJitter()
	if len(p.GetSid()) != 16 || p.GetSid()[0] != 1 || p.GetNegativeOwd() != 1 || p.GetInvalidRtt() != 2 ||
		p.GetTxTimestampMissing() != 3 || p.GetTxTimestampInvalid() != 4 || p.GetUnsupportedTimestampFormat() != 5 ||
		!p.GetClock().GetMaxClockErrorUnknown() || !p.GetClock().GetTxTimestamps() || p.GetDscpReflected() != nil ||
		j.GetIpdvFwdMax().AsDuration() != 3*time.Millisecond || j.GetIpdvFwdP95().AsDuration() != 2*time.Millisecond ||
		j.GetIpdvRevMax().AsDuration() != 5*time.Millisecond || j.GetIpdvRevP95().AsDuration() != 4*time.Millisecond {
		t.Errorf("SummaryProto = %v", p)
	}
	if d := p.GetRepliesDiscarded(); d.GetMalformed() != 6 || d.GetAuth() != 7 || d.GetLate() != 8 || d.GetStray() != 9 || d.GetForeignSource() != 10 {
		t.Errorf("replies_discarded = %v", d)
	}
	// None is 0, not unknown.
	if p := SummaryProto(sender.Summary{}, "", "r", nil, nil, gotwampv1.SummaryKind_SUMMARY_KIND_RUN); p.RepliesDiscarded == nil {
		t.Error("a summary without discards does not say so")
	}
	if ev := ErrorEvent(store.RunError{Stage: "internal", Message: "panic"}); ev.GetError().GetStage() != gotwampv1.RunStage_RUN_STAGE_INTERNAL {
		t.Errorf("stage internal = %v", ev.GetError().GetStage())
	}
}

// TestPacketEvent: the delays of a reply reach its event only when they are
// usable, the reflected DSCP and ECN only when the reflector wrote them, and
// an error estimate only when it bounds the error.
func TestPacketEvent(t *testing.T) {
	t1 := time.Unix(1_800_000_000, 0)
	r := sender.PacketResult{TOS: 46<<2 | 1, T1FromKernel: true, SenderErrorEstimate: errest.New(true, false, 32, 2)}
	r.Record = stats.PacketRecord{
		SenderSeq: 3, ReflectorSeq: 4, SenderTTL: 254, ReplyTTL: 253, HasDSCPECN: true, DSCPECN: 34<<2 | 3,
		T1: t1, T2: t1.Add(1 * time.Millisecond), T3: t1.Add(3 * time.Millisecond), T4: t1.Add(7 * time.Millisecond),
	}
	r.Result.Reordered = true
	r.Result.Metrics = stats.Metrics{
		DelayUsable: true, OWDValid: true, RTT: 5 * time.Millisecond, RTTRaw: 7 * time.Millisecond, Forward: time.Millisecond,
		Reverse: 4 * time.Millisecond, ReflectorDelay: 2 * time.Millisecond, ClockOffset: -1500 * time.Microsecond,
	}
	p := PacketEvent(r).GetPacket()
	if p.GetSeq() != 3 || p.GetReflectorSeq() != 4 || p.GetSenderTtlAtReflector() != 254 || p.GetReflectorTtlReceived() != 253 ||
		!p.GetReordered() || !p.GetT1FromKernel() || !p.GetOwdValid() || p.GetDuplicate() {
		t.Errorf("packet = %v", p)
	}
	if !p.GetT1().AsTime().Equal(r.Record.T1) || !p.GetT2().AsTime().Equal(r.Record.T2) || !p.GetT3().AsTime().Equal(r.Record.T3) || !p.GetT4().AsTime().Equal(r.Record.T4) {
		t.Errorf("timestamps of %v", p)
	}
	if p.GetRtt().AsDuration() != 5*time.Millisecond || p.GetRttRaw().AsDuration() != 7*time.Millisecond || p.GetFwdDelay().AsDuration() != time.Millisecond ||
		p.GetRevDelay().AsDuration() != 4*time.Millisecond || p.GetReflectorDelay().AsDuration() != 2*time.Millisecond || p.GetClockOffsetHint().AsDuration() != -1500*time.Microsecond {
		t.Errorf("delays of %v", p)
	}
	if p.GetDscpReceived() != 46 || p.GetDscpReflected() != 34 || p.GetEcnReflected() != 3 {
		t.Errorf("DSCP received %d, reflected %d with ECN %d; want 46, 34 and 3", p.GetDscpReceived(), p.GetDscpReflected(), p.GetEcnReflected())
	}
	// Scale 32 counts whole seconds; a Multiplier of 0 is no estimate.
	if e := p.GetSenderErrest(); !e.GetSynchronized() || e.GetScale() != 32 || e.GetMultiplier() != 2 || e.GetError().AsDuration() != 2*time.Second {
		t.Errorf("sender error estimate = %v", e)
	}
	if e := p.GetReflectorErrest(); e.GetSynchronized() || e.GetError() != nil {
		t.Errorf("reflector error estimate = %v, want one without a bound", e)
	}

	r.TOS, r.Record.HasDSCPECN, r.Result.Metrics.DelayUsable = -1, false, false
	p = PacketEvent(r).GetPacket()
	if p.GetDscpReceived() != 0 || p.DscpReflected != nil || p.EcnReflected != nil || p.GetRtt() != nil || p.GetFwdDelay() != nil || p.GetClockOffsetHint() != nil {
		t.Errorf("without TOS, DSCP-ECN and usable delays: %v", p)
	}
}

// TestPacketEventKinds: duplicates say on which path they arose, and replies
// that belong to no outstanding packet have no event.
func TestPacketEventKinds(t *testing.T) {
	for kind, want := range map[stats.Kind]gotwampv1.DuplicateKind{
		stats.KindAccepted:   gotwampv1.DuplicateKind_DUPLICATE_KIND_UNSPECIFIED,
		stats.KindDupForward: gotwampv1.DuplicateKind_DUPLICATE_KIND_FORWARD,
		stats.KindDupReverse: gotwampv1.DuplicateKind_DUPLICATE_KIND_REVERSE,
	} {
		p := PacketEvent(sender.PacketResult{Result: stats.Result{Kind: kind}}).GetPacket()
		if p == nil || p.GetDuplicateKind() != want || p.GetDuplicate() != (kind != stats.KindAccepted) {
			t.Errorf("%v: %v, want duplicate kind %v", kind, p, want)
		}
	}
	for _, kind := range []stats.Kind{stats.KindLate, stats.KindStray} {
		if ev := PacketEvent(sender.PacketResult{Result: stats.Result{Kind: kind}}); ev != nil {
			t.Errorf("%v: %v, want no event", kind, ev)
		}
	}
}
