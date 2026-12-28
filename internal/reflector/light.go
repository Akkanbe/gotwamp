//declscope:namespace light

// Package reflector implements the Session-Reflector of gotwampd.
//
// The Full reflector (full.go, SPEC §6.4) answers in the sessions that the
// TWAMP-Control server opens.
//
// The Light reflector (SPEC §6.6) answers TWAMP-Test packets on preconfigured
// UDP listeners without TWAMP-Control. Reflecting one packet (SPEC §6.4) is
// split into the part every reflector shares, in core.go, and what is
// particular to Light: the ACL, the per-source rate limit and the flow table
// that numbers the replies of each 4-tuple, and the TLVs and sessions of STAMP
// (stamp.go, SPEC §6.7).
package reflector

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"sync"
	"time"

	"github.com/Akkanbe/gotwamp/internal/control/server"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// Sweep interval bounds for expiring flows and rate-limit buckets.
const (
	minSweep = time.Second
	maxSweep = time.Minute
)

// Deps are the collaborators of the Light and the Full reflector.
type Deps struct {
	// Listen opens a UDP socket; nil means tstamp.Listen.
	Listen func(network string, local netip.AddrPort, opts tstamp.Options) (tstamp.Conn, error)
	// Clock reports the clock state for the Error Estimate; nil sends
	// errest.Unknown.
	Clock ClockState
	// TAIOffset reports TAI − UTC and whether it is known, for the replies
	// with PTPv2 timestamps (SPEC §8.7); nil means unknown.
	TAIOffset func() (offset time.Duration, known bool)
	// Logger receives operational messages; nil discards them.
	Logger *slog.Logger
	// Hook takes part in every Light reply (SPEC §13); nil means none. The Full reflector does not use it.
	//
	//declscope:ignore overexported // the extension point of SPEC §13, exercised by the tests
	Hook Hook
	// HostAddresses lists the addresses of the interfaces of this host and
	// their VRFs, to tell the reflector's own (SPEC §6.6); nil means
	// tstamp.HostAddresses.
	//
	//declscope:ignore overexported // the tests replace the addresses of the machine they run on
	HostAddresses func() ([]tstamp.HostAddress, map[int]int, error)
	// InterfaceIndex returns the index of the interface that a listener is
	// bound to; nil means tstamp.InterfaceIndex.
	//
	//declscope:ignore overexported // the tests replace the interfaces of the machine they run on
	InterfaceIndex func(name string) (int, error)
}

// ListenerStatus is the state of one Light listener.
type ListenerStatus struct {
	// Address is the bound address and port.
	Address netip.AddrPort
	// Interface is the network interface or VRF the listener is bound to, or
	// empty.
	Interface string
	// Timestamping is the receive timestamping in effect.
	Timestamping tstamp.Mode
	// Counters are the packet counters of the listener.
	Counters Counters
}

// Status is a snapshot of the Light reflector.
type Status struct {
	// Listeners are in configuration order.
	Listeners []ListenerStatus
	// Counters sum the counters of every listener.
	Counters Counters
	// FlowsActive is the number of flows with state.
	FlowsActive int
	// FlowsOverflow counts packets of new flows handled statelessly
	// because the flow table was full, or their source had its share of it.
	FlowsOverflow uint64
}

// Light is a TWAMP Light reflector.
type Light struct {
	cfg       Config
	clock     ClockState
	taiOffset func() (time.Duration, bool)
	log       *slog.Logger
	listeners []*listener
	flows     *flowTable
	limiter   *rateLimiter // nil when unlimited
	acl       []netip.Prefix
	hook      Hook
	unsent    unsentReplies
	own       ownAddresses

	// mu guards the lifecycle fields below it.
	mu      sync.Mutex
	serving bool               // Serve has been called
	closed  bool               // Close has been called
	stop    context.CancelFunc // ends a running Serve; nil before Serve
	served  chan struct{}      // closed when Serve returns; nil before Serve

	closeOnce sync.Once
	closeErr  error
}

// listener is one bound socket and its counters.
type listener struct {
	conn     tstamp.Conn
	addr     netip.AddrPort
	ifname   string // the interface it is bound to, or empty
	own      *ownListener
	counters counters
}

// ListenLight validates cfg, applying its defaults, and binds every listener.
// Call Serve to start reflecting, or Close to release the sockets.
func ListenLight(cfg Config, deps Deps) (*Light, error) {
	cfg = cfg.WithDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	listen := deps.Listen
	if listen == nil {
		listen = tstamp.Listen
	}
	l := &Light{
		cfg:       cfg,
		clock:     deps.Clock,
		taiOffset: deps.TAIOffset,
		log:       deps.Logger,
		flows:     newFlowTable(cfg),
		acl:       make([]netip.Prefix, len(cfg.ACL)),
		hook:      deps.Hook,
	}
	if l.log == nil {
		l.log = slog.New(slog.DiscardHandler)
	}
	l.own.log, l.own.read = l.log, deps.HostAddresses
	if l.own.read == nil {
		l.own.read = tstamp.HostAddresses
	}
	indexOf := deps.InterfaceIndex
	if indexOf == nil {
		indexOf = tstamp.InterfaceIndex
	}
	l.unsent.log, l.unsent.dontFragment = l.log, cfg.DontFragment
	if cfg.RateLimitPPS > 0 {
		l.limiter = newRateLimiter(cfg.RateLimitPPS)
	}
	for i, p := range cfg.ACL {
		l.acl[i] = unmapPrefix(p)
	}
	opts := tstamp.Options{TTL: cfg.TTL, DontFragment: cfg.DontFragment, Mode: cfg.Timestamping, ReadBuffer: cfg.ReadBuffer}
	if cfg.DSCPPolicy == DSCPFixed {
		opts.TOS = int(cfg.DSCPFixed) << 2
	}
	for i, addr := range cfg.Listeners {
		network := "udp6"
		if addr.Addr().Unmap().Is4() {
			network = "udp4"
			addr = netip.AddrPortFrom(addr.Addr().Unmap(), addr.Port())
		}
		opts.BindInterface = cfg.listenerInterface(i)
		conn, err := listen(network, addr, opts)
		if err != nil {
			err = fmt.Errorf("light reflector: listen %v: %w", addr, err)
			return nil, errors.Join(err, l.Close())
		}
		ln := &listener{conn: conn, addr: conn.LocalAddr(), ifname: opts.BindInterface}
		index := 0
		if ln.ifname != "" {
			index, _ = indexOf(ln.ifname) // the socket has just been bound to it
		}
		ln.own = l.own.add(ln.addr, index)
		l.listeners = append(l.listeners, ln)
	}
	return l, nil
}

// unmapPrefix turns an IPv4-mapped IPv6 prefix into the IPv4 prefix it
// stands for, so that it matches the unmapped source addresses.
func unmapPrefix(p netip.Prefix) netip.Prefix {
	if !p.Addr().Is4In6() || p.Bits() < 96 {
		return p.Masked()
	}
	return netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96).Masked()
}

// Addrs returns the bound address of every listener, in configuration order.
func (l *Light) Addrs() []netip.AddrPort {
	out := make([]netip.AddrPort, len(l.listeners))
	for i, ln := range l.listeners {
		out[i] = ln.addr
	}
	return out
}

// Serve reflects packets until ctx is done or Close is called, then closes
// the listeners and returns. It may be called once, and not after Close.
func (l *Light) Serve(ctx context.Context) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	l.mu.Lock()
	switch {
	case l.serving:
		l.mu.Unlock()
		return errors.New("light reflector: Serve called twice")
	case l.closed:
		l.mu.Unlock()
		return errors.New("light reflector: Serve called after Close")
	}
	served := make(chan struct{})
	l.serving, l.stop, l.served = true, stop, served
	l.mu.Unlock()
	defer close(served)

	var wg sync.WaitGroup
	for _, ln := range l.listeners {
		wg.Go(func() { l.serveListener(ln) })
	}
	wg.Go(func() { l.sweep(ctx) })

	<-ctx.Done()
	err := l.closeListeners()
	wg.Wait()
	return err
}

// Close closes every listener and, when Serve is running, ends it and waits
// for it to return. It may be called before Serve, more than once and
// concurrently, but not from a Hook: Serve waits for the goroutine that runs
// the Hook.
func (l *Light) Close() error {
	l.mu.Lock()
	l.closed = true
	stop, served := l.stop, l.served
	l.mu.Unlock()
	if stop != nil {
		stop()
	}
	err := l.closeListeners()
	if served != nil {
		<-served
	}
	return err
}

// closeListeners closes every listener socket once, and returns the same
// result on later calls.
func (l *Light) closeListeners() error {
	l.closeOnce.Do(func() {
		var errs []error
		for _, ln := range l.listeners {
			if err := ln.conn.Close(); err != nil {
				errs = append(errs, fmt.Errorf("light reflector: close %v: %w", ln.addr, err))
			}
		}
		l.closeErr = errors.Join(errs...)
	})
	return l.closeErr
}

// Status returns the counters and flow counts.
func (l *Light) Status() Status {
	var s Status
	for _, ln := range l.listeners {
		c := ln.counters.snapshot()
		s.Listeners = append(s.Listeners, ListenerStatus{Address: ln.addr, Interface: ln.ifname, Timestamping: ln.conn.Mode(), Counters: c})
		s.Counters.add(c)
	}
	s.FlowsActive, s.FlowsOverflow = l.flows.stats()
	return s
}

// Flows returns a snapshot of the flows that have not expired, unordered.
func (l *Light) Flows() []Flow {
	return l.flows.list(time.Now())
}

// sweep forgets idle flows and rate-limit buckets until ctx is done.
func (l *Light) sweep(ctx context.Context) {
	t := time.NewTicker(min(max(l.cfg.FlowTimeout/10, minSweep), maxSweep))
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			l.flows.expire(now)
			if l.limiter != nil {
				l.limiter.sweep(now)
			}
		}
	}
}

// serveListener reads and reflects packets of one listener until its socket
// is closed.
func (l *Light) serveListener(ln *listener) {
	// One octet more than the largest accepted packet detects longer ones;
	// the buffer must also hold the longest reply header that is not that of
	// the request.
	buf := make([]byte, max(l.cfg.MaxPacketSize+1, wire.ReflectorDSCPECNHeaderSize))
	est := estimator{clock: l.clock, taiOffset: l.taiOffset, methodError: reflectorMethodError(l.cfg.UserspaceError, l.cfg.KernelError)}
	keys := stampKeyring{keys: l.cfg.STAMPKeys}
	errs := readErrors{log: l.log}
	for {
		n, from, rx, err := ln.conn.ReadFrom(buf)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			if !errors.Is(err, os.ErrDeadlineExceeded) {
				errs.failed("light reflector: read failed", err, "listener", ln.addr)
			}
			continue
		}
		if rx.At.IsZero() {
			rx.At = time.Now()
		}
		l.handle(ln, &est, &keys, buf, n, from, rx)
	}
}

// handle reflects one received datagram (SPEC §6.4 steps 2–9).
func (l *Light) handle(ln *listener, est *estimator, keys *stampKeyring, buf []byte, n int, from netip.AddrPort, rx tstamp.RxMeta) {
	ln.counters.received.Add(1)
	src := from.Addr().Unmap()
	if !l.allowed(src) {
		ln.counters.dropped[DropACL].Add(1)
		return
	}
	// local is where the packet arrived: the listener's address, or for a
	// listener on the wildcard the destination the socket reported. It keys
	// the flow and is the source of the reply (SPEC §6.1, §6.6).
	local, replyFrom := ln.addr, netip.Addr{}
	if ln.addr.Addr().IsUnspecified() && rx.Dst.IsValid() {
		replyFrom = rx.Dst.Unmap()
		local = netip.AddrPortFrom(replyFrom, ln.addr.Port())
	}
	if l.own.has(from, local.Addr(), ln.own) {
		ln.counters.dropped[DropLoop].Add(1)
		return
	}
	if l.limiter != nil && !l.limiter.allow(server.Source(src, l.cfg.IPv6SourcePrefix), ln.ifname, rx.At) {
		ln.counters.dropped[DropRateLimit].Add(1)
		return
	}
	req, reason, ok := l.readRequest(buf[:n], keys)
	if !ok {
		ln.counters.dropped[reason].Add(1)
		return
	}
	var in *HookPacket // allocated only when a hook is installed
	if l.hook != nil {
		// The reply is built over the request: keep its head for the hook.
		in = &HookPacket{From: from, To: local, Len: n, RX: rx}
		in.Head = append(in.headBuf[:0], buf[:min(n, len(in.headBuf))]...)
	}
	key := flowKey{from, local, ln.ifname, req.ssid}
	fp := l.flows.receive(key, rx.At, req.seq, l.cfg.Sequence == SequenceCopySender)
	clk := est.replyClock(rx.At, l.replyPTPv2(req.ptpv2))
	// Reflect cannot fail: readRequest checked n and buf holds any reply header.
	m, _ := buildReply(buf, n, fp.seq, clk, rx, replyFormat{dscpecn: l.cfg.DSCPECNMonitoring, stamp: l.cfg.STAMP, stampAuth: l.cfg.STAMPAuthenticated})
	tos := l.replyTOS(rx)
	if l.cfg.STAMP {
		tos = l.answerTLVs(buf[l.stampBase():m], req, key, fp, clk, rx, tos)
	}
	if in != nil {
		if m, ok = l.hook.Reply(in, buf[:m]); !ok || m < wire.SenderHeaderSize || m > len(buf) {
			ln.counters.dropped[DropMalformed].Add(1)
			if fp.stateful {
				l.flows.unanswered(key, time.Now())
			}
			return
		}
	}
	var sealer *replySealer
	if l.cfg.STAMPAuthenticated {
		sealer = req.key
	}
	t3, err := sendReply(ln.conn, buf[:m], from, replyFrom, tos, clk, sealer)
	if err != nil {
		if fp.stateful {
			l.flows.unanswered(key, t3)
		}
		ln.counters.dropped[l.unsent.drop(ln.conn, err, m, from, replyFrom, tos)].Add(1)
		return
	}
	ln.counters.reflected.Add(1)
	if fp.stateful {
		l.flows.reflected(key, sentReply{fp.seq, t3})
	}
}

// allowed applies the ACL to an unmapped source address. Its zone, which a
// link-local address has, does not count: no prefix contains an address with
// one.
func (l *Light) allowed(src netip.Addr) bool {
	if len(l.acl) == 0 {
		return true
	}
	src = src.WithZone("")
	for _, p := range l.acl {
		if p.Contains(src) {
			return true
		}
	}
	return false
}

// replyPTPv2 reports whether to answer in PTPv2 timestamps a packet whose
// timestamp is PTPv2 when ptpv2 is set (CMP-24).
func (l *Light) replyPTPv2(ptpv2 bool) bool {
	switch l.cfg.TimestampFormat {
	case TimestampNTP:
		return false
	case TimestampPTPv2:
		return true
	default:
		return ptpv2
	}
}

// replyTOS returns the per-packet TOS of a reply (SPEC §6.4 step 7). DSCP
// copy keeps the received DSCP and clears ECN to Not-ECT (SPEC §6.1); an
// unreadable TOS falls back to CS0. DSCP fixed leaves the socket's TOS.
func (l *Light) replyTOS(rx tstamp.RxMeta) int {
	if l.cfg.DSCPPolicy == DSCPFixed {
		return -1
	}
	if rx.TOS < 0 {
		return 0
	}
	return rx.TOS &^ 0x03
}
