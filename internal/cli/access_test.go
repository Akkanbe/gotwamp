package cli

import (
	"fmt"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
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
	full := proto.CloneOf(bounds)
	full.ControlPorts, full.SenderPorts = []string{"862", "8620-8629"}, []string{"1024-65535"}
	full.Client = &gotwampv1.DelegationShare{Name: "agent", MaxConcurrent: 1, Running: 1, BudgetPackets: 5000, BudgetRemaining: 4800}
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
		{
			&gotwampv1.ClientAccess{Level: gotwampv1.AccessLevel_ACCESS_LEVEL_DELEGATED, Delegation: full},
			"access        delegated\n" +
				"delegation    to 192.0.2.0/24, 2001:db8::/32\n" +
				"              ports: 862, 8620-8629 for Full (TCP), none for Light and STAMP (UDP); from 1024-65535\n" +
				"              per test: 1000 packets, 50 packets/s, 1m0s, 1400 octets of padding\n" +
				"              now: 1 of 2 tests running, 9700 of 10000 packets left in 1h0m0s\n" +
				"              this client (agent): 1 of 1 tests running, 4800 of 5000 packets left in 1h0m0s\n",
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
