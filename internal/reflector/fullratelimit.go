//declscope:namespace full

package reflector

import "time"

// sessionLimiter is the token bucket of one Full test session (SPEC §5.10):
// it holds one second of the rate, and is full before the first packet. The
// zero value does not limit. It is not safe for concurrent use.
type sessionLimiter struct {
	rate   float64 // tokens per second, and the size of the bucket; 0 does not limit
	tokens float64
	last   time.Time // when tokens was last brought up to date
}

func newSessionLimiter(pps int) sessionLimiter {
	return sessionLimiter{rate: float64(pps), tokens: float64(pps)}
}

// allow takes one token for a packet that arrived at now and reports whether
// there was one. Receive times are wall-clock times, so they can go back when
// the clock is set (refillBucket).
func (l *sessionLimiter) allow(now time.Time) bool {
	if l.rate == 0 {
		return true
	}
	l.tokens, l.last = refillBucket(l.tokens, l.rate, l.last, now)
	if l.tokens < 1 {
		return false
	}
	l.tokens--
	return true
}
