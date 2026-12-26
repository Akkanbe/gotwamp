package sender

import (
	"math"
	"time"

	"github.com/Akkanbe/gotwamp/internal/twamp/deviate"
	"github.com/Akkanbe/gotwamp/internal/twamp/ntptime"
)

// sendSchedule gives the scheduled send times of a run one after the other
// (SPEC §6.5), as offsets from its start t0.
//
//declscope:shared // the run sends its packets by it
type sendSchedule struct {
	interval time.Duration
	// i is the index of the next packet of a fixed schedule.
	i uint64
	// deviates spaces the packets exponentially with a mean of interval;
	// nil keeps them interval apart.
	deviates *deviate.Source
	// sum adds up the deviates in the RFC 4656 format, which keeps the
	// rounding to nanoseconds from adding up.
	sum ntptime.Timestamp
}

// newSendSchedule returns the schedule of a run. Without deviates its
// packets leave interval apart; with them, as a Poisson stream whose mean
// distance is interval.
//
//declscope:shared // the run starts with one
func newSendSchedule(interval time.Duration, deviates *deviate.Source) *sendSchedule {
	return &sendSchedule{interval: interval, deviates: deviates}
}

// next returns the scheduled time of the next packet after t0. The first
// packet of a fixed schedule leaves at t0; that of an exponential one waits
// its first deviate (RFC 4656 §3.6).
//
//declscope:shared // the run asks for each packet
func (s *sendSchedule) next() time.Duration {
	if s.deviates == nil {
		at := time.Duration(s.i) * s.interval //nolint:gosec // G115: 292 years of packets
		s.i++
		return at
	}
	s.sum += s.deviates.Next(ntptime.FromDuration(s.interval))
	return s.sum.Duration()
}

// maxInFlight returns about how many packets of cfg may await their reply at
// once. An exponential schedule crowds more of them into a timeout than the
// n of its mean: the 8√n added is 8 standard deviations.
//
//declscope:shared // the run sizes the T1' tracker with it
func maxInFlight(cfg Config) int {
	n := int(min(cfg.Timeout/cfg.Interval, 1<<20))
	if cfg.Poisson {
		n += int(8 * math.Sqrt(float64(n)))
	}
	return n + 64
}
