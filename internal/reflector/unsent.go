package reflector

import (
	"errors"
	"log/slog"
	"net/netip"
	"sync"
	"syscall"
	"time"

	"github.com/Akkanbe/gotwamp/internal/tstamp"
)

// unsentLogEvery bounds how often a reflector logs replies that it could not
// send: a firewall rule or a missing route makes one of every packet.
const unsentLogEvery = time.Minute

// unsentReplies handles the replies that the kernel does not send: those that
// exceed the MTU, which happens with DontFragment only (SPEC §6.1.2), and
// those that fail for another reason.
//
//declscope:shared // the Light and the Full reflector have one each
type unsentReplies struct {
	log *slog.Logger
	// dontFragment is DontFragment of the configuration.
	dontFragment bool

	//declscope:private
	tooLarge unsentLog
	//declscope:private
	failed unsentLog
}

// drop returns why a reply of size octets to to, which sendReply sent from the
// address from and with the TOS tos and which failed with err, was not sent.
// For each reason it logs the first at once and later ones at most once per
// unsentLogEvery, with how many it left out, and the MTU where it is the
// cause and the kernel tells it.
//
//declscope:shared // the Light and Full reflectors ask it about a failed send
func (r *unsentReplies) drop(conn tstamp.Conn, err error, size int, to netip.AddrPort, from netip.Addr, tos int) DropReason {
	if !r.dontFragment || !errors.Is(err, syscall.EMSGSIZE) {
		if skipped, ok := r.failed.due(); ok {
			r.log.Warn("reply not sent", "to", to, "local", conn.LocalAddr(), "err", err, "suppressed", skipped)
		}
		return DropSendFailed
	}
	if skipped, ok := r.tooLarge.due(); ok {
		mtu := 0 // not known
		if m, ok := conn.(tstamp.MTUReporter); ok {
			mtu, _ = m.RefusingMTU(to, from, tos, size)
		}
		r.log.Warn("reply not sent: larger than the MTU, and reflector.dont_fragment is set",
			"to", to, "local", conn.LocalAddr(), "udp_payload", size, "mtu", mtu, "suppressed", skipped)
	}
	return DropReplyTooLarge
}

// unsentLog says when to log the replies not sent for one reason.
type unsentLog struct {
	mu      sync.Mutex
	last    time.Time
	skipped int
}

// due reports whether to log the reply at hand, and how many it left out
// since the last one it logged.
func (l *unsentLog) due() (skipped int, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if !l.last.IsZero() && now.Sub(l.last) < unsentLogEvery {
		l.skipped++
		return 0, false
	}
	skipped = l.skipped
	l.last, l.skipped = now, 0
	return skipped, true
}
