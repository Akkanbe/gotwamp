//declscope:namespace run

package sender

import (
	"context"
	"encoding/binary"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Akkanbe/gotwamp/internal/twamp/errest"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

const testTAI = 37 * time.Second

// TestTimestampFormats runs a sender of either format against a reflector of
// either format over a link of known delays: T1 goes out in the format asked
// for, the replies are read by their own Z bits, and the delays are exact and
// the same whatever the formats are.
func TestTimestampFormats(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		send, reply            bool // PTPv2
		taiKnown               bool
		wantSender, wantReply  TimestampFormat
		wantOWDValid, wantInfo bool
	}{
		{"ntp", false, false, true, TimestampNTP, TimestampNTP, true, false},
		{"ptpv2", true, true, true, TimestampPTPv2, TimestampPTPv2, true, true},
		{"ptpv2 to an ntp reflector", true, false, true, TimestampPTPv2, TimestampNTP, true, true},
		{"ntp to a ptpv2 reflector", false, true, true, TimestampNTP, TimestampPTPv2, true, true},
		{"ptpv2 without a TAI offset", true, true, false, TimestampPTPv2, TimestampPTPv2, false, false},
		{"ntp to a ptpv2 reflector without a TAI offset", false, true, false, TimestampNTP, TimestampPTPv2, false, false},
		{"ntp without a TAI offset", false, false, false, TimestampNTP, TimestampNTP, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newLink()
				l.replyFormat = wire.TimeFormat{PTPv2: tc.reply, TAIOffset: testTAI}
				l.reflectorEst = errest.New(true, tc.reply, 10, 210)
				cfg := testConfig(4)
				cfg.PTPv2Timestamps = tc.send
				t0 := time.Now()
				sum, rec, err := startRun(t.Context(), t, cfg, l,
					WithClock(func() (bool, time.Duration) { return true, time.Millisecond }),
					WithTAIOffset(func() (time.Duration, bool) { return testTAI, tc.taiKnown }))
				if err != nil {
					t.Fatal(err)
				}
				sent := l.sentPackets()[0].pkt
				written := wire.TimeFormat{PTPv2: tc.send}
				if tc.taiKnown {
					written.TAIOffset = testTAI
				}
				if sent.Timestamp != written.Encode(t0) || sent.ErrorEstimate.PTP() != tc.send ||
					sent.ErrorEstimate.Synchronized() != (tc.taiKnown || !tc.send) {
					t.Errorf("sent T1 %x, %v", sent.Timestamp, sent.ErrorEstimate)
				}
				want := Timestamps{Sender: tc.wantSender, Reflector: tc.wantReply}
				if tc.wantInfo {
					want.TAIOffset, want.TAIKnown = testTAI, true
				}
				if sum.Timestamps != want {
					t.Errorf("timestamps %+v, want %+v", sum.Timestamps, want)
				}
				if sum.Received != 4 || sum.Unsupported != 0 || sum.RTT.Count != 4 || sum.RTT.Min != 10*time.Millisecond ||
					sum.RTT.Max != 10*time.Millisecond || sum.OWDValid != tc.wantOWDValid {
					t.Errorf("summary %+v", sum.Summary)
				}
				for _, p := range rec.packets {
					if m := p.Result.Metrics; m.OWDValid != tc.wantOWDValid || tc.wantOWDValid && (m.Forward != 5*time.Millisecond || m.Reverse != 5*time.Millisecond) {
						t.Errorf("metrics %+v", m)
					}
				}
			})
		})
	}
}

// TestInconsistentTimestampFormat: a reply whose format indicators
// contradict its timestamps is received, but gives no delays (SPEC §7.6).
func TestInconsistentTimestampFormat(t *testing.T) {
	const (
		senderEstimate = 36 // the offset of the echoed Error Estimate
		zBit           = 0x40
	)
	for _, tc := range []struct {
		name  string
		send  bool
		setup func(l *link)
	}{
		{"Z=1 with an NTP fraction", false, func(l *link) {
			l.reflectorEst = errest.New(true, true, 10, 210)
			l.behave = func(uint32) behavior { return behavior{fwd: 500 * time.Millisecond, rev: time.Millisecond} } // T2 about .5 s: 2^31 as nanoseconds
		}},
		{"echoed Z set", false, func(l *link) { l.tamper = func(b []byte) { b[senderEstimate] |= zBit } }},
		{"echoed Z cleared", true, func(l *link) { l.tamper = func(b []byte) { b[senderEstimate] &^= zBit } }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newLink()
				tc.setup(l)
				cfg := testConfig(1)
				cfg.PTPv2Timestamps = tc.send
				sum, rec, err := startRun(t.Context(), t, cfg, l,
					WithClock(func() (bool, time.Duration) { return true, time.Millisecond }),
					WithTAIOffset(func() (time.Duration, bool) { return testTAI, true }))
				if err != nil {
					t.Fatal(err)
				}
				if sum.Received != 1 || sum.Lost != 0 || sum.Unsupported != 1 || sum.RTT.Count != 0 || sum.Forward.Count != 0 || sum.OWDValid {
					t.Errorf("summary %+v", sum.Summary)
				}
				if m := rec.packets[0].Result.Metrics; m.DelayUsable || m.OWDValid {
					t.Errorf("metrics %+v", m)
				}
			})
		})
	}
}

// TestTAIOffsetPerWindow: a TAI offset that changes during a continuous
// session, as at a leap second, takes effect with the next window; no RTT
// notices. Replies in both formats make the format of a window mixed.
func TestTAIOffsetPerWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLink()
		l.reflectorEst = errest.New(true, true, 10, 210)
		l.replyFormat = wire.TimeFormat{PTPv2: true, TAIOffset: testTAI}
		start := time.Now()
		l.tamper = func(b []byte) { // the replies to every other packet are in NTP
			if b[3]%2 == 1 {
				var p wire.ReflectorPacket
				_ = p.Decode(b)
				t2, _ := l.replyFormat.Decode(p.ReceiveTimestamp, start)
				t3, _ := l.replyFormat.Decode(p.Timestamp, start)
				binary.BigEndian.PutUint64(b[4:], uint64(wire.TimeFormat{}.Encode(t3)))
				binary.BigEndian.PutUint16(b[12:], uint16(errest.New(true, false, 10, 210)))
				binary.BigEndian.PutUint64(b[16:], uint64(wire.TimeFormat{}.Encode(t2)))
			}
		}
		cfg := testConfig(0)
		cfg.PTPv2Timestamps = true
		cfg.Window = time.Second
		calls := 0
		ctx, cancel := context.WithTimeout(t.Context(), 1950*time.Millisecond)
		defer cancel()
		_, rec, err := startRun(ctx, t, cfg, l, WithTAIOffset(func() (time.Duration, bool) {
			calls++
			return testTAI + time.Duration(calls-1)*time.Second, true
		}))
		if err != nil && ctx.Err() == nil {
			t.Fatal(err)
		}
		if len(rec.summaries) != 2 {
			t.Fatalf("%d windows", len(rec.summaries))
		}
		for i, sum := range rec.summaries {
			want := Timestamps{Sender: TimestampPTPv2, Reflector: TimestampMixed, TAIOffset: testTAI + time.Duration(i)*time.Second, TAIKnown: true}
			if sum.Timestamps != want {
				t.Errorf("window %d: %+v, want %+v", i, sum.Timestamps, want)
			}
			if sum.InvalidRTT != 0 || sum.RTT.Count == 0 || sum.RTT.Min != 10*time.Millisecond || sum.RTT.Max != 10*time.Millisecond {
				t.Errorf("window %d: RTT %+v, %d invalid", i, sum.RTT, sum.InvalidRTT)
			}
		}
	})
}

func TestTimestampFormatNames(t *testing.T) {
	for f, want := range map[TimestampFormat]string{TimestampUnknown: "unknown", TimestampNTP: "ntp", TimestampPTPv2: "ptpv2", TimestampMixed: "mixed", 9: "unknown"} {
		if got := f.String(); got != want {
			t.Errorf("%d: %q, want %q", f, got, want)
		}
	}
}
