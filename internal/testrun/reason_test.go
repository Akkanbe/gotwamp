package testrun

import (
	"errors"
	"fmt"
	"io"
	"syscall"
	"testing"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/control/client"
	"github.com/Akkanbe/gotwamp/internal/schedule"
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/store"
)

// TestErrorReason: every reason of the API has an error that leads to it,
// and its name converts back.
func TestErrorReason(t *testing.T) {
	stage := func(stage string, err error) error {
		return &schedule.StageError{Stage: stage, Err: fmt.Errorf("in detail: %w", err)}
	}
	seen := map[gotwampv1.RunErrorReason]bool{}
	for _, tc := range []struct {
		err  error
		want string
	}{
		{stage("connect", syscall.ECONNREFUSED), "connect_failed"},
		{stage("greeting", client.ErrServerRefused), "server_refused"},
		{stage("greeting", client.ErrNoCommonMode), "no_common_security_mode"},
		{stage("greeting", client.ErrExtensionNotOffered), "extension_not_offered"},
		{stage("request", client.ErrExtensionNotOffered), "extension_not_offered"},
		{stage("request", client.ErrRejected), "rejected"},
		{stage("setup", client.ErrTimeout), "control_timeout"},
		{stage("test", client.ErrControlLost), "control_lost"},
		{stage("greeting", io.ErrUnexpectedEOF), "control_lost"},
		{stage("stop", syscall.EPIPE), "control_lost"},
		{stage("request", client.ErrAlternatePort), "alternate_port"},
		{stage("greeting", client.ErrCountTooLarge), "greeting_count"},
		{stage("start", client.ErrUnexpectedMessage), "protocol_error"},
		{stage("test", errors.New("no socket")), "local_failure"},
		{errors.New("sendmsg: no route"), "local_failure"},
		{sender.ErrSSIDNotReturned, "ssid_not_returned"},
		{stage("test", sender.ErrNoReply), ""},
		{stage("internal", errors.New("panic")), "internal"},
		{stage("request", errors.New("padding too short")), ""},
	} {
		got := ErrorReason(tc.err)
		if got != tc.want {
			t.Errorf("ErrorReason(%v) = %q, want %q", tc.err, got, tc.want)
		}
		r := ErrorEvent(store.RunError{Reason: got}).GetError().GetReason()
		if reasonName(r) != got {
			t.Errorf("%q became %v", got, r)
		}
		seen[r] = true
	}
	for n, name := range gotwampv1.RunErrorReason_name {
		if !seen[gotwampv1.RunErrorReason(n)] {
			t.Errorf("no error leads to %s", name)
		}
	}
}
