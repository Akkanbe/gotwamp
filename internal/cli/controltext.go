package cli

import (
	"fmt"
	"strings"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// controlText tells what control connection a session with a control group
// uses, and with whom or why not.
//
//declscope:shared // session show prints it
func controlText(c *gotwampv1.ControlConnection) string {
	group := "group " + c.GetGroup() + ": "
	switch c.GetSharing() {
	case gotwampv1.ControlSharing_CONTROL_SHARING_NOT_CONNECTED:
		return group + "not connected"
	case gotwampv1.ControlSharing_CONTROL_SHARING_SHARED:
		with := "no other session on it"
		if names := c.GetSessions(); len(names) > 0 {
			with = "shared with " + strings.Join(names, ", ")
			if more := int(c.GetSessionsTotal()) - len(names); more > 0 {
				with += fmt.Sprintf(" and %d more", more)
			}
		}
		return fmt.Sprintf("%sone connection from %s, %s", group, endpoint(c.GetLocal()), with)
	case gotwampv1.ControlSharing_CONTROL_SHARING_SEPARATE:
		why := c.GetDetail()
		if why == "" {
			why = strings.ToLower(strings.TrimPrefix(c.GetReason().String(), "CONTROL_SEPARATE_REASON_"))
		}
		return group + "not shared: " + why
	default:
		return group + "unknown state"
	}
}
