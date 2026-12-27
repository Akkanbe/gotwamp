package cli

import (
	"fmt"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// TestAccessRows: status and capabilities tell what the client may do and, where tests are
// delegated, the bounds and what is left.
func TestAccessRows(t *testing.T) {
	bounds := &gotwampv1.DelegationStatus{
		Destinations: []string{"192.0.2.0/24", "2001:db8::/32"}, MaxRatePps: 50, MaxPackets: 1000, MaxDuration: durationpb.New(time.Minute), MaxPadding: 1400,
		MaxConcurrent: 2, Running: 1, BudgetPackets: 10_000, BudgetPeriod: durationpb.New(time.Hour), BudgetRemaining: 9700,
	}
	for _, tt := range []struct {
		access *gotwampv1.ClientAccess
		want   string
	}{
		{nil, ""},
		{&gotwampv1.ClientAccess{Level: gotwampv1.AccessLevel_ACCESS_LEVEL_READ_ONLY}, "access        read-only\n"},
		{&gotwampv1.ClientAccess{Level: gotwampv1.AccessLevel_ACCESS_LEVEL_DELEGATED}, "access        delegated (this gotwampd delegates no tests)\n"},
		{
			&gotwampv1.ClientAccess{Level: gotwampv1.AccessLevel_ACCESS_LEVEL_FULL, Delegation: bounds},
			"access        full\n" +
				"delegation    to 192.0.2.0/24, 2001:db8::/32\n" +
				"              per test: 1000 packets, 50 packets/s, 1m0s, 1400 octets of padding\n" +
				"              now: 1 of 2 tests running, 9700 of 10000 packets left in 1h0m0s\n",
		},
	} {
		got := ""
		for _, r := range accessRows(tt.access) {
			got += fmt.Sprintf("%-13s %s\n", r[0], r[1])
		}
		if got != tt.want {
			t.Errorf("accessRows(%v):\n%s\nwant\n%s", tt.access, got, tt.want)
		}
	}
}
