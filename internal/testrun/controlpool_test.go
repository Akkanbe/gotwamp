package testrun

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Akkanbe/gotwamp/internal/control/client"
	"github.com/Akkanbe/gotwamp/internal/control/server"
	"github.com/Akkanbe/gotwamp/internal/schedule"
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// poolConn is one end of a control connection in memory.
type poolConn struct {
	net.Conn
	local, remote netip.AddrPort
}

func (c poolConn) LocalAddr() net.Addr  { return net.TCPAddrFromAddrPort(c.local) }
func (c poolConn) RemoteAddr() net.Addr { return net.TCPAddrFromAddrPort(c.remote) }

type poolHandler struct{}

func (poolHandler) Open(server.SessionSpec) (server.Session, error) {
	return nil, errors.New("not in this test")
}

// poolPeer is a TWAMP server in memory that counts its connections.
type poolPeer struct {
	t     *testing.T
	pool  *ControlPool
	srv   *server.Server
	log   *strings.Builder
	dials int
	conns []net.Conn    // of the server
	delay time.Duration // of the dial
	err   error         // of the dial, when set
}

func newPoolPeer(t *testing.T, features wire.Modes) *poolPeer {
	t.Helper()
	srv, err := server.New(server.Config{Modes: wire.ModeUnauthenticated | features, ServWait: 24 * time.Hour}, poolHandler{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	p := &poolPeer{t: t, srv: srv, log: &strings.Builder{}}
	p.pool = NewControlPool(slog.New(slog.NewTextHandler(p.log, nil)))
	return p
}

// logged returns the log, once the goroutines of the pool have written what
// they have to: a connection writes its records by itself, and the builder
// has no lock of its own.
func (p *poolPeer) logged() string {
	p.t.Helper()
	synctest.Wait()
	return p.log.String()
}

var poolServer = netip.MustParseAddrPort("192.0.2.10:862")

// acquire asks for the connection of session in group, with change made to
// the settings.
func (p *poolPeer) acquire(ctx context.Context, session, group string, change func(*sender.FullConfig)) (controlLease, error) {
	cfg := sender.DefaultConfig(netip.AddrPort{})
	fc := sender.FullConfig{Server: poolServer, Features: wire.ModeIndividualSessionControl, ControlTimeout: 15 * time.Second}
	if change != nil {
		change(&fc)
	}
	fc.Dial = func(ctx context.Context, _ netip.Addr, to netip.AddrPort) (net.Conn, error) {
		select {
		case <-time.After(p.delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if p.err != nil {
			return nil, p.err
		}
		p.dials++
		local := netip.AddrPortFrom(netip.MustParseAddr("198.51.100.5"), uint16(40000+p.dials))
		a, b := net.Pipe()
		p.conns = append(p.conns, b)
		go p.srv.ServeConn(p.t.Context(), poolConn{b, to, local})
		return poolConn{a, local, to}, nil
	}
	return p.pool.acquire(ctx, session, group, newControlKey(cfg, fc), func(ctx context.Context) (*sender.Control, error) {
		return sender.ConnectShared(ctx, cfg, fc)
	})
}

// join is acquire for a session that must share.
func (p *poolPeer) join(session string) controlLease {
	p.t.Helper()
	l, err := p.acquire(p.t.Context(), session, "g", nil)
	if err != nil || l.control == nil || !l.control.Shared() {
		p.t.Fatalf("%s: lease %+v, %v", session, l, err)
	}
	return l
}

func (p *poolPeer) sharing(session string, want ControlSharing) {
	p.t.Helper()
	synctest.Wait()
	if st := p.pool.Status(session); st.Sharing != want {
		p.t.Errorf("%s: %+v, want sharing %d", session, st, want)
	}
}

// TestControlPoolShares opens one connection for runs that come at once, and
// keeps it for later ones until no session is left.
func TestControlPoolShares(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newPoolPeer(t, server.FeatureModes)
		p.delay = time.Second
		leases := make(chan controlLease)
		for _, name := range []string{"a", "b", "c"} {
			go func() { leases <- p.join(name) }()
		}
		first := <-leases
		for range 2 {
			if l := <-leases; l.control != first.control || l.reused {
				t.Errorf("another connection: %+v", l)
			}
		}
		if p.dials != 1 {
			t.Errorf("%d connections", p.dials)
		}
		st := p.pool.Status("b")
		if st.Sharing != ControlShared || !slices.Equal(st.Sessions, []string{"a", "c"}) || st.Local.Port() != 40001 {
			t.Errorf("status of b: %+v", st)
		}
		// The runs end; the next of a finds the connection.
		for range 3 {
			first.release()
		}
		time.Sleep(9 * time.Minute)
		if l := p.join("a"); !l.reused || p.dials != 1 {
			t.Errorf("after 9 minutes: %+v, %d connections", l, p.dials)
		}
		// Sessions leave while a runs, then a does.
		p.pool.Leave("b")
		p.pool.Leave("c")
		p.pool.Leave("a")
		synctest.Wait()
		if first.control.Err() != nil {
			t.Error("closed under a run")
		}
		first.release()
		<-first.control.Lost()
		p.sharing("a", ControlNotConnected)
		if !strings.Contains(p.logged(), "no session uses it any more") {
			t.Errorf("log: %s", p.logged())
		}
		p.pool.Close()
	})
}

// TestControlPoolIdle closes a connection 10 minutes after its last run.
func TestControlPoolIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newPoolPeer(t, server.FeatureModes)
		p.join("a").release()
		time.Sleep(5 * time.Minute)
		l := p.join("b")
		time.Sleep(time.Hour) // a run of any length
		if l.control.Err() != nil {
			t.Fatal("closed under a run")
		}
		p.sharing("a", ControlShared)
		l.release()
		begin := time.Now()
		<-l.control.Lost()
		if d := time.Since(begin); d != controlIdle {
			t.Errorf("closed after %v", d)
		}
		p.sharing("a", ControlNotConnected)
		p.join("a").release()
		if p.dials != 2 {
			t.Errorf("%d connections", p.dials)
		}
		p.pool.Close()
	})
}

// TestControlPoolLost loses the connection: the next runs open another, and
// once more share it.
func TestControlPoolLost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newPoolPeer(t, server.FeatureModes)
		a, b := p.join("a"), p.join("b")
		_ = p.conns[0].Close()
		<-a.control.Lost()
		// At once, before the pool may have noticed.
		if l := p.join("a"); l.control == a.control || l.reused {
			t.Errorf("a got the lost connection: %+v", l)
		}
		a.release()
		b.release()
		p.sharing("b", ControlNotConnected)
		if l := p.join("b"); !l.reused || p.dials != 2 {
			t.Errorf("b: %+v, %d connections", l, p.dials)
		}
		if !strings.Contains(p.logged(), "level=WARN msg=\"shared control connection lost\" group=g server=192.0.2.10:862 local=198.51.100.5:40001 sessions=\"[a b]\"") {
			t.Errorf("log: %s", p.logged())
		}
		p.pool.Close()
	})
}

// TestControlPoolWithoutISC gives every run a connection of its own when the
// server lacks RFC 5938, without connecting twice for the first.
func TestControlPoolWithoutISC(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newPoolPeer(t, 0)
		p.delay = time.Second
		leases := make(chan controlLease, 2)
		for _, name := range []string{"a", "b"} {
			go func() {
				l, err := p.acquire(t.Context(), name, "g", nil)
				if err != nil {
					t.Error(err)
				}
				leases <- l
			}()
		}
		x, y := <-leases, <-leases
		if x.control == nil {
			x, y = y, x
		}
		if x.control == nil || x.control.Shared() || y.control != nil || p.dials != 1 {
			t.Errorf("leases %+v and %+v, %d connections", x, y, p.dials)
		}
		x.release()
		y.release()
		for _, name := range []string{"a", "b"} {
			if st := p.pool.Status(name); st.Sharing != ControlSeparate || st.Reason != SeparateNoISC || st.Detail == "" {
				t.Errorf("%s: %+v", name, st)
			}
		}
		// Again: the log does not repeat itself.
		if l, err := p.acquire(t.Context(), "a", "g", nil); err != nil || l.control == nil {
			t.Errorf("second run: %+v, %v", l, err)
		} else {
			l.release()
		}
		if n := strings.Count(p.logged(), "reason=no_individual_session_control"); n != 2 {
			t.Errorf("%d records, want one for each session:\n%s", n, p.logged())
		}
		p.pool.Close()
	})
}

// TestControlPoolMismatch keeps a session with other settings off the
// connection that others use, says why without the passphrase, and lets it
// have the group once they are gone.
func TestControlPoolMismatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newPoolPeer(t, server.FeatureModes)
		other := func(fc *sender.FullConfig) { fc.ControlDSCP, fc.Passphrase = 46, []byte("hunter2") }
		a := p.join("a")
		a.release() // a is between two runs: the group is still its own
		l, err := p.acquire(t.Context(), "b", "g", other)
		if err != nil || l.control != nil {
			t.Fatalf("b: %+v, %v", l, err)
		}
		st := p.pool.Status("b")
		if st.Reason != SeparateMismatch || !strings.Contains(st.Detail, "control_dscp 46 instead of 0") || !strings.Contains(st.Detail, "another passphrase") {
			t.Errorf("status %+v", st)
		}
		if strings.Contains(p.logged()+st.Detail, "hunter2") {
			t.Error("the passphrase is in the log or the status")
		}
		// Another group is another matter.
		if l, err := p.acquire(t.Context(), "c", "h", other); err != nil || !l.control.Shared() {
			t.Errorf("c: %+v, %v", l, err)
		}
		// a is redefined to the settings of b, both start again.
		if l, err := p.acquire(t.Context(), "a", "g", other); err != nil || l.control == a.control || !l.control.Shared() {
			t.Errorf("a redefined: %+v, %v", l, err)
		}
		<-a.control.Lost()
		if l, err := p.acquire(t.Context(), "b", "g", other); err != nil || l.control == nil {
			t.Errorf("b again: %+v, %v", l, err)
		}
		p.pool.joined("b", "g")
		p.sharing("b", ControlShared)
		p.pool.Close()
	})
}

// TestControlKeyModes: the extensions that a run asks for with a setting of the
// test, and not of the connection, are negotiated for the connection too: runs
// that differ in one do not share it (SPEC §5.6.1).
func TestControlKeyModes(t *testing.T) {
	plain := sender.DefaultConfig(netip.AddrPort{})
	ptp, dscpECN := plain, plain
	ptp.PTPv2Timestamps, dscpECN.DSCPECNMonitoring = true, true
	fc := sender.FullConfig{Server: poolServer}
	keys := []controlKey{newControlKey(plain, fc), newControlKey(ptp, fc), newControlKey(dscpECN, fc)}
	for i, k := range keys {
		for j, have := range keys {
			if detail := k.diff(have); (k == have) != (i == j) || (detail == "") != (i == j) {
				t.Errorf("keys %d and %d: equal %v, difference %q", i, j, k == have, detail)
			}
		}
	}
}

// TestControlPoolConnectFails fails every run that waited for the
// connection; the next one tries again.
func TestControlPoolConnectFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newPoolPeer(t, server.FeatureModes)
		p.delay, p.err = time.Second, errors.New("no route")
		errs := make(chan error, 2)
		for _, name := range []string{"a", "b"} {
			go func() {
				_, err := p.acquire(t.Context(), name, "g", nil)
				errs <- err
			}()
		}
		for range 2 {
			var ce *client.Error
			if err := <-errs; !errors.Is(err, p.err) || !errors.As(err, &ce) || ce.Stage != client.StageConnect {
				t.Errorf("err = %v", err)
			}
		}
		p.sharing("a", ControlNotConnected)
		p.err = nil
		p.join("a")
		p.pool.Close()
	})
}

// TestControlPoolConnectPanics: a panic while the connection is set up, which
// happens on a goroutine of the pool, fails the runs that wait for it and not
// the process (SPEC §12.2); the next one tries again.
func TestControlPoolConnectPanics(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newPoolPeer(t, server.FeatureModes)
		key := newControlKey(sender.DefaultConfig(netip.AddrPort{}), sender.FullConfig{Server: poolServer})
		errs := make(chan error, 2)
		for _, name := range []string{"a", "b"} {
			go func() {
				_, err := p.pool.acquire(t.Context(), name, "g", key, func(context.Context) (*sender.Control, error) {
					time.Sleep(time.Second) // the other waits by then
					panic("boom")
				})
				errs <- err
			}()
		}
		for range 2 {
			err := <-errs
			if se, ok := errors.AsType[*schedule.StageError](err); !ok || se.Stage != "internal" || !strings.Contains(err.Error(), "boom") {
				t.Errorf("err = %v", err)
			}
		}
		p.sharing("a", ControlNotConnected)
		p.join("a")
		p.pool.Close()
	})
}

// TestControlPoolCanceledRun cancels runs that wait for the connection: it
// opens for the one that stays, and is given up when none does.
func TestControlPoolCanceledRun(t *testing.T) {
	for _, features := range []wire.Modes{server.FeatureModes, 0} {
		synctest.Test(t, func(t *testing.T) {
			p := newPoolPeer(t, features)
			p.delay = time.Second
			ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
			defer cancel()
			stays := make(chan controlLease, 1)
			go func() {
				time.Sleep(50 * time.Millisecond)
				l, err := p.acquire(t.Context(), "b", "g", nil)
				if err != nil {
					t.Error(err)
				}
				stays <- l
			}()
			if _, err := p.acquire(ctx, "a", "g", nil); !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("a: %v", err)
			}
			l := <-stays
			if shared := l.control != nil && l.control.Shared(); shared != (features != 0) || p.dials != 1 {
				t.Errorf("b: %+v, %d connections", l, p.dials)
			}
			l.release()
			p.pool.Leave("a")
			p.pool.Leave("b")
			ctx, cancel = context.WithTimeout(t.Context(), 100*time.Millisecond)
			defer cancel()
			if _, err := p.acquire(ctx, "a", "g", nil); !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("a alone: %v", err)
			}
			time.Sleep(2 * time.Second)
			if p.dials != 1 {
				t.Errorf("%d connections: the one nobody waits for was opened", p.dials)
			}
			p.pool.Close()
			if l, err := p.acquire(t.Context(), "a", "g", nil); err != nil || l.control != nil {
				t.Errorf("after Close: %+v, %v", l, err)
			}
		})
	}
}

// TestControlPoolFull takes a session that the server refused off the
// connection.
func TestControlPoolFull(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newPoolPeer(t, server.FeatureModes)
		p.join("a")
		b := p.join("b")
		b.release()
		p.pool.full("b", "g")
		p.sharing("b", ControlSeparate)
		if st := p.pool.Status("a"); len(st.Sessions) != 0 || st.Sharing != ControlShared {
			t.Errorf("a: %+v", st)
		}
		// It asks again with the next run, and stays separate until the
		// server accepts it.
		p.join("b")
		p.sharing("b", ControlSeparate)
		p.pool.joined("b", "g")
		p.sharing("b", ControlShared)
		p.pool.Close()
	})
}
