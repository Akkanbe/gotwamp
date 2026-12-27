//declscope:namespace light

package reflector

import (
	"net/netip"
	"testing"
	"time"
)

func addr(i int) netip.Addr {
	return netip.AddrFrom4([4]byte{10, byte(i >> 16), byte(i >> 8), byte(i)})
}

// TestRateLimiterFullTable checks that a table full of busy sources refuses
// new ones without scanning the table for each of them, and that it admits
// them again once a sweep can free refilled buckets.
func TestRateLimiterFullTable(t *testing.T) {
	r := newRateLimiter(1)
	now := time.Unix(1000, 0)
	for i := range maxBuckets {
		if !r.allow(addr(i), "", now) {
			t.Fatalf("source %d refused while the table had room", i)
		}
	}
	// Every bucket is empty now. The first new source sweeps and is refused.
	if r.allow(netip.MustParseAddr("192.0.2.1"), "", now) {
		t.Fatal("new source admitted into a full table of busy sources")
	}
	swept := r.lastSweep
	// Within the interval no further sweep runs.
	later := now.Add(fullSweepInterval / 2)
	if r.allow(netip.MustParseAddr("192.0.2.2"), "", later) || r.lastSweep != swept {
		t.Fatal("a second sweep ran within fullSweepInterval")
	}
	// Known sources still get their refilled tokens meanwhile.
	if !r.allow(addr(7), "", now.Add(fullSweepInterval)) {
		t.Error("known source refused after refilling")
	}
	// After the interval the buckets are full again and a sweep frees them.
	if !r.allow(netip.MustParseAddr("192.0.2.3"), "", now.Add(2*fullSweepInterval)) {
		t.Error("new source refused after the buckets refilled")
	}
	if len(r.buckets) > maxBuckets {
		t.Errorf("table grew to %d", len(r.buckets))
	}
}

func BenchmarkRateLimiterFullTable(b *testing.B) {
	r := newRateLimiter(1)
	now := time.Unix(1000, 0)
	for i := range maxBuckets {
		r.allow(addr(i), "", now)
	}
	b.ResetTimer()
	for i := range b.N {
		r.allow(netip.AddrFrom4([4]byte{172, byte(i >> 16), byte(i >> 8), byte(i)}), "", now)
	}
}

// TestRateLimiterClockStep: receive times are wall-clock times. After a step
// backwards a source gets tokens again at its rate, without waiting for the
// clock to reach the time before the step.
func TestRateLimiterClockStep(t *testing.T) {
	r := newRateLimiter(1)
	src := netip.MustParseAddr("192.0.2.1")
	now := time.Unix(100000, 0)
	if !r.allow(src, "", now) {
		t.Fatal("first packet refused")
	}
	stepped := now.Add(-time.Hour)
	if r.allow(src, "", stepped) {
		t.Error("the step itself gave a token")
	}
	if !r.allow(src, "", stepped.Add(time.Second)) {
		t.Error("no token a second after the step")
	}
}

// TestRateLimiterReorderedTimes: two listeners read the packets of one source
// with receive times that go back and forth, by as much as one of them is
// behind. Such a step back is no clock step: it must not let the time
// between the two give tokens again and again.
func TestRateLimiterReorderedTimes(t *testing.T) {
	r := newRateLimiter(100)
	src := netip.MustParseAddr("192.0.2.1")
	now := time.Unix(100000, 0)
	for i := range 100 {
		if !r.allow(src, "", now) {
			t.Fatalf("packet %d of the burst refused", i)
		}
	}
	// 2000 packets within 100 ms, every other one read 50 ms late.
	allowed := 0
	for i := range 1000 {
		at := now.Add(time.Duration(i) * 100 * time.Microsecond)
		for _, late := range []time.Duration{0, 50 * time.Millisecond} {
			if r.allow(src, "", at.Add(-late)) {
				allowed++
			}
		}
	}
	if allowed > 10 {
		t.Errorf("%d packets allowed in 100 ms at 100 pps, want at most 10", allowed)
	}
	// The bucket goes on at its rate.
	if !r.allow(src, "", now.Add(time.Second)) {
		t.Error("no token a second later")
	}
}

// TestRateLimiterSweepAfterClockStep: the sources seen before a clock step back
// make room in a full table as soon as their buckets are full, not when the
// clock reaches the time before the step.
func TestRateLimiterSweepAfterClockStep(t *testing.T) {
	r := newRateLimiter(1)
	now := time.Unix(100000, 0)
	for i := range maxBuckets {
		r.allow(addr(i), "", now)
	}
	stepped := now.Add(-time.Hour)
	r.allow(netip.MustParseAddr("192.0.2.1"), "", stepped) // sweeps, and learns of the step
	if !r.allow(netip.MustParseAddr("192.0.2.1"), "", stepped.Add(2*fullSweepInterval)) {
		t.Error("a new source is refused two seconds after the step")
	}
}
