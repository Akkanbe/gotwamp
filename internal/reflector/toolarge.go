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

// tooLargeLogEvery bounds how often a reflector logs replies that the kernel
// refused: every large packet of a sender makes one.
const tooLargeLogEvery = time.Minute

// tooLargeReplies handles the replies that the kernel does not send because
// they exceed the MTU, which happens with DontFragment only (SPEC §6.1.2).
//
//declscope:shared // the Light and the Full reflector have one each
type tooLargeReplies struct {
	log *slog.Logger
	// enabled is DontFragment.
	enabled bool

	//declscope:private
	mu sync.Mutex
	//declscope:private
	last time.Time
	//declscope:private
	skipped int
}

// refused reports whether err is such a refusal of a reply of size octets to
// to, which sendReply sent from the address from and with the TOS tos. It
// logs the first at once and later ones at most once per tooLargeLogEvery,
// with how many it left out, and the MTU where the kernel tells it.
//
//declscope:shared // the Light and Full reflectors ask it about a failed send
func (r *tooLargeReplies) refused(conn tstamp.Conn, err error, size int, to netip.AddrPort, from netip.Addr, tos int) bool {
	if !r.enabled || !errors.Is(err, syscall.EMSGSIZE) {
		return false
	}
	r.mu.Lock()
	now := time.Now()
	if !r.last.IsZero() && now.Sub(r.last) < tooLargeLogEvery {
		r.skipped++
		r.mu.Unlock()
		return true
	}
	skipped := r.skipped
	r.last, r.skipped = now, 0
	r.mu.Unlock()
	mtu := 0 // not known
	if m, ok := conn.(tstamp.MTUReporter); ok {
		mtu, _ = m.RefusingMTU(to, from, tos, size)
	}
	r.log.Warn("reply not sent: larger than the MTU, and reflector.dont_fragment is set",
		"to", to, "local", conn.LocalAddr(), "udp_payload", size, "mtu", mtu, "suppressed", skipped)
	return true
}
