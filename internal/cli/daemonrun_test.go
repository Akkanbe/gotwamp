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
}
