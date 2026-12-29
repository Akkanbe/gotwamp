package testrun

import (
	"context"
	"errors"
	"fmt"
	"io"
	mrand "math/rand/v2"
	"net"
	"net/netip"
	"syscall"
	"time"

	"github.com/Akkanbe/gotwamp/internal/control/client"
	"github.com/Akkanbe/gotwamp/internal/schedule"
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// Observer is told of the progress of a run besides its packets. Its
// functions may be nil.
type Observer struct {
	// Started is told of the start of the run: at once for Light, after
	// Accept-Session for Full.
	Started func(Start)
	// ControlSetup is told how long a Full run took from connecting to
	// Start-Ack.
	ControlSetup func(time.Duration)
	// Ready is told that the run is set up, and returns when its send
	// schedule starts (sender.WithStart). Without it the run starts at once.
	Ready func(context.Context) (time.Time, error)
}

// Start is what is known of a run when it starts.
type Start struct {
	// Local and Remote are where the run sends from and to.
	Local, Remote netip.AddrPort
	// SID is the TWAMP session identifier; nil for Light.
	SID []byte
	// Negotiation tells which features the run uses.
	Negotiation sender.Negotiation
}

// Runner carries out test runs, in TWAMP Light or Full. The zero value looks
// names up with the system's resolver, opens sockets with tstamp.Listen and
// reports an unsynchronized clock.
type Runner struct {
	// Resolve looks host names up; nil means net.DefaultResolver.
	Resolve func(ctx context.Context, network, host string) ([]netip.Addr, error)
	// Clock reports the state of the local clock.
	Clock func() (synced bool, maxErr time.Duration)
	// TAIOffset reports TAI − UTC, which PTPv2 timestamps need; nil means
	// unknown.
	TAIOffset func() (offset time.Duration, known bool)
	// Listen opens the test sockets; nil means tstamp.Listen. target is the
	// address the socket sends to, or the zero Addr where the local address
	// already follows from the control connection.
	Listen func(network string, local netip.AddrPort, opts tstamp.Options, target netip.Addr) (tstamp.Conn, error)
	// Controls holds the control connections that monitoring sessions share;
	// nil: every run has its own.
	Controls *ControlPool
}

// listen opens a test socket.
func (r *Runner) listen(network string, local netip.AddrPort, opts tstamp.Options, target netip.Addr) (tstamp.Conn, error) {
	if r.Listen != nil {
		return r.Listen(network, local, opts, target)
	}
	return tstamp.Listen(network, local, opts)
}

// Run carries out one run of p with the test parameters cfg (the plan's, or
// the scheduler's for a continuous session). Control protocol failures come
// back as *schedule.StageError. A run with a Count of which no packet could be
// sent fails too, after its summary.
func (r *Runner) Run(ctx context.Context, p *Plan, cfg sender.Config, hooks sender.Hooks, obs Observer) (sender.Summary, error) {
	if obs.Started == nil {
		obs.Started = func(Start) {}
	}
	addr := p.addr
	if !addr.IsValid() {
		var err error
		if addr, err = r.target(ctx, p); err != nil {
			return sender.Summary{}, &schedule.StageError{Stage: "connect", Err: err}
		}
	}
	opts := []sender.Option{sender.WithHooks(hooks)}
	if r.Clock != nil {
		opts = append(opts, sender.WithClock(r.Clock))
	}
	if r.TAIOffset != nil {
		opts = append(opts, sender.WithTAIOffset(r.TAIOffset))
	}
	if obs.Ready != nil {
		opts = append(opts, sender.WithStart(obs.Ready))
	}
	addr, err := tstamp.BoundTarget(addr, cfg.Interface)
	if err != nil {
		return sender.Summary{}, &schedule.StageError{Stage: "connect", Err: err}
	}
	if p.Full {
		return unlessNothingSent(r.runFull(ctx, p, cfg, addr, opts, obs))
	}

	target := netip.AddrPortFrom(addr, p.receiverPort)
	// Light has no control exchange: a socket that cannot be opened is a
	// local failure of the test stage, not a protocol error (B6).
	conn, err := r.openLight(p, target, cfg)
	if err != nil {
		return sender.Summary{}, &schedule.StageError{Stage: "test", Err: err}
	}
	defer conn.Close()
	cfg.Target = target
	snd, err := sender.New(cfg, append(opts, sender.WithConn(conn))...)
	if err != nil {
		return sender.Summary{}, &schedule.StageError{Stage: "test", Err: err}
	}
	defer snd.Close()
	obs.Started(Start{Local: displayLocal(conn.LocalAddr(), target, cfg.Interface), Remote: target, Negotiation: snd.Negotiation()})
	return unlessNothingSent(snd.Run(ctx))
}

// unlessNothingSent makes a run without an error a failure when no packet of it
// could be sent, and adds the cause to the error of one that was stopped.
func unlessNothingSent(sum sender.Summary, err error) (sender.Summary, error) {
	switch {
	case err == nil:
		err = sum.NothingSent()
	case errors.Is(err, context.Canceled):
		s := sum
		s.Aborted = false // NothingSent leaves out an aborted run
		if cause := s.NothingSent(); cause != nil {
			err = nothingSentError{err, cause}
		}
	}
	return sum, err
}

// nothingSentError is that of a run which was stopped while the host could
// send none of its packets. To errors.Is it is that of a stopped run.
//
//declscope:shared // the end of an ad hoc test tells the cause
type nothingSentError struct {
	//declscope:private
	stopped error
	cause   error
}

func (e nothingSentError) Error() string { return fmt.Sprintf("%v: %v", e.stopped, e.cause) }

func (e nothingSentError) Unwrap() error { return e.stopped }

func (r *Runner) runFull(ctx context.Context, p *Plan, cfg sender.Config, addr netip.Addr, opts []sender.Option, obs Observer) (sender.Summary, error) {
	cfg, fc := fullSettings(p, cfg, addr)
	var local netip.AddrPort
	fc.Listen = func(network string, l netip.AddrPort, o tstamp.Options) (tstamp.Conn, error) {
		c, err := r.listen(network, l, o, netip.Addr{})
		if err == nil {
			local = c.LocalAddr()
		}
		return c, err
	}
	begin := time.Now()
	fc.Accepted = func(sid wire.SID, reflector netip.AddrPort, n sender.Negotiation) {
		obs.Started(Start{Local: local, Remote: reflector, SID: sid[:], Negotiation: n})
	}
	// The control setup ends at Start-Ack (gotwamp_sender_control_setup_seconds).
	fc.Started = func() {
		if obs.ControlSetup != nil {
			obs.ControlSetup(time.Since(begin))
		}
	}
	sum, err := r.runShared(ctx, p, cfg, fc, opts)
	return sum, stageError(err)
}

// fullSettings returns the settings of a Full run of p with the parameters
// cfg and the Server at addr.
func fullSettings(p *Plan, cfg sender.Config, addr netip.Addr) (sender.Config, sender.FullConfig) {
	fc := p.fc
	fc.Server = netip.AddrPortFrom(addr, p.ControlPort)
	if p.source.IsValid() {
		cfg.Source = netip.AddrPortFrom(p.source, 0)
	}
	return cfg, fc
}

// stageError makes a failure of the control protocol a *schedule.StageError.
// The stage is a field of its own; the cause keeps the sentinels.
func stageError(err error) error {
	var ce *client.Error
	if errors.As(err, &ce) {
		return &schedule.StageError{Stage: ce.Stage.String(), Accept: int(ce.Accept), Err: ce.Err}
	}
	return err
}

// connectJoint opens the control connection of n Full runs that start and stop
// together. p, whose target is resolved, is the plan of any of them.
//
//declscope:shared // the rows of a comparison run on one
func (r *Runner) connectJoint(ctx context.Context, p *Plan, n int) (*sender.Control, error) {
	addr, err := tstamp.BoundTarget(p.addr, p.Test.Interface)
	if err != nil {
		return nil, &schedule.StageError{Stage: "connect", Err: err}
	}
	cfg, fc := fullSettings(p, p.Test, addr)
	c, err := sender.ConnectJoint(ctx, cfg, fc, n)
	return c, stageError(err)
}

// runShared carries out a Full run on the control connection of p, on that of
// its group, if it has one and shares it, or else on one of its own.
func (r *Runner) runShared(ctx context.Context, p *Plan, cfg sender.Config, fc sender.FullConfig, opts []sender.Option) (sender.Summary, error) {
	if p.control != nil {
		fc.Control = p.control
		return sender.RunFull(ctx, cfg, fc, opts...)
	}
	if p.group == "" || r.Controls == nil {
		return sender.RunFull(ctx, cfg, fc, opts...)
	}
	key, settings := newControlKey(cfg, fc), fc
	connect := func(ctx context.Context) (*sender.Control, error) { return sender.ConnectShared(ctx, cfg, settings) }
	accepted, tell := false, fc.Accepted
	fc.Accepted = func(sid wire.SID, reflector netip.AddrPort, n sender.Negotiation) {
		accepted = true
		if fc.Control != nil && fc.Control.Shared() {
			r.Controls.joined(p.session, p.group)
		}
		tell(sid, reflector, n)
	}
	for again := true; ; again = false {
		lease, err := r.Controls.acquire(ctx, p.session, p.group, key, connect)
		if err != nil {
			return sender.Summary{}, err
		}
		fc.Control = lease.control
		sum, err := func() (sender.Summary, error) {
			defer lease.release() // a panic must not keep the connection
			return sender.RunFull(ctx, cfg, fc, opts...)
		}()
		var ce *client.Error
		if err == nil || accepted || lease.control == nil || !errors.As(err, &ce) {
			return sum, err
		}
		switch {
		case ce.Accept == wire.AcceptPermanentLimit && lease.control.Shared():
			r.Controls.full(p.session, p.group)
			fc.Control = nil
			return sender.RunFull(ctx, cfg, fc, opts...)
		case again && lease.reused && lease.control.Err() != nil && connectionEnded(err):
			// Lost before the run had a session: once more.
		default:
			return sum, err
		}
	}
}

// connectionEnded reports whether err, the failure of a run that asked for its
// session on a shared control connection, says that the connection had ended:
// the connection told so, or the exchange of the run itself met its end, as on
// one that a middlebox dropped while it was idle. A Server that did not answer
// in time is not one of them, and neither is one that broke the protocol.
//
//declscope:shared // a comparison tells with it that a server takes one session only
func connectionEnded(err error) bool {
	switch {
	case errors.Is(err, client.ErrTimeout):
		return false
	case errors.Is(err, client.ErrControlLost), errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return true
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return false // a net.Error too
	}
	// syscall.Errno is a net.Error as well: a reset connection.
	_, ok := errors.AsType[net.Error](err)
	return ok
}

// target resolves the target of p in the address family the plan asks for,
// or that of its source address.
//
//declscope:shared // an ad hoc test resolves its target before it starts (adhoc.go)
func (r *Runner) target(ctx context.Context, p *Plan) (netip.Addr, error) {
	host, ipv, source := p.host, p.ipv, p.source
	resolve := r.Resolve
	if resolve == nil {
		resolve = net.DefaultResolver.LookupNetIP
	}
	network := "ip"
	switch {
	case ipv == "4":
		network = "ip4"
	case ipv == "6":
		network = "ip6"
	case source.IsValid() && source.Is4():
		network = "ip4"
	case source.IsValid():
		network = "ip6"
	}
	addrs, err := resolve(ctx, network, host)
	if err != nil {
		return netip.Addr{}, fmt.Errorf("cannot resolve %q: %w", host, err)
	}
	for _, a := range addrs {
		a = a.Unmap()
		if (network == "ip4" && !a.Is4()) || (network == "ip6" && a.Is4()) {
			continue
		}
		if source.IsValid() && source.Is4() != a.Is4() {
			continue
		}
		return a, nil
	}
	return netip.Addr{}, fmt.Errorf("%q has no %s address", host, map[string]string{"ip": "usable", "ip4": "IPv4", "ip6": "IPv6"}[network])
}

// openLight binds the Sender socket of a Light run: on the configured
// source address or the wildcard, at the fixed Sender Port or a free one of
// the range scanned from a random start.
func (r *Runner) openLight(p *Plan, target netip.AddrPort, cfg sender.Config) (tstamp.Conn, error) {
	network, src := "udp6", netip.IPv6Unspecified()
	if target.Addr().Is4() {
		network, src = "udp4", netip.IPv4Unspecified()
	}
	if p.source.IsValid() {
		src = p.source
	}
	opts := tstamp.Options{
		TTL: cfg.TTL, TOS: cfg.DSCP << 2, DontFragment: cfg.DontFragment, Mode: cfg.Timestamping, ReadBuffer: cfg.ReadBuffer,
		TxTimestamps: cfg.Timestamping != tstamp.ModeUserspace, // T1' (SPEC §8.2)

		BindInterface: cfg.Interface,
	}
	if p.senderPort != 0 {
		return r.listen(network, netip.AddrPortFrom(src, p.senderPort), opts, target.Addr())
	}
	lo, hi := int(p.senderPorts.First), int(p.senderPorts.Last)
	size := hi - lo + 1
	start := mrand.IntN(size) //nolint:gosec // G404: a port choice, not a secret
	var err error
	for i := range size {
		port := uint16(lo + (start+i)%size) //nolint:gosec // G115: within the range by construction
		var c tstamp.Conn
		if c, err = r.listen(network, netip.AddrPortFrom(src, port), opts, target.Addr()); err == nil {
			return c, nil
		}
		if !errors.Is(err, syscall.EADDRINUSE) && !errors.Is(err, syscall.EACCES) {
			return nil, err // no other port would help
		}
	}
	return nil, fmt.Errorf("no usable sender port in %d-%d: %w", lo, hi, err)
}

// displayLocal replaces a wildcard local address with the source address
// the route to target uses, which is what the reflector sees. ifname is the
// interface the socket is bound to, or empty.
func displayLocal(local, target netip.AddrPort, ifname string) netip.AddrPort {
	if !local.Addr().IsUnspecified() {
		return local
	}
	src, err := tstamp.RouteSource(target.Addr(), ifname)
	if err != nil {
		return local
	}
	return netip.AddrPortFrom(src, local.Port())
}

// recovered runs f; a panic in it fails the run instead of the process
// (SPEC §12.2), as the scheduler does for monitoring sessions.
//
//declscope:shared // ad hoc runs and the goroutines of the pool go through it
func recovered[T any](f func() (T, error)) (v T, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = &schedule.StageError{Stage: "internal", Err: fmt.Errorf("panic: %v", p)}
		}
	}()
	return f()
}
