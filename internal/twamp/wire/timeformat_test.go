package wire

import (
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/twamp/ntptime"
)

func TestTimeFormat(t *testing.T) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 123456789, time.UTC)
	ntp, ptp := TimeFormat{TAIOffset: 37 * time.Second}, TimeFormat{PTPv2: true, TAIOffset: 37 * time.Second}

	if got := ntp.Encode(at); got != ntptime.FromTime(at) {
		t.Errorf("NTP: %#x, want that of ntptime, whatever the TAI offset", uint64(got))
	}
	// 1767225637 s and 123456789 ns.
	if got := ptp.Encode(at); got != 0x6955B925_075BCD15 {
		t.Errorf("PTPv2: %#x", uint64(got))
	}
	for _, f := range []TimeFormat{ntp, ptp} {
		if got, ok := f.Decode(f.Encode(at), at.Add(time.Second)); !ok || !got.Equal(at) {
			t.Errorf("%+v: round trip = %v, %v", f, got, ok)
		}
	}
	if _, ok := ptp.Decode(ntptime.New(1767225637, 1_000_000_000), at); ok {
		t.Error("a PTPv2 timestamp with 1e9 ns decodes")
	}
	if _, ok := ntp.Decode(ntptime.New(1767225637, 0xFFFFFFFF), at); !ok {
		t.Error("every NTP timestamp must decode")
	}
}
