package sender

import (
	"time"

	"github.com/Akkanbe/gotwamp/internal/stats"
	"github.com/Akkanbe/gotwamp/internal/twamp/errest"
	"github.com/Akkanbe/gotwamp/internal/twamp/ntptime"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// TimestampFormat is a format of the timestamps in the test packets (RFC
// 8186).
type TimestampFormat uint8

const (
	// TimestampUnknown is the format of a Summary recorded without one, and of
	// the reflector when there was no reply.
	TimestampUnknown TimestampFormat = iota
	// TimestampNTP is the NTP format.
	TimestampNTP
	// TimestampPTPv2 is the truncated PTPv2 format.
	TimestampPTPv2
	// TimestampMixed tells that replies came in both formats.
	TimestampMixed
)

// String returns the configuration name of f, or "unknown".
func (f TimestampFormat) String() string {
	switch f {
	case TimestampNTP:
		return "ntp"
	case TimestampPTPv2:
		return "ptpv2"
	case TimestampMixed:
		return "mixed"
	default:
		return "unknown"
	}
}

// Timestamps tells in which formats the timestamps of a run or window were on
// the wire. It says nothing about whether the clocks are synchronized, which
// the Error Estimates tell, nor how the timestamps were taken, which
// Summary.Timestamping does. Its zero value means unknown.
//
// The JSON keys are short for the reason that those of Negotiation are.
type Timestamps struct {
	// Sender is the format of T1 as sent.
	Sender TimestampFormat `json:"s"`
	// Reflector is the format of T2 and T3 in the accepted replies, by the Z
	// bit of their Error Estimate.
	Reflector TimestampFormat `json:"r"`
	// TAIOffset is TAI − UTC as the PTPv2 timestamps were written and read
	// with. It is valid only with TAIKnown.
	TAIOffset time.Duration `json:"o"`
	// TAIKnown is set when PTPv2 timestamps were in use and the TAI offset
	// was known. Without it their one-way delays are invalid (SPEC §8.7).
	TAIKnown bool `json:"k"`
}

// windowFormat converts the timestamps of the packets of one window. The TAI
// offset is taken once for all of them: T1 is read back with the offset it
// was written with, so that a change in between, at a leap second or when a
// time daemon sets it, cannot disturb an RTT.
//
//declscope:shared // every window of a run has one
type windowFormat struct {
	// sent is the format of T1. The receiver uses its TAI offset for the
	// PTPv2 timestamps of the reflector too.
	//
	//declscope:private
	sent wire.TimeFormat
	//declscope:private
	taiKnown bool
	// ntp and ptpv2 record the formats of the accepted replies. The receiver
	// alone uses them.
	//
	//declscope:private
	ntp, ptpv2 bool
}

// newWindowFormat returns the conversion for a window that sends PTPv2 or NTP
// timestamps. tai reports the TAI offset; nil means unknown, for which PTPv2
// timestamps are written with the offset 0.
//
//declscope:shared // the run makes one for each window
func newWindowFormat(ptpv2 bool, tai func() (time.Duration, bool)) windowFormat {
	f := windowFormat{sent: wire.TimeFormat{PTPv2: ptpv2}}
	if tai != nil {
		if offset, known := tai(); known {
			f.sent.TAIOffset, f.taiKnown = offset, true
		}
	}
	return f
}

// estimate returns the Error Estimate for a T1 with the error maxErr.
//
//declscope:shared // the transmitter writes it beside T1
func (f *windowFormat) estimate(maxErr time.Duration, synced bool) errest.Estimate {
	if f.sent.PTPv2 {
		return errest.ComputePTPv2(maxErr, synced, f.taiKnown)
	}
	return errest.Compute(maxErr, synced)
}

// unknownEstimate is estimate without a clock state.
//
//declscope:shared // the transmitter writes it beside T1
func (f *windowFormat) unknownEstimate() errest.Estimate {
	if f.sent.PTPv2 {
		return errest.UnknownPTPv2
	}
	return errest.Unknown
}

// read sets T1, T2, T3 and the clock states of rec from the reply p, received
// at rec.T4. Each Error Estimate tells the format of its own timestamps,
// whatever was asked for. A format that is inconsistent leaves them
// unusable (SPEC §7.6).
//
//declscope:shared // the receiver reads every reply with it
func (f *windowFormat) read(p *wire.ReflectorPacket, rec *stats.PacketRecord) {
	format := func(e errest.Estimate) wire.TimeFormat {
		return wire.TimeFormat{PTPv2: e.PTP(), TAIOffset: f.sent.TAIOffset}
	}
	var ok1, ok2, ok3 bool
	rec.T1, ok1 = format(p.SenderErrorEstimate).Decode(p.SenderTimestamp, rec.T4)
	rec.T2, ok2 = format(p.ErrorEstimate).Decode(p.ReceiveTimestamp, rec.T4)
	rec.T3, ok3 = format(p.ErrorEstimate).Decode(p.Timestamp, rec.T4)

	rec.SenderClock = f.clockStatus(p.SenderErrorEstimate)
	rec.ReflectorClock = f.clockStatus(p.ErrorEstimate)
	rec.SenderClock.UnsupportedFormat = !ok1 || p.SenderErrorEstimate.PTP() != f.sent.PTPv2
	rec.ReflectorClock.UnsupportedFormat = !ok2 || !ok3
}

// reflectorTime converts another timestamp of a reply with the Error Estimate
// e, received at ref; false when it is not valid in its format.
//
//declscope:shared // stamp.go reads the Follow-Up Timestamp with it
func (f *windowFormat) reflectorTime(e errest.Estimate, ts ntptime.Timestamp, ref time.Time) (time.Time, bool) {
	return wire.TimeFormat{PTPv2: e.PTP(), TAIOffset: f.sent.TAIOffset}.Decode(ts, ref)
}

func (f *windowFormat) clockStatus(e errest.Estimate) stats.ClockStatus {
	return stats.ClockStatus{
		Synced:       e.Synchronized(),
		Error:        e.Duration(),
		ErrorUnknown: !e.Valid(),
		ScaleUnknown: e.PTP() && !f.taiKnown,
	}
}

// accepted records the format of an accepted reply with the Error Estimate e.
//
//declscope:shared // the receiver calls it
func (f *windowFormat) accepted(e errest.Estimate) {
	if e.PTP() {
		f.ptpv2 = true
	} else {
		f.ntp = true
	}
}

// timestamps returns what the summary of the window reports.
//
//declscope:shared // the run puts it into the summary
func (f *windowFormat) timestamps() Timestamps {
	t := Timestamps{Sender: TimestampNTP}
	if f.sent.PTPv2 {
		t.Sender = TimestampPTPv2
	}
	switch {
	case f.ntp && f.ptpv2:
		t.Reflector = TimestampMixed
	case f.ptpv2:
		t.Reflector = TimestampPTPv2
	case f.ntp:
		t.Reflector = TimestampNTP
	}
	if f.taiKnown && (f.sent.PTPv2 || f.ptpv2) {
		t.TAIOffset, t.TAIKnown = f.sent.TAIOffset, true
	}
	return t
}

// encode returns T1 as it goes on the wire.
//
//declscope:shared // the transmitter stamps every packet with it
func (f *windowFormat) encode(t1 time.Time) ntptime.Timestamp { return f.sent.Encode(t1) }
