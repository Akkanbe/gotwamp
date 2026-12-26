//declscope:namespace light

package reflector_test

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/Akkanbe/gotwamp/internal/reflector"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
	"github.com/Akkanbe/gotwamp/internal/twamp/errest"
	"github.com/Akkanbe/gotwamp/internal/twamp/ntptime"
	"github.com/Akkanbe/gotwamp/internal/twamp/ptptime"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

const taiOffset = 37 * time.Second

// ptpSenderPacket is senderPacket with a PTPv2 timestamp.
//
//declscope:shared // shared by the Light and Full tests
func ptpSenderPacket(seq uint32, n int) []byte {
	b := senderPacket(seq, n)
	p := wire.SenderPacket{Seq: seq, Timestamp: ntptime.Timestamp(ptptime.New(0x11223344, 5)), ErrorEstimate: errest.New(true, true, 10, 210)}
	_ = p.PutHeader(b)
	return b
}

// TestLightTimestampFormat: one listener answers an NTP sender and a PTPv2
// sender each in the format of its own timestamps, or both in the configured
// one (CMP-24, RFC 8186 §2.3.1). The Z bit always tells the format written,
// and the Sender's timestamp and Error Estimate come back untouched.
func TestLightTimestampFormat(t *testing.T) {
	for _, tc := range []struct {
		name       string
		format     reflector.TimestampFormat
		ntp, ptpv2 bool // whether the replies to either sender are in PTPv2
	}{
		{"match_sender", reflector.TimestampMatchSender, false, true},
		{"ntp", reflector.TimestampNTP, false, false},
		{"ptpv2", reflector.TimestampPTPv2, true, true},
	} {
		for _, stamp := range []bool{false, true} {
			t.Run(tc.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					deps := reflector.Deps{
						Clock:     func() (bool, time.Duration) { return true, time.Millisecond },
						TAIOffset: func() (time.Duration, bool) { return taiOffset, true },
					}
					h := start(t, reflector.Config{TimestampFormat: tc.format, STAMP: stamp}, deps)
					for _, s := range []struct {
						in    []byte
						ptpv2 bool
					}{{senderPacket(1, 44), tc.ntp}, {ptpSenderPacket(2, 44), tc.ptpv2}} {
						t2 := time.Now()
						p, tx := h.reflect(0, s.in, senderA, tstamp.RxMeta{TTL: 64, TOS: -1})
						if want := errest.New(true, s.ptpv2, p.ErrorEstimate.Scale(), p.ErrorEstimate.Multiplier()); p.ErrorEstimate != want {
							t.Errorf("Error Estimate %v, want %v", p.ErrorEstimate, want)
						}
						f := wire.TimeFormat{PTPv2: s.ptpv2, TAIOffset: taiOffset}
						if p.ReceiveTimestamp != f.Encode(t2) || p.Timestamp != f.Encode(tx.at) {
							t.Errorf("T2 %x, T3 %x; want %x, %x", p.ReceiveTimestamp, p.Timestamp, f.Encode(t2), f.Encode(tx.at))
						}
						var sp wire.SenderPacket
						_ = sp.Decode(s.in)
						if p.SenderTimestamp != sp.Timestamp || p.SenderErrorEstimate != sp.ErrorEstimate {
							t.Errorf("echoed %x %v, want %x %v", p.SenderTimestamp, p.SenderErrorEstimate, sp.Timestamp, sp.ErrorEstimate)
						}
					}
				})
			})
		}
	}
	if err := (reflector.Config{TimestampFormat: 3}).WithDefaults().Validate(); err == nil {
		t.Error("unknown timestamp format accepted")
	}
}

// TestLightUnknownTAIOffset: PTPv2 replies are then in UTC and say that they
// are not synchronized, with an error that covers the offset (SPEC §8.7). NTP
// replies do not change, and the offset takes effect once it is known.
func TestLightUnknownTAIOffset(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		known := false
		h := start(t, reflector.Config{UserspaceError: 20 * time.Microsecond}, reflector.Deps{
			Clock:     func() (bool, time.Duration) { return true, time.Millisecond },
			TAIOffset: func() (time.Duration, bool) { return taiOffset, known },
		})
		check := func(offset time.Duration, wantPTPv2 errest.Estimate) {
			t.Helper()
			now := time.Now()
			p, _ := h.reflect(0, ptpSenderPacket(1, 41), senderA, tstamp.RxMeta{TTL: 64, TOS: -1})
			if want := (wire.TimeFormat{PTPv2: true, TAIOffset: offset}).Encode(now); p.ReceiveTimestamp != want || p.ErrorEstimate != wantPTPv2 {
				t.Errorf("T2 %x %v, want %x %v", p.ReceiveTimestamp, p.ErrorEstimate, want, wantPTPv2)
			}
			if p, _ = h.reflect(0, senderPacket(2, 41), senderA, tstamp.RxMeta{TTL: 64, TOS: -1}); p.ErrorEstimate != errest.Compute(1020*time.Microsecond, true) {
				t.Errorf("NTP reply: %v", p.ErrorEstimate)
			}
		}
		unknown := errest.ComputePTPv2(1020*time.Microsecond, true, false)
		if unknown.Synchronized() || unknown.Duration() < taiOffset {
			t.Errorf("Error Estimate without a TAI offset: %v", unknown)
		}
		check(0, unknown)
		known = true
		time.Sleep(time.Second) // the clock is read once a second
		check(taiOffset, errest.ComputePTPv2(1020*time.Microsecond, true, true))
	})
}
