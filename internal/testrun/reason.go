package testrun

import (
	"errors"
	"io"
	"net"
	"strings"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/control/client"
	"github.com/Akkanbe/gotwamp/internal/schedule"
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// causes are the reasons that follow from an error of the control protocol.
var causes = []struct {
	err    error
	reason gotwampv1.RunErrorReason
}{
	{client.ErrServerRefused, gotwampv1.RunErrorReason_RUN_ERROR_REASON_SERVER_REFUSED},
	{client.ErrNoCommonMode, gotwampv1.RunErrorReason_RUN_ERROR_REASON_NO_COMMON_SECURITY_MODE},
	{client.ErrExtensionNotOffered, gotwampv1.RunErrorReason_RUN_ERROR_REASON_EXTENSION_NOT_OFFERED},
	{client.ErrCountTooLarge, gotwampv1.RunErrorReason_RUN_ERROR_REASON_GREETING_COUNT},
	{client.ErrCountTooSmall, gotwampv1.RunErrorReason_RUN_ERROR_REASON_GREETING_COUNT},
	{client.ErrRejected, gotwampv1.RunErrorReason_RUN_ERROR_REASON_REJECTED},
	{client.ErrTimeout, gotwampv1.RunErrorReason_RUN_ERROR_REASON_CONTROL_TIMEOUT},
	{client.ErrControlLost, gotwampv1.RunErrorReason_RUN_ERROR_REASON_CONTROL_LOST},
	{client.ErrAlternatePort, gotwampv1.RunErrorReason_RUN_ERROR_REASON_ALTERNATE_PORT},
	{client.ErrInvalidPort, gotwampv1.RunErrorReason_RUN_ERROR_REASON_PROTOCOL_ERROR},
	{client.ErrReflectedOctets, gotwampv1.RunErrorReason_RUN_ERROR_REASON_PROTOCOL_ERROR},
	{client.ErrUnexpectedMessage, gotwampv1.RunErrorReason_RUN_ERROR_REASON_PROTOCOL_ERROR},
	{sender.ErrNoReply, gotwampv1.RunErrorReason_RUN_ERROR_REASON_UNSPECIFIED}, // not a failure of this host
	{sender.ErrSSIDNotReturned, gotwampv1.RunErrorReason_RUN_ERROR_REASON_SSID_NOT_RETURNED},
	{wire.ErrIntegrity, gotwampv1.RunErrorReason_RUN_ERROR_REASON_PROTOCOL_ERROR},
}

// ErrorReason classifies an error of Runner.Run: a RunErrorReason of the API
// in lower case without its prefix, such as "extension_not_offered", or ""
// for an error it does not know. As in the scheduler, an error without a
// stage belongs to the test itself.
func ErrorReason(err error) string {
	stage := "test"
	if se, ok := errors.AsType[*schedule.StageError](err); ok {
		stage = se.Stage
	}
	return reasonName(classify(stage, err))
}

func classify(stage string, err error) gotwampv1.RunErrorReason {
	// A stage of its own says more than the cause, which may be any error.
	switch stage {
	case "connect":
		return gotwampv1.RunErrorReason_RUN_ERROR_REASON_CONNECT_FAILED
	case "internal":
		return gotwampv1.RunErrorReason_RUN_ERROR_REASON_INTERNAL
	}
	for _, c := range causes {
		if errors.Is(err, c.err) {
			return c.reason
		}
	}
	if stage == "test" {
		return gotwampv1.RunErrorReason_RUN_ERROR_REASON_LOCAL_FAILURE
	}
	// syscall.Errno is a net.Error too.
	if _, ok := errors.AsType[net.Error](err); ok || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return gotwampv1.RunErrorReason_RUN_ERROR_REASON_CONTROL_LOST
	}
	return gotwampv1.RunErrorReason_RUN_ERROR_REASON_UNSPECIFIED
}

// reasonPrefix starts the names of the RunErrorReason values.
const reasonPrefix = "RUN_ERROR_REASON_"

func reasonName(r gotwampv1.RunErrorReason) string {
	if r == gotwampv1.RunErrorReason_RUN_ERROR_REASON_UNSPECIFIED {
		return ""
	}
	return strings.ToLower(strings.TrimPrefix(r.String(), reasonPrefix))
}

// reasonProto converts a reason of ErrorReason.
//
//declscope:shared // the error event carries it
func reasonProto(name string) gotwampv1.RunErrorReason {
	return gotwampv1.RunErrorReason(gotwampv1.RunErrorReason_value[reasonPrefix+strings.ToUpper(name)])
}
