//declscope:namespace controlpool // the comparisons run against the server of its tests

package testrun

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/control/client"
	"github.com/Akkanbe/gotwamp/internal/control/keystore"
	"github.com/Akkanbe/gotwamp/internal/control/server"
	"github.com/Akkanbe/gotwamp/internal/schedule"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

const (
	jointDSCP    = gotwampv1.ComparisonDimension_COMPARISON_DIMENSION_DSCP
	jointPadding = gotwampv1.ComparisonDimension_COMPARISON_DIMENSION_PADDING
)

var jointKeys = keystore.Map{"probe": []byte("a passphrase")}

// jointServer offers every security mode and extension.
func jointServer() server.Config {
	return server.Config{
		Modes: wire.ModeUnauthenticated | wire.ModeAuthenticated | wire.ModeEncrypted | wire.ModeMixed | server.FeatureModes,
		Keys:  jointKeys, Count: wire.GreetingCountMin,
	}
}

// jointResult is what a comparison told.
type jointResult struct {
	started    map[uint32]string // the SID by row
	comparison *gotwampv1.ComparisonSummary
	failure    *gotwampv1.TestEvent
	err        error
}

// compare runs a Full comparison of values against p, with 4 packets a row
// and 2 ms between the packets, unless change says otherwise.
func (p *sharedPeer) compare(ctx context.Context, t *testing.T, dimension gotwampv1.ComparisonDimension, values []uint32, change func(*gotwampv1.TestSpec)) jointResult {
	t.Helper()
	spec := &gotwampv1.TestSpec{
		Target: "127.0.0.1", Mode: gotwampv1.Mode_MODE_FULL, ControlPort: uint32(p.port), Count: proto.Uint32(uint32(4 * len(values))),
		Interval: durationpb.New(2 * time.Millisecond), Timeout: durationpb.New(500 * time.Millisecond),
		Compare: &gotwampv1.TestComparison{Dimension: dimension, Values: values},
	}
	if change != nil {
		change(spec)
	}
	a, err := NewAdHoc(config.Default(), jointKeys, spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.ResolveTarget(ctx, &p.runner); err != nil {
		t.Fatal(err)
	}
	res := jointResult{started: map[uint32]string{}}
	_, res.err = a.Run(ctx, &p.runner)
	a.End(res.err)
	if err := a.Deliver(func(ev *gotwampv1.TestEvent) error {
		switch {
		case ev.GetStarted() != nil:
			if _, again := res.started[ev.GetRow()]; again {
				t.Errorf("row %d started twice", ev.GetRow())
			}
			res.started[ev.GetRow()] = string(ev.GetStarted().GetSid())
			if got := ev.GetStarted().GetRemote().GetControlPort(); got != uint32(p.port) {
				t.Errorf("row %d started with the control port %d, want %d", ev.GetRow(), got, p.port)
			}
		case ev.GetComparison() != nil:
			res.comparison = ev.GetComparison()
		case ev.GetError() != nil:
			res.failure = ev
		}
		return nil
	}, func() {}); err != nil {
		t.Fatal(err)
	}
	if n := p.open.Load(); n != 0 {
		t.Errorf("%d test sockets still open", n)
	}
	return res
}

// complete checks that a comparison measured all n rows without a loss, each
// in the session it had told of.
func (r jointResult) complete(t *testing.T, n int) {
	t.Helper()
	if r.err != nil || len(r.comparison.GetRows()) != n || len(r.started) != n {
		t.Fatalf("%v; %d rows started; %v", r.err, len(r.started), r.comparison)
	}
	sids := map[string]bool{}
	for i, row := range r.comparison.GetRows() {
		s := row.GetSummary()
		sid := string(s.GetSid())
		if s.GetSent() != 4 || s.GetReceived() != 4 || s.GetInvalid() || s.GetAborted() || row.GetError() != nil || sid != r.started[uint32(i)] || sids[sid] {
			t.Errorf("row %d: %v", i, row)
		}
		sids[sid] = true
	}
}

// accepted checks how many control connections the server has accepted, and
// that it refused none.
func (p *sharedPeer) accepted(t *testing.T, want uint64) {
	t.Helper()
	if st := p.srv.Status(); st.ConnectionsAccepted != want || st.ConnectionsRejected != 0 {
		t.Errorf("%d control connections accepted and %d refused, want %d", st.ConnectionsAccepted, st.ConnectionsRejected, want)
	}
}

// drained waits until the server has let go of every connection and session.
func (p *sharedPeer) drained(t *testing.T) {
	t.Helper()
	for range 500 {
		if st := p.srv.Status(); st.ConnectionsActive == 0 && st.SessionsActive == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the server still has %+v", p.srv.Status())
}

// TestComparisonOneConnection: the rows of a Full comparison share one control
// connection in every security mode, also with a server that takes only one
// from each client.
func TestComparisonOneConnection(t *testing.T) {
	for security := gotwampv1.SecurityMode_SECURITY_MODE_UNAUTHENTICATED; security <= gotwampv1.SecurityMode_SECURITY_MODE_MIXED; security++ {
		for name, tc := range map[string]struct {
			dimension gotwampv1.ComparisonDimension
			values    []uint32
		}{
			"2 classes":  {jointDSCP, []uint32{0, 46}},
			"8 classes":  {jointDSCP, []uint32{0, 8, 10, 18, 26, 34, 46, 48}},
			"2 paddings": {jointPadding, []uint32{100, 1200}},
			"8 paddings": {jointPadding, []uint32{0, 50, 100, 200, 400, 800, 1000, 1200}},
		} {
			for _, whole := range []bool{false, true} {
				t.Run(fmt.Sprintf("%v/%s/dont_fragment=%v", security, name, whole), func(t *testing.T) {
					t.Parallel()
					cfg := jointServer()
					cfg.MaxConnectionsPerSource = 1
					p := newSharedPeer(t, cfg)
					res := p.compare(t.Context(), t, tc.dimension, tc.values, func(s *gotwampv1.TestSpec) {
						s.Security, s.DontFragment, s.DscpEcnMonitoring = security, &whole, proto.Bool(true)
						if security != gotwampv1.SecurityMode_SECURITY_MODE_UNAUTHENTICATED {
							s.KeyId = "probe"
						}
					})
					res.complete(t, len(tc.values))
					p.accepted(t, 1)
					if c := res.comparison; c.GetControlConnections() != 1 || c.GetControlSeparate() != "" {
						t.Errorf("told of %d control connections, %q", c.GetControlConnections(), c.GetControlSeparate())
					}
					for i, row := range res.comparison.GetRows() {
						if d := row.GetSummary().GetDscpReflected(); tc.dimension == jointDSCP && d.GetMode() != tc.values[i] {
							t.Errorf("row %d: the reflector saw DSCP %v, want %d", i, d, tc.values[i])
						}
					}
					p.drained(t)
				})
			}
		}
	}
}

// TestComparisonIndividualSessionControl: a user who asks for RFC 5938 gets
// its commands, for all rows at once.
func TestComparisonIndividualSessionControl(t *testing.T) {
	p := newSharedPeer(t, jointServer())
	p.compare(t.Context(), t, jointDSCP, []uint32{0, 34, 46}, func(s *gotwampv1.TestSpec) {
		s.RequireExtensions = []gotwampv1.Extension{gotwampv1.Extension_EXTENSION_INDIVIDUAL_SESSION_CONTROL}
	}).complete(t, 3)
	p.accepted(t, 1)
}

// closingListener makes the first connection end when the client sends more
// than left octets.
type closingListener struct {
	net.Listener
	left int
	used bool
}

// closingAfter returns a listener on loopback whose first connection ends
// after so many octets, or a normal one for 0.
func closingAfter(t *testing.T, octets int) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if octets == 0 {
		return ln
	}
	return &closingListener{Listener: ln, left: octets}
}

func (l *closingListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil || l.used {
		return c, err
	}
	l.used = true
	return &closingConn{Conn: c, left: l.left}, nil
}

type closingConn struct {
	net.Conn
	left int
}

func (c *closingConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if c.left -= n; c.left < 0 {
		_ = c.Close()
		return 0, io.EOF
	}
	return n, err
}

// TestComparisonSeparate: a server that takes one session on a connection
// gets a connection for each row, and the result says why.
func TestComparisonSeparate(t *testing.T) {
	limited := jointServer()
	limited.MaxSessionsPerConnection = 1
	for name, tc := range map[string]struct {
		cfg   server.Config
		close int // the octets after which the first connection ends; 0: never
		why   string
	}{
		"refuses the next session": {limited, 0, "accept=4"},
		"closes the connection":    {jointServer(), wire.SetUpResponseSize + wire.RequestTWSessionSize, "request: "},
	} {
		t.Run(name, func(t *testing.T) {
			p := newSharedPeerOn(t, tc.cfg, closingAfter(t, tc.close))
			res := p.compare(t.Context(), t, jointDSCP, []uint32{0, 34, 46}, nil)
			res.complete(t, 3)
			p.accepted(t, 4)
			if c := res.comparison; c.GetControlConnections() != 3 || !strings.Contains(c.GetControlSeparate(), tc.why) {
				t.Errorf("told of %d control connections, %q", c.GetControlConnections(), c.GetControlSeparate())
			}
			p.drained(t)
		})
	}
}

// slowListener makes the server notice the end of a connection only after wait.
type slowListener struct {
	net.Listener
	wait func()
}

func (l slowListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	return slowConn{c, l.wait}, err
}

type slowConn struct {
	net.Conn
	wait func()
}

func (c slowConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if errors.Is(err, io.EOF) {
		c.wait()
	}
	return n, err
}

// TestComparisonSeparateWithinLimits: the connections for each row wait until
// the server has let go of the one that it refused them on, so that limits per
// source as high as the number of rows are enough.
func TestComparisonSeparateWithinLimits(t *testing.T) {
	for name, limit := range map[string]func(*server.Config){
		"connections": func(c *server.Config) { c.MaxConnectionsPerSource = 2 },
		"sessions":    func(c *server.Config) { c.MaxSessionsPerSource = 2 },
	} {
		for _, isc := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/isc=%v", name, isc), func(t *testing.T) {
				cfg := jointServer()
				cfg.MaxSessionsPerConnection = 1
				limit(&cfg)
				p := newSharedPeerOn(t, cfg, slowListener{closingAfter(t, 0), func() { time.Sleep(100 * time.Millisecond) }})
				res := p.compare(t.Context(), t, jointDSCP, []uint32{0, 46}, func(s *gotwampv1.TestSpec) {
					if isc {
						s.RequireExtensions = []gotwampv1.Extension{gotwampv1.Extension_EXTENSION_INDIVIDUAL_SESSION_CONTROL}
					}
				})
				if res.err != nil {
					t.Fatal(res.err)
				}
				res.complete(t, 2)
				p.accepted(t, 3)
			})
		}
	}
}

// TestComparisonRefusedAtOnce: when no other connections follow, the refusal is
// told without a wait for the server, which here never lets go by itself.
func TestComparisonRefusedAtOnce(t *testing.T) {
	cfg := jointServer()
	cfg.MaxPadding = 100
	told := make(chan struct{})
	p := newSharedPeerOn(t, cfg, slowListener{closingAfter(t, 0), func() { <-told }})
	began := time.Now()
	res := p.compare(t.Context(), t, jointPadding, []uint32{200, 1000}, nil)
	took := time.Since(began)
	close(told)
	if accept := res.failure.GetError().GetAccept(); accept != 3 || took >= time.Second {
		t.Errorf("accept %d after %v, want 3 at once; %v", accept, took, res.err)
	}
	p.accepted(t, 1)
}

// TestComparisonNotSetUp: what fails a comparison before it starts, how many
// connections that took, and whether the error belongs to a row.
func TestComparisonNotSetUp(t *testing.T) {
	for name, tc := range map[string]struct {
		cfg       func(*server.Config)
		close     int // as in TestComparisonSeparate
		paddings  []uint32
		accepted  uint64
		stage     gotwampv1.RunStage
		accept    uint32
		row, text string
	}{
		"no common mode": {
			cfg: func(c *server.Config) { c.Modes = wire.ModeAuthenticated }, paddings: []uint32{0, 50},
			accepted: 1, stage: gotwampv1.RunStage_RUN_STAGE_GREETING, row: "none",
		},
		// The value is what the server does not take: other connections
		// would not change that.
		"unsupported value": {
			cfg: func(c *server.Config) { c.MaxPadding = 100 }, paddings: []uint32{50, 1000},
			accepted: 1, stage: gotwampv1.RunStage_RUN_STAGE_REQUEST, accept: 3, row: "1",
		},
		"no session at all": {
			cfg: func(*server.Config) {}, close: wire.SetUpResponseSize, paddings: []uint32{50, 1000},
			accepted: 1, stage: gotwampv1.RunStage_RUN_STAGE_REQUEST, row: "any",
		},
		"neither way": {
			cfg: func(c *server.Config) { c.MaxSessions = 1 }, paddings: []uint32{50, 1000},
			accepted: 3, stage: gotwampv1.RunStage_RUN_STAGE_REQUEST, accept: 5, row: "any", text: "before, on one control connection: ",
		},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := jointServer()
			tc.cfg(&cfg)
			p := newSharedPeerOn(t, cfg, closingAfter(t, tc.close))
			res := p.compare(t.Context(), t, jointPadding, tc.paddings, nil)
			e := res.failure.GetError()
			row := "none"
			if res.failure != nil && res.failure.Row != nil {
				if row = fmt.Sprint(res.failure.GetRow()); tc.row == "any" {
					row = "any"
				}
			}
			if res.comparison != nil || e.GetStage() != tc.stage || tc.accept != 0 && e.GetAccept() != tc.accept || row != tc.row || !strings.Contains(e.GetMessage(), tc.text) {
				t.Errorf("row %s, %v; %v", row, e, res.comparison)
			}
			p.accepted(t, tc.accepted)
			p.drained(t)
		})
	}
}

// longer makes a comparison that ends by itself only after a minute.
func longer(s *gotwampv1.TestSpec) {
	s.Count, s.Interval = proto.Uint32(6000), durationpb.New(10*time.Millisecond)
}

// waitSessions waits until n sessions run on the server for a while.
func (p *sharedPeer) waitSessions(t *testing.T, n int) {
	t.Helper()
	for range 500 {
		if p.srv.Status().SessionsActive == n {
			time.Sleep(300 * time.Millisecond)
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Errorf("no %d sessions: %+v", n, p.srv.Status())
}

// TestComparisonLosesConnection: every row is invalid when the server goes
// away.
func TestComparisonLosesConnection(t *testing.T) {
	p := newSharedPeer(t, jointServer())
	go func() { p.waitSessions(t, 3); p.kill() }()
	res := p.compare(t.Context(), t, jointDSCP, []uint32{0, 34, 46}, longer)
	if !errors.Is(res.err, client.ErrControlLost) || res.failure.GetError().GetReason() != gotwampv1.RunErrorReason_RUN_ERROR_REASON_CONTROL_LOST {
		t.Errorf("%v; %v", res.err, res.failure)
	}
	if len(res.comparison.GetRows()) != 3 {
		t.Fatalf("%v", res.comparison)
	}
	for i, row := range res.comparison.GetRows() {
		if s := row.GetSummary(); !s.GetInvalid() || s.GetReceived() == 0 || row.GetError().GetReason() != gotwampv1.RunErrorReason_RUN_ERROR_REASON_CONTROL_LOST {
			t.Errorf("row %d: %v", i, row)
		}
	}
	p.accepted(t, 1)
}

// TestComparisonStopped: a comparison that is stopped has results that count,
// and leaves nothing on the server.
func TestComparisonStopped(t *testing.T) {
	p := newSharedPeer(t, jointServer())
	ctx, cancel := context.WithCancel(t.Context())
	go func() { p.waitSessions(t, 3); cancel() }()
	res := p.compare(ctx, t, jointDSCP, []uint32{0, 34, 46}, longer)
	if !errors.Is(res.err, context.Canceled) || res.failure != nil || !res.comparison.GetAborted() {
		t.Errorf("%v; %v; %v", res.err, res.failure, res.comparison)
	}
	for i, row := range res.comparison.GetRows() {
		if s := row.GetSummary(); s.GetInvalid() || !s.GetAborted() || s.GetReceived() == 0 {
			t.Errorf("row %d: %v", i, row)
		}
	}
	p.accepted(t, 1)
	p.drained(t)
}

// TestComparisonStoppedAnytime: whenever a comparison is stopped, also while it
// connects and while it falls back to a connection for each row, it ends
// without an error event, and no socket, session or connection is left.
func TestComparisonStoppedAnytime(t *testing.T) {
	for name, limit := range map[string]int{"one connection": 0, "fallback": 1} {
		t.Run(name, func(t *testing.T) {
			cfg := jointServer()
			cfg.MaxSessionsPerConnection = limit
			p := newSharedPeer(t, cfg)
			for after := time.Duration(0); after < 20*time.Millisecond; after += time.Millisecond {
				ctx, cancel := context.WithCancel(t.Context())
				time.AfterFunc(after, cancel)
				res := p.compare(ctx, t, jointDSCP, []uint32{0, 34, 46}, longer)
				if !errors.Is(res.err, context.Canceled) || res.failure != nil {
					t.Errorf("after %v: %v; %v", after, res.err, res.failure)
				}
			}
			p.drained(t)
		})
	}
}

// breakingConn fails to read after a while.
type breakingConn struct {
	tstamp.Conn
	at     time.Time
	closed atomic.Pointer[time.Time] // of the first Close
}

func (c *breakingConn) Close() error {
	now := time.Now()
	c.closed.CompareAndSwap(nil, &now)
	return c.Conn.Close()
}

var errBreaks = errors.New("the socket broke")

func (c *breakingConn) ReadFrom(b []byte) (int, netip.AddrPort, tstamp.RxMeta, error) {
	if time.Now().After(c.at) {
		return 0, netip.AddrPort{}, tstamp.RxMeta{}, errBreaks
	}
	return c.Conn.ReadFrom(b)
}

// TestComparisonRowEndsEarly: a row that fails closes its socket and leaves
// the others running on the connection, and their results count.
func TestComparisonRowEndsEarly(t *testing.T) {
	p := newSharedPeer(t, jointServer())
	listen := p.runner.Listen
	var broken *breakingConn
	p.runner.Listen = func(network string, local netip.AddrPort, opts tstamp.Options, target netip.Addr) (tstamp.Conn, error) {
		c, err := listen(network, local, opts, target)
		if err == nil && opts.TOS>>2 == 34 {
			broken = &breakingConn{Conn: c, at: time.Now().Add(300 * time.Millisecond)}
			c = broken
		}
		return c, err
	}
	res := p.compare(t.Context(), t, jointDSCP, []uint32{0, 34, 46}, func(s *gotwampv1.TestSpec) {
		s.Count, s.Interval = proto.Uint32(90), durationpb.New(10*time.Millisecond)
	})
	se, ok := errors.AsType[*schedule.StageError](res.err)
	if !errors.Is(res.err, errBreaks) || ok && se.Accept != 0 || res.failure.GetRow() != 1 || len(res.comparison.GetRows()) != 3 {
		t.Fatalf("%v; %v; %v", res.err, res.failure, res.comparison)
	}
	for i, row := range res.comparison.GetRows() {
		s := row.GetSummary()
		if i == 1 && (row.GetError() == nil || !s.GetAborted()) || i != 1 && (row.GetError() != nil || s.GetReceived() != 30 || s.GetInvalid()) {
			t.Errorf("row %d: %v", i, row)
		}
	}
	// The other rows send for 0.9 s; the broken one does not hold its socket
	// until their common Stop-Sessions (SPEC §5.6.2).
	if at := broken.closed.Load(); at == nil || time.Since(*at) < 300*time.Millisecond {
		t.Errorf("the row that failed closed its socket at %v, with the others", at)
	}
	p.accepted(t, 1)
	p.drained(t)
}
