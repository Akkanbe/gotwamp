package cli

import (
	"bytes"
	"strings"
	"testing"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

func TestStoreText(t *testing.T) {
	for s, want := range map[*gotwampv1.StoreStatus]string{
		nil:                 "-",
		{Backend: "memory"}: "memory",
		{Backend: "sqlite", Path: "/x.db", ResultsFailed: 2}: "sqlite /x.db (0 results written, 0 dropped, 2 failed)",
	} {
		if got := storeText(s); got != want {
			t.Errorf("storeText(%v) = %q, want %q", s, got, want)
		}
	}
}

// TestStatusHardwareRejected: rejected hardware timestamps show up next to the
// timestamping mode.
func TestStatusHardwareRejected(t *testing.T) {
	st := &gotwampv1.GetStatusResponse{
		TimestampingMode:           gotwampv1.TimestampingMode_TIMESTAMPING_MODE_HARDWARE,
		HardwareTimestampsRejected: 5,
	}
	var out bytes.Buffer
	if err := printStatus(&out, st); err != nil || !strings.Contains(out.String(), "timestamping  hardware (5 receive timestamps rejected: ") {
		t.Errorf("printStatus: %v\n%s", err, out.String())
	}
}
