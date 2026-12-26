//go:build soak && linux

package soak

import (
	"fmt"
	"math"
	"math/bits"
	"strconv"
	"testing"
	"time"
)

// Buckets of errorHistogram: 32 per power of two, so that a quantile is at
// most 1/32 above the true value.
const (
	subBits    = 5
	subBuckets = 1 << subBits
	numBuckets = (64 - subBits + 1) * subBuckets
)

// errorHistogram counts absolute errors in constant memory, whatever the
// length of the run.
//
//declscope:shared // the interval meter fills them, the samples hold one
type errorHistogram struct {
	count uint64
	max   time.Duration
	//declscope:private
	sum float64 // nanoseconds
	//declscope:private
	buckets [numBuckets]uint64
}

//declscope:shared // the interval meter calls it
func (h *errorHistogram) add(d time.Duration) {
	h.buckets[bucketOf(uint64(d))]++
	h.count++
	h.sum += float64(d)
	h.max = max(h.max, d)
}

//declscope:shared // the interval meter calls it
func (h *errorHistogram) merge(o *errorHistogram) {
	for i, n := range o.buckets {
		h.buckets[i] += n
	}
	h.count += o.count
	h.sum += o.sum
	h.max = max(h.max, o.max)
}

//declscope:shared // the interval meter calls it
func (h *errorHistogram) mean() time.Duration {
	if h.count == 0 {
		return 0
	}
	return time.Duration(h.sum / float64(h.count))
}

// quantile returns the upper end of the bucket holding quantile q.
//
//declscope:shared // the interval meter and the sample log report it
func (h *errorHistogram) quantile(q float64) time.Duration {
	rank := uint64(math.Ceil(q * float64(h.count)))
	var seen uint64
	for i, n := range h.buckets {
		if seen += n; n > 0 && seen >= rank {
			return min(time.Duration(bucketEnd(i)), h.max)
		}
	}
	return 0
}

func (h *errorHistogram) String() string {
	r := func(d time.Duration) time.Duration { return d.Round(100 * time.Nanosecond) }
	return fmt.Sprintf("mean %v, p50 %v, p99 %v, max %v over %d intervals",
		r(h.mean()), r(h.quantile(0.5)), r(h.quantile(0.99)), r(h.max), h.count)
}

// errorColumns name the values of csv.
//
//declscope:shared // the sample file has the same columns
var errorColumns = []string{"intervals", "interval_error_mean_us", "interval_error_p50_us", "interval_error_p99_us", "interval_error_max_us"}

//declscope:shared // the sample file has the same columns
func (h *errorHistogram) csv() []string {
	us := func(d time.Duration) string { return strconv.FormatFloat(float64(d)/1e3, 'f', 1, 64) }
	return []string{strconv.FormatUint(h.count, 10), us(h.mean()), us(h.quantile(0.5)), us(h.quantile(0.99)), us(h.max)}
}

func bucketOf(v uint64) int {
	if v < subBuckets {
		return int(v)
	}
	shift := bits.Len64(v) - 1 - subBits
	return (shift+1)*subBuckets + int(v>>shift)&(subBuckets-1)
}

// bucketEnd returns the largest value of bucket i.
func bucketEnd(i int) uint64 {
	if i < subBuckets {
		return uint64(i)
	}
	shift := i/subBuckets - 1
	return uint64(subBuckets+i%subBuckets+1)<<shift - 1
}

func TestErrorHistogram(t *testing.T) {
	for _, v := range []uint64{0, 1, 31, 32, 33, 63, 64, 1000, 999_999, 1 << 40, math.MaxInt64} {
		i := bucketOf(v)
		if end := bucketEnd(i); end < v || float64(end-v) > float64(v)/subBuckets {
			t.Errorf("%d is in bucket %d, which ends at %d", v, i, end)
		}
		if i > 0 && bucketEnd(i-1) >= v {
			t.Errorf("%d is also within bucket %d", v, i-1)
		}
	}
	var h errorHistogram
	if h.quantile(0.99) != 0 || h.mean() != 0 {
		t.Error("an empty histogram has values")
	}
	for i := 1; i <= 1000; i++ {
		h.add(time.Duration(i) * time.Microsecond)
	}
	for q, want := range map[float64]time.Duration{0.5: 500 * time.Microsecond, 0.99: 990 * time.Microsecond, 1: time.Millisecond} {
		if got := h.quantile(q); got < want || got > want+want/subBuckets {
			t.Errorf("quantile %v is %v, want %v", q, got, want)
		}
	}
}
