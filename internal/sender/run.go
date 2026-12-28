package sender

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"runtime"
	"sync"
	"syscall"
	"time"

	"github.com/Akkanbe/gotwamp/internal/stats"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
	"github.com/Akkanbe/gotwamp/internal/twamp/deviate"
	"github.com/Akkanbe/gotwamp/internal/twamp/errest"
	"github.com/Akkanbe/gotwamp/internal/twamp/ntptime"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// maxExpirePeriod bounds how often the receiver looks for timed-out packets
// (SPEC §6.5: the shorter of interval and 100 ms).
const maxExpirePeriod = 100 * time.Millisecond

// minClockStep is the difference between the wall clock and the monotonic one
// that is taken for a step of the wall clock. Slewing is no difference, as it
// changes the rate of both, and between its two readings time.Now is rarely
// interrupted for as long; time daemons step by more (ntpd from 128 ms).
const minClockStep = 100 * time.Millisecond

// maxReply is the receive buffer size. A reflector reply is never longer
// than the largest UDP payload.
const maxReply = 65535

// runParams is what a Sender hands over to its run.
//
//declscope:shared // Sender.Run fills it
type runParams struct {
	// cfg is normalized.
	cfg  Config
	conn tstamp.Conn
	// packet is the Session-Sender packet with its padding filled.
	packet []byte
	// clock may be nil.
	clock func() (bool, time.Duration)
	// tai reports the TAI offset; it may be nil.
	tai func() (time.Duration, bool)
	// start gives the start of the schedule; nil starts at once.
	start func(context.Context) (time.Time, error)
	hooks Hooks
	// deviates spaces the packets of an exponential schedule; nil for a
	// fixed one.
	deviates *deviate.Source
	// fresh tells that the reflector numbers its reflections from 0: a new
	// TWAMP Full session.
	fresh bool
	// sec protects the test packets of the authenticated modes.
	sec testSecurity
	// reflected are the octets every reply must return (RFC 6038).
	reflected []byte
	// negotiation goes into every Summary.
	negotiation Negotiation
}

// runSession carries out one run of a Sender.
//
//declscope:shared // Sender.Run hands its state over here
func runSession(ctx context.Context, p runParams) (Summary, error) {
	r := newRun(p.cfg, p.conn, p.packet, p.clock, p.hooks)
	r.tai, r.fresh, r.reflected, r.negotiation = p.tai, p.fresh, p.reflected, p.negotiation
	r.schedule = newSendSchedule(p.cfg.Interval, p.deviates)
	if p.cfg.STAMP {
		r.tlvs = newSTAMPTLVs(p.packet[stampBase(p.cfg):])
		if p.cfg.STAMPAuthenticated || p.cfg.STAMPTLVs.HMAC {
			r.txSTAMP, r.rxSTAMP = wire.NewSTAMPAuth(p.cfg.STAMPKey), wire.NewSTAMPAuth(p.cfg.STAMPKey)
		}
	}
	sec := p.sec
	if sec.mode != 0 {
		// The transmitter and the receiver run in two goroutines: one each.
		var err error
		if r.txCrypto, err = wire.NewTestCrypto(sec.mode, sec.keys); err != nil {
			return Summary{}, fmt.Errorf("sender: %w", err)
		}
		r.rxCrypto, _ = wire.NewTestCrypto(sec.mode, sec.keys)
	}
	t0 := time.Now()
	if p.start != nil {
		var err error
		if t0, err = p.start(ctx); err != nil {
			return Summary{}, err
		}
	}
	return r.execute(ctx, t0)
}

func newRun(cfg Config, conn tstamp.Conn, packet []byte, clock func() (bool, time.Duration), hooks Hooks) *run {
	r := &run{
		cfg:         cfg,
		conn:        conn,
		packet:      packet,
		clock:       clock,
		hooks:       hooks,
		schedule:    newSendSchedule(cfg.Interval, nil),
		perWindow:   cfg.Count,
		methodError: cfg.MethodError,
		rbuf:        make([]byte, maxReply+1),
	}
	if r.perWindow == 0 {
		r.perWindow = uint32(max(1, min(cfg.Window/cfg.Interval, 1<<31)))
	}
	if r.methodError == 0 {
		switch conn.Mode() {
		case tstamp.ModeHardware:
			r.methodError = cmp.Or(cfg.HardwareError, cfg.KernelError, defaultKernelError)
		case tstamp.ModeKernel:
			r.methodError = cmp.Or(cfg.KernelError, defaultKernelError)
		default:
			r.methodError = cmp.Or(cfg.UserspaceError, defaultUserspaceError)
		}
	}
	r.local = localAddr(conn, cfg.Target, cfg.Interface)
	wait := cmp.Or(cfg.TxTimestampWait, defaultTxTimestampWait)
	r.tx = newTxTracker(conn, max(wait, 0), maxInFlight(cfg))
	return r
}

// window is the accumulator of a run, or of one window of a continuous
// session: the packets with Sender Sequence Numbers first to
// first + perWindow − 1.
type window struct {
	index   int
	first   uint32
	started time.Time
	acc     *stats.Accumulator
	// format converts the timestamps of its packets.
	format windowFormat
	// sendDone is set once the last packet of the window is sent. Until
	// then the transmitter calls acc too, under run.mu.
	sendDone bool
	// late is set once a reply was late. The loss of its packet is counted
	// then, but may not be reported yet: see closeDecided.
	late bool
	// notSentTooLarge and notSentMTU are Summary.NotSentTooLarge and
	// NotSentMTU. The transmitter writes them until sendDone is set, and
	// they are read after that or after the transmitter has ended.
	notSentTooLarge uint64
	notSentMTU      int
	// sendError is Summary.SendError, written and read like them.
	sendError string
	// The other counters are used by the receiver only.
	malformed, foreign   uint64
	authFailed           uint64
	reflectedMismatch    uint64
	txMissing, txInvalid uint64
	// stamp is nil unless the packets are STAMP ones.
	stamp *STAMPSummary
}

// run is the state of one Run. The transmitter and the receiver share the
// open windows under mu; everything else belongs to one of them.
type run struct {
	cfg         Config
	conn        tstamp.Conn
	hooks       Hooks
	clock       func() (bool, time.Duration)
	tai         func() (time.Duration, bool)
	methodError time.Duration
	// packet is the Session-Sender packet, owned by the transmitter.
	packet []byte
	// schedule gives the send times, to the transmitter once it runs.
	schedule  *sendSchedule
	perWindow uint32
	// tx pairs packets with their kernel transmit timestamps; nil when the
	// socket gives none.
	tx *txTracker
	// local is the address the packets leave from, as reported in Summary.
	local netip.AddrPort
	// seqBase is the Sender Sequence Number of the first packet; 0 but in
	// tests of the wrap-around.
	seqBase uint32
	// fresh tells that the reflector numbers the reflections of the run
	// from 0, which the first window then knows as its base (SPEC §7.2).
	fresh bool
	// txCrypto and rxCrypto protect the test packets of the authenticated
	// and encrypted modes, for the transmitter and the receiver; nil when
	// unauthenticated.
	txCrypto, rxCrypto *wire.TestCrypto
	// txSTAMP and rxSTAMP are the same for STAMP, whose packets are
	// authenticated or carry an HMAC TLV.
	txSTAMP, rxSTAMP *wire.STAMPAuth
	// reflected are the octets each reply must return at the start of its
	// padding (RFC 6038 Reflect Octets); nil when none.
	reflected []byte
	// tlvs is nil unless the packets are STAMP ones with TLVs.
	tlvs *stampTLVs
	// negotiation goes into every Summary.
	negotiation Negotiation

	mu       sync.Mutex
	windows  []*window
	sendDone bool

	// Receiver state, reused to keep the receive path free of allocation.
	rbuf       []byte
	lost       []stats.Lost
	lostEvents []LostPacket
	done       []*window
	last       Summary
	// failure ends the run once handle or closeDecided has set it.
	failure error
}

// execute runs the test, whose send schedule starts at t0.
func (r *run) execute(ctx context.Context, t0 time.Time) (Summary, error) {
	start := t0.Add(r.schedule.next())
	first := r.newWindow(0, r.seqBase, start)
	if r.fresh {
		first.acc.SetReflectorBase(0)
	}
	r.windows = append(r.windows, first)

	// runCtx also ends the run when the transmitter panics, which fails the
	// run instead of the process (SPEC §12.2).
	runCtx, stopRun := context.WithCancelCause(ctx)
	defer stopRun(nil)
	sendCtx, stopSending := context.WithCancel(runCtx)
	defer stopSending()
	var wg sync.WaitGroup
	wg.Go(func() {
		defer func() {
			if v := recover(); v != nil {
				stopRun(fmt.Errorf("sender: transmit panicked: %v", v))
			}
		}()
		r.transmit(sendCtx, t0, start)
	})
	// Wake the receiver as soon as the run is canceled.
	stopWaking := context.AfterFunc(runCtx, func() { _ = r.conn.SetReadDeadline(time.Now()) })
	defer stopWaking()

	err := r.receive(runCtx, t0)
	stopSending()
	wg.Wait()
	_ = r.conn.SetReadDeadline(time.Time{})

	r.mu.Lock()
	open := r.windows
	r.windows = nil
	r.mu.Unlock()
	now := time.Now()
	for _, w := range open {
		r.emit(w, now, true)
	}
	if err == nil && runCtx.Err() != nil {
		err = context.Cause(runCtx)
	}
	return r.last, err
}

// localAddr returns the address and port conn sends to target from. A
// socket bound to the wildcard address takes its source address from the
// route, which a UDP socket connected to target reveals without sending
// anything (SPEC §7.5: the actual addresses). bind is the interface conn is
// bound to, or empty: the route of a bound socket is that of its interface.
func localAddr(conn tstamp.Conn, target netip.AddrPort, bind string) netip.AddrPort {
	la := conn.LocalAddr()
	if !la.Addr().IsUnspecified() || !target.IsValid() {
		return la
	}
	src, err := tstamp.RouteSource(target.Addr(), bind)
	if err != nil {
		return la
	}
	return netip.AddrPortFrom(src, la.Port())
}

func (r *run) newWindow(index int, first uint32, started time.Time) *window {
	ttl := uint8(255) // normalize keeps TTL within 1–255
	if r.cfg.TTL > 0 && r.cfg.TTL < 255 {
		ttl = uint8(r.cfg.TTL)
	}
	return &window{
		index:   index,
		first:   first,
		started: started,
		format:  newWindowFormat(r.cfg.PTPv2Timestamps, r.tai),
		stamp:   newSTAMPSummary(r.cfg),
		acc: stats.NewAccumulator(stats.Config{
			Timeout:            r.cfg.Timeout,
			MaxSamples:         r.cfg.MaxSamples,
			SendTTL:            ttl,
			StatelessReflector: r.cfg.StatelessReflector,
			SendDSCP:           uint8(r.cfg.DSCP), //nolint:gosec // G115: normalize keeps DSCP within 0–63
		}),
	}
}

// transmit sends the packets at their scheduled times (SPEC §6.5), the first
// at start and the others as r.schedule places them after t0, opening a new
// window every perWindow packets. Only a run that sent every packet marks
// its last window done.
func (r *run) transmit(ctx context.Context, t0, start time.Time) {
	if r.cfg.LockOSThread {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
	}
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	r.mu.Lock()
	cur := r.windows[0]
	r.mu.Unlock()
	at := start
	for i := uint64(0); r.cfg.Count == 0 || i < uint64(r.cfg.Count); i++ {
		if i > 0 {
			at = t0.Add(r.schedule.next())
		}
		if !r.wait(ctx, timer, at) {
			// Canceled: the open windows are aborted, not completed.
			return
		}
		seq := r.seqBase + uint32(i) //nolint:gosec // G115: the sequence number wraps by design
		// A new window also starts where the sequence number wraps, so that
		// no window holds numbers from both ends (RFC 4737 compares them).
		if seq-cur.first >= r.perWindow || seq == 0 && i > 0 {
			next := r.newWindow(cur.index+1, seq, at)
			r.mu.Lock()
			cur.sendDone = true
			r.windows = append(r.windows, next)
			r.mu.Unlock()
			cur = next
		}
		r.send(cur, seq)
	}
	r.mu.Lock()
	cur.sendDone = true
	r.sendDone = true
	r.mu.Unlock()
}

// wait sleeps until SpinBefore ahead of at and spins for the rest (SPEC
// §8.6). It reports false when ctx is canceled first.
func (r *run) wait(ctx context.Context, timer *time.Timer, at time.Time) bool {
	spin := max(r.cfg.SpinBefore, 0)
	if d := time.Until(at); d > spin {
		timer.Reset(d - spin)
		select {
		case <-ctx.Done():
			timer.Stop()
			return false
		case <-timer.C:
		}
	}
	for time.Now().Before(at) {
		if ctx.Err() != nil {
			return false
		}
		runtime.Gosched()
	}
	return ctx.Err() == nil
}

// send stamps and sends packet seq. The packet is recorded before it is
// handed to the socket, so that a reply can never arrive unannounced; a
// packet that cannot be sent is turned into a send error, unless it was too
// large to be sent without fragmentation.
func (r *run) send(w *window, seq uint32) {
	b := r.packet
	ee := r.estimate(w)
	t1 := time.Now()
	r.stamp(b, seq, ee, w.format.encode(t1))
	r.mu.Lock()
	w.acc.Sent(seq, t1)
	r.mu.Unlock()

	err := r.write(b, seq)
	if errors.Is(err, syscall.ENOBUFS) || errors.Is(err, syscall.EAGAIN) {
		t1 = time.Now()
		r.stamp(b, seq, ee, w.format.encode(t1))
		r.mu.Lock()
		w.acc.Resent(seq, t1)
		r.mu.Unlock()
		err = r.write(b, seq)
	}
	switch {
	case err == nil:
		if r.tlvs != nil {
			r.tlvs.transmitted++
		}
	case r.cfg.DontFragment && errors.Is(err, syscall.EMSGSIZE):
		r.refused(w, len(b))
	default:
		r.mu.Lock()
		unsent := w.acc.Unsent(seq)
		r.mu.Unlock()
		if unsent && w.sendError == "" {
			w.sendError = err.Error()
		}
	}
	if r.tx != nil {
		// Collect T1' every iteration (SPEC §8.2), which also keeps the
		// error queue from filling the receive buffer.
		r.tx.drain()
	}
}

// refused counts a packet of w, of size octets, that the host did not send
// for its size (SPEC §6.1.2). The packet stays among those that wait for a
// reply and times out as lost, like one that a router with the same MTU
// dropped. The MTU is asked for once per window.
func (r *run) refused(w *window, size int) {
	w.notSentTooLarge++
	if w.notSentTooLarge > 1 {
		return
	}
	if m, ok := r.conn.(tstamp.MTUReporter); ok {
		// Without an answer the MTU stays 0, not known.
		w.notSentMTU, _ = m.RefusingMTU(r.cfg.Target, netip.Addr{}, -1, size)
	}
}

// stamp writes the header of packet seq with T1 into b, and seals it in the
// authenticated and encrypted modes, where T1 lies under the HMAC or the
// cipher. b always holds the header.
func (r *run) stamp(b []byte, seq uint32, ee errest.Estimate, t1 ntptime.Timestamp) {
	if r.cfg.STAMP {
		pkt := wire.STAMPSenderPacket{Seq: seq, Timestamp: t1, ErrorEstimate: ee, SSID: r.cfg.SSID}
		r.tlvs.count()
		if r.txSTAMP != nil {
			r.txSTAMP.SealTLVs(b[stampBase(r.cfg):], seq)
		}
		if r.cfg.STAMPAuthenticated {
			_ = pkt.PutAuthHeader(b)
			_ = r.txSTAMP.SealBase(b)
			return
		}
		_ = pkt.PutHeader(b)
		return
	}
	if r.txCrypto == nil {
		pkt := wire.SenderPacket{Seq: seq, Timestamp: t1, ErrorEstimate: ee}
		_ = pkt.PutHeader(b)
		return
	}
	pkt := wire.AuthSenderPacket{Seq: seq, Timestamp: t1, ErrorEstimate: ee}
	_ = pkt.PutHeader(b)
	_ = r.txCrypto.SealSender(b)
}

// write hands packet seq to the socket, through the T1' tracker when there
// is one.
func (r *run) write(b []byte, seq uint32) error {
	if r.tx != nil {
		return r.tx.send(b, r.cfg.Target, seq)
	}
	_, err := r.conn.WriteTo(b, r.cfg.Target, -1)
	return err
}

// estimate returns the Error Estimate of the next packet of w (SPEC §8.4).
func (r *run) estimate(w *window) errest.Estimate {
	if r.clock == nil {
		return w.format.unknownEstimate()
	}
	synced, maxErr := r.clock()
	return w.format.estimate(maxErr+r.methodError, synced)
}

// receive reads replies until every window is summarized, the context is
// canceled, or the socket fails. Timed-out packets are retired every
// min(interval, 100 ms), up to a time by which every reply that had arrived
// has been handled: the receiver may be behind, after a slow hook or a stall of
// the host, and what waits in the socket has the time it arrived. That time gets
// a monotonic reading like all others here, by which the packets are retired: a
// step of the wall clock does not decide it (SPEC §6.5).
func (r *run) receive(ctx context.Context, t0 time.Time) error {
	if r.cfg.LockOSThread {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
	}
	period := min(r.cfg.Interval, maxExpirePeriod)
	next := t0.Add(period) // a reply from then on retires packets
	until := next          // how long to wait for one
	mark := t0             // the packets are retired up to then
	var armed time.Time
	for ctx.Err() == nil && !r.finished() {
		if !until.Equal(armed) {
			if err := r.conn.SetReadDeadline(until); err != nil {
				return fmt.Errorf("sender: set read deadline: %w", err)
			}
			armed = until
		}
		asked := time.Now()
		n, from, meta, err := r.conn.ReadFrom(r.rbuf)
		if err != nil {
			if !errors.Is(err, os.ErrDeadlineExceeded) {
				if ctx.Err() != nil {
					return nil
				}
				return fmt.Errorf("sender: receive: %w", err)
			}
			if asked.Before(until) { // the socket was empty until then, or until ctx ended
				now := time.Now()
				if now.Before(until) {
					until = now
				}
				r.expire(until)
				if r.failure != nil {
					return r.failure
				}
				mark = until
				until = now.Add(period)
				next = until
			} else { // the deadline had passed: the socket was not looked at
				until = asked.Add(maxExpirePeriod)
			}
			continue
		}
		late := r.handle(n, from, meta)
		if r.failure != nil {
			return r.failure
		}
		due := !meta.At.Before(next)
		if late || due { // a late one may decide its window, but the loss is to be reported first
			arrived := arrival(meta.At, asked, until, mark)
			r.expire(arrived)
			mark = arrived
			if due {
				next, until = arrived.Add(period), time.Now().Add(period)
			}
		}
	}
	return nil
}

// arrival gives at, the wall-clock time a reply arrived, a monotonic reading,
// from the clock as it was read at asked, right before the read that returned
// the reply and that would have ended at until. Without a step of the wall
// clock in between the result is at.
//
// With a step it is not when the reply arrived. One that seems to have arrived
// after until did not: the read had ended. The clock was set forward during
// the read, or back while the reply waited in the socket, and then replies
// that arrived before now may wait behind it. All that is known is that it
// arrived after the reply before it, so that the packets stay retired up to
// mark, where they are already. A result before mark, after a step the other
// way, is of no more use.
func arrival(at, asked, until, mark time.Time) time.Time {
	arrived := asked.Add(at.Sub(asked))
	if arrived.After(until) || arrived.Before(mark) {
		return mark
	}
	return arrived
}

func (r *run) finished() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.sendDone && len(r.windows) == 0
}

// handle validates one datagram and passes it to the window of its Sender
// Sequence Number (SPEC §6.5 receive steps 2–5). It reports whether the reply
// was late.
func (r *run) handle(n int, from netip.AddrPort, meta tstamp.RxMeta) bool {
	r.mu.Lock()
	if len(r.windows) == 0 {
		r.mu.Unlock()
		return false
	}
	newest := r.windows[len(r.windows)-1]
	r.mu.Unlock()
	if netip.AddrPortFrom(from.Addr().Unmap(), from.Port()) != r.cfg.Target {
		newest.foreign++
		return false
	}
	p, err := r.decodeReply(r.rbuf[:n])
	if errors.Is(err, wire.ErrIntegrity) {
		newest.authFailed++
		return false
	}
	if err != nil {
		newest.malformed++
		return false
	}
	// A STAMP reply carrying another session's SSID is not ours (RFC 8972
	// §3); a TWAMP reflector returns zero there. The SSID says something only
	// once the reply has passed its HMAC: one of another mode has other fields
	// there.
	ssid := replySSID(r.cfg, r.rbuf[:n])
	if r.cfg.SSID != 0 && ssid != 0 && ssid != r.cfg.SSID {
		newest.foreign++
		return false
	}
	if r.cfg.DropZeroMultiplier && !p.ErrorEstimate.Valid() {
		newest.malformed++
		return false
	}
	// Only this goroutine closes windows: w stays open meanwhile.
	r.mu.Lock()
	w := r.windowOf(p.SenderSeq)
	r.mu.Unlock()
	if r.reflected != nil && !bytes.HasPrefix(p.Padding, r.reflected) {
		w.reflectedMismatch++
	}
	rec := stats.PacketRecord{
		SenderSeq:    p.SenderSeq,
		ReflectorSeq: p.Seq,
		T4:           meta.At,
		SenderTTL:    p.SenderTTL,
		DSCPECN:      uint8(p.DSCPECN),
		HasDSCPECN:   p.HasDSCPECN,
	}
	w.format.read(&p, &rec)
	var stamp *STAMPReply
	if r.tlvs != nil {
		stamp = r.tlvs.read(r.rbuf[min(n, stampBase(r.cfg)):n], r.rxSTAMP, &p, &w.format, rec.T4)
		if c := stamp.ClassOfService; c != nil {
			rec.DSCPECN, rec.HasDSCPECN = c.DSCP2<<2|c.ECN, true
		}
	}
	if meta.TTL > 0 && meta.TTL <= 255 {
		rec.ReplyTTL = uint8(meta.TTL)
	}
	outcome := txMissing
	// A T1 that could not be read cannot be compared with T1'.
	paired := r.tx != nil && !rec.SenderClock.UnsupportedFormat
	if paired {
		rec.T1, outcome = r.tx.t1(p.SenderSeq, rec.T1, meta)
	}

	r.mu.Lock()
	res := w.acc.Add(rec)
	if p.SenderSeq-w.first >= r.perWindow { // of a window that has been summarized
		for _, open := range r.windows {
			open.acc.ForeignReflection(p.Seq)
		}
	}
	r.mu.Unlock()
	if res.Kind == stats.KindAccepted {
		w.format.accepted(p.ErrorEstimate)
		if w.stamp != nil {
			w.stamp.add(stamp, r.cfg.STAMPTLVs.ReplyDSCP, meta.TOS)
			if r.cfg.SSID != 0 && ssid == 0 {
				w.stamp.SSIDNotReturned++
				if r.cfg.StopOnZeroSSID {
					r.failure = ErrSSIDNotReturned
				}
			}
		}
	}
	if paired && res.Kind == stats.KindAccepted {
		switch outcome {
		case txMissing:
			w.txMissing++
		case txInvalid:
			w.txInvalid++
		}
	}
	if r.hooks.Packet != nil {
		r.hooks.Packet(PacketResult{
			Window:                 w.index,
			Record:                 rec,
			Result:                 res,
			SenderErrorEstimate:    p.SenderErrorEstimate,
			ReflectorErrorEstimate: p.ErrorEstimate,
			TOS:                    meta.TOS,
			T1FromKernel:           outcome == txKernel,
			STAMP:                  stamp,
		})
	}
	switch res.Kind {
	case stats.KindAccepted:
		r.closeDecided(meta.At)
	case stats.KindLate:
		w.late = true
	}
	return res.Kind == stats.KindLate
}

// decodeReply decodes a reply, which in the authenticated and encrypted
// modes must first pass its HMAC (RFC 4656 §4.2: MUST be discarded
// otherwise); a mismatch matches wire.ErrIntegrity. With DSCP and ECN monitoring the unauthenticated header is 44
// octets, and a shorter reply is malformed (RFC 7750 §2.1).
func (r *run) decodeReply(b []byte) (wire.ReflectorPacket, error) {
	p := wire.ReflectorPacket{HasDSCPECN: r.cfg.DSCPECNMonitoring}
	if r.cfg.STAMPAuthenticated {
		if err := r.rxSTAMP.OpenBase(b); err != nil {
			return p, err
		}
		err := p.DecodeSTAMPAuth(b)
		return p, err
	}
	if r.rxCrypto == nil {
		if len(b) < wire.ReflectorHeaderSize {
			return p, wire.ErrShortBuffer
		}
		err := p.Decode(b)
		return p, err
	}
	a := wire.AuthReflectorPacket{HasDSCPECN: r.cfg.DSCPECNMonitoring}
	if err := r.rxCrypto.OpenReflector(b); err != nil {
		return p, err
	}
	if err := a.Decode(b); err != nil {
		return p, err
	}
	p.Seq, p.Timestamp, p.ErrorEstimate, p.ReceiveTimestamp = a.Seq, a.Timestamp, a.ErrorEstimate, a.ReceiveTimestamp
	p.SenderSeq, p.SenderTimestamp, p.SenderErrorEstimate = a.SenderSeq, a.SenderTimestamp, a.SenderErrorEstimate
	p.SenderTTL, p.DSCPECN, p.Padding = a.SenderTTL, a.DSCPECN, a.Padding
	return p, nil
}

// windowOf returns the open window that sent seq, or the newest one, whose
// accumulator then counts the reply as stray. r.mu must be held.
func (r *run) windowOf(seq uint32) *window {
	for i := len(r.windows) - 1; i >= 0; i-- {
		if w := r.windows[i]; seq-w.first < r.perWindow {
			return w
		}
	}
	return r.windows[len(r.windows)-1]
}

// expire retires the packets whose timeout passed by now in every open
// window, reports the lost ones and summarizes the windows that are done.
func (r *run) expire(now time.Time) {
	r.lostEvents = r.lostEvents[:0]
	r.mu.Lock()
	for _, w := range r.windows {
		r.lost = w.acc.Expire(now, r.lost[:0])
		for _, l := range r.lost {
			r.lostEvents = append(r.lostEvents, LostPacket{Window: w.index, Seq: l.Seq, T1: l.T1})
		}
	}
	r.mu.Unlock()
	if r.hooks.Lost != nil {
		for _, l := range r.lostEvents {
			r.hooks.Lost(l)
		}
	}
	r.closeDecided(now)
}

// closeDecided summarizes and drops the windows whose packets are all sent
// and decided. The window the transmitter is filling is never one of them,
// so windows is empty only once the run is finished.
func (r *run) closeDecided(now time.Time) {
	r.done = r.done[:0]
	r.mu.Lock()
	open := r.windows[:0]
	for i, w := range r.windows {
		if !w.sendDone || w.acc.Pending() != 0 {
			open = append(open, w)
			continue
		}
		// Pass the base before removing windows: the successor may be
		// decided in this same pass, or it may already be gone (§7.2).
		if i+1 < len(r.windows) && r.windows[i+1].index == w.index+1 {
			if base, ok := w.acc.NextReflectorBase(); ok {
				r.windows[i+1].acc.SetReflectorBase(base)
			}
		}
		// Windows can end out of order: each pair is compared when the
		// first of the two does.
		for _, earlier := range open {
			earlier.acc.LaterReflections(w.acc)
		}
		for _, later := range r.windows[i+1:] {
			w.acc.LaterReflections(later.acc)
		}
		r.done = append(r.done, w)
	}
	clear(r.windows[len(open):])
	r.windows = open
	r.mu.Unlock()
	// The transmitter no longer touches a window once sendDone is set, so
	// the summaries can be built without holding the lock.
	for _, w := range r.done {
		if w.late {
			// After a step of the wall clock a reply can be late before its
			// packet is retired, which reports the loss. Every packet of w
			// is decided: retire them all.
			r.lost = w.acc.Expire(time.Now().Add(r.cfg.Timeout), r.lost[:0])
			for _, l := range r.lost {
				if r.hooks.Lost != nil {
					r.hooks.Lost(LostPacket{Window: w.index, Seq: l.Seq, T1: l.T1})
				}
			}
		}
		r.emit(w, now, false)
		if r.cfg.Count == 0 && r.last.NothingSent() != nil && r.bindingLost() {
			r.failure = fmt.Errorf("sender: the interface %s that the socket is bound to was removed or replaced", r.cfg.Interface)
		}
	}
	// A later batch may be smaller. Release all completed windows now.
	clear(r.done)
}

// bindingLost reports whether the interface that the socket is bound to is gone.
// The socket would send nothing for as long as a continuous run goes on, also
// once there is an interface of that name again (SPEC §6.1.1).
func (r *run) bindingLost() bool {
	b, ok := r.conn.(tstamp.BindingReporter)
	return ok && b.BindingLost()
}

func (r *run) emit(w *window, now time.Time, aborted bool) {
	// The clock is read here, once a window: any earlier reading may be from
	// before a step that the window ended with.
	read := time.Now()
	started, ended := onWallClock(w.started, read), onWallClock(now, read)
	// A run may be canceled ahead of the first packet, whose time an
	// exponential schedule puts after the start. The two are compared as the
	// wall-clock times they are reported as.
	if started.After(ended.Round(0)) {
		started = ended
	}
	r.last = Summary{
		Summary:           w.acc.Summary(),
		Window:            w.index,
		StartedAt:         started,
		EndedAt:           ended,
		Aborted:           aborted,
		NotSentTooLarge:   w.notSentTooLarge,
		NotSentMTU:        w.notSentMTU,
		SendError:         w.sendError,
		Malformed:         w.malformed,
		AuthFailed:        w.authFailed,
		ReflectedMismatch: w.reflectedMismatch,
		ForeignSource:     w.foreign,
		TxTimestamps:      r.tx != nil,
		TxMissing:         w.txMissing,
		TxInvalid:         w.txInvalid,
		Local:             r.local,
		Remote:            r.cfg.Target,
		Timestamping:      r.conn.Mode(),
		Timestamps:        w.format.timestamps(),
		STAMP:             w.stamp,
		Negotiation:       r.negotiation,
	}
	if r.hooks.Summary != nil {
		r.hooks.Summary(r.last)
	}
}

// onWallClock returns the instant t in the time of the wall clock at read, a
// reading of the clock. They differ if the wall clock was stepped after the
// reading that t derives from, such as the start of the session. Without a
// step, or without a monotonic reading in t, the result is t itself.
func onWallClock(t, read time.Time) time.Time {
	step := read.Round(0).Sub(t.Round(0)) - read.Sub(t)
	if step.Abs() < minClockStep {
		return t
	}
	return t.Round(0).Add(step)
}
