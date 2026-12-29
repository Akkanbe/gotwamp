package client

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// ErrAbandoned is what the callers of a Joint get when another one of them
// has no session, so that none can start. The other one has the cause.
var ErrAbandoned = errors.New("another session of the control connection could not be set up")

// farewellTimeout bounds the wait of Joint.HangUp for the server.
const farewellTimeout = time.Second

// Joint is one control connection carrying the sessions of several callers
// that start and stop together (SPEC §7.7.1): each requests one session, then
// one Start-Sessions starts them all, and one Stop-Sessions stops them all
// (RFC 5357 §3.7, §3.8). This needs nothing beyond RFC 5357 of the server.
// With Individual Session Control, Start-N-Sessions and Stop-N-Sessions for
// all sessions take their place, as RFC 5938 §3.1 demands. Its methods are
// safe for concurrent use.
//
// Every session that Request returned must be given to Stop or Release. A
// caller that fails before it has one must end the contexts of the others,
// which wait for it in Start.
type Joint struct {
	c    *Client
	turn chan struct{} // holds a token while a session is being requested

	mu      sync.Mutex
	missing int        // the callers that have not come to Start
	open    []*Session // accepted, and neither stopped nor released
	ok      bool       // a session was stopped without a failure

	abandoned         chan struct{} // closed when a caller gave up before the start
	started, stopped  chan struct{} // closed after the exchange, once its error is set
	startErr, stopErr error
}

// NewJoint makes c, which must be IDLE and without sessions, the connection
// of n callers. c still has to be closed, after the last of them is done.
func NewJoint(c *Client, n int) *Joint {
	c.joint = true
	return &Joint{
		c: c, turn: make(chan struct{}, 1), missing: n,
		abandoned: make(chan struct{}), started: make(chan struct{}), stopped: make(chan struct{}),
	}
}

// Greeting returns the Server Greeting.
func (j *Joint) Greeting() wire.ServerGreeting { return j.c.Greeting() }

// Features returns the extensions negotiated.
func (j *Joint) Features() wire.Modes { return j.c.Features() }

// Security returns the security mode of the connection.
func (j *Joint) Security() wire.SecurityMode { return j.c.Security() }

// Lost is Client.Lost, once Start has returned: every session loses the
// connection at the same time.
func (j *Joint) Lost() <-chan struct{} { return j.c.Lost() }

// Err returns why Lost was closed, or nil.
func (j *Joint) Err() error { return j.c.Err() }

// Request asks for a session, as Client.Request, one caller after the other.
// When it fails, no session of the connection starts.
func (j *Joint) Request(ctx context.Context, r Request) (*Session, error) {
	select {
	case j.turn <- struct{}{}:
		defer func() { <-j.turn }()
	case <-ctx.Done():
		j.abandon()
		return nil, &Error{Stage: StageRequest, Err: ctx.Err()}
	}
	select {
	case <-j.abandoned:
		return nil, &Error{Stage: StageRequest, Err: ErrAbandoned}
	default:
	}
	sess, err := j.c.Request(ctx, r)
	j.mu.Lock()
	defer j.mu.Unlock()
	if err != nil {
		j.abandonLocked()
		return nil, err
	}
	j.open = append(j.open, sess)
	return sess, nil
}

// abandon releases the callers that wait in Start, unless all have come.
func (j *Joint) abandon() {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.abandonLocked()
}

func (j *Joint) abandonLocked() {
	select {
	case <-j.abandoned:
	default:
		if j.missing > 0 {
			close(j.abandoned)
		}
	}
}

// Start waits until every caller has come to it with its session. The last
// one starts them all, and each gets the same outcome.
func (j *Joint) Start(ctx context.Context, _ *Session) error {
	j.mu.Lock()
	j.missing--
	last := j.missing == 0
	sessions := slices.Clone(j.open)
	j.mu.Unlock()
	if last {
		select {
		case <-j.abandoned:
		default:
			j.startErr = j.startAll(ctx, sessions)
			close(j.started)
		}
	}
	select {
	case <-j.started:
		return j.startErr
	case <-j.abandoned:
		return &Error{Stage: StageStart, Err: ErrAbandoned}
	case <-ctx.Done():
	}
	j.abandon()
	select {
	case <-j.abandoned:
		return &Error{Stage: StageStart, Err: ctx.Err()}
	case <-j.started: // the last one had come: its exchange decides
		return j.startErr
	}
}

func (j *Joint) startAll(ctx context.Context, sessions []*Session) error {
	if !j.isc() {
		return j.c.Start(ctx)
	}
	started, err := j.c.StartN(ctx, sessions)
	if err != nil && len(started) > 0 {
		// The server refused some and started the others (RFC 5938 §3.3). No
		// caller runs then, so those are stopped: the server would keep them
		// until REFWAIT. After a failed exchange the connection is closed,
		// and this does nothing.
		_, _ = j.c.StopN(ctx, started)
	}
	return err
}

func (j *Joint) isc() bool { return j.c.Features().Has(wire.ModeIndividualSessionControl) }

// Stop waits until every session is stopped or released, whatever ctx says:
// a single one cannot be stopped. The last caller stops them all, within its
// ctx, and each gets the same outcome. The server is told accept only when no
// session was stopped with AcceptOK, because a failure would declare the
// results of all sessions invalid (RFC 5357 §3.8). Stop returns early when
// the connection is lost.
func (j *Joint) Stop(ctx context.Context, sess *Session, accept wire.Accept) error {
	if !j.leave(ctx, sess, accept) {
		return &Error{Stage: StageStop, Err: ErrState}
	}
	select {
	case <-j.stopped:
		return j.stopErr
	case <-j.c.Lost():
		return j.c.Err()
	}
}

// Release gives up sess without waiting for the others. Before the start it
// keeps all of them from starting. After Stop it does nothing.
func (j *Joint) Release(sess *Session) { j.leave(context.Background(), sess, wire.AcceptFailure) }

// leave takes sess out, and stops all sessions when it was the last one that
// ran. It reports whether sess ran.
func (j *Joint) leave(ctx context.Context, sess *Session, accept wire.Accept) bool {
	j.mu.Lock()
	i := slices.Index(j.open, sess)
	if i < 0 {
		j.mu.Unlock()
		return false
	}
	j.open = slices.Delete(j.open, i, i+1)
	j.abandonLocked()
	if accept == wire.AcceptOK {
		j.ok = true
	}
	if j.ok {
		accept = wire.AcceptOK
	}
	last := len(j.open) == 0
	j.mu.Unlock()

	select {
	case <-j.started:
		if j.startErr != nil {
			return false
		}
	default:
		return false
	}
	if last {
		j.stopErr = j.stopAll(ctx, accept)
		close(j.stopped)
	}
	return true
}

// HangUp closes the connection after a refusal, for callers that connect again
// next, each for itself (SPEC §5.6.2). A server that limits the connections or
// the sessions of a client could refuse them while it still counts this
// connection, so HangUp waits for it to let go: a second at most, and not
// beyond the end of ctx. Closing the Client alone does not wait.
func (j *Joint) HangUp(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, farewellTimeout)
	defer cancel()
	return j.c.hangUp(ctx)
}

func (j *Joint) stopAll(ctx context.Context, accept wire.Accept) error {
	if j.isc() {
		_, err := j.c.StopN(ctx, j.c.Started())
		return err
	}
	return j.c.Stop(ctx, accept)
}
