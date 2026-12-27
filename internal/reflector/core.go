package reflector

import (
	"errors"
	"log/slog"
	"net/netip"
	"syscall"
	"time"

	"github.com/Akkanbe/gotwamp/internal/tstamp"
	"github.com/Akkanbe/gotwamp/internal/twamp/errest"
	"github.com/Akkanbe/gotwamp/internal/twamp/ntptime"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// This file is the part of reflecting one packet that the Light reflector
// and the Full Session-Reflector (M3) share: SPEC §6.4 steps 4–6, 8 and 9.

// ttlUnknown is the Sender TTL written when the receive TTL cannot be read
// (RFC 5357 §4.2.1 MUST).
const ttlUnknown = 255

// estimateRefresh is how often a listener recomputes its Error Estimate.
const estimateRefresh = time.Second

// readErrorBackoff spaces out reads after a socket error that is neither a
// timeout nor a close, so that a persistent error cannot spin the CPU.
const readErrorBackoff = 10 * time.Millisecond

// readErrorLogEvery bounds how often a read loop whose socket keeps failing
// logs: the backoff alone would let it warn a hundred times a second.
const readErrorLogEvery = time.Minute

// bucketClockStep is the least step backwards of the receive times that a
// token bucket takes for a clock that was set. A shorter one may be the
// order in which packets were read: two listeners, each with a queue of its
// own, hand the packets of one source over with times that go back and
// forth. It is the time a bucket takes to fill, so that waiting for the
// clock to catch up costs no more than that.
const bucketClockStep = time.Second

// refillBucket brings a token bucket up to date for a packet that arrived at
// now: it holds tokens, was last brought up to date at last, gains rate
// tokens per second and holds one second of them. It returns the tokens and
// the time to keep.
//
// Receive times are wall-clock times. After a step backwards of more than
// bucketClockStep the bucket gains nothing, but refills from the new time
// on: waiting for the old time to come again would stop it for as long as
// the step was. A shorter step leaves the bucket as it is, so that no span
// of time gives tokens twice.
//
//declscope:shared // the buckets of the Light sources and of the Full sessions refill with it
func refillBucket(tokens, rate float64, last, now time.Time) (float64, time.Time) {
	switch elapsed := now.Sub(last); {
	case elapsed > 0:
		return min(rate, tokens+elapsed.Seconds()*rate), now
	case elapsed < -bucketClockStep:
		return tokens, now
	}
	return tokens, last
}

// readErrors handles the read errors of one read loop, which owns it: it
// logs the first at once and later ones at most once per readErrorLogEvery,
// with how many it left out, then backs off.
//
//declscope:shared // the Light and Full read loops keep one each
type readErrors struct {
	log *slog.Logger
	//declscope:private
	last time.Time
	//declscope:private
	skipped int
}

// failed reports err with attrs and waits readErrorBackoff.
//
//declscope:shared // the Light and Full read loops call it
func (r *readErrors) failed(msg string, err error, attrs ...any) {
	if now := time.Now(); r.last.IsZero() || now.Sub(r.last) >= readErrorLogEvery {
		r.log.Warn(msg, append(attrs, "err", err, "suppressed", r.skipped)...)
		r.last, r.skipped = now, 0
	} else {
		r.skipped++
	}
	time.Sleep(readErrorBackoff)
}

// ClockState reports whether the clock is synchronized and its maximum error.
// internal/clock provides it; a nil ClockState means unknown.
type ClockState func() (synchronized bool, maxErr time.Duration)

// estimator caches the reflector's Error Estimate and TAI offset for one
// goroutine.
//
//declscope:shared // one per listener goroutine of light.go
type estimator struct {
	clock ClockState
	// taiOffset gives the TAI offset of PTPv2 timestamps; nil means unknown.
	taiOffset   func() (time.Duration, bool)
	methodError time.Duration
	// ntp and ptpv2 are the cached values for the two timestamp formats.
	//
	//declscope:private
	ntp, ptpv2 replyClock
	// at is when they were computed.
	//
	//declscope:private
	at time.Time
}

// reflectorMethodError is the timestamping error of a reflector's Error
// Estimate, which covers both of its timestamps (RFC 5357 §4.2.1): T2 may be
// the kernel's, but T3 is always taken in user space right before sendmsg,
// so the larger error applies (SPEC §8.2).
//
//declscope:shared // the Light and Full reflectors build their estimators with it
func reflectorMethodError(userspace, kernel time.Duration) time.Duration {
	return max(userspace, kernel)
}

// replyClock is what the timestamps of one reply have in common: T2 and T3
// are written in one format, with one TAI offset, and covered by one Error
// Estimate, whose Z bit tells the format (RFC 8186 §2.3).
//
//declscope:shared // the Light and Full reflectors hand it from the estimator to the reply
type replyClock struct {
	estimate errest.Estimate
	format   wire.TimeFormat
	// source is what the clock is synchronized to, as far as the kernel
	// tells: free running, or not known.
	source wire.SyncSource
}

// replyClock returns the Error Estimate at now (SPEC §8.4) and the format of
// a reply with PTPv2 or NTP timestamps, reading the clock state at most once
// per estimateRefresh. Without a clock the estimate is errest.Unknown.
//
//declscope:shared // called per packet by light.go
func (e *estimator) replyClock(now time.Time, ptpv2 bool) replyClock {
	if e.at.IsZero() || now.Sub(e.at) >= estimateRefresh || now.Before(e.at) {
		e.refresh()
		e.at = now
	}
	if ptpv2 {
		return e.ptpv2
	}
	return e.ntp
}

// refresh reads the clock state and the TAI offset.
func (e *estimator) refresh() {
	e.ntp = replyClock{estimate: errest.Unknown}
	e.ptpv2 = replyClock{estimate: errest.UnknownPTPv2, format: wire.TimeFormat{PTPv2: true}}
	taiKnown := false
	if e.taiOffset != nil {
		// Unknown is written as 0, which the estimate announces (SPEC §8.7).
		if offset, known := e.taiOffset(); known {
			e.ptpv2.format.TAIOffset, taiKnown = offset, true
		}
	}
	if e.clock != nil {
		synced, maxErr := e.clock()
		e.ntp.estimate = errest.Compute(maxErr+e.methodError, synced)
		e.ptpv2.estimate = errest.ComputePTPv2(maxErr+e.methodError, synced, taiKnown)
		if !synced {
			// The kernel says that the clock is synchronized, not to what.
			e.ntp.source, e.ptpv2.source = wire.SyncFreeRunning, wire.SyncFreeRunning
		}
	}
}

// replyFormat selects the layout of a reply.
//
//declscope:shared // the Light and Full reflectors choose it per listener or session
type replyFormat struct {
	// dscpecn takes the RFC 7750 layout: the S-DSCP-ECN octet at offset 41
	// (or 81 when authenticated) carries the DSCP and ECN of the received
	// packet, which is the TOS / Traffic Class octet as received (0 when the
	// socket could not read it), and the reply is at least 44 octets.
	dscpecn bool
	// symmetric keeps the padding in place (RFC 6038 Symmetrical Size): the
	// reply is as long as the request. With dscpecn it moves by two octets
	// (RFC 7750 §2.2.2).
	symmetric bool
	// reflect is the length of padding to reflect (RFC 6038 Reflect Octets):
	// with dscpecn and without symmetric, the reply grows rather than lose
	// one of these octets.
	reflect uint16
	// stamp answers in the STAMP format (RFC 8762 §4.3.1): the SSID copied,
	// a 44-octet base, the octets after it copied back. Light answers the
	// TLVs among them afterwards (stamp.go).
	stamp bool
	// stampAuth is stamp for the authenticated mode (RFC 8762 §4.3.2), whose
	// base has 112 octets.
	stampAuth bool
}

// buildReply turns the Session-Sender packet in b[:n] into the reply in place
// (SPEC §6.4 steps 4–6) in format f, with T2 as c has it, and returns the reply length, max(n, 41)
// (44 with dscpecn or stamp; with dscpecn, 44 and the octets to be reflected).
// The caller has checked n against the length limits; b must hold the reply,
// at least 44 octets. With stampAuth the caller has also checked that the
// request has the 112-octet base, and the reply is as long as the request.
//
//declscope:shared // shared by the Light and Full reflectors
func buildReply(b []byte, n int, seq uint32, c replyClock, rx tstamp.RxMeta, f replyFormat) (int, error) {
	p := wire.ReflectorPacket{
		Seq:              seq,
		ErrorEstimate:    c.estimate,
		ReceiveTimestamp: c.format.Encode(rx.At),
		SenderTTL:        senderTTL(rx),
		HasDSCPECN:       f.dscpecn,
		SymmetricalSize:  f.symmetric,
		ReflectLength:    f.reflect,
	}
	if f.stampAuth {
		return p.ReflectSTAMPAuth(b, n)
	}
	if f.stamp {
		return p.ReflectSTAMP(b, n)
	}
	if f.dscpecn && rx.TOS >= 0 && rx.TOS <= 255 {
		p.DSCPECN = wire.DSCPECN(rx.TOS)
	}
	return p.Reflect(b, n)
}

// replySealer protects the replies of an authenticated or encrypted session,
// or of a STAMP one in the authenticated mode. It keeps the plaintext header,
// so that a retry can take T3 again and seal anew: in encrypted mode T3 lies
// under the HMAC and the cipher, and in STAMP under the HMAC.
//
//declscope:shared // the Full reflector builds one per session, stamp.go one per key; sendReply uses it
type replySealer struct {
	// crypto protects the packets of TWAMP, stampAuth those of STAMP; one of
	// them is set.
	crypto    *wire.TestCrypto
	stampAuth *wire.STAMPAuth
	//declscope:private
	plain [wire.AuthReflectorHeaderSize]byte
}

// stamp writes T3 into the plaintext header, then the HMAC, and encrypts.
func (r *replySealer) stamp(reply []byte, t3 ntptime.Timestamp) error {
	copy(reply, r.plain[:])
	_ = wire.PutAuthTimestamp(reply, t3) // cannot fail: the reply holds the header
	if r.stampAuth != nil {
		return r.stampAuth.SealBase(reply)
	}
	return r.crypto.SealReflector(reply)
}

// senderTTL returns the Sender TTL of a reply: the received TTL or Hop
// Limit, 255 when the socket could not read it (RFC 5357 §4.2.1 MUST).
//
//declscope:shared // the unauthenticated and authenticated replies share it
func senderTTL(rx tstamp.RxMeta) uint8 {
	if rx.TTL >= 0 && rx.TTL <= 255 {
		return uint8(rx.TTL)
	}
	return ttlUnknown
}

// sendReply writes T3, as c has it, into the reply and sends it at once (SPEC §6.4 step 8).
// When the socket buffer is full it takes T3 again and retries once (step 9).
// A non-nil sealer seals the authenticated or encrypted reply after T3.
// A valid from is the source address of the reply: the address a socket
// bound to the wildcard was reached at, so that the Session-Sender sees the
// reply come from where it sent (SPEC §6.1). It needs a tstamp.SourceWriter;
// other sockets let the route choose. It returns the time of T3.
//
//declscope:shared // shared by the Light and Full reflectors
func sendReply(conn tstamp.Conn, reply []byte, to netip.AddrPort, from netip.Addr, tos int, c replyClock, sealer *replySealer) (time.Time, error) {
	sw, fromOK := conn.(tstamp.SourceWriter)
	fromOK = fromOK && from.IsValid()
	if sealer != nil {
		if len(reply) < wire.AuthReflectorHeaderSize {
			return time.Time{}, errShortReply
		}
		copy(sealer.plain[:], reply)
	}
	var (
		sent time.Time
		err  error
	)
	for range 2 {
		sent = time.Now()
		t3 := c.format.Encode(sent)
		if sealer != nil {
			err = sealer.stamp(reply, t3)
		} else {
			err = wire.PutTimestamp(reply, t3)
		}
		if err != nil {
			return sent, err
		}
		if fromOK {
			_, err = sw.WriteToFrom(reply, to, from, tos)
		} else {
			_, err = conn.WriteTo(reply, to, tos)
		}
		if err == nil || !retryable(err) {
			return sent, err
		}
	}
	return sent, err
}

var errShortReply = errors.New("reply shorter than its header")

// retryable reports whether a send failed only because the socket or device
// queue was momentarily full.
func retryable(err error) bool {
	return errors.Is(err, syscall.ENOBUFS) || errors.Is(err, syscall.EAGAIN)
}
