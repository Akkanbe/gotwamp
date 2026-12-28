package testrun

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/Akkanbe/gotwamp/internal/control/client"
	"github.com/Akkanbe/gotwamp/internal/sender"
)

// controlIdle is how long a shared control connection stays open without a
// run (SPEC §5.6.1, Appendix A). It is below the 900 s after which a Server
// may close an idle connection (SERVWAIT, RFC 5357 §3.1).
const controlIdle = 10 * time.Minute

// ControlSharing tells what control connection a monitoring session with a
// control group uses.
type ControlSharing uint8

const (
	// ControlNotConnected means that no connection is open for the session:
	// it had no run yet, or the connection it used is closed.
	ControlNotConnected ControlSharing = iota
	// ControlShared means that the session uses the connection of its group.
	ControlShared
	// ControlSeparate means that the latest run of the session had a
	// connection of its own.
	ControlSeparate
)

// SeparateReason tells why a session does not share.
type SeparateReason uint8

// Reasons for a connection of its own, for ControlSeparate.
const (
	SeparateNone SeparateReason = iota
	// SeparateNoISC means that the Server does not offer Individual Session
	// Control.
	SeparateNoISC
	// SeparateMismatch means that the group has a connection with other
	// settings.
	SeparateMismatch
	// SeparateFull means that the Server refused one more session on the
	// connection.
	SeparateFull
)

var separateReasons = [...]string{"", "no_individual_session_control", "mismatch", "connection_full"}

// String returns the reason as the log names it.
func (r SeparateReason) String() string { return separateReasons[r] }

// ControlStatus is the state of a session in its control group.
type ControlStatus struct {
	// Sharing tells which of the other fields apply.
	Sharing ControlSharing
	// Sessions are the other sessions on the connection, by name
	// (ControlShared).
	Sessions []string
	// Local is the local endpoint of the connection (ControlShared).
	Local netip.AddrPort
	// Reason and Detail tell why the session does not share
	// (ControlSeparate).
	Reason SeparateReason
	Detail string
}

// ControlPool holds the control connections that monitoring sessions share
// (SPEC §5.6.1): one for each control group. It is safe for concurrent use.
type ControlPool struct {
	log *slog.Logger

	mu       sync.Mutex
	groups   map[string]*pooledControl // the connection of each group
	sessions map[string]*controlMember // by session name
	closed   bool
	wg       sync.WaitGroup // the goroutines of the connections
}

// pooledControl is a connection of the pool, from the moment a run asks for
// it. Its fields are guarded by the mutex of the pool, but for the first
// group, which does not change.
type pooledControl struct {
	group string
	key   controlKey
	ctx   context.Context // of the connection; end cancels it
	end   context.CancelCauseFunc
	ready chan struct{} // closed when control or err is set

	control *sender.Control
	err     error
	opener  string // the session whose run opened it, and gets it when it is not Shared
	left    bool   // that run is gone
	runs    int    // runs that wait for it or use it
	// using counts the runs that got it, by session, and hit names the
	// sessions whose run let it go after it was lost.
	using map[string]int
	hit   []string
	idle  *time.Timer
	// members are the sessions that use it, or used it last.
	members map[string]*controlMember
}

// names returns the members in order, but for except.
func (c *pooledControl) names(except string) []string {
	var out []string
	for name := range c.members {
		if name != except {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// controlMember is what the pool knows of a session: the connection it uses,
// or used last while that is open.
type controlMember struct {
	conn   *pooledControl
	reason SeparateReason // of its latest run
	detail string
}

// controlLease is the connection of one run.
type controlLease struct {
	// control is the connection to run on; nil: the run opens its own.
	//
	//declscope:shared // runShared hands it to the sender
	control *sender.Control
	// reused reports that the connection was open before, so that it may be
	// lost just as the run comes.
	//
	//declscope:shared // runShared tries once more then
	reused bool
	// release ends the use.
	//
	//declscope:shared // runShared calls it after the run
	release func()
}

// Reasons for the end of a connection that the pool closes itself.
var (
	errControlIdle     = errors.New("no run for " + controlIdle.String())
	errControlUnused   = errors.New("no session uses it any more")
	errControlReplaced = errors.New("the sessions of the group use other settings now")
	errControlShutdown = errors.New("gotwampd stops")
)

// NewControlPool returns an empty pool that logs to log.
func NewControlPool(log *slog.Logger) *ControlPool {
	return &ControlPool{log: log, groups: map[string]*pooledControl{}, sessions: map[string]*controlMember{}}
}

// Status returns the state of session.
func (p *ControlPool) Status(session string) ControlStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	m := p.sessions[session]
	switch {
	case m == nil:
		return ControlStatus{}
	case m.reason != SeparateNone:
		return ControlStatus{Sharing: ControlSeparate, Reason: m.reason, Detail: m.detail}
	case m.conn == nil || m.conn.control == nil || m.conn.control.Err() != nil:
		// Not opened yet, or lost, which serve has yet to notice.
		return ControlStatus{}
	}
	return ControlStatus{Sharing: ControlShared, Sessions: m.conn.names(session), Local: m.conn.control.LocalAddr()}
}

// Leave forgets session, which was stopped, deleted or redefined, after its
// run has ended. A connection that no session uses any more closes.
func (p *ControlPool) Leave(session string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if m := p.sessions[session]; m != nil {
		delete(p.sessions, session)
		p.part(session, m)
	}
}

// Close closes every connection and waits until they are gone. A run after it
// gets a connection of its own.
func (p *ControlPool) Close() {
	p.mu.Lock()
	p.closed = true
	for _, c := range p.groups {
		c.end(errControlShutdown)
	}
	p.mu.Unlock()
	p.wg.Wait()
}

// acquire returns the connection for a run of session: that of group, which
// connect opens if there is none, or none at all if the run has to open its
// own. An error is the failure to connect, or the end of ctx.
//
//declscope:shared // runShared gets the connection of a run with it
func (p *ControlPool) acquire(ctx context.Context, session, group string, key controlKey, connect func(context.Context) (*sender.Control, error)) (controlLease, error) {
	own := controlLease{release: func() {}}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return own, nil
	}
	m := p.sessions[session]
	if m == nil {
		m = &controlMember{}
		p.sessions[session] = m
	}
	if old := m.conn; old != nil && (old.group != group || old.key != key) {
		p.part(session, m)
	}
	c := p.groups[group]
	if c != nil && c.control != nil && c.control.Err() != nil {
		p.detach(c, nil) // lost, which serve has yet to notice
		c = nil
	}
	if c != nil && c.key != key {
		if others := c.names(session); len(others) > 0 {
			p.separate(session, group, SeparateMismatch, "the connection of the group, used by "+others[0]+", differs: "+key.diff(c.key))
			p.mu.Unlock()
			return own, nil
		}
		p.detach(c, errControlReplaced)
		c = nil
	}
	reused := c != nil && c.control != nil
	if c == nil {
		c = &pooledControl{group: group, key: key, opener: session, ready: make(chan struct{}), members: map[string]*controlMember{}, using: map[string]int{}}
		c.ctx, c.end = context.WithCancelCause(context.Background())
		p.groups[group] = c
		p.wg.Go(func() { p.serve(c, connect) })
	}
	m.conn, c.members[session] = c, m
	c.runs++
	if c.idle != nil {
		c.idle.Stop()
		c.idle = nil
	}
	p.mu.Unlock()

	select {
	case <-c.ready:
	case <-ctx.Done():
		p.mu.Lock()
		if c.opener == session && !c.left {
			c.left = true
			if c.control != nil && !c.control.Shared() {
				c.control.Close()
			}
		}
		p.release(c)
		p.mu.Unlock()
		return own, &client.Error{Stage: client.StageConnect, Err: ctx.Err()}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case c.err != nil:
		return own, c.err
	case c.control.Shared():
		c.using[session]++
		return controlLease{control: c.control, reused: reused, release: func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			if c.using[session]--; c.using[session] == 0 {
				delete(c.using, session)
			}
			if c.control.Err() != nil {
				c.hit = append(c.hit, session)
			}
			p.release(c)
		}}, nil
	}
	p.separate(session, group, SeparateNoISC, "the server does not offer individual_session_control (RFC 5938)")
	if c.opener == session && !c.left {
		return controlLease{control: c.control, release: c.control.Close}, nil
	}
	return own, nil
}

// joined records that the Server accepted a session of the run of session on
// the connection of its group.
//
//declscope:shared // runShared learns it from Accept-Session
func (p *ControlPool) joined(session, group string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if m := p.sessions[session]; m != nil && m.reason != SeparateNone {
		p.log.Info("session shares the control connection of its group again", "session", session, "group", group)
		m.reason, m.detail = SeparateNone, ""
	}
}

// full records that the Server refused one more session on the connection of
// the group of session, whose run goes on with a connection of its own.
//
//declscope:shared // runShared learns it from the refusal
func (p *ControlPool) full(session, group string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	m := p.sessions[session]
	if m == nil {
		return
	}
	p.part(session, m)
	p.separate(session, group, SeparateFull, "the server refused one more session on the connection of the group (accept 4)")
}

// serve opens c and keeps it until it is lost or ended.
func (p *ControlPool) serve(c *pooledControl, connect func(context.Context) (*sender.Control, error)) {
	defer c.end(nil)
	control, err := recovered(func() (*sender.Control, error) { return connect(c.ctx) })
	p.mu.Lock()
	if err == nil && c.ctx.Err() != nil {
		control.Close()
		err = &client.Error{Stage: client.StageConnect, Err: context.Cause(c.ctx)}
	}
	c.control, c.err = control, err
	shared := err == nil && control.Shared()
	if !shared {
		p.detach(c, nil) // the next run tries again
		if err == nil && c.left {
			control.Close()
		}
	}
	close(c.ready)
	p.mu.Unlock()
	if !shared {
		return
	}
	log := p.log.With("group", c.group, "server", c.key.server.String(), "local", control.LocalAddr().String())
	log.Info("shared control connection opened", "session", c.opener)
	select {
	case <-control.Lost():
		p.mu.Lock()
		// The runs may have noticed before.
		hit := slices.AppendSeq(slices.Clone(c.hit), maps.Keys(c.using))
		p.detach(c, nil)
		p.mu.Unlock()
		control.Close()
		if len(hit) == 0 {
			log.Info("shared control connection lost between runs", "err", control.Err())
			return
		}
		slices.Sort(hit)
		log.Warn("shared control connection lost", "sessions", slices.Compact(hit), "err", control.Err())
	case <-c.ctx.Done():
		control.Close()
		p.mu.Lock()
		p.detach(c, nil)
		p.mu.Unlock()
		log.Info("shared control connection closed", "reason", context.Cause(c.ctx).Error())
	}
}

// release ends the use of c by a run. The last one starts the idle time.
// p.mu is held.
func (p *ControlPool) release(c *pooledControl) {
	c.runs--
	if c.runs > 0 || p.groups[c.group] != c {
		return
	}
	if c.control == nil || len(c.members) == 0 {
		p.detach(c, errControlUnused)
		return
	}
	var idle *time.Timer
	idle = time.AfterFunc(controlIdle, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if c.idle == idle { // else a run has come meanwhile
			p.detach(c, errControlIdle)
		}
	})
	c.idle = idle
}

// part takes m, the member named session, off its connection, which ends when
// neither a session nor a run uses it any more. p.mu is held.
func (p *ControlPool) part(session string, m *controlMember) {
	c := m.conn
	if c == nil {
		return
	}
	m.conn = nil
	delete(c.members, session)
	if c.runs == 0 && len(c.members) == 0 && p.groups[c.group] == c {
		p.detach(c, errControlUnused)
	}
}

// detach takes c out of the pool, and ends it when why is set. p.mu is held.
func (p *ControlPool) detach(c *pooledControl, why error) {
	if p.groups[c.group] == c {
		delete(p.groups, c.group)
	}
	if c.idle != nil {
		c.idle.Stop()
		c.idle = nil
	}
	for _, m := range c.members {
		m.conn = nil
	}
	clear(c.members)
	if why != nil {
		c.end(why)
	}
}

// separate records, and logs when it is new, why session has a connection of
// its own. p.mu is held.
func (p *ControlPool) separate(session, group string, reason SeparateReason, detail string) {
	m := p.sessions[session]
	if m.reason != reason || m.detail != detail {
		p.log.Warn("session has a control connection of its own", "session", session, "group", group, "reason", reason.String(), "detail", detail)
	}
	m.reason, m.detail = reason, detail
}
