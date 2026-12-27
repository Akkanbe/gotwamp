//declscope:namespace accumulator // the accumulator's working parts

package stats

import (
	"math"
	"math/bits"
	"slices"
	"time"
)

// Distribution summarizes one delay metric over a run or window (SPEC §7.5).
// When Count is zero every other field is zero and undefined.
type Distribution struct {
	// Count is the number of values observed.
	Count uint64
	// Samples is the number of values the percentiles were computed from.
	// It is less than Count when the series was decimated.
	Samples int
	// Min is the smallest value observed.
	Min time.Duration
	// Max is the largest value observed.
	Max time.Duration
	// Mean is the arithmetic mean of all values observed.
	Mean time.Duration
	// StdDev is the sample standard deviation of all values observed. It is
	// zero when Count is one.
	StdDev time.Duration
	// Median is the 50th percentile.
	Median time.Duration
	// P90 is the 90th percentile.
	P90 time.Duration
	// P95 is the 95th percentile.
	P95 time.Duration
	// P99 is the 99th percentile.
	P99 time.Duration
	// P999 is the 99.9th percentile.
	P999 time.Duration
}

// series accumulates one metric: exact moments and extremes over every value,
// and an equally spaced subset of at most limit values for the percentiles.
// When the subset fills, every other value is dropped and the stride doubles,
// so the kept values are those whose index is a multiple of stride.
type series struct {
	n       uint64
	mean    float64
	m2      float64
	min     time.Duration
	max     time.Duration
	samples []time.Duration
	limit   int
	stride  uint64
}

// newSeries returns an empty series keeping at most limit samples.
func newSeries(limit int) *series {
	return &series{limit: max(limit, 1), stride: 1}
}

// add observes one value.
func (s *series) add(d time.Duration) {
	i := s.n
	s.n++
	if i == 0 || d < s.min {
		s.min = d
	}
	if i == 0 || d > s.max {
		s.max = d
	}
	x := float64(d)
	delta := x - s.mean
	s.mean += delta / float64(s.n)
	s.m2 += delta * (x - s.mean)

	if i%s.stride != 0 {
		return
	}
	if len(s.samples) == s.limit {
		kept := s.samples[:0]
		for k := 0; k < len(s.samples); k += 2 {
			kept = append(kept, s.samples[k])
		}
		s.samples = kept
		s.stride *= 2
		if i%s.stride != 0 || len(s.samples) == s.limit {
			return
		}
	}
	s.samples = append(s.samples, d)
}

// clone returns a snapshot with room for up to extra new samples.
func (s *series) clone(extra int) *series {
	c := *s
	n := len(s.samples)
	c.samples = make([]time.Duration, n, n+min(extra, s.limit-n))
	copy(c.samples, s.samples)
	return &c
}

// distribution summarizes the values observed so far.
func (s *series) distribution() Distribution {
	return s.clone(0).finish()
}

// finish reorders the snapshot in place. Only snapshots may be consumed this
// way because decimation depends on the original observation order.
func (s *series) finish() Distribution {
	if s.n == 0 {
		return Distribution{}
	}
	d := Distribution{
		Count:   s.n,
		Samples: len(s.samples),
		Min:     s.min,
		Max:     s.max,
		Mean:    time.Duration(math.Round(s.mean)),
	}
	if s.n > 1 {
		d.StdDev = time.Duration(math.Round(math.Sqrt(s.m2 / float64(s.n-1))))
	}
	var q [5]time.Duration
	percentiles(q[:], s.samples, 0.50, 0.90, 0.95, 0.99, 0.999)
	d.Median, d.P90, d.P95, d.P99, d.P999 = q[0], q[1], q[2], q[3], q[4]
	return d
}

// sortedBelow is the number of values up to which percentiles sorts them all:
// measured, selecting five quantiles is faster from about 50 values on.
const sortedBelow = 32

// percentiles sets quantiles[i] to the ps[i]-quantile of values (0 ≤ p ≤ 1,
// ascending), by linear interpolation between the closest ranks (Hyndman and
// Fan type 7, the default of R, NumPy and Excel PERCENTILE.INC): with x the
// values in ascending order and h = (n − 1)·p, it is
// x[⌊h⌋] + (h − ⌊h⌋)·(x[⌊h⌋+1] − x[⌊h⌋]). The median of an even number of
// values is therefore the mean of the two middle ones. Without values all are
// zero. It reorders values.
func percentiles(quantiles, values []time.Duration, ps ...float64) {
	if len(values) == 0 {
		clear(quantiles)
		return
	}
	// Values that are in order already, as those of a constant delay are,
	// need no selection; finding out costs next to nothing for the others,
	// since it ends at the first pair that is out of order. A few values are
	// sorted faster than five quantiles are selected among them.
	sorted := slices.IsSorted(values)
	if !sorted && len(values) <= sortedBelow {
		slices.Sort(values)
		sorted = true
	}
	placed := 0 // no value from here on is smaller than one before
	for i, p := range ps {
		h := p * float64(len(values)-1)
		lo := int(math.Floor(h))
		if !sorted {
			selectNth(values[placed:], lo-placed)
			placed = lo
		}
		quantiles[i] = values[lo]
		if above := values[lo+1:]; len(above) > 0 {
			next := above[0]
			if !sorted {
				next = slices.Min(above)
			}
			quantiles[i] += time.Duration(math.Round((h - float64(lo)) * float64(next-values[lo])))
		}
	}
}

// selectNth reorders s so that s[n] is the value that sorting would put
// there, with no larger one before it and no smaller one behind it. It is
// quickselect: a run may keep millions of samples, and the goroutine that
// summarizes a window also receives the replies of the next one. The values
// come from the peer, so the number of partitions is bounded, and sorting what
// is left then bounds the time.
func selectNth(s []time.Duration, n int) {
	for budget := 2 * bits.Len(uint(len(s))); budget > 0 && len(s) > 16; budget-- {
		pivot := median3(s[0], s[len(s)/2], s[len(s)-1])
		// Afterwards s[:i] ≤ pivot, s[j+1:] ≥ pivot and what is between them
		// equals it.
		i, j := 0, len(s)-1
		for i <= j {
			for s[i] < pivot {
				i++
			}
			for s[j] > pivot {
				j--
			}
			if i <= j {
				s[i], s[j] = s[j], s[i]
				i++
				j--
			}
		}
		switch {
		case n <= j:
			s = s[:j+1]
		case n >= i:
			s, n = s[i:], n-i
		default:
			return
		}
	}
	slices.Sort(s)
}

func median3(a, b, c time.Duration) time.Duration {
	return max(min(a, b), min(max(a, b), c))
}

// shift returns d with every location statistic reduced by base. It turns
// the RTT distribution into PDV, rtt − min(rtt) (RFC 5481 §4.2); the spread
// is unchanged.
func (d Distribution) shift(base time.Duration) Distribution {
	if d.Count == 0 {
		return d
	}
	d.Min -= base
	d.Max -= base
	d.Mean -= base
	d.Median -= base
	d.P90 -= base
	d.P95 -= base
	d.P99 -= base
	d.P999 -= base
	return d
}
