// Package ptptime converts between time.Time and the truncated PTPv2
// timestamp format that RFC 8186 allows in TWAMP-Test packets (RFC 8186
// §2.3, RFC 8877 §4.3).
//
// A Timestamp holds seconds since 1970-01-01 00:00:00 TAI in its high 32 bits
// and the nanoseconds of the second, 0 to 999,999,999, in its low 32 bits.
// It counts TAI, not UTC, so both directions need the TAI offset (TAI − UTC,
// 37 s since 2017), which the caller supplies. The seconds field wraps on
// 7 February 2106, so decoding needs a reference time to pick the era.
package ptptime

import (
	"math"
	"time"
)

const nanosPerSecond = 1_000_000_000

// Timestamp is a 64-bit truncated PTPv2 timestamp: 32 bits of seconds and 32
// bits of nanoseconds. Encode it with encoding/binary in network byte order.
type Timestamp uint64

// New builds a Timestamp from its seconds and nanoseconds fields.
func New(sec, nsec uint32) Timestamp {
	return Timestamp(uint64(sec)<<32 | uint64(nsec))
}

// FromTime converts t, a time on the UTC scale of time.Time, with the TAI
// offset taiOffset. The seconds field is taken modulo 2^32.
func FromTime(t time.Time, taiOffset time.Duration) Timestamp {
	t = t.Add(taiOffset)
	sec := uint32(t.Unix() & math.MaxUint32)       // mod 2^32
	nsec := uint32(t.Nanosecond() & math.MaxInt32) // always below 1e9
	return New(sec, nsec)
}

// seconds returns the seconds field.
func (t Timestamp) seconds() uint32 { return uint32(t >> 32) }

// nanoseconds returns the nanoseconds field as received, which is 1e9 or more
// in a Timestamp that is not Valid.
func (t Timestamp) nanoseconds() uint32 { return uint32(t & math.MaxUint32) }

// Valid reports whether the nanoseconds field is below 1e9, as RFC 8877 §4.3
// requires. Most NTP timestamps read as PTPv2 are not valid.
func (t Timestamp) Valid() bool { return t.nanoseconds() < nanosPerSecond }

// Time converts t to a time.Time in UTC, given the TAI offset. The era is
// chosen so that the result lies within [ref-2^31 s, ref+2^31 s); pass the
// local receive time as ref. The result of a Timestamp that is not Valid
// means nothing.
func (t Timestamp) Time(ref time.Time, taiOffset time.Duration) time.Time {
	refSec := ref.Add(taiOffset).Unix()
	delta := int64(t.seconds() - uint32(refSec&math.MaxUint32))
	if delta >= 1<<31 {
		delta -= 1 << 32
	}
	return time.Unix(refSec+delta, int64(t.nanoseconds())).Add(-taiOffset).UTC()
}
