package cli

import (
	"strings"
	"testing"
	"time"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

func TestIntervalFlag(t *testing.T) {
	const (
		unset       = gotwampv1.IntervalDistribution_INTERVAL_DISTRIBUTION_UNSPECIFIED
		fixed       = gotwampv1.IntervalDistribution_INTERVAL_DISTRIBUTION_FIXED
		exponential = gotwampv1.IntervalDistribution_INTERVAL_DISTRIBUTION_EXPONENTIAL
	)
	for _, tt := range []struct {
		in           string
		want         time.Duration
		distribution gotwampv1.IntervalDistribution
		text         string
	}{
		// The forms ping took before the suffixes.
		{"0.1", 100 * time.Millisecond, unset, "100ms"},
		{"100ms", 100 * time.Millisecond, unset, "100ms"},
		{"1s", time.Second, unset, "1s"},
		{"1e-2", 10 * time.Millisecond, unset, "10ms"},
		// twping's.
		{"0.1e", 100 * time.Millisecond, exponential, "0.1e"},
		{"0.1E", 100 * time.Millisecond, exponential, "0.1e"},
		{"1f", time.Second, fixed, "1f"},
		{"0.02F", 20 * time.Millisecond, fixed, "0.02f"},
		{".5e", 500 * time.Millisecond, exponential, "0.5e"},
		{"1e-2e", 10 * time.Millisecond, exponential, "0.01e"},
	} {
		var i intervalFlag
		if err := i.Set(tt.in); err != nil {
			t.Errorf("%q: %v", tt.in, err)
			continue
		}
		var s gotwampv1.TestSpec
		i.apply(&s)
		if s.GetInterval().AsDuration() != tt.want || s.GetIntervalDistribution() != tt.distribution || i.String() != tt.text {
			t.Errorf("%q: interval %v, distribution %v, shown as %q; want %v, %v, %q",
				tt.in, s.GetInterval().AsDuration(), s.GetIntervalDistribution(), i.String(), tt.want, tt.distribution, tt.text)
		}
	}
	for in, want := range map[string]string{
		"0.1e,0.2f": "several slots",
		"100mse":    "follow a number of seconds",
		"100msf":    "follow a number of seconds",
		"e":         "follow a number of seconds",
		"0.1x":      "neither seconds nor a duration",
		"":          "neither seconds nor a duration",
		"nan":       "out of range",
		"inf":       "follow a number of seconds",
		"infe":      "out of range",
		"1e300":     "out of range",
		"-1e300f":   "out of range",
	} {
		var i intervalFlag
		if err := i.Set(in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: error %v, want one with %q", in, err, want)
		}
	}
}

func TestIntervalText(t *testing.T) {
	s := &gotwampv1.TestSpec{}
	i := intervalFlag{value: seconds(20 * time.Millisecond)}
	i.apply(s)
	if got := intervalText(s); got != "interval 20ms" {
		t.Errorf("fixed: %q", got)
	}
	s.IntervalDistribution = gotwampv1.IntervalDistribution_INTERVAL_DISTRIBUTION_EXPONENTIAL
	if got := intervalText(s); got != "mean interval 20ms (exponential)" {
		t.Errorf("exponential: %q", got)
	}
}
