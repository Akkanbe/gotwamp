package sender

import (
	"bytes"
	"math"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/twamp/deviate"
	"github.com/Akkanbe/gotwamp/internal/twamp/ntptime"
)

func TestSendScheduleFixed(t *testing.T) {
	s := newSendSchedule(100*time.Millisecond, nil)
	for i := range 1000 {
		if got, want := s.next(), time.Duration(i)*100*time.Millisecond; got != want {
			t.Fatalf("packet %d at %v, want %v", i, got, want)
		}
	}
}

// TestSendScheduleExponential checks the send times against the sum of the
// deviates in the RFC 4656 format: rounding each to a nanosecond would have
// drifted from it by now.
func TestSendScheduleExponential(t *testing.T) {
	const n, mean = 100_000, 100 * time.Millisecond
	source := func() *deviate.Source {
		src, err := deviate.New(bytes.NewReader([]byte("0123456789abcdef")))
		if err != nil {
			t.Fatal(err)
		}
		return src
	}
	s, src := newSendSchedule(mean, source()), source()
	var sum ntptime.Timestamp
	var last time.Duration
	for i := range n {
		sum += src.Next(ntptime.FromDuration(mean))
		got := s.next()
		if got != sum.Duration() || got < last {
			t.Fatalf("packet %d at %v after %v, want %v", i, got, last, sum.Duration())
		}
		last = got
	}
	// The sum of n deviates has a standard deviation of √n means.
	if off := math.Abs(float64(last)/float64(mean) - n); off > 4*math.Sqrt(n) {
		t.Errorf("%d packets took %v, %.0f means off", n, last, off)
	}
}

func TestMaxInFlight(t *testing.T) {
	cfg := Config{Timeout: 2 * time.Second, Interval: 5 * time.Millisecond}
	if got := maxInFlight(cfg); got != 464 {
		t.Errorf("fixed: %d, want 464", got)
	}
	cfg.Poisson = true
	if got := maxInFlight(cfg); got != 624 {
		t.Errorf("exponential: %d, want 624", got)
	}
}
