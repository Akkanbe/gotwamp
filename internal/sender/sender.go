// Package sender runs the TWAMP Session-Sender (RFC 5357 §4.1, SPEC §6.5):
// it sends test packets on an absolute schedule, matches the reflected
// packets, and streams per-packet results and run or window summaries.
//
// The same Sender serves TWAMP Light, where it opens its own socket, and
// TWAMP Full, where the control layer binds the Sender Port before
// Request-TW-Session and hands the socket over with [WithConn].
package sender

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	mrand "math/rand/v2"
	"net/netip"
	"sync"
	"time"

	"github.com/Akkanbe/gotwamp/internal/stats"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
	"github.com/Akkanbe/gotwamp/internal/twamp/deviate"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// Defaults of SPEC Appendix A and §9.2.
const (
	DefaultTimeout    = stats.DefaultTimeout
	DefaultPadding    = wire.DefaultPaddingLength
	defaultWindow     = time.Minute
	defaultSpinBefore = 200 * time.Microsecond
)

// Defaults the run reads too (SPEC Appendix A, §8.4).
//
//declscope:shared // DefaultConfig and normalize set them; the run falls back on the errors, and its tests on the interval
const (
	defaultInterval       = 100 * time.Millisecond
	defaultUserspaceError = 50 * time.Microsecond
	defaultKernelError    = 5 * time.Microsecond
)

// maxPadding is the largest padding a Sender accepts, the reflector's
// default max_padding.
const maxPadding = 9000

// PaddingFill selects the content of the Packet Padding.
type PaddingFill uint8

const (
	// PaddingAuto is random for TWAMP Full and STAMP, and zero for TWAMP
	// Light (SPEC §6.2): some Light reflectors read the padding as STAMP TLVs.
	PaddingAuto PaddingFill = iota
	// PaddingRandom fills the padding with pseudo-random octets.
	PaddingRandom
	// PaddingZero fills the padding with zeros.
	PaddingZero
)

// Config describes one test session. Zero durations select the defaults.
type Config struct {
	// Target is the reflector address and its Receiver Port. Only replies
	// from this address and port are accepted.
	Target netip.AddrPort
	// Source is the local address and port to bind. The zero value lets the
	// system choose both. An IPv4-mapped IPv6 address stands for its IPv4
	// address. It is not used with WithConn.
	Source netip.AddrPort
	// Interface binds the socket, and the control connection of RunFull, to a
	// network interface or a VRF (SPEC §6.1.1); empty binds to none. It is
	// not used with WithConn.
	Interface string
	// Count is the number of packets of the run. Zero runs continuously,
	// summarizing every Window, until the context is canceled.
	Count uint32
	// Window is the summary period of a continuous session. Each window
	// holds Window / Interval packets, at least one; with
	// Poisson it lasts Window on average.
	Window time.Duration
	// Interval is the time between the scheduled sends, on average if
	// Poisson is set.
	Interval time.Duration
	// Poisson sends the packets as a Poisson stream: the times between them
	// are exponentially distributed with mean Interval, by the generator of
	// RFC 4656 §5.
	Poisson bool
	// Timeout is how long after T1 a reply is accepted.
	Timeout time.Duration
	// Padding is the length of the Packet Padding in octets, taken as given:
	// zero sends 14-octet packets. DefaultPadding is the usual choice.
	Padding int
	// PaddingFill selects the padding content.
	PaddingFill PaddingFill
	// DSCP is the DSCP of the test packets, 0–63. ECN is always Not-ECT.
	// With WithConn it must match the socket, since the summary compares the
	// DSCP that the reflector reports with it.
	DSCP int
	// TTL is the IP TTL / Hop Limit of the test packets, 1–255. Zero means
	// 255. With WithConn it must match the socket, since hop counts derive
	// from it.
	TTL int
	// DontFragment forbids the fragmentation of the test packets (SPEC
	// §6.1.2). A packet that the host refuses for its size is counted in
	// Summary.NotSentTooLarge and becomes lost; the run goes on. A socket
	// given with WithConn must have been opened with
	// tstamp.Options.DontFragment.
	DontFragment bool
	// SpinBefore is how long before each scheduled send the Sender stops
	// sleeping and spins. Zero means 200 µs; negative disables
	// spinning.
	SpinBefore time.Duration
	// Timestamping is the timestamping mode of the socket. It is not used
	// with WithConn.
	Timestamping tstamp.Mode
	// ReadBuffer is the receive socket buffer in octets; zero means the
	// tstamp default. It is not used with WithConn.
	ReadBuffer int
	// UserspaceError, KernelError and HardwareError are the errors of the
	// timestamping methods added to the clock error in the Error Estimate
	// (SPEC §8.4); the socket's mode picks one. Zero means 50 µs and 5 µs
	// (SPEC appendix A), and KernelError for HardwareError: a card's
	// timestamps are at least as good as the kernel's.
	UserspaceError time.Duration
	KernelError    time.Duration
	HardwareError  time.Duration
	// MethodError, when non-zero, overrides the three, whatever the mode.
	MethodError time.Duration
	// StatelessReflector is set when the reflector copies the Sender
	// Sequence Number (SPEC §6.6 copy_sender). It is ignored by RunFull.
	StatelessReflector bool
	// DropZeroMultiplier discards replies whose Error Estimate has
	// Multiplier 0 instead of accepting them with invalid one-way delays
	// (tolerate_zero_multiplier: false, SPEC §7.6).
	DropZeroMultiplier bool
	// MaxSamples bounds the values each delay metric of a run or window
	// keeps for percentiles. Zero means 100,000 (the stats default).
	MaxSamples int
	// DSCPECNMonitoring reads the S-DSCP-ECN octet at offset 41 of the
	// replies, 81 in the authenticated and encrypted modes (RFC 7750): the
	// DSCP and ECN with which the test packets reached the reflector. A
	// Light reflector must be configured to write it. A Full run asks the
	// server for it (Modes bit 8) and goes on without it where it is not
	// offered. Unauthenticated replies shorter than 44 octets are then
	// malformed.
	DSCPECNMonitoring bool
	// STAMP sends STAMP Session-Sender packets (RFC 8762 §4.2.1, TWAMP Light
	// only): the 44-octet base with SSID, and the Padding, when not zero,
	// as one Extra Padding TLV (RFC 8972 §4.1), which needs at least its
	// 4-octet header. Replies are read as TWAMP replies, which they are on
	// the wire; one carrying another non-zero SSID counts as foreign.
	STAMP bool
	// STAMPAuthenticated is the authenticated mode of STAMP (RFC 8762
	// §4.2.2), for which the reflector must be configured too: 112-octet bases
	// under the HMAC of STAMPKey, in both directions. A reply that fails its
	// HMAC counts as AuthFailed. TLVs other than the padding then get an HMAC
	// TLV, whatever STAMPTLVs.HMAC says (RFC 8972 §4.8).
	STAMPAuthenticated bool
	// STAMPKey is the key of the authenticated mode and of the HMAC TLV that
	// STAMPTLVs.HMAC asks for.
	STAMPKey []byte
	// SSID is the STAMP Session-Sender Identifier (RFC 8972 §3); 0 sends
	// none.
	SSID uint16
	// StopOnZeroSSID ends the run with ErrSSIDNotReturned when a reply to a
	// packet with an SSID has none: the reflector does not support it. Without
	// it such replies are counted (RFC 8972 §3).
	StopOnZeroSSID bool
	// STAMPTLVs are the TLVs of a STAMP packet that ask the reflector for
	// something (RFC 8972 §4), after the base and before the padding. What
	// the replies say is in PacketResult.STAMP and Summary.STAMP; the DSCP
	// and ECN of the Class of Service TLV are reported like those of
	// DSCPECNMonitoring.
	STAMPTLVs wire.TLVRequest
	// PTPv2Timestamps writes T1 in the truncated PTPv2 format of RFC 8186
	// instead of the NTP format. A Full run also asks the server for it
	// (Modes bit 9), and both ends use NTP where it is not offered; a Light
	// or STAMP reflector answers as it is configured. Replies are read in
	// the format their Z bit names in any case.
	PTPv2Timestamps bool
	// LockOSThread pins the send and receive goroutines to OS threads
	// (realtime.lock_os_thread, SPEC §8.6).
	LockOSThread bool
	// TxTimestampWait is how long a reply waits for the kernel transmit
	// timestamp of its packet (tx_timestamp_wait, SPEC §8.2). Zero means
	// 1 ms (SPEC appendix A); negative does not wait.
	TxTimestampWait time.Duration
}

// DefaultConfig returns the configuration of SPEC Appendix A for target.
func DefaultConfig(target netip.AddrPort) Config {
	return Config{
		Target:   target,
		Count:    100,
		Window:   defaultWindow,
		Interval: defaultInterval,
		Timeout:  DefaultTimeout,
		Padding:  DefaultPadding,
		TTL:      255,
	}
}

// Hooks receive the results of a run. Every hook is optional. They are
// called from the goroutine that runs Run, one at a time, and must return
// quickly: replies wait in the socket buffer meanwhile, and a hook that
// blocks holds the run, its cancellation included, until it returns. A
// consumer that may block, such as a network stream, must queue the
// results and drop or fail when the queue is full.
type Hooks struct {
	// Packet is called for every reply from the reflector, duplicates and
	// strays included.
	Packet func(PacketResult)
	// Lost is called when a packet times out.
	Lost func(LostPacket)
	// Summary is called when a run or window completes or is aborted.
	Summary func(Summary)
}

// Option adapts a Sender to TWAMP Full, or injects its dependencies.
type Option func(*options)

type options struct {
	conn tstamp.Conn
	full bool
	// negotiation is what TWAMP-Control settled for a Full session.
	negotiation Negotiation
	security    testSecurity
	layout      testLayout
	rand        io.Reader
	// seed is the seed of the exponential schedule of a Full session; nil
	// takes one from rand.
	seed  io.Reader
	clock func() (synced bool, maxErr time.Duration)
	tai   func() (offset time.Duration, known bool)
	start func(context.Context) (time.Time, error)
	hooks Hooks
}

// WithConn makes the Sender use conn, already bound and configured with the
// TTL and TOS of the session, instead of opening its own socket. TWAMP Full
// binds the Sender Port before Request-TW-Session this way. The Sender
// never closes conn.
func WithConn(conn tstamp.Conn) Option {
	return func(o *options) { o.conn = conn }
}

// withFull marks a session negotiated with TWAMP-Control: PaddingAuto is
// random, and the reflector numbers its packets per session.
//
//declscope:shared // RunFull sets it; the run tests set it to play a Full session
func withFull() Option {
	return func(o *options) { o.full = true }
}

// testSecurity is the protection of the test packets of a TWAMP Full
// session in the authenticated or encrypted mode (RFC 4656 §4.1.2); the
// zero value leaves them unauthenticated.
//
//declscope:shared // RunFull sets it from Accept-Session; the run applies it
type testSecurity struct {
	mode wire.SecurityMode
	keys wire.TestKeys
}

// withSecurity sends and receives the test packets in mode, which takes
// effect only when authenticated or encrypted, with the session's keys.
//
//declscope:shared // RunFull passes the mode it negotiated
func withSecurity(mode wire.SecurityMode, keys wire.TestKeys) Option {
	return func(o *options) {
		if mode := mode.TestMode(); mode == wire.SecurityAuthenticated || mode == wire.SecurityEncrypted {
			o.security = testSecurity{mode: mode, keys: keys}
		}
	}
}

// testMode returns the security mode of the test packets.
func (t testSecurity) testMode() wire.SecurityMode {
	if t.mode == 0 {
		return wire.SecurityUnauthenticated
	}
	return t.mode
}

// testLayout is the RFC 6038 and RFC 7750 layout of the test packets of a
// TWAMP Full session.
//
//declscope:shared // RunFull sets it from Accept-Session; the run checks the reflected octets
type testLayout struct {
	layout       wire.PaddingLayout
	serverOctets uint16
}

// withLayout sends the test packets in the negotiated layout of the session:
// the MBZ octets of Symmetrical Size, and the server octets at the start of
// the padding to be reflected, whose return each reply is checked for.
//
//declscope:shared // RunFull passes what it negotiated
func withLayout(layout wire.PaddingLayout, serverOctets uint16) Option {
	return func(o *options) { o.layout = testLayout{layout: layout, serverOctets: serverOctets} }
}

// withRand sets the source of random padding, and of the seed of an
// exponential schedule in TWAMP Light. The defaults are ChaCha8 seeded from
// crypto/rand, and crypto/rand.
//
//declscope:shared // the padding and schedule tests make the random octets predictable
func withRand(r io.Reader) Option {
	return func(o *options) { o.rand = r }
}

// withScheduleSeed seeds an exponential schedule with the SID of the
// session, as RFC 4656 §5 does: whoever knows the SID can compute the
// schedule.
//
//declscope:shared // RunFull passes the SID of Accept-Session
func withScheduleSeed(sid wire.SID) Option {
	return func(o *options) { o.seed = bytes.NewReader(sid[:]) }
}

// WithClock sets the clock state written into the Error Estimate: whether
// the clock is synchronized and its maximum error. Without it the Sender
// sends the unknown estimate (S clear, Scale 63, Multiplier 255).
func WithClock(status func() (synced bool, maxErr time.Duration)) Option {
	return func(o *options) { o.clock = status }
}

// WithTAIOffset sets the source of the TAI offset (TAI − UTC), which PTPv2
// timestamps are written and read with. Without it, or while it reports that
// the offset is not known, the one-way delays of PTPv2 timestamps are invalid
// (SPEC §8.7).
func WithTAIOffset(tai func() (offset time.Duration, known bool)) Option {
	return func(o *options) { o.tai = tai }
}

// WithStart makes Run call start before its first packet and take the time it
// returns as the start of the send schedule (t0, SPEC §6.5), so that several
// Senders can run by one clock. start may block. An error ends the run before
// it sends anything, without a summary. TWAMP Full calls it after Start-Ack.
func WithStart(start func(context.Context) (time.Time, error)) Option {
	return func(o *options) { o.start = start }
}

// WithHooks sets the receivers of results.
func WithHooks(h Hooks) Option {
	return func(o *options) { o.hooks = h }
}

// Sender is one Session-Sender. Create it with New, call Run once, then
// Close.
type Sender struct {
	cfg     Config
	opts    options
	conn    tstamp.Conn
	ownConn bool
	// packet is the Session-Sender packet; its padding is filled once and
	// the header is rewritten for every send.
	packet []byte
	// deviates are the random numbers of an exponential schedule, else nil.
	deviates *deviate.Source
	used     bool
	// closeOnce makes Close idempotent: closeErr is what the first Close
	// returned.
	closeOnce sync.Once
	closeErr  error
}

// New validates cfg and opens the socket, unless one is given with
// WithConn.
func New(cfg Config, opts ...Option) (*Sender, error) {
	s := &Sender{}
	for _, o := range opts {
		o(&s.opts)
	}
	if err := normalize(&cfg, s.opts.full); err != nil {
		return nil, err
	}
	s.cfg = cfg
	if err := s.fillPadding(); err != nil {
		return nil, err
	}
	if err := s.seedSchedule(); err != nil {
		return nil, err
	}

	if s.opts.conn != nil {
		s.conn = s.opts.conn
		return s, nil
	}
	network := "udp6"
	if cfg.Target.Addr().Is4() {
		network = "udp4"
	}
	conn, err := tstamp.Listen(network, cfg.Source, tstamp.Options{
		TTL:          cfg.TTL,
		TOS:          cfg.DSCP << 2,
		DontFragment: cfg.DontFragment,
		Mode:         cfg.Timestamping,
		ReadBuffer:   cfg.ReadBuffer,
		TxTimestamps: cfg.Timestamping != tstamp.ModeUserspace,

		BindInterface: cfg.Interface,
	})
	if err != nil {
		return nil, fmt.Errorf("sender: open socket: %w", err)
	}
	s.conn, s.ownConn = conn, true
	return s, nil
}

// fillPadding allocates the Session-Sender packet and fills its padding,
// once for the session.
func (s *Sender) fillPadding() error {
	hdr := s.header()
	s.packet = make([]byte, hdr+s.cfg.Padding)
	defer s.finishPadding(hdr)
	fill := s.cfg.PaddingFill
	// RFC 8972 §4.1 wants the Extra Padding TLV "filled by a sequence of
	// pseudorandom numbers", and behind the header of the TLV they cannot be
	// taken for one.
	if fill != PaddingRandom && (fill != PaddingAuto || !s.opts.full && !s.cfg.STAMP) || s.cfg.Padding == 0 {
		return nil
	}
	r := s.opts.rand
	if r == nil {
		var seed [32]byte
		_, _ = rand.Read(seed[:])
		r = mrand.NewChaCha8(seed)
	}
	if _, err := io.ReadFull(r, s.packet[hdr:]); err != nil {
		return fmt.Errorf("sender: fill padding: %w", err)
	}
	return nil
}

// seedSchedule seeds the random numbers of an exponential schedule.
func (s *Sender) seedSchedule() error {
	if !s.cfg.Poisson {
		return nil
	}
	seed := s.opts.seed
	if seed == nil {
		seed = s.opts.rand
	}
	if seed == nil {
		seed = rand.Reader
	}
	var err error
	if s.deviates, err = deviate.New(seed); err != nil {
		return fmt.Errorf("sender: send schedule: %w", err)
	}
	return nil
}

// header returns the length of the Session-Sender header: 14, or 48 in the
// authenticated and encrypted modes, grown by the MBZ octets of Symmetrical
// Size, or the STAMP base of 44 or 112 octets and the TLVs before the padding.
func (s *Sender) header() int {
	if s.cfg.STAMP {
		return stampBase(s.cfg) + s.cfg.STAMPTLVs.Size()
	}
	return s.opts.layout.layout.SenderHeaderSize(s.opts.security.testMode())
}

// finishPadding writes into the filled padding what goes at its start: the
// server octets of RFC 6038, or the header of the STAMP Extra Padding TLV. It
// also writes the other STAMP TLVs, which are before the padding.
func (s *Sender) finishPadding(hdr int) {
	padding := s.packet[hdr:]
	if o := s.opts.layout.serverOctets; o != 0 {
		// Whatever the length to reflect, which the server set aside when it
		// asked for them (RFC 6038 §4.3). The client checked the room.
		binary.BigEndian.PutUint16(padding, o)
	}
	if !s.cfg.STAMP {
		return
	}
	_ = s.cfg.STAMPTLVs.Put(s.packet[stampBase(s.cfg):]) // normalize checked them
	if len(padding) > 0 {
		_ = wire.PutExtraPadding(padding) // and the length
	}
}

// normalize applies the defaults to cfg and validates it.
func normalize(cfg *Config, full bool) error {
	if !cfg.Target.IsValid() || cfg.Target.Port() == 0 {
		return errors.New("sender: target address and port are required")
	}
	cfg.Target = netip.AddrPortFrom(cfg.Target.Addr().Unmap(), cfg.Target.Port())
	if cfg.Source.IsValid() {
		cfg.Source = netip.AddrPortFrom(cfg.Source.Addr().Unmap(), cfg.Source.Port())
	}
	if cfg.Source.IsValid() && cfg.Source.Addr().Is4() != cfg.Target.Addr().Is4() {
		return fmt.Errorf("sender: source %v and target %v differ in address family", cfg.Source, cfg.Target)
	}
	if cfg.Interval <= 0 {
		cfg.Interval = defaultInterval
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = DefaultTimeout
	}
	if cfg.Window <= 0 {
		cfg.Window = defaultWindow
	}
	if cfg.SpinBefore == 0 {
		cfg.SpinBefore = defaultSpinBefore
	}
	if cfg.TTL == 0 {
		cfg.TTL = 255
	}
	if full {
		cfg.StatelessReflector = false
	}
	switch {
	case cfg.STAMP && full:
		return errors.New("sender: stamp is for TWAMP Light; TWAMP Full negotiates its packets")
	case cfg.STAMP && cfg.DSCPECNMonitoring:
		return errors.New("sender: stamp and dscp_ecn_monitoring exclude each other: STAMP keeps offset 41 MBZ")
	case cfg.STAMP && cfg.Padding > 0 && cfg.Padding < 4:
		return fmt.Errorf("sender: stamp padding %d is shorter than the 4-octet Extra Padding TLV header", cfg.Padding)
	case cfg.SSID != 0 && !cfg.STAMP:
		return errors.New("sender: an SSID needs stamp")
	case (len(cfg.STAMPTLVs.Types) > 0 || cfg.STAMPTLVs.HMAC) && !cfg.STAMP:
		return errors.New("sender: stamp tlvs need stamp")
	case cfg.STAMPAuthenticated && !cfg.STAMP:
		return errors.New("sender: the stamp authenticated mode needs stamp")
	case (cfg.STAMPAuthenticated || cfg.STAMPTLVs.HMAC) && len(cfg.STAMPKey) == 0:
		return errors.New("sender: the integrity protection of stamp needs a key")
	case cfg.Padding < 0 || cfg.Padding > maxPadding:
		return fmt.Errorf("sender: padding %d out of range 0-%d", cfg.Padding, maxPadding)
	case cfg.DSCP < 0 || cfg.DSCP > 63:
		return fmt.Errorf("sender: dscp %d out of range 0-63", cfg.DSCP)
	case cfg.TTL < 1 || cfg.TTL > 255:
		return fmt.Errorf("sender: ttl %d out of range 1-255", cfg.TTL)
	case cfg.PaddingFill > PaddingZero:
		return fmt.Errorf("sender: unknown padding fill %d", cfg.PaddingFill)
	case cfg.Timestamping > tstamp.ModeHardware:
		return fmt.Errorf("sender: unknown timestamping mode %v", cfg.Timestamping)
	case cfg.ReadBuffer < 0:
		return fmt.Errorf("sender: read buffer %d is negative", cfg.ReadBuffer)
	case cfg.UserspaceError < 0 || cfg.KernelError < 0 || cfg.HardwareError < 0 || cfg.MethodError < 0:
		return errors.New("sender: timestamping errors must not be negative")
	}
	// "All authenticated STAMP base packets … MUST additionally authenticate
	// the optional TLVs", but for a single Extra Padding TLV (RFC 8972 §4.8).
	if cfg.STAMPAuthenticated && len(cfg.STAMPTLVs.Types) > 0 {
		cfg.STAMPTLVs.HMAC = true
	}
	return checkSTAMPTLVs(cfg.STAMPTLVs)
}

// Run sends the packets and collects their replies, until every packet of a
// run with a Count is decided or the context is canceled. It returns the
// summary of the run, or of the last window of a continuous session.
//
// Canceling ctx aborts the run: the windows still open are summarized with
// Aborted set, their undecided packets counted as Pending, and Run returns
// the context's error with the last summary. Any other error is a failure of
// the socket. Run may be called once.
func (s *Sender) Run(ctx context.Context) (Summary, error) {
	if s.used {
		return Summary{}, errors.New("sender: Run called twice")
	}
	s.used = true
	p := runParams{
		cfg: s.cfg, conn: s.conn, packet: s.packet, clock: s.opts.clock, tai: s.opts.tai, start: s.opts.start, hooks: s.opts.hooks, deviates: s.deviates,
		fresh: s.opts.full, sec: s.opts.security, negotiation: s.Negotiation(),
	}
	if l := s.opts.layout.layout.ReflectLength; l > 0 {
		hdr := s.header()
		p.reflected = s.packet[hdr:min(hdr+int(l), len(s.packet))]
	}
	return runSession(ctx, p)
}

// LocalAddr returns the address and port the Sender sends from.
//
//declscope:ignore overexported // a caller letting New bind the socket learns its port here before Run
func (s *Sender) LocalAddr() netip.AddrPort {
	return s.conn.LocalAddr()
}

// Close closes the socket the Sender opened. A socket given with WithConn
// is left open. Later calls return what the first one did.
func (s *Sender) Close() error {
	s.closeOnce.Do(func() {
		if !s.ownConn {
			return
		}
		if err := s.conn.Close(); err != nil {
			s.closeErr = fmt.Errorf("sender: close: %w", err)
		}
	})
	return s.closeErr
}
