package wire

import (
	"time"

	"github.com/Akkanbe/gotwamp/internal/twamp/ntptime"
	"github.com/Akkanbe/gotwamp/internal/twamp/ptptime"
)

// TimeFormat is the format of the timestamps of a TWAMP-Test packet, which
// the Z bit of the Error Estimate beside them names (RFC 8186 §2.3). The zero
// value is the NTP format.
//
// Both formats take 64 bits at the same offsets. The packets of this package
// hold them as ntptime.Timestamp, the type of the NTP format: beside an Error
// Estimate whose Z bit is set, its 64 bits are a PTPv2 timestamp, which only
// Decode reads correctly.
type TimeFormat struct {
	// PTPv2 selects the truncated PTPv2 format.
	PTPv2 bool
	// TAIOffset is TAI − UTC, which PTPv2 timestamps include. The NTP format
	// does not use it.
	TAIOffset time.Duration
}

// Encode returns the 64 bits of t in format f, to be written as any
// timestamp.
func (f TimeFormat) Encode(t time.Time) ntptime.Timestamp {
	if f.PTPv2 {
		return ntptime.Timestamp(ptptime.FromTime(t, f.TAIOffset))
	}
	return ntptime.FromTime(t)
}

// Decode converts the 64 bits ts of format f to a time near ref, the local
// receive time. It reports false for a PTPv2 timestamp whose nanoseconds
// field is out of range: the indicator or the timestamp is wrong, and the
// time means nothing.
func (f TimeFormat) Decode(ts ntptime.Timestamp, ref time.Time) (time.Time, bool) {
	if f.PTPv2 {
		p := ptptime.Timestamp(ts)
		return p.Time(ref, f.TAIOffset), p.Valid()
	}
	return ts.Time(ref), true
}
