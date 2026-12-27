//declscope:namespace client

package client

import (
	"context"
	"fmt"

	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// This file is the client side of RFC 5938 Individual Session Control and
// the RFC 6038 padding layout.

// isc reports whether Individual Session Control was negotiated.
func (c *Client) isc() bool { return c.features.Has(wire.ModeIndividualSessionControl) }

// layout returns the layout of the test packets req asks for under the modes
// negotiated.
func (c *Client) layout(req *wire.RequestTWSession) wire.PaddingLayout {
	return wire.PaddingLayout{
		SymmetricalSize: c.features.Has(wire.ModeSymmetricalSize),
		DSCPECN:         c.features.Has(wire.ModeDSCPECNMonitoring),
		ReflectLength:   req.PaddingToReflect,
	}
}

// StartN sends Start-N-Sessions for sessions, which must be accepted and not
// started, and reads the Start-N-Acks (RFC 5938 §3.2, §3.3). It needs
// Individual Session Control, under which Request, StartN and StopN may
// interleave freely. It returns the sessions the server started; when it
// refused some, the error is an *Error with their Accept, and the others
// still run. The client is ACTIVE while any session runs.
func (c *Client) StartN(ctx context.Context, sessions []*Session) ([]*Session, error) {
	ok, refused, err := c.startN(ctx, sessions)
	return ok, firstRefusal(sessions, refused, err)
}

// startN is StartN with an *Error for every session the server refused; err
// is a failure of the exchange, after which the connection is closed.
//
//declscope:shared // a Shared (shared.go) starts the sessions of several callers at once
func (c *Client) startN(ctx context.Context, sessions []*Session) (ok []*Session, refused map[*Session]*Error, err error) {
	if !c.isc() || c.state == StateClosed || len(sessions) == 0 || !contains(c.pending, sessions) {
		return nil, nil, &Error{Stage: StageStart, Err: ErrState}
	}
	if err := c.pause(); err != nil {
		return nil, nil, err
	}
	defer c.resume()
	ok, refused, err = c.exchangeN(ctx, StageStart, wire.CommandStartNSessions, sessions)
	c.pending = without(c.pending, ok)
	c.active = append(c.active, ok...)
	if len(ok) > 0 && c.state == StateIdle {
		c.activate()
	}
	return ok, refused, err
}

// StopN sends Stop-N-Sessions for sessions, started or only accepted, and
// reads the Stop-N-Acks (RFC 5938 §3.4, §3.5). The server drains the started
// ones for their Timeout and forgets the others. It returns the sessions the
// server stopped; the client is IDLE again once none runs.
func (c *Client) StopN(ctx context.Context, sessions []*Session) ([]*Session, error) {
	ok, refused, err := c.stopN(ctx, sessions)
	return ok, firstRefusal(sessions, refused, err)
}

// stopN is StopN with an *Error for every session the server refused, as
// startN. On a shared connection a session is forgotten even if the server
// refuses to stop it: its caller is gone, and does not ask again.
//
//declscope:shared // a Shared (shared.go) stops the sessions of several callers at once
func (c *Client) stopN(ctx context.Context, sessions []*Session) (ok []*Session, refused map[*Session]*Error, err error) {
	if !c.isc() || c.state == StateClosed || len(sessions) == 0 || !contains(append(c.active[:len(c.active):len(c.active)], c.pending...), sessions) {
		return nil, nil, &Error{Stage: StageStop, Err: ErrState}
	}
	if err := c.pause(); err != nil {
		return nil, nil, err
	}
	defer c.resume()
	ok, refused, err = c.exchangeN(ctx, StageStop, wire.CommandStopNSessions, sessions)
	gone := ok
	if c.shared {
		gone = sessions
	}
	c.active = without(c.active, gone)
	c.pending = without(c.pending, gone)
	if len(c.active) == 0 && c.state == StateActive {
		c.state = StateIdle
	}
	return ok, refused, err
}

// firstRefusal returns err, or else the refusal of the first of sessions that
// has one.
func firstRefusal(sessions []*Session, refused map[*Session]*Error, err error) error {
	if err != nil {
		return err
	}
	for _, s := range sessions {
		if r := refused[s]; r != nil {
			return r
		}
	}
	return nil
}

// exchangeN sends cmd for sessions and reads acknowledgements until each
// session has one. It returns the sessions acknowledged with Accept 0, and
// an *Error for each of the others; err is a failure of the exchange itself,
// which closes the connection. The caller owns pausing/resuming the monitor
// so its session and state updates precede resumption.
func (c *Client) exchangeN(ctx context.Context, stage Stage, cmd wire.Command, sessions []*Session) (ok []*Session, refused map[*Session]*Error, err error) {
	msg := wire.SessionControl{Command: cmd}
	bySID := make(map[wire.SID]*Session, len(sessions))
	for _, s := range sessions {
		msg.SIDs = append(msg.SIDs, s.SID)
		bySID[s.SID] = s
	}
	if err := c.send(ctx, stage, msg.Append(nil)); err != nil {
		return nil, nil, c.fail(err)
	}
	refused = map[*Session]*Error{}
	for len(bySID) > 0 {
		ack, err := c.receiveN(ctx, stage, len(bySID))
		if err != nil {
			return ok, refused, c.fail(err)
		}
		if ack.Command != cmd+1 { // the ack of 7 is 8, of 9 is 10
			return ok, refused, c.fail(&Error{Stage: stage, Err: fmt.Errorf("%w: %v answering %v", ErrUnexpectedMessage, ack.Command, cmd)})
		}
		for _, sid := range ack.SIDs {
			s, found := bySID[sid]
			if !found {
				return ok, refused, c.fail(&Error{Stage: stage, Err: fmt.Errorf("%w: %v for session %v, not asked or acknowledged twice", ErrUnexpectedMessage, ack.Command, sid)})
			}
			delete(bySID, sid)
			if ack.Accept == wire.AcceptOK {
				ok = append(ok, s)
			} else {
				refused[s] = rejected(stage, fmt.Sprintf("%v for %d of %d sessions", ack.Command, len(ack.SIDs), len(sessions)), ack.Accept)
			}
		}
	}
	return ok, refused, nil
}

// receiveN reads one Start-N-Ack or Stop-N-Ack listing at most most
// sessions: the header first, whose Number of Sessions gives the length.
func (c *Client) receiveN(ctx context.Context, stage Stage, most int) (wire.SessionControl, error) {
	var ack wire.SessionControl
	head := make([]byte, wire.ControlHeaderSize, wire.SessionControlSize(most))
	if err := c.read(ctx, stage, head); err != nil {
		return ack, err
	}
	if err := c.sec.Open(head); err != nil {
		return ack, &Error{Stage: stage, Err: err}
	}
	n := wire.SessionControlCount(head)
	if !wire.Command(head[0]).IsSessionControl() || n == 0 || n > uint32(most) { //nolint:gosec // G115: a count of sessions held in memory
		return ack, &Error{Stage: stage, Err: fmt.Errorf("%w: %v listing %d sessions", ErrUnexpectedMessage, wire.Command(head[0]), n)}
	}
	msg := head[:wire.SessionControlSize(int(n))]
	rest := msg[wire.ControlHeaderSize:]
	if err := c.read(ctx, stage, rest); err != nil {
		return ack, err
	}
	if err := c.sec.Open(rest); err != nil {
		return ack, &Error{Stage: stage, Err: err}
	}
	if err := c.sec.Verify(msg); err != nil {
		return ack, &Error{Stage: stage, Err: err}
	}
	if err := ack.Decode(msg); err != nil {
		return ack, &Error{Stage: stage, Err: err}
	}
	return ack, nil
}

// contains reports whether every session of want is in have.
func contains(have, want []*Session) bool {
	for _, w := range want {
		found := false
		for _, h := range have {
			found = found || h == w
		}
		if !found {
			return false
		}
	}
	return true
}

// without returns list minus the sessions of drop, in a new slice.
func without(list, drop []*Session) []*Session {
	var out []*Session
	for _, s := range list {
		if !contains(drop, []*Session{s}) {
			out = append(out, s)
		}
	}
	return out
}
