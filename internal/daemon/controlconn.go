package daemon

import (
	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/testrun"
)

// maxListedPeers bounds the names of other sessions in the view of one, so
// that a page of ListSessions does not grow with the square of a group.
//
//declscope:shared(test) // sessionpage_test.go fills a session with as many
const maxListedPeers = 16

// controlConnectionProto reports what control connection a session of group
// uses (SPEC §5.6.1, §9.5).
//
//declscope:shared // the view of a session (sendersvc.go) includes it
func controlConnectionProto(group string, st testrun.ControlStatus) *gotwampv1.ControlConnection {
	c := &gotwampv1.ControlConnection{Group: group, Sharing: gotwampv1.ControlSharing_CONTROL_SHARING_NOT_CONNECTED}
	switch st.Sharing {
	case testrun.ControlShared:
		c.Sharing = gotwampv1.ControlSharing_CONTROL_SHARING_SHARED
		c.Sessions = st.Sessions[:min(len(st.Sessions), maxListedPeers)]
		c.SessionsTotal = uint32(len(st.Sessions)) //nolint:gosec // G115: at most daemon.limits.max_sessions
		c.Local = testrun.Endpoint(st.Local)
	case testrun.ControlSeparate:
		c.Sharing = gotwampv1.ControlSharing_CONTROL_SHARING_SEPARATE
		c.Detail = st.Detail
		switch st.Reason {
		case testrun.SeparateNoISC:
			c.Reason = gotwampv1.ControlSeparateReason_CONTROL_SEPARATE_REASON_NO_INDIVIDUAL_SESSION_CONTROL
		case testrun.SeparateMismatch:
			c.Reason = gotwampv1.ControlSeparateReason_CONTROL_SEPARATE_REASON_MISMATCH
		case testrun.SeparateFull:
			c.Reason = gotwampv1.ControlSeparateReason_CONTROL_SEPARATE_REASON_CONNECTION_FULL
		}
	}
	return c
}
