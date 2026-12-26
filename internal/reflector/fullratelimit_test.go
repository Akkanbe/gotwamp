//declscope:namespace full

package reflector_test

import (
	"net/netip"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Akkanbe/gotwamp/internal/control/server"
	"github.com/Akkanbe/gotwamp/internal/reflector"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// reflected sends n packets that arrive now and returns the Reflector
// Sequence Numbers of the replies.
func reflected(t *testing.T, c *fakeConn, n int) []uint32 {
	t.Helper()
	var seqs []uint32
	for range n {
		for _, out := range send(c, senderPacket(1, 41), fullSender) {
			var p wire.ReflectorPacket
			if err := p.Decode(out.b); err != nil {
				t.Fatal(err)
			}
			seqs = append(seqs, p.Seq)
		}
	}
	return seqs
}

// TestFullRateLimit: a session reflects a burst of one second of its limit
// and then as many packets per second (SPEC §5.10). What it drops counts as
// rate_limit, not as received by the session (REFWAIT), and leaves no gap in
// the Reflector Sequence Numbers.
func TestFullRateLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newFull(t, reflector.FullConfig{RateLimitPPS: 10})
		s, c := h.open(server.SessionSpec{})
		s.Start(time.Now())
		burst := time.Now()
		if got := reflected(t, c, 25); len(got) != 10 || got[9] != 9 {
			t.Fatalf("a burst of 25: replies %v, want 0 to 9", got)
		}
		time.Sleep(50 * time.Millisecond)
		if got := reflected(t, c, 1); len(got) != 0 {
			t.Errorf("reflected with half a token")
		}
		if last := s.Stats().LastReceived; !last.Equal(burst) {
			t.Errorf("a dropped packet moved the last reception to %v", last)
		}
		time.Sleep(50 * time.Millisecond)
		if got := reflected(t, c, 2); len(got) != 1 || got[0] != 10 {
			t.Errorf("after 100ms: replies %v, want number 10 only", got)
		}
		// A sender at the limit loses nothing.
		for i := range 50 {
			time.Sleep(100 * time.Millisecond)
			if got := reflected(t, c, 1); len(got) != 1 {
				t.Fatalf("packet %d at the limit was dropped", i)
			}
		}
		// A pause fills the bucket, up to one second.
		time.Sleep(time.Minute)
		if got := reflected(t, c, 25); len(got) != 10 {
			t.Errorf("a burst after a pause: %d replies, want 10", len(got))
		}
		st, cnt := s.Stats(), h.full.Counters()
		if st.Received != 71 || st.Reflected != 71 {
			t.Errorf("stats = %+v, want 71 packets", st)
		}
		if cnt.Received != 103 || cnt.Reflected != 71 || cnt.Dropped[reflector.DropRateLimit] != 32 {
			t.Errorf("counters = %+v, want 103 received, 71 reflected, 32 rate_limit", cnt)
		}
	})
}

// TestFullRateLimitPerSession: every session has a bucket of its own.
func TestFullRateLimitPerSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newFull(t, reflector.FullConfig{RateLimitPPS: 3})
		for i := range 2 {
			s, c := h.open(server.SessionSpec{})
			s.Start(time.Now())
			if got := reflected(t, c, 5); len(got) != 3 {
				t.Errorf("session %d: %d replies, want 3", i, len(got))
			}
		}
	})
}

// TestFullRateLimitOff: there is no limit by default.
func TestFullRateLimitOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newFull(t, reflector.FullConfig{})
		s, c := h.open(server.SessionSpec{})
		s.Start(time.Now())
		if got := reflected(t, c, 1000); len(got) != 1000 {
			t.Errorf("%d of 1000 packets reflected", len(got))
		}
	})
}

// TestFullRateLimitOwnPackets: only packets that would be reflected take
// tokens. The others are dropped for the reason they have without a limit, so
// that they cannot use up the session's rate.
func TestFullRateLimitOwnPackets(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newFull(t, reflector.FullConfig{RateLimitPPS: 2})
		s, c := h.open(server.SessionSpec{})
		reflected(t, c, 3) // before Start-Sessions
		s.Start(time.Now())
		for range 3 {
			send(c, senderPacket(1, 41), netip.MustParseAddrPort("203.0.113.9:50000"))
			send(c, senderPacket(1, 13), fullSender)
		}
		if got := reflected(t, c, 3); len(got) != 2 {
			t.Errorf("%d replies, want 2", len(got))
		}
		s.Stop(time.Now().Add(-time.Nanosecond))
		reflected(t, c, 3)
		d := h.full.Counters().Dropped
		if d[reflector.DropNotStarted] != 3 || d[reflector.DropUnknownSession] != 3 || d[reflector.DropMalformed] != 3 ||
			d[reflector.DropRateLimit] != 1 || d[reflector.DropDrained] != 3 {
			t.Errorf("dropped = %v", d)
		}
	})
	// The HMAC is checked first as well.
	synctest.Test(t, func(t *testing.T) {
		h := newFull(t, reflector.FullConfig{RateLimitPPS: 1})
		spec, crypto := authSession(t, wire.SecurityAuthenticated, 1)
		_, other := authSession(t, wire.SecurityAuthenticated, 2)
		s, c := h.open(spec)
		s.Start(time.Now())
		for range 3 {
			send(c, authPacket(other, 1, 64), fullSender)
		}
		if out := send(c, authPacket(crypto, 1, 64), fullSender); len(out) != 1 {
			t.Error("forged packets used up the rate of the session")
		}
		if d := h.full.Counters().Dropped; d[reflector.DropAuth] != 3 || d[reflector.DropRateLimit] != 0 {
			t.Errorf("dropped = %v", d)
		}
	})
}

// TestFullRateLimitClockStep: receive times are wall-clock times. After a step
// back the session goes on at its rate, and does not wait for the old time.
func TestFullRateLimitClockStep(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newFull(t, reflector.FullConfig{RateLimitPPS: 1})
		s, c := h.open(server.SessionSpec{})
		now := time.Now()
		s.Start(now.Add(-2 * time.Hour))
		arrive := func(at time.Time) int {
			c.in <- rxPacket{b: senderPacket(1, 41), from: fullSender, meta: tstamp.RxMeta{At: at.Round(0), TTL: 64, TOS: -1}}
			synctest.Wait()
			return len(c.sent())
		}
		for i, step := range []struct {
			at   time.Duration
			want int
		}{
			{0, 1},
			{-time.Hour, 0}, // the step itself gains no token
			{-time.Hour + time.Second, 1},
			{-time.Hour + 1500*time.Millisecond, 0},
			{-time.Hour + 2*time.Second, 1},
		} {
			if got := arrive(now.Add(step.at)); got != step.want {
				t.Errorf("packet %d at %v: %d replies, want %d", i, step.at, got, step.want)
			}
		}
	})
}

// TestFullRateLimitReorderedTimes: a receive time a little before the last
// one is no clock step. The time between the two gives its tokens once.
func TestFullRateLimitReorderedTimes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newFull(t, reflector.FullConfig{RateLimitPPS: 10})
		s, c := h.open(server.SessionSpec{})
		now := time.Now()
		s.Start(now.Add(-time.Hour))
		arrive := func(at time.Time) int {
			c.in <- rxPacket{b: senderPacket(1, 41), from: fullSender, meta: tstamp.RxMeta{At: at.Round(0), TTL: 64, TOS: -1}}
			synctest.Wait()
			return len(c.sent())
		}
		for i := range 10 {
			if arrive(now) != 1 {
				t.Fatalf("packet %d of the burst dropped", i)
			}
		}
		replies := 0
		for i := range 100 {
			at := now.Add(time.Duration(i) * time.Millisecond)
			replies += arrive(at) + arrive(at.Add(-500*time.Millisecond))
		}
		if replies > 1 {
			t.Errorf("%d replies in 100 ms at 10 pps, want at most 1", replies)
		}
	})
}
