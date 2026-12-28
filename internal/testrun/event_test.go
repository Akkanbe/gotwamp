package testrun

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/export/jsonl"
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

// TestRunSummaryControlPort: the remote end of a Full test has the port of the
// Server, and that of a Light one, which has none, 0.
func TestRunSummaryControlPort(t *testing.T) {
	s := sender.Summary{Remote: netip.MustParseAddrPort("192.0.2.10:50000")}
	for mode, want := range map[gotwampv1.Mode]uint32{gotwampv1.Mode_MODE_FULL: 8620, gotwampv1.Mode_MODE_LIGHT: 0} {
		spec := &gotwampv1.TestSpec{Mode: mode, ControlPort: 8620}
		p := SummaryProto(s, "", "r", spec, nil, gotwampv1.SummaryKind_SUMMARY_KIND_RUN)
		if p.GetRemote().GetControlPort() != want || p.GetRemote().GetPort() != 50000 || p.GetLocal().GetControlPort() != 0 {
			t.Errorf("%v: local %v, remote %v, want control port %d", mode, p.GetLocal(), p.GetRemote(), want)
		}
	}
}

// TestRunSummaryCounters: the counters and flags of sender.Summary reach
// the RunSummary (B21).
func TestRunSummaryCounters(t *testing.T) {
	var s sender.Summary
	s.SID = wire.SID{1}
	s.NegativeOWD, s.InvalidRTT, s.TxMissing, s.TxInvalid, s.Unsupported = 1, 2, 3, 4, 5
	s.Malformed, s.AuthFailed, s.Late, s.Stray, s.ForeignSource = 6, 7, 8, 9, 10
	s.NotSentTooLarge, s.NotSentMTU, s.SendErrors = 11, 1400, 12
	s.MaxClockErrorUnknown, s.TxTimestamps = true, true
	s.Jitter.IPDVForward = stats.Distribution{Count: 2, Max: 3 * time.Millisecond, P95: 2 * time.Millisecond}
	s.Jitter.IPDVReverse = stats.Distribution{Count: 2, Max: 5 * time.Millisecond, P95: 4 * time.Millisecond}
	p := SummaryProto(s, "", "r", nil, nil, gotwampv1.SummaryKind_SUMMARY_KIND_RUN)
	j := p.GetJitter()
	if len(p.GetSid()) != 16 || p.GetSid()[0] != 1 || p.GetNegativeOwd() != 1 || p.GetInvalidRtt() != 2 ||
		p.GetTxTimestampMissing() != 3 || p.GetTxTimestampInvalid() != 4 || p.GetNotSentTooLarge() != 11 || p.GetNotSentMtu() != 1400 || p.GetSendErrors() != 12 || p.GetUnsupportedTimestampFormat() != 5 ||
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
	// So are the hops: 0 with a count, and unset without one (SPEC §7.1).
	h := SummaryProto(sender.Summary{Summary: stats.Summary{ReverseHops: stats.Hops{Count: 3, Max: 2}}}, "", "r", nil, nil, gotwampv1.SummaryKind_SUMMARY_KIND_RUN).GetHops()
	if h.FwdMin != nil || h.FwdMax != nil || h.Fwd != nil || h.RevMin == nil || h.Rev == nil || h.GetRevMin() != 0 || h.GetRevMax() != 2 || h.GetRev() != 0 {
		t.Errorf("hops = %v", h)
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

// TestJitterAgreesWithJSONLines: a jitter metric that the JSON Lines record of
// a summary leaves null is absent from the JSON of the API, and the others
// have the same value, with no reply, one and two (SPEC §7.5).
func TestJitterAgreesWithJSONLines(t *testing.T) {
	for replies, defined := range [][]string{
		0: nil,
		1: {"jitter_p95_p50", "pdv_rtt_p95", "pdv_rtt_p99", "pdv_rtt_p999"},
		2: {
			"ipdv_fwd_max", "ipdv_fwd_mean", "ipdv_fwd_p95", "ipdv_rev_max", "ipdv_rev_mean", "ipdv_rev_p95",
			"ipdv_rtt_max", "ipdv_rtt_mean", "ipdv_rtt_p95", "jitter_p95_p50", "jitter_rfc3550", "pdv_rtt_p95", "pdv_rtt_p99", "pdv_rtt_p999",
		},
	} {
		t.Run(fmt.Sprintf("%d replies", replies), func(t *testing.T) {
			start := time.Unix(1_800_000_000, 0)
			acc := stats.NewAccumulator(stats.Config{Timeout: time.Second})
			for i := range replies {
				seq, t1 := uint32(i), start.Add(time.Duration(i)*time.Second)
				t2 := t1.Add(time.Duration(i+1) * 4 * time.Millisecond)
				acc.Sent(seq, t1)
				acc.Add(stats.PacketRecord{SenderSeq: seq, ReflectorSeq: seq, T1: t1, T2: t2, T3: t2, T4: t2.Add(4 * time.Millisecond)})
			}
			s := sender.Summary{Summary: acc.Summary()}

			path := filepath.Join(t.TempDir(), "results.jsonl")
			w, err := jsonl.Open(jsonl.Config{Path: path})
			if err != nil {
				t.Fatal(err)
			}
			w.Publish(store.Event{Kind: store.EventRunSummary, Session: &store.SessionInfo{Name: "a"}, Summary: &s})
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			line, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var record struct{ Jitter map[string]*float64 }
			if err := json.Unmarshal(line, &record); err != nil {
				t.Fatalf("%v in %s", err, line)
			}
			lines := map[string]float64{}
			for k, v := range record.Jitter {
				if v != nil {
					lines[k] = *v
				}
			}
			if got := slices.Sorted(maps.Keys(lines)); !slices.Equal(got, defined) {
				t.Errorf("JSON Lines has %v, want %v", got, defined)
			}

			b, err := protojson.MarshalOptions{UseProtoNames: true}.Marshal(SummaryProto(s, "a", "r", nil, nil, gotwampv1.SummaryKind_SUMMARY_KIND_RUN).GetJitter())
			if err != nil {
				t.Fatal(err)
			}
			var api map[string]string
			if err := json.Unmarshal(b, &api); err != nil {
				t.Fatalf("%v in %s", err, b)
			}
			delete(api, "rtt_stddev") // rtt.stddev in JSON Lines
			if got := slices.Sorted(maps.Keys(api)); !slices.Equal(got, defined) {
				t.Errorf("the API has %v, want %v", got, defined)
			}
			for k, v := range api {
				d, err := time.ParseDuration(v)
				if err != nil {
					t.Fatal(err)
				}
				if math.Abs(d.Seconds()-lines[k]) > 1e-12 {
					t.Errorf("%s: %v in the API, %v in JSON Lines", k, d.Seconds(), lines[k])
				}
			}
		})
	}
}
