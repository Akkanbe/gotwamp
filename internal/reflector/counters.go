package reflector

import "sync/atomic"

// DropReason is why the reflector did not answer a test packet. The values follow
// the DropReason enum of the gRPC API and the reason label of
// gotwamp_reflector_packets_dropped_total (SPEC §9.6).
type DropReason uint8

// Drop reasons, in the order of the gRPC enum.
const (
	DropACL            DropReason = iota // source not allowed by the ACL (Light)
	DropMalformed                        // too short or too long
	DropUnknownSession                   // source does not match the Full session
	DropRateLimit                        // rate limit exceeded: per source (Light), per session (Full)
	DropNotStarted                       // Full session not started yet
	DropDrained                          // after Stop-Sessions plus Timeout (Full)
	DropAuth                             // failed its HMAC: another key, or changed on the way (Full, STAMP)
	DropReplyTooLarge                    // the reply exceeds the MTU, with DontFragment
	DropSendFailed                       // the reply could not be sent, after the one retry
	DropLoop                             // the source is the reflector itself
	numDropReasons
)

var dropReasonNames = [numDropReasons]string{
	DropACL:            "acl",
	DropMalformed:      "malformed",
	DropUnknownSession: "unknown_session",
	DropRateLimit:      "rate_limit",
	DropNotStarted:     "not_started",
	DropDrained:        "drained",
	DropAuth:           "auth",
	DropReplyTooLarge:  "reply_too_large",
	DropSendFailed:     "send_failed",
	DropLoop:           "loop",
}

// String returns the metric label of r.
func (r DropReason) String() string {
	if r < numDropReasons {
		return dropReasonNames[r]
	}
	return "unknown"
}

// DropReasons lists every reason, in label order for metrics.
func DropReasons() []DropReason {
	return []DropReason{DropACL, DropMalformed, DropUnknownSession, DropRateLimit, DropNotStarted, DropDrained, DropAuth, DropReplyTooLarge, DropSendFailed, DropLoop}
}

// Counters is a snapshot of packet counters.
type Counters struct {
	// Received counts every datagram read, including dropped ones.
	Received uint64
	// Reflected counts replies sent.
	Reflected uint64
	// Dropped counts the packets without a reply, indexed by DropReason.
	Dropped [numDropReasons]uint64
}

// add accumulates o into c.
//
//declscope:shared // Light.Status sums its listeners
func (c *Counters) add(o Counters) {
	c.Received += o.Received
	c.Reflected += o.Reflected
	for i := range c.Dropped {
		c.Dropped[i] += o.Dropped[i]
	}
}

// counters is the live, atomically updated form of Counters.
//
//declscope:shared // updated by every listener of light.go
type counters struct {
	received  atomic.Uint64
	reflected atomic.Uint64
	dropped   [numDropReasons]atomic.Uint64
}

// snapshot reads the counters. Each field is read atomically; the set is not.
//
//declscope:shared // read by Light.Status
func (c *counters) snapshot() Counters {
	s := Counters{
		Received:  c.received.Load(),
		Reflected: c.reflected.Load(),
	}
	for i := range c.dropped {
		s.Dropped[i] = c.dropped[i].Load()
	}
	return s
}
