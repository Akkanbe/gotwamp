package testrun

import (
	"testing"
	"time"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/stats"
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
	if ev := ErrorEvent("internal", "panic", 0); ev.GetError().GetStage() != gotwampv1.RunStage_RUN_STAGE_INTERNAL {
		t.Errorf("stage internal = %v", ev.GetError().GetStage())
	}
}
