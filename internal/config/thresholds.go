package config

import (
	"fmt"

	"github.com/Akkanbe/gotwamp/internal/stats"
)

// Criteria returns what the test demands of its results (SPEC §7.7). The
// error is for thresholds that Validate refuses.
func (p *TestParams) Criteria() (stats.Criteria, error) {
	list, err := stats.ParseThresholds(p.Thresholds)
	if err != nil {
		return stats.Criteria{}, fmt.Errorf("thresholds: %w", err)
	}
	// A session stored by a version without min_samples has 0.
	return stats.Criteria{Thresholds: list, MinSamples: uint64(max(p.MinSamples, 1)), AccuracyBudget: p.AccuracyBudget}, nil
}
