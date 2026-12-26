package cli

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// intervalFlag is the value of --interval (SPEC §10.3): a duration like
// those of the other flags, or twping's number of seconds with the suffix e
// for an exponential distribution with that mean, or f for a fixed interval.
//
//declscope:shared // the test flags have one
type intervalFlag struct {
	//declscope:private
	value seconds
	// distribution is unspecified without a suffix: sender.defaults decides.
	//declscope:private
	distribution gotwampv1.IntervalDistribution
}

// defaultInterval is the interval of Appendix A, which the help shows.
//
//declscope:shared // the test flags start with it
func defaultInterval() intervalFlag { return intervalFlag{value: seconds(100 * time.Millisecond)} }

func (i *intervalFlag) String() string {
	switch i.distribution {
	case gotwampv1.IntervalDistribution_INTERVAL_DISTRIBUTION_EXPONENTIAL:
		return fmt.Sprintf("%ge", time.Duration(i.value).Seconds())
	case gotwampv1.IntervalDistribution_INTERVAL_DISTRIBUTION_FIXED:
		return fmt.Sprintf("%gf", time.Duration(i.value).Seconds())
	default:
		return i.value.String()
	}
}

func (i *intervalFlag) Set(v string) error {
	if strings.Contains(v, ",") {
		return fmt.Errorf("%q is a list: twping's schedules of several slots are not supported", v)
	}
	number, distribution := v, gotwampv1.IntervalDistribution_INTERVAL_DISTRIBUTION_UNSPECIFIED
	switch {
	case strings.HasSuffix(v, "e"), strings.HasSuffix(v, "E"):
		number, distribution = v[:len(v)-1], gotwampv1.IntervalDistribution_INTERVAL_DISTRIBUTION_EXPONENTIAL
	case strings.HasSuffix(v, "f"), strings.HasSuffix(v, "F"):
		number, distribution = v[:len(v)-1], gotwampv1.IntervalDistribution_INTERVAL_DISTRIBUTION_FIXED
	}
	var value seconds
	if distribution != gotwampv1.IntervalDistribution_INTERVAL_DISTRIBUTION_UNSPECIFIED {
		if _, err := strconv.ParseFloat(number, 64); err != nil {
			return fmt.Errorf("%q: the suffixes e and f follow a number of seconds, as in 0.1e", v)
		}
	}
	if err := value.Set(number); err != nil {
		return err
	}
	*i = intervalFlag{value: value, distribution: distribution}
	return nil
}

func (*intervalFlag) Type() string { return "interval" }

// apply puts the interval into the request.
//
//declscope:shared // ping and session add build their request with it
func (i *intervalFlag) apply(s *gotwampv1.TestSpec) {
	s.Interval = durationpb.New(time.Duration(i.value))
	s.IntervalDistribution = i.distribution
}

// intervalText describes the interval of a resolved test.
//
//declscope:shared // the first line of ping and session show print it
func intervalText(s *gotwampv1.TestSpec) string {
	if s.GetIntervalDistribution() == gotwampv1.IntervalDistribution_INTERVAL_DISTRIBUTION_EXPONENTIAL {
		return fmt.Sprintf("mean interval %v (exponential)", s.GetInterval().AsDuration())
	}
	return fmt.Sprintf("interval %v", s.GetInterval().AsDuration())
}
