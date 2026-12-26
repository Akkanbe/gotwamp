//go:build linux

package clock

import (
	"errors"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestFromTimex(t *testing.T) {
	cases := []struct {
		name       string
		state      int
		status     int32
		maxerrorUS int64
		tai        int32
		want       state
	}{
		{"synced", unix.TIME_OK, 0, 1500, 37, state{true, 1500 * time.Microsecond, 37 * time.Second}},
		{"leap insert pending", unix.TIME_INS, 0x0010, 20, 36, state{true, 20 * time.Microsecond, 36 * time.Second}},
		{"STA_UNSYNC", unix.TIME_OK, unix.STA_UNSYNC, 16_000_000, 0, state{false, 16 * time.Second, 0}},
		{"TIME_ERROR", unix.TIME_ERROR, 0, 100, 37, state{false, 100 * time.Microsecond, 37 * time.Second}},
		{"maxerror above limit", unix.TIME_OK, 0, 17_000_000, 0, state{true, maxErrorLimit, 0}},
		{"negative maxerror", unix.TIME_OK, 0, -1, 0, state{true, maxErrorLimit, 0}},
	}
	for _, tc := range cases {
		if got := fromTimex(tc.state, tc.status, tc.maxerrorUS, tc.tai); got != tc.want {
			t.Errorf("%s: fromTimex = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestAdjtimexReadsTheKernel(t *testing.T) {
	got, err := systemSource().read()
	if errors.Is(err, unix.EPERM) {
		t.Skipf("adjtimex is not permitted here: %v", err)
	}
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if got.maxErr < 0 || got.maxErr > maxErrorLimit {
		t.Errorf("maxErr = %v, want within [0, %v]", got.maxErr, maxErrorLimit)
	}
}
