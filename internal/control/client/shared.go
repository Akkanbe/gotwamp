package client

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// Shared is one control connection carrying the sessions of independent
// callers (SPEC §5.6.1), over Individual Session Control (RFC 5938). Its
// methods are safe for concurrent use.
//
// A connection answers one command at a time, so a goroutine carries the
// commands out: the stops first, then the starts, then the requests, with the
// stops, and the starts, that wait at the same time in one message. A
// canceled caller does not cut an exchange short, which would cost the others
// their connection: it only stops waiting.
//
// Every session that Request returned must be given to Stop or Release once,
// whatever Start returned.
type Shared struct {
	c      *Client
	ctx    context.Context // of the exchanges; Close cancels it
	cancel context.CancelFunc
	done   chan struct{} // closed when the goroutine has returned
	lost   chan struct{} // closed when the connection is gone, after err is set
	err    error

	mu     sync.Mutex
	queue  [sharedKinds][]*sharedCall
	closed bool          // no call is queued any more
	wake   chan struct{} // holds a token when a call is queued
}

// sharedKind is a kind of command, in the order they are carried out.
type sharedKind uint8

const (
	sharedStop sharedKind = iota
	sharedStart
	sharedRequest
	sharedKinds
)

// sharedCall is a command on its way: of req, or for sess.
type sharedCall struct {
	kind sharedKind
	req  Request
	sess *Session // of a request, its result
	err  error
	done chan struct{} // closed when sess and err are set
	left bool          // the caller of a request does not wait any more (Shared.mu)
}

// errSharedClosed is the cause of a connection that Close closed.
var errSharedClosed = errors.New("closed by this side")

// NewShared makes c, which must be IDLE with Individual Session Control
// negotiated, the connection of independent callers. c belongs to the Shared
// from then on.
func NewShared(c *Client) (*Shared, error) {
	if err := c.share(); err != nil {
		return nil, err
	}
	s := &Shared{c: c, done: make(chan struct{}), lost: make(chan struct{}), wake: make(chan struct{}, 1)}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	go s.run()
	return s, nil
}

// LocalAddr returns the local endpoint of the connection.
func (s *Shared) LocalAddr() netip.AddrPort { return s.c.local }

// Greeting returns the Server Greeting.
func (s *Shared) Greeting() wire.ServerGreeting { return s.c.Greeting() }

// Features returns the extensions negotiated.
func (s *Shared) Features() wire.Modes { return s.c.Features() }

// Security returns the security mode of the connection.
func (s *Shared) Security() wire.SecurityMode { return s.c.Security() }

// Lost returns a channel closed once the connection is gone, for every
// session on it: the server closed it, an exchange failed, or Close was
// called. Err then tells why.
func (s *Shared) Lost() <-chan struct{} { return s.lost }

// Err returns why Lost was closed, an *Error matching ErrControlLost, or nil.
func (s *Shared) Err() error {
	select {
	case <-s.lost:
		return s.err
	default:
		return nil
	}
}

// Request asks for a session, as Client.Request. A refusal, by the server or
// by r, concerns this session only. When ctx ends first, a session that the
// server accepts later is stopped again. Request and Start fail with ErrTimeout
// when their turn does not come within Config.Timeout.
func (s *Shared) Request(ctx context.Context, r Request) (*Session, error) {
	call := &sharedCall{kind: sharedRequest, req: r, done: make(chan struct{})}
	if err := s.do(ctx, StageRequest, call); err != nil {
		return nil, err
	}
	return call.sess, nil
}

// Start starts sess, which Request returned.
func (s *Shared) Start(ctx context.Context, sess *Session) error {
	return s.do(ctx, StageStart, &sharedCall{kind: sharedStart, sess: sess, done: make(chan struct{})})
}

// Stop stops sess, started or not, and waits for the acknowledgement. When
// ctx ends first, the session is stopped all the same.
func (s *Shared) Stop(ctx context.Context, sess *Session) error {
	return s.do(ctx, StageStop, &sharedCall{kind: sharedStop, sess: sess, done: make(chan struct{})})
}

// Release stops sess without waiting.
func (s *Shared) Release(sess *Session) {
	s.enqueue(&sharedCall{kind: sharedStop, sess: sess, done: make(chan struct{})})
}

// Close closes the connection, on which the server ends the sessions left,
// and returns once nothing runs on it.
func (s *Shared) Close() {
	s.cancel()
	<-s.done
}

// do queues call and waits for it, until ctx ends. A request and a start also
// give up when their turn has not come within the control timeout: what they
// are for would be late.
func (s *Shared) do(ctx context.Context, stage Stage, call *sharedCall) error {
	s.enqueue(call)
	var overdue <-chan time.Time
	if call.kind != sharedStop {
		t := time.NewTimer(s.c.cfg.Timeout)
		defer t.Stop()
		overdue = t.C
	}
	busy := &Error{Stage: stage, Err: fmt.Errorf("%w in %v: the shared control connection is busy", ErrTimeout, stage)}
	select {
	case <-call.done:
		return sharedError(stage, call.err)
	case <-ctx.Done():
	case <-overdue:
		s.mu.Lock()
		waiting := s.unqueue(call)
		s.mu.Unlock()
		if waiting {
			return busy
		}
		select { // its exchange, which has a timeout of its own
		case <-call.done:
			return sharedError(stage, call.err)
		case <-ctx.Done():
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-call.done: // meanwhile
		return sharedError(stage, call.err)
	default:
	}
	call.left = true
	if call.kind != sharedStop {
		s.unqueue(call)
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return busy
	}
	return &Error{Stage: stage, Err: ctx.Err()}
}

// unqueue takes call back, and reports whether it was still waiting. s.mu is
// held.
func (s *Shared) unqueue(call *sharedCall) bool {
	i := slices.Index(s.queue[call.kind], call)
	if i < 0 {
		return false
	}
	s.queue[call.kind] = slices.Delete(s.queue[call.kind], i, i+1)
	return true
}

// sharedError returns err, the outcome of a call in stage. The loss of the
// connection is an error of StageTest to the sessions that run; it is one of
// stage to a session that has not come so far.
func sharedError(stage Stage, err error) error {
	if errors.Is(err, ErrControlLost) {
		return &Error{Stage: stage, Err: errors.Unwrap(err)}
	}
	return err
}

// enqueue hands call to the goroutine, or fails it when the connection is
// gone.
func (s *Shared) enqueue(call *sharedCall) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		call.err = s.err
		close(call.done)
		return
	}
	s.queue[call.kind] = append(s.queue[call.kind], call)
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// next takes the calls to carry out together off the queue: all the stops,
// else all the starts, else one request.
func (s *Shared) next() []*sharedCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	for kind := range s.queue {
		calls := s.queue[kind]
		if len(calls) == 0 {
			continue
		}
		if sharedKind(kind) == sharedRequest { //nolint:gosec // G115: below sharedKinds
			s.queue[kind] = calls[1:]
			return calls[:1:1]
		}
		s.queue[kind] = nil
		return calls
	}
	return nil
}

// run carries out the calls until the connection is gone, which it then
// tells everyone.
func (s *Shared) run() {
	defer close(s.done)
	defer s.cancel()
	var cause error
	// last are the calls of the exchange that closed the connection. Their
	// callers learn the outcome once Err tells the loss, so that none takes
	// the connection for open after its own call has failed on it.
	var last []*sharedCall
	for cause == nil {
		calls := s.next()
		if calls == nil {
			select {
			case <-s.wake:
			case <-s.c.Lost():
				cause = s.c.Err()
			case <-s.ctx.Done():
				cause = errSharedClosed
			}
			continue
		}
		err := s.exchange(calls)
		if s.c.State() != StateClosed {
			s.mu.Lock()
			s.settle(calls)
			s.mu.Unlock()
			continue
		}
		last = calls
		if cause = err; s.ctx.Err() != nil || cause == nil {
			cause = errSharedClosed
		}
	}
	_ = s.c.Close()
	if !errors.Is(cause, ErrControlLost) {
		cause = &Error{Stage: StageTest, Err: fmt.Errorf("%w: %w", ErrControlLost, cause)}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed, s.err = true, cause
	close(s.lost)
	s.settle(last)
	for _, calls := range s.queue {
		for _, call := range calls {
			call.err = cause
			close(call.done)
		}
	}
	s.queue = [sharedKinds][]*sharedCall{}
}

// exchange carries out calls, all of one kind, and leaves the outcome in each
// of them for settle. It returns the failure that closed the connection, if
// one did.
func (s *Shared) exchange(calls []*sharedCall) error {
	if calls[0].kind == sharedRequest {
		call := calls[0]
		call.sess, call.err = s.c.Request(s.ctx, call.req)
		return call.err
	}
	stage, from, send := StageStart, s.c.pending, s.c.startN
	if calls[0].kind == sharedStop {
		stage, from, send = StageStop, slices.Concat(s.c.active, s.c.pending), s.c.stopN
	}
	// A session that is not there would fail the command for the others.
	var sessions []*Session
	for _, call := range calls {
		if slices.Contains(from, call.sess) && !slices.Contains(sessions, call.sess) {
			sessions = append(sessions, call.sess)
		} else {
			call.err = &Error{Stage: stage, Err: ErrState}
		}
	}
	var refused map[*Session]*Error
	var err error
	if len(sessions) > 0 {
		_, refused, err = send(s.ctx, sessions)
	}
	for _, call := range calls {
		if call.err == nil {
			call.err = err
		}
		if r := refused[call.sess]; r != nil && call.err == nil {
			call.err = r
		}
	}
	return err
}

// settle tells the callers of calls the outcome that exchange left in them.
// The session of a request whose caller left is stopped. s.mu is held.
func (s *Shared) settle(calls []*sharedCall) {
	for _, call := range calls {
		close(call.done)
		if call.kind == sharedRequest && call.left && call.sess != nil {
			s.queue[sharedStop] = append(s.queue[sharedStop], &sharedCall{kind: sharedStop, sess: call.sess, done: make(chan struct{})})
		}
	}
}
