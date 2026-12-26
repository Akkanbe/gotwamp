package ptptime

import (
	"testing"
	"time"
)

// tai is TAI − UTC since 2017-01-01.
const tai = 37 * time.Second

func utc(year int, month time.Month, day, hour, minute, sec, nsec int) time.Time {
	return time.Date(year, month, day, hour, minute, sec, nsec, time.UTC)
}

// TestVectors pins both directions. The seconds are Unix seconds plus the
// TAI offset, computed by hand.
func TestVectors(t *testing.T) {
	cases := []struct {
		name string
		at   time.Time
		tai  time.Duration
		sec  uint32
		nsec uint32
	}{
		// 1970-01-01 00:00:00 TAI itself, for a TAI offset of 0.
		{"epoch", utc(1970, 1, 1, 0, 0, 0, 0), 0, 0, 0},
		{"TAI offset", utc(1970, 1, 1, 0, 0, 0, 0), tai, 37, 0},
		{"2026", utc(2026, 1, 1, 0, 0, 0, 123456789), tai, 1767225637, 123456789},
		{"UTC scale", utc(2026, 1, 1, 0, 0, 0, 1), 0, 1767225600, 1},
		{"last nanosecond", utc(2026, 1, 1, 0, 0, 0, 999999999), tai, 1767225637, 999999999},
		// 2^32 s after the epoch is 2106-02-07T06:28:16; TAI gets there 37 s
		// earlier than UTC.
		{"end of era 0", utc(2106, 2, 7, 6, 27, 38, 999999999), tai, 0xFFFFFFFF, 999999999},
		{"start of era 1", utc(2106, 2, 7, 6, 27, 39, 0), tai, 0, 0},
		{"NTP era rollover means nothing here", utc(2036, 2, 7, 6, 28, 16, 0), tai, 2085978533, 0},
		{"before the epoch", utc(1969, 12, 31, 23, 59, 59, 0), 0, 0xFFFFFFFF, 0},
	}
	for _, tc := range cases {
		got := FromTime(tc.at, tc.tai)
		if want := New(tc.sec, tc.nsec); got != want {
			t.Errorf("%s: FromTime = %d.%09d, want %d.%09d", tc.name, got.seconds(), got.nanoseconds(), tc.sec, tc.nsec)
		}
		if !got.Valid() {
			t.Errorf("%s: not valid", tc.name)
		}
		if back := got.Time(tc.at.Add(3*time.Second), tc.tai); !back.Equal(tc.at) {
			t.Errorf("%s: Time = %v, want %v", tc.name, back, tc.at)
		}
	}
}

// TestEraFromReference: decoding stays continuous across the 2106 wrap,
// whichever side of it the reference is on.
func TestEraFromReference(t *testing.T) {
	wrap := utc(2106, 2, 7, 6, 28, 16, 0).Add(-tai)
	for _, at := range []time.Time{wrap.Add(-time.Nanosecond), wrap, wrap.Add(time.Second)} {
		for _, ref := range []time.Time{wrap.Add(-time.Hour), wrap.Add(time.Hour)} {
			if got := FromTime(at, tai).Time(ref, tai); !got.Equal(at) {
				t.Errorf("decoding %v near %v = %v", at, ref, got)
			}
		}
	}
	// The window is [ref - 2^31 s, ref + 2^31 s).
	ref := utc(2026, 1, 1, 0, 0, 0, 0)
	const half = time.Duration(1<<31) * time.Second
	if got := FromTime(ref.Add(-half), tai).Time(ref, tai); !got.Equal(ref.Add(-half)) {
		t.Errorf("lower edge = %v", got)
	}
	if got := FromTime(ref.Add(half), tai).Time(ref, tai); !got.Equal(ref.Add(-half)) {
		t.Errorf("upper edge = %v, want the lower one", got)
	}
}

// TestLeapSecond walks through the insertion of the leap second at the end of
// 2016: CLOCK_REALTIME repeats 23:59:59 and the TAI offset goes from 36 to
// 37 s, so that PTPv2 timestamps advance by one second each time.
func TestLeapSecond(t *testing.T) {
	last := utc(2016, 12, 31, 23, 59, 59, 500_000_000)
	steps := []struct {
		at  time.Time
		tai time.Duration
	}{
		{last.Add(-time.Second), 36 * time.Second},
		{last, 36 * time.Second},
		{last, 37 * time.Second}, // the leap second, 23:59:60
		{last.Add(time.Second), 37 * time.Second},
	}
	const first = uint32(1483228798 + 36)
	for i, s := range steps {
		ts := FromTime(s.at, s.tai)
		if want := New(first+uint32(i), 500_000_000); ts != want {
			t.Errorf("step %d: %d.%09d, want %d", i, ts.seconds(), ts.nanoseconds(), want.seconds())
		}
		if got := ts.Time(s.at, s.tai); !got.Equal(s.at) {
			t.Errorf("step %d decodes to %v, want %v", i, got, s.at)
		}
	}
	// A removed second: the offset goes down as CLOCK_REALTIME jumps ahead.
	if a, b := FromTime(last.Add(-time.Second), tai), FromTime(last.Add(time.Second), tai-time.Second); b.seconds()-a.seconds() != 1 {
		t.Errorf("removed second: %d then %d", a.seconds(), b.seconds())
	}
}

func TestValid(t *testing.T) {
	cases := []struct {
		nsec uint32
		want bool
	}{{0, true}, {999_999_999, true}, {1_000_000_000, false}, {0xFFFFFFFF, false}}
	for _, tc := range cases {
		if got := New(1767225637, tc.nsec).Valid(); got != tc.want {
			t.Errorf("%d ns: Valid = %v, want %v", tc.nsec, got, tc.want)
		}
	}
}

// FuzzTime: decoding never panics and stays within the window, and a valid
// timestamp survives the round trip.
func FuzzTime(f *testing.F) {
	f.Add(uint64(0), int64(0), int64(0))
	f.Add(uint64(New(1767225637, 123456789)), int64(1767225600), int64(37))
	f.Add(uint64(New(0, 999_999_999)), int64(4294967295), int64(37))
	f.Add(^uint64(0), int64(-1), int64(-1))
	f.Fuzz(func(t *testing.T, raw uint64, refSec, taiSec int64) {
		ts := Timestamp(raw)
		// Any year that time.Time can hold with room for the window.
		ref := time.Unix(refSec%(1<<38), 0)
		offset := time.Duration(taiSec%256) * time.Second
		got := ts.Time(ref, offset)
		if d := got.Unix() - ref.Unix(); d < -1<<31 || d >= 1<<31+4 {
			t.Fatalf("Time is %d s from the reference", d)
		}
		if ts.Valid() && FromTime(got, offset) != ts {
			t.Fatalf("round trip of %#x gave %#x", raw, uint64(FromTime(got, offset)))
		}
	})
}
