//declscope:namespace sender

package sender

import (
	"context"
	"errors"
	"fmt"
	mrand "math/rand/v2"
	"net"
	"net/netip"
	"syscall"
	"time"

	"github.com/Akkanbe/gotwamp/internal/control/client"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// Defaults of a Full run (SPEC §5.1, §5.6, §5.9, appendix A).
const (
	defaultControlPort    = 862
	defaultControlTimeout = client.DefaultTimeout
)

// TCP keepalive of the control connection (SPEC §5.1, the Junos defaults).
const (
	keepAliveIdle     = 120 * time.Second
	keepAliveInterval = 5 * time.Second
	keepAliveCount    = 6
)

// stopTimeout bounds sending Stop-Sessions after the run's context ended. It
// leaves room in the 5 s that gotwampd has to shut down (SPEC §9.1).
const stopTimeout = 2 * time.Second

// silenceLimit bounds the windows without a reply after which a continuous run
// on a Shared connection ends: as many as fit in it, but at least one (SPEC
// §5.6.1). It is below the 900 s after which a Server ends a session that gets
// no packets, by default (REFWAIT).
const silenceLimit = 10 * time.Minute

// ErrNoReply ends a continuous run on a Shared connection whose windows had no
// reply for up to 10 minutes. The Server may have ended the session, which it
// does not tell; the next run gets a new one.
var ErrNoReply = errors.New("the server may have ended the session")

// PortRange is an inclusive range of UDP ports.
type PortRange struct {
	Low, High uint16
}

// defaultSenderPorts is where the Sender Port of a Full run comes from: the
// ports both SR Linux / Junos Evolved (49152–65535) and IOS-XR (≤ 57343)
// accept (CMP-21).
var defaultSenderPorts = PortRange{Low: 49152, High: 57343}

// FullConfig holds the TWAMP-Control side of a Full run. Zero values take
// the defaults; the test packets are described by Config, whose Target is
// set from Accept-Session.
type FullConfig struct {
	// Control, when set, is an open control connection to Server that
	// carries the run, made by ConnectShared or ConnectJoint with the same
	// settings. The run leaves it open. Nil: the run opens one of its own.
	Control *Control
	// Server is the TWAMP-Control server. Port 0 means 862.
	Server netip.AddrPort
	// ControlTimeout bounds connecting and every control exchange.
	ControlTimeout time.Duration
	// MaxPBKDF2Count is the largest Count of a Server Greeting accepted (RFC
	// 5357 §6); 0 means 32768.
	MaxPBKDF2Count uint32
	// ControlDSCP is the DSCP of the control connection, 0–63 (CMP-16).
	ControlDSCP int
	// SenderPort fixes the Sender Port (CMP-14); 0 picks a free one from
	// SenderPorts.
	SenderPort uint16
	// SenderPorts is the range the Sender Port is picked from (CMP-21).
	SenderPorts PortRange
	// ReceiverPort is the port asked of the reflector; 0 asks for the Sender
	// Port (CMP-03).
	ReceiverPort uint16
	// ZeroAddresses sends zero Sender and Receiver Addresses (CMP-01).
	ZeroAddresses bool
	// StartTimeNow sends the current time as Start Time instead of 0 (CMP-02).
	StartTimeNow bool
	// RejectAlternatePort fails the run when the server offers another
	// Receiver Port (accept_alternate_port: false, CMP-04).
	RejectAlternatePort bool
	// EndDelay is the wait between the end of the run and Stop-Sessions
	// (CMP-18).
	EndDelay time.Duration
	// Dial opens the control connection from local (invalid: any address);
	// nil dials TCP with keepalive and ControlDSCP, on Config.Interface.
	Dial func(ctx context.Context, local netip.Addr, server netip.AddrPort) (net.Conn, error)
	// Listen opens the Sender socket; nil means tstamp.Listen.
	Listen func(network string, local netip.AddrPort, opts tstamp.Options) (tstamp.Conn, error)
	// Accepted, when set, is called once the server has accepted the
	// session, before Start-Sessions, with its SID, the reflector address
	// and port the test packets go to, and the features in use.
	Accepted func(sid wire.SID, reflector netip.AddrPort, n Negotiation)
	// Started, when set, is called once Start-Ack has accepted the start,
	// just before the first test packet: the end of the control setup.
	Started func()
	// Modes are the security modes accepted, of which the strongest the
	// server offers is used (RFC 4656 §3.1, RFC 5618); zero means
	// unauthenticated only.
	Modes wire.Modes
	// KeyID and Passphrase are the shared secret of the authenticated,
	// encrypted and mixed modes.
	KeyID      string
	Passphrase []byte
	// Features are the TWAMP extensions to use where the server offers
	// them, of client.FeatureModes: under Individual Session Control the
	// session starts and stops by SID (RFC 5938); Symmetrical Size and
	// Reflect Octets shape the test packets (RFC 6038). DSCP and ECN
	// Monitoring (RFC 7750) is asked for with Config.DSCPECNMonitoring, and
	// PTPv2 Timestamp (RFC 8186) with Config.PTPv2Timestamps; their bits here
	// do the same. Summary.Negotiation tells which are in use.
	Features wire.Modes
	// Required are the extensions the run cannot do without, of
	// client.FeatureModes: it asks for them as for Features, and fails with
	// client.ErrExtensionNotOffered, before any session, when the server
	// lacks one.
	Required wire.Modes
	// OctetsToReflect and PaddingToReflect are the Reflect Octets fields of
	// the request (RFC 6038 §4.2); they need that mode. The replies are
	// checked for the reflected padding (Summary.ReflectedMismatch).
	OctetsToReflect  uint16
	PaddingToReflect uint16
}

// withDefaults returns fc with zero values replaced by the defaults.
func (fc FullConfig) withDefaults() FullConfig {
	if fc.Server.Port() == 0 {
		fc.Server = netip.AddrPortFrom(fc.Server.Addr(), defaultControlPort)
	}
	fc.Server = netip.AddrPortFrom(fc.Server.Addr().Unmap(), fc.Server.Port())
	if fc.ControlTimeout <= 0 {
		fc.ControlTimeout = defaultControlTimeout
	}
	if fc.SenderPorts == (PortRange{}) {
		fc.SenderPorts = defaultSenderPorts
	}
	if fc.Listen == nil {
		fc.Listen = tstamp.Listen
	}
	return fc
}

func (fc FullConfig) validate() error {
	switch {
	case !fc.Server.Addr().IsValid():
		return errors.New("sender: control server address is required")
	case fc.ControlDSCP < 0 || fc.ControlDSCP > 63:
		return fmt.Errorf("sender: control dscp %d out of range 0-63", fc.ControlDSCP)
	case fc.SenderPorts.Low == 0 || fc.SenderPorts.Low > fc.SenderPorts.High:
		return fmt.Errorf("sender: sender port range %d-%d is empty or starts at 0", fc.SenderPorts.Low, fc.SenderPorts.High)
	case fc.EndDelay < 0:
		return fmt.Errorf("sender: end delay %v is negative", fc.EndDelay)
	}
	return nil
}

// checkReflection rejects Reflect Octets fields that no negotiation can
// accept (RFC 6038 §4.2): set without asking for Reflect Octets, or with a
// padding too short in every security mode fc.Modes allows. The mode and
// features the server negotiates are checked again in the session request:
// Symmetrical Size, without which the padding must be longer, may not be
// among them. DSCP and ECN Monitoring needs more padding only together with
// Symmetrical Size (2 octets instead of 1 past those to be reflected).
func (fc FullConfig) checkReflection(padding int) error {
	if fc.OctetsToReflect == 0 && fc.PaddingToReflect == 0 {
		return nil
	}
	if !fc.Features.Has(wire.ModeReflectOctets) {
		return errors.New("octets to reflect need the reflect octets feature")
	}
	layout := wire.PaddingLayout{SymmetricalSize: fc.Features.Has(wire.ModeSymmetricalSize), ReflectLength: fc.PaddingToReflect}
	modes := fc.Modes
	if modes == 0 {
		modes = wire.ModeUnauthenticated
	}
	var errs []error
	for _, m := range []wire.SecurityMode{wire.SecurityUnauthenticated, wire.SecurityAuthenticated, wire.SecurityEncrypted, wire.SecurityMixed} {
		if !modes.Has(m.Mode()) {
			continue
		}
		err := layout.Validate(m.TestMode(), uint32(padding)) //nolint:gosec // G115: 0..maxPadding, checked by normalize
		if err == nil {
			return nil
		}
		errs = append(errs, fmt.Errorf("%v: %w", m, err))
	}
	return fmt.Errorf("padding to reflect: %w", errors.Join(errs...))
}

// RunFull carries out one TWAMP Full run on its own control connection, or
// on fc.Control (SPEC §5.6): it connects, binds the Sender Port, negotiates the session,
// starts it, runs the Session-Sender as Run does, and sends Stop-Sessions,
// also when ctx is canceled (SPEC §4.4). cfg.Target is ignored: test
// packets go to the address and port of Accept-Session.
//
// Errors of the control protocol, including a failed connect, are
// *client.Error, whose Stage and Accept tell what failed (SPEC §10.4 exit
// code 4). A canceled ctx returns its error with the aborted summary; once
// the packets are all decided, a cancellation only cuts EndDelay short.
// When the control connection is lost before Stop-Sessions is sent (with
// Individual Session Control, before its Stop-N-Ack arrives), the summary
// is marked invalid and comes with an error matching client.ErrControlLost;
// a failed Stop-Sessions marks it invalid too. ErrNoReply ends a continuous
// run on a Shared connection, whose results stay valid.
func RunFull(ctx context.Context, cfg Config, fc FullConfig, opts ...Option) (Summary, error) {
	cfg, fc, err := fc.prepare(cfg)
	if err != nil {
		return Summary{}, err
	}
	control := fc.Control
	if control == nil {
		if control, err = fc.connect(ctx, cfg); err != nil {
			return Summary{}, err
		}
		defer control.Close()
	}
	c := control.link
	// Without the mode the reflector does not send the S-DSCP-ECN octet: the
	// run goes on without it, as without the other extensions.
	cfg.DSCPECNMonitoring = c.Features().Has(wire.ModeDSCPECNMonitoring)
	// A server that does not offer PTPv2 timestamps can read NTP ones only
	// (RFC 8186 §2): the sender falls back too.
	cfg.PTPv2Timestamps = c.Features().Has(wire.ModePTPv2Timestamp)
	negotiation := negotiated(c, fc.Features)

	conn, err := fc.bindSender(control.local.Addr(), cfg)
	if err != nil {
		return Summary{}, err
	}
	defer conn.Close()

	req := client.Request{
		SenderPort:       conn.LocalAddr().Port(),
		ReceiverPort:     fc.ReceiverPort,
		ZeroAddresses:    fc.ZeroAddresses,
		PaddingLength:    uint32(cfg.Padding), //nolint:gosec // 0..MaxPadding, checked by normalize
		Timeout:          cfg.Timeout,
		DSCP:             uint8(cfg.DSCP), //nolint:gosec // 0..63, checked by normalize
		OctetsToReflect:  fc.OctetsToReflect,
		PaddingToReflect: fc.PaddingToReflect,

		RejectAlternatePort: fc.RejectAlternatePort,
	}
	if fc.StartTimeNow {
		req.StartTime = time.Now()
	}
	sess, err := c.Request(ctx, req)
	if err != nil {
		return Summary{}, err
	}
	defer c.Release(sess) // when the run does not come to its stop
	if fc.Accepted != nil {
		fc.Accepted(sess.SID, sess.Reflector, negotiation)
	}
	cfg.Target = sess.Reflector
	cfg.Source = netip.AddrPort{}
	// Results collected when the control connection was lost are kept but
	// marked invalid (SPEC §5.6), in the summaries the hooks get too, which
	// also carry the SID. A completed window of a continuous run is
	// reported at once; the summary of a bounded run and those of aborted
	// windows wait for the end of the session, which can still mark them
	// invalid, so that the hooks get what RunFull returns.
	var o options
	for _, f := range opts {
		f(&o)
	}
	runCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	renews := cfg.Count == 0 && control.Shared()
	var silent time.Duration // the windows without a reply up to now
	var held []Summary
	report := o.hooks.Summary
	if report != nil || renews {
		h := o.hooks
		h.Summary = func(s Summary) {
			if silent += cfg.Window; s.Received+s.Late+s.Stray+s.Malformed+s.AuthFailed > 0 {
				silent = 0
			}
			// The last reply may be almost a window older than silent tells.
			if renews && silent > 0 && silent+cfg.Window > silenceLimit {
				cancel(&client.Error{Stage: client.StageTest, Err: fmt.Errorf("no reply for %v, %w", silent, ErrNoReply)})
			}
			if report == nil {
				return
			}
			s.SID = sess.SID
			s.Invalid = s.Invalid || c.Err() != nil
			if cfg.Count > 0 || s.Aborted {
				held = append(held, s)
				return
			}
			report(s)
		}
		opts = append(opts, WithHooks(h))
	}
	snd, err := New(cfg, append(opts, WithConn(conn), withFull(), withScheduleSeed(sess.SID), withNegotiation(negotiation), withSecurity(sess.Security, sess.TestKeys), withLayout(sess.Layout, sess.ServerOctets))...)
	if err != nil {
		return Summary{}, err
	}
	if err := c.Start(ctx, sess); err != nil {
		return Summary{}, err
	}
	if fc.Started != nil {
		fc.Started()
	}

	go func() {
		select {
		case <-c.Lost():
			cancel(c.Err())
		case <-runCtx.Done():
		}
	}()
	sum, runErr := snd.Run(runCtx)
	sum.SID = sess.SID
	// An error other than the cancellation of ctx is a failure of the
	// socket, which Stop-Sessions reports to the server.
	failed := runErr != nil && (ctx.Err() == nil || !errors.Is(runErr, context.Cause(ctx)))
	if failed {
		// Not at the return: on a connection of several runs Stop waits for
		// the others (SPEC §5.6.2).
		_ = conn.Close()
	}
	if runErr == nil && fc.EndDelay > 0 && c.Err() == nil {
		select {
		case <-time.After(fc.EndDelay):
		case <-ctx.Done():
		case <-c.Lost():
		}
	}
	var stopErr error
	if c.Err() == nil {
		accept := wire.AcceptOK
		if failed {
			accept = wire.AcceptFailure
		}
		stopCtx, stopCancel := context.WithTimeout(context.WithoutCancel(ctx), stopTimeout)
		stopErr = c.Stop(stopCtx, sess, accept)
		stopCancel()
	}
	// A control connection lost during the run or before Stop-Sessions was
	// sent (Stop-Sessions has no acknowledgment; with Individual Session
	// Control, before the Stop-N-Ack arrived), or a failed Stop-Sessions,
	// leaves the results invalid (SPEC §5.6). A socket failure aborts the
	// run without that mark, as in a Light run.
	lost := c.Err()
	switch {
	case lost != nil:
		runErr = lost
	case runErr == nil:
		runErr = stopErr
	}
	invalid := lost != nil || stopErr != nil
	sum.Invalid = sum.Invalid || invalid
	for _, s := range held {
		s.Invalid = s.Invalid || invalid
		report(s)
	}
	return sum, runErr
}

// prepare fills in the defaults of a run and checks it, before any I/O.
//
//declscope:shared // ConnectShared (control.go) prepares the settings as a run does
func (fc FullConfig) prepare(cfg Config) (Config, FullConfig, error) {
	fc, err := fc.prepareControl(cfg)
	if err != nil {
		return cfg, fc, err
	}
	check := cfg
	check.Target = fc.Server
	if err := normalize(&check, true); err != nil {
		return cfg, fc, err
	}
	if err := fc.checkReflection(check.Padding); err != nil {
		return cfg, fc, &client.Error{Stage: client.StageRequest, Err: err}
	}
	cfg.Timeout, cfg.Source, cfg.Window = check.Timeout, check.Source, check.Window
	return cfg, fc, nil
}

// prepareControl is prepare for what belongs to the control connection.
//
//declscope:shared // ConnectJoint (control.go) connects before it knows the test packets of each run
func (fc FullConfig) prepareControl(cfg Config) (FullConfig, error) {
	fc = fc.withDefaults()
	if err := fc.validate(); err != nil {
		return fc, err
	}
	fc.Features |= fc.Required
	if cfg.DSCPECNMonitoring {
		fc.Features |= wire.ModeDSCPECNMonitoring
	}
	if cfg.PTPv2Timestamps {
		fc.Features |= wire.ModePTPv2Timestamp
	}
	// The security settings fail here rather than after connecting, with
	// the stage Handshake gives them; the reflection settings (prepare) keep
	// the stage of the session request.
	if err := (client.Config{Modes: fc.Modes, KeyID: fc.KeyID, Passphrase: fc.Passphrase, Features: fc.Features}).Validate(); err != nil {
		return fc, &client.Error{Stage: client.StageSetup, Err: err}
	}
	return fc, nil
}

// dial opens the control connection, from local when it is valid and through
// the interface ifname when it is not empty.
//
//declscope:shared // connect (control.go) opens the connection with it
func (fc FullConfig) dial(ctx context.Context, local netip.Addr, ifname string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, fc.ControlTimeout)
	defer cancel()
	if fc.Dial != nil {
		return fc.Dial(ctx, local, fc.Server)
	}
	d := net.Dialer{
		KeepAliveConfig: net.KeepAliveConfig{Enable: true, Idle: keepAliveIdle, Interval: keepAliveInterval, Count: keepAliveCount},
	}
	if local.IsValid() {
		d.LocalAddr = net.TCPAddrFromAddrPort(netip.AddrPortFrom(local, 0))
	}
	tos, v6 := fc.ControlDSCP<<2, !fc.Server.Addr().Is4()
	d.Control = func(_, _ string, rc syscall.RawConn) error {
		if ifname != "" {
			if err := tstamp.BindToInterface(rc, ifname); err != nil {
				return err
			}
		}
		if tos != 0 {
			return setTOS(rc, tos, v6)
		}
		return nil
	}
	return d.DialContext(ctx, "tcp", fc.Server.String())
}

// bindSender binds the Sender Port on the local address of the control
// connection: SenderPort when fixed, else a free port of SenderPorts scanned
// from a random start.
func (fc FullConfig) bindSender(local netip.Addr, cfg Config) (tstamp.Conn, error) {
	network := "udp6"
	if local.Is4() {
		network = "udp4"
	}
	opts := tstamp.Options{
		TTL: cfg.TTL, TOS: cfg.DSCP << 2, DontFragment: cfg.DontFragment, Mode: cfg.Timestamping, ReadBuffer: cfg.ReadBuffer,
		TxTimestamps: cfg.Timestamping != tstamp.ModeUserspace, // T1' (SPEC §8.2)

		BindInterface: cfg.Interface,
	}
	if fc.SenderPort != 0 {
		conn, err := fc.Listen(network, netip.AddrPortFrom(local, fc.SenderPort), opts)
		if err != nil {
			return nil, fmt.Errorf("sender: bind sender port %d: %w", fc.SenderPort, err)
		}
		return conn, nil
	}
	r := fc.SenderPorts
	size := int(r.High) - int(r.Low) + 1
	start := mrand.IntN(size) //nolint:gosec // port choice, not a secret
	var err error
	for i := range size {
		port := uint16(int(r.Low) + (start+i)%size) //nolint:gosec // within r by construction
		var conn tstamp.Conn
		if conn, err = fc.Listen(network, netip.AddrPortFrom(local, port), opts); err == nil {
			return conn, nil
		}
		if !errors.Is(err, syscall.EADDRINUSE) && !errors.Is(err, syscall.EACCES) {
			break
		}
	}
	return nil, fmt.Errorf("sender: bind a sender port in %d-%d: %w", r.Low, r.High, err)
}
