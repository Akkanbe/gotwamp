package cli

import (
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

func TestRunDeadline(t *testing.T) {
	s := &gotwampv1.TestSpec{
		Count: proto.Uint32(40), Interval: durationpb.New(time.Second), Timeout: durationpb.New(2 * time.Second),
		Compat: &gotwampv1.CompatOptions{EndDelay: durationpb.New(time.Second)},
	}
	if got := runDeadline(s, 30*time.Second); got != 73*time.Second {
		t.Errorf("runDeadline = %v, want 73s", got)
	}
	// The rows of a comparison end with the whole, but on a random schedule
	// the few packets of a row can take longer than all together.
	compared := proto.CloneOf(s)
	compared.Compare = &gotwampv1.TestComparison{Values: []uint32{1, 2, 3, 4, 5, 6, 7, 8}}
	if got := runDeadline(compared, 30*time.Second); got != 73*time.Second {
		t.Errorf("runDeadline of a comparison = %v, want 73s", got)
	}
	s.IntervalDistribution, compared.IntervalDistribution = gotwampv1.IntervalDistribution_INTERVAL_DISTRIBUTION_EXPONENTIAL, gotwampv1.IntervalDistribution_INTERVAL_DISTRIBUTION_EXPONENTIAL
	if one, all := runDeadline(s, 0), runDeadline(compared, 0); all <= one {
		t.Errorf("runDeadline of a random comparison = %v, not more than the %v of one test", all, one)
	}
}
