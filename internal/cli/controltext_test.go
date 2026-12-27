package cli

import (
	"strings"
	"testing"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

func TestControlText(t *testing.T) {
	local := &gotwampv1.Endpoint{Address: "192.0.2.1", Port: 40000}
	for _, tc := range []struct {
		c    *gotwampv1.ControlConnection
		want string
	}{
		{&gotwampv1.ControlConnection{Sharing: gotwampv1.ControlSharing_CONTROL_SHARING_NOT_CONNECTED}, "group g: not connected"},
		{&gotwampv1.ControlConnection{Sharing: gotwampv1.ControlSharing_CONTROL_SHARING_SHARED, Local: local}, "group g: one connection from 192.0.2.1:40000, no other session on it"},
		{
			&gotwampv1.ControlConnection{Sharing: gotwampv1.ControlSharing_CONTROL_SHARING_SHARED, Local: local, Sessions: []string{"a", "b"}, SessionsTotal: 5},
			"group g: one connection from 192.0.2.1:40000, shared with a, b and 3 more",
		},
		{&gotwampv1.ControlConnection{Sharing: gotwampv1.ControlSharing_CONTROL_SHARING_SEPARATE, Detail: "because"}, "group g: not shared: because"},
		{
			&gotwampv1.ControlConnection{Sharing: gotwampv1.ControlSharing_CONTROL_SHARING_SEPARATE, Reason: gotwampv1.ControlSeparateReason_CONTROL_SEPARATE_REASON_CONNECTION_FULL},
			"group g: not shared: connection_full",
		},
		{&gotwampv1.ControlConnection{Sharing: 99}, "group g: unknown state"},
	} {
		tc.c.Group = "g"
		if got := controlText(tc.c); got != tc.want {
			t.Errorf("%q, want %q", got, tc.want)
		}
	}
}

// TestControlGroupRequest: the flag and the key of a session file reach the
// request, and a gotwampd that drops the group is warned of.
func TestControlGroupRequest(t *testing.T) {
	h := newHarness(t)
	code, out, errs := h.run(t.Context(), "session", "add", "x", "--target", "192.0.2.10", "--full", "--control-group", "lab")
	if got := h.fake.last("CreateSession").(*gotwampv1.CreateSessionRequest).GetSpec().GetControlGroup(); code != ExitOK || got != "lab" {
		t.Errorf("exit %d, group %q: %s%s", code, got, out, errs)
	}
	spec, err := parseSessionFile([]byte("{name: x, target: 192.0.2.10, control_group: lab, schedule: {frequency: 60s}}"))
	if err != nil || spec.GetControlGroup() != "lab" {
		t.Errorf("file: %v, %v", spec, err)
	}
	h.fake.dropGroup = true
	if _, _, errs := h.run(t.Context(), "session", "update", "x", "--target", "192.0.2.10", "--full", "--control-group", "lab"); !strings.Contains(errs, "too old for control_group") {
		t.Errorf("no warning: %q", errs)
	}
}
