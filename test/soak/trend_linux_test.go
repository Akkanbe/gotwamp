//go:build soak && linux

package soak

import (
	"slices"
	"testing"
	"time"
)

// maxTrendPoints bounds the pairs growthOf compares; longer series are
// thinned evenly.
const maxTrendPoints = 500

// point is one reading of a resource.
//
//declscope:shared // TestSoak turns its samples into series
type point struct {
	at    time.Duration
	value float64
}

// growthOf fits a line to a series and returns how far it rises, or falls,
// from the first reading to the last. The slope is the median of the slopes
// between all pairs of readings (Theil–Sen), so that a few outliers, such as
// an RSS peak during a garbage collection, do not make a trend.
//
//declscope:shared // TestSoak judges each resource by it
func growthOf(series []point) float64 {
	if step := (len(series) + maxTrendPoints - 1) / maxTrendPoints; step > 1 {
		var thin []point
		for i := (len(series) - 1) % step; i < len(series); i += step {
			thin = append(thin, series[i])
		}
		series = thin
	}
	var slopes []float64
	for i, a := range series {
		for _, b := range series[i+1:] {
			if b.at > a.at {
				slopes = append(slopes, (b.value-a.value)/float64(b.at-a.at))
			}
		}
	}
	if len(slopes) == 0 {
		return 0
	}
	slices.Sort(slopes)
	n := len(slopes)
	return (slopes[(n-1)/2] + slopes[n/2]) / 2 * float64(series[len(series)-1].at-series[0].at)
}

func TestGrowthOf(t *testing.T) {
	series := func(n int, value func(i int) float64) []point {
		var out []point
		for i := range n {
			out = append(out, point{time.Duration(i) * time.Minute, value(i)})
		}
		return out
	}
	near := func(name string, got, want, tolerance float64) {
		t.Helper()
		if got < want-tolerance || got > want+tolerance {
			t.Errorf("%s: growth %.2f, want %.2f ± %.2f", name, got, want, tolerance)
		}
	}
	near("empty", growthOf(nil), 0, 0)
	near("one reading", growthOf(series(1, func(int) float64 { return 5 })), 0, 0)
	near("flat", growthOf(series(50, func(int) float64 { return 5 })), 0, 0)
	near("steady leak", growthOf(series(50, func(i int) float64 { return float64(i) })), 49, 0.01)
	near("sawtooth", growthOf(series(60, func(i int) float64 { return float64(i % 6) })), 0, 0.5)
	near("one peak at the end", growthOf(series(50, func(i int) float64 {
		if i == 49 {
			return 1000
		}
		return 5
	})), 0, 0.01)
	near("leak in a long series", growthOf(series(4321, func(i int) float64 { return float64(i) + float64(i%7) })), 4320, 20)
}
