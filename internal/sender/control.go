package sender

import (
	"context"
	"net"
	"net/netip"

	"github.com/Akkanbe/gotwamp/internal/control/client"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// Control is an open control connection to a Server, for the sessions of one
// run, of several at once when it is Shared, or of those that ConnectJoint
// opened it for.
type Control struct {
	// link carries the control commands of a run.
	//
	//declscope:shared // RunFull drives its session with it
	link controlLink
	// local is the local endpoint of the connection.
	//
	//declscope:shared // RunFull binds the test socket to its address
	local netip.AddrPort

	shared *client.Shared // nil: for one run
	close  func()
}

// ConnectShared opens a control connection for the runs of fc and cfg, and of
// every other test whose control settings are the same (SPEC §5.6.1). When the
// Server does not offer Individual Session Control the connection serves one
// run only, which Shared tells. The errors are those of RunFull.
func ConnectShared(ctx context.Context, cfg Config, fc FullConfig) (*Control, error) {
	cfg, fc, err := fc.prepare(cfg)
	if err != nil {
		return nil, err
	}
	c, err := fc.connect(ctx, cfg)
	if err != nil || !c.link.Features().Has(wire.ModeIndividualSessionControl) {
		return c, err
	}
	sh, err := client.NewShared(c.link.(ownLink).Client)
	if err != nil {
		c.Close()
		return nil, err
	}
	return &Control{link: sharedLink{sh}, local: c.local, shared: sh, close: sh.Close}, nil
}

// ConnectJoint opens a control connection for n runs whose control settings
// are those of fc and cfg, and which start and stop together (SPEC §7.7.1).
// Every one of them must be carried out on it, at the same time: none sends a
// packet before all have a session, and each ends when the last one has. When
// one fails before that, the contexts of the others must be canceled. The
// errors are those of RunFull.
func ConnectJoint(ctx context.Context, cfg Config, fc FullConfig, n int) (*Control, error) {
	fc, err := fc.prepareControl(cfg)
	if err != nil {
		return nil, err
	}
	c, err := fc.connect(ctx, cfg)
	if err != nil {
		return nil, err
	}
	c.link = client.NewJoint(c.link.(ownLink).Client, n)
	return c, nil
}

// Shared reports whether the connection can carry several independent runs at
// once.
func (c *Control) Shared() bool { return c.shared != nil }

// LocalAddr returns the local endpoint of the connection.
func (c *Control) LocalAddr() netip.AddrPort { return c.local }

// Lost returns a channel closed when a Shared connection is gone; Err then
// tells why.
func (c *Control) Lost() <-chan struct{} { return c.link.Lost() }

// Err returns why Lost was closed, or nil.
func (c *Control) Err() error { return c.link.Err() }

// Close closes the connection. A run on it loses it.
func (c *Control) Close() { c.close() }

// HangUp is Close for a connection of ConnectJoint that the Server refused a
// session on, when its runs connect again next, each for itself: it waits, a
// second at most, until the Server has closed the connection too (SPEC §5.6.2).
func (c *Control) HangUp(ctx context.Context) {
	if j, ok := c.link.(*client.Joint); ok {
		_ = j.HangUp(ctx)
	}
}

// connect opens the control connection of a prepared run.
//
//declscope:shared // RunFull opens its own connection with it
func (fc FullConfig) connect(ctx context.Context, cfg Config) (*Control, error) {
	tcp, err := fc.dial(ctx, cfg.Source.Addr(), cfg.Interface)
	if err != nil {
		return nil, &client.Error{Stage: client.StageConnect, Err: err}
	}
	c, err := client.Handshake(ctx, tcp, client.Config{
		Timeout: fc.ControlTimeout, MaxCount: fc.MaxPBKDF2Count,
		Modes: fc.Modes, KeyID: fc.KeyID, Passphrase: fc.Passphrase, Features: fc.Features, Required: fc.Required,
	})
	if err != nil {
		return nil, err
	}
	return &Control{link: ownLink{c}, local: localEndpoint(tcp.LocalAddr()), close: func() { _ = c.Close() }}, nil
}

// localEndpoint returns a TCP endpoint with its IP address unmapped, or the
// invalid one for other kinds of endpoints.
func localEndpoint(a net.Addr) netip.AddrPort {
	var ap netip.AddrPort
	if t, ok := a.(*net.TCPAddr); ok {
		ap = t.AddrPort()
	} else {
		ap, _ = netip.ParseAddrPort(a.String())
	}
	return netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())
}

// controlLink is what a run needs of its control connection.
//
//declscope:shared // negotiation.go reads what was negotiated from it
type controlLink interface {
	Greeting() wire.ServerGreeting
	Features() wire.Modes
	Security() wire.SecurityMode
	Request(ctx context.Context, r client.Request) (*client.Session, error)
	// Start starts sess, and Stop stops it. Of the two kinds of stop only
	// Stop-Sessions can tell accept.
	Start(ctx context.Context, sess *client.Session) error
	Stop(ctx context.Context, sess *client.Session, accept wire.Accept) error
	// Release gives up a session that Stop was not called for, without
	// waiting.
	Release(sess *client.Session)
	Lost() <-chan struct{}
	Err() error
}

// ownLink is the connection of a single run.
type ownLink struct{ *client.Client }

// Start uses Start-N-Sessions under Individual Session Control (RFC 5938),
// else Start-Sessions.
func (l ownLink) Start(ctx context.Context, sess *client.Session) error {
	if l.Features().Has(wire.ModeIndividualSessionControl) {
		_, err := l.StartN(ctx, []*client.Session{sess})
		return err
	}
	return l.Client.Start(ctx)
}

// Stop uses Stop-N-Sessions under Individual Session Control, which has no
// Accept to mark the results invalid, else Stop-Sessions.
func (l ownLink) Stop(ctx context.Context, sess *client.Session, accept wire.Accept) error {
	if l.Features().Has(wire.ModeIndividualSessionControl) {
		_, err := l.StopN(ctx, []*client.Session{sess})
		return err
	}
	return l.Client.Stop(ctx, accept)
}

// Release does nothing: the session goes with the connection.
func (ownLink) Release(*client.Session) {}

// sharedLink is a connection that other runs use as well.
type sharedLink struct{ *client.Shared }

func (l sharedLink) Stop(ctx context.Context, sess *client.Session, _ wire.Accept) error {
	return l.Shared.Stop(ctx, sess)
}
