package cli

import (
	"fmt"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// suggest returns what may be looked at after p; earlier are the probes of
// the same target before it. What is not known is worded as a possibility: in
// particular, silence does not tell where packets were lost.
//
//declscope:shared // the doctor adds them to its probes
func suggest(p *probe, earlier []*probe) []string {
	var s []string
	switch {
	case p.runErr != nil:
		s = append(s, suggestError(p))
	case p.timedOut:
		s = append(s, "the time limit tells nothing about the cause: gotwamp ping --direct has no such limit and shows each step")
	case p.err != nil && p.exitCode() == ExitUsage:
		s = append(s, "check the spelling of the target, the name service of this host, and -4 or -6 when it has addresses of one family only")
	}
	if p.lastStage() != stageSent {
		return s
	}
	if causes := discardCauses(p.summary); len(causes) > 0 {
		return append(s, causes...)
	}
	s = append(s, fmt.Sprintf("no reply came from %s/udp, which does not tell whether the test packets or the replies were lost, nor where. "+
		"Possible: nothing answers at that port, the reflector accepts only configured senders or ports, a device on the way drops UDP or "+
		"translates addresses, or there is no route back. A capture on the reflector's host tells whether the packets arrive", endpoint(p.remote())))
	for _, e := range earlier {
		if e.lastStage() == stageReplies {
			s = append(s, "the target answers TWAMP "+e.modeName()+", so this may only mean that it does not offer TWAMP "+p.modeName()+" at that port")
		}
	}
	return s
}

// suggestError returns what may be looked at after a run error.
func suggestError(p *probe) string {
	port := p.spec.GetControlPort()
	switch p.runErr.GetReason() {
	case gotwampv1.RunErrorReason_RUN_ERROR_REASON_CONNECT_FAILED:
		return fmt.Sprintf("no connection to port %d/tcp. Possible: the reflector offers TWAMP Light only, listens on another port (-p), "+
			"is not running, or something on the way or on its host refuses or drops the connection", port)
	case gotwampv1.RunErrorReason_RUN_ERROR_REASON_SERVER_REFUSED:
		return "the server is there and declines this client. Possible: it accepts only configured client addresses, or has no room for another connection"
	case gotwampv1.RunErrorReason_RUN_ERROR_REASON_NO_COMMON_SECURITY_MODE:
		return "the server offers no unauthenticated mode, the only one the probe uses: measure with gotwamp ping --security and --key-id"
	case gotwampv1.RunErrorReason_RUN_ERROR_REASON_REJECTED:
		return "the server refused the session. Possible: it does not support the request, is out of resources, or does not allow the test ports or " +
			"addresses; its log may tell. Behind address translation, try gotwamp ping --zero-addresses"
	case gotwampv1.RunErrorReason_RUN_ERROR_REASON_CONTROL_TIMEOUT, gotwampv1.RunErrorReason_RUN_ERROR_REASON_CONTROL_LOST:
		return fmt.Sprintf("the connection to port %d/tcp opened, but the exchange did not go on. Possible: the server accepts only configured "+
			"clients, another service listens on that port, or a device on the way interferes", port)
	case gotwampv1.RunErrorReason_RUN_ERROR_REASON_PROTOCOL_ERROR, gotwampv1.RunErrorReason_RUN_ERROR_REASON_GREETING_COUNT:
		return fmt.Sprintf("what listens on port %d/tcp answered outside the protocol. Possible: it is another service, or an implementation that "+
			"deviates from RFC 5357", port)
	case gotwampv1.RunErrorReason_RUN_ERROR_REASON_LOCAL_FAILURE:
		return "the test failed on this host: see the checks above it, and gotwamp selftest"
	}
	return "see the message; gotwamp ping --direct shows each step"
}
