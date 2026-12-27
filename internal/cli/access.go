package cli

import (
	"fmt"
	"strings"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// accessRows describe what this client may do with gotwampd, and the bounds of
// delegated tests. There are none for a gotwampd that does not tell.
//
//declscope:shared // status and capabilities print them
func accessRows(a *gotwampv1.ClientAccess) [][2]string {
	if a == nil {
		return nil
	}
	level := strings.ReplaceAll(strings.ToLower(strings.TrimPrefix(a.GetLevel().String(), "ACCESS_LEVEL_")), "_", "-")
	d := a.GetDelegation()
	if d == nil {
		if a.GetLevel() == gotwampv1.AccessLevel_ACCESS_LEVEL_DELEGATED {
			level += " (this gotwampd delegates no tests)"
		}
		return [][2]string{{"access", level}}
	}
	rows := [][2]string{
		{"access", level},
		{"delegation", "to " + strings.Join(d.GetDestinations(), ", ")},
	}
	if len(d.GetSenderPorts()) > 0 { // an older gotwampd does not bound ports
		rows = append(rows, [2]string{"", fmt.Sprintf("ports: %s for Full (TCP), %s for Light and STAMP (UDP); from %s",
			portList(d.GetControlPorts()), portList(d.GetLightPorts()), portList(d.GetSenderPorts()))})
	}
	period := d.GetBudgetPeriod().AsDuration()
	rows = append(rows, [][2]string{
		{"", fmt.Sprintf("per test: %d packets, %d packets/s, %v, %d octets of padding", d.GetMaxPackets(), d.GetMaxRatePps(), d.GetMaxDuration().AsDuration(), d.GetMaxPadding())},
		{"", fmt.Sprintf("now: %d of %d tests running, %d of %d packets left in %v", d.GetRunning(), d.GetMaxConcurrent(), d.GetBudgetRemaining(), d.GetBudgetPackets(), period)},
	}...)
	if c := d.GetClient(); c != nil {
		rows = append(rows, [2]string{"", fmt.Sprintf("this client (%s): %d of %d tests running, %d of %d packets left in %v",
			c.GetName(), c.GetRunning(), c.GetMaxConcurrent(), c.GetBudgetRemaining(), c.GetBudgetPackets(), period)})
	}
	return rows
}

func portList(ports []string) string {
	if len(ports) == 0 {
		return "none"
	}
	return strings.Join(ports, ", ")
}
