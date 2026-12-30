package sender

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
	"unsafe"

	"github.com/Akkanbe/gotwamp/internal/stats"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
	"github.com/Akkanbe/gotwamp/internal/twamp/deviate"
	"github.com/Akkanbe/gotwamp/internal/twamp/errest"
	"github.com/Akkanbe/gotwamp/internal/twamp/ntptime"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

var (
	reflectorAddr = netip.MustParseAddrPort("192.0.2.10:862")
	senderAddr    = netip.MustParseAddrPort("198.51.100.5:50000")
)

// behavior is what the network and the fake reflector do with one packet.
type behavior struct {
	drop       bool          // lost on the forward path
	fwd, rev   time.Duration // one-way delays
	forwardDup bool          // the reflector receives it twice, 1 ms apart
	reverseDup bool          // every reply arrives twice, 1 ms apart
	// step is how far the wall clock was set forward between the send and the
	// arrival of the reply.
	step time.Duration
}

var normal = behavior{fwd: 5 * time.Millisecond, rev: 5 * time.Millisecond}

type datagram struct {
	b    []byte
	from netip.AddrPort
	at   time.Time // when it arrived, which the kernel notes however late it is read
}

type sentPacket struct {
	at  time.Time
	pkt wire.SenderPacket
	len int
}

// link is an in-memory tstamp.Conn whose peer is a stateful TWAMP Light
// reflector 1 ms of processing away. It runs inside a synctest bubble.
type link struct {
	behave       func(seq uint32) behavior
	writeErr     func(seq uint32, attempt int) error
	readErr      error
	reflectorEst errest.Estimate
	// dscpecn, when set, makes the reflector write the S-DSCP-ECN octet the
	// packet seq arrived with (RFC 7750).
	dscpecn func(seq uint32) wire.DSCPECN
	// replySSID, when set, is written into the replies as a STAMP SSID.
	replySSID uint16
	// stamp, when set, makes the reflector a STAMP one, which processes the
	// TLVs of packet seq with it (RFC 8972 §4).
	stamp func(seq uint32, tlvs []byte)
	// stampAuth, when set beside stamp, answers in the authenticated mode.
	stampAuth *wire.STAMPAuth
	// tos is the TOS octet the replies arrive with.
	tos int
	// replyFormat is the format the reflector writes T2 and T3 in. Its Error
	// Estimate is reflectorEst, whose Z bit may contradict it.
	replyFormat wire.TimeFormat
	// tamper, when set, changes a reply before it is delivered.
	tamper func(reply []byte)

	in   chan datagram
	wake chan struct{}

	mu       sync.Mutex
	deadline time.Time
	rseq     uint32
	attempts map[uint32]int
	sent     []sentPacket
}

func newLink() *link {
	return &link{
		behave:       func(uint32) behavior { return normal },
		reflectorEst: errest.Compute(10*time.Microsecond, true),
		in:           make(chan datagram, 4096),
		wake:         make(chan struct{}, 1),
		attempts:     make(map[uint32]int),
	}
}

func (l *link) WriteTo(b []byte, to netip.AddrPort, tos int) (time.Time, error) {
	now := time.Now()
	var p wire.SenderPacket
	if err := p.Decode(b); err != nil || to != reflectorAddr || tos != -1 {
		panic("bad send")
	}
	l.mu.Lock()
	attempt := l.attempts[p.Seq]
	l.attempts[p.Seq]++
	l.mu.Unlock()
	if l.writeErr != nil {
		if err := l.writeErr(p.Seq, attempt); err != nil {
			return now, err
		}
	}
	p.Padding = bytes.Clone(p.Padding)
	l.mu.Lock()
	l.sent = append(l.sent, sentPacket{at: now, pkt: p, len: len(b)})
	l.mu.Unlock()

	bh := l.behave(p.Seq)
	if bh.drop {
		return now, nil
	}
	l.reflect(b, now.Add(bh.fwd), bh)
	if bh.forwardDup {
		l.reflect(b, now.Add(bh.fwd+time.Millisecond), bh)
	}
	return now, nil
}

func (l *link) reflect(b []byte, t2 time.Time, bh behavior) {
	t3 := t2.Add(time.Millisecond)
	buf := make([]byte, max(len(b), wire.ReflectorDSCPECNHeaderSize))
	copy(buf, b)
	l.mu.Lock()
	rseq := l.rseq
	l.rseq++
	l.mu.Unlock()
	rp := wire.ReflectorPacket{
		Seq:              rseq,
		Timestamp:        l.replyFormat.Encode(t3),
		ErrorEstimate:    l.reflectorEst,
		ReceiveTimestamp: l.replyFormat.Encode(t2),
		SenderTTL:        250,
	}
	if l.dscpecn != nil {
		var sp wire.SenderPacket
		_ = sp.Decode(b)
		rp.HasDSCPECN, rp.DSCPECN = true, l.dscpecn(sp.Seq)
	}
	var (
		n   int
		err error
	)
	if l.stampAuth != nil {
		if n, err = rp.ReflectSTAMPAuth(buf, len(b)); err == nil {
			l.stamp(rp.SenderSeq, rp.Padding)
			_ = l.stampAuth.SealBase(buf[:n])
		}
	} else if l.stamp != nil {
		if n, err = rp.ReflectSTAMP(buf, len(b)); err == nil {
			l.stamp(rp.SenderSeq, rp.Padding)
		}
	} else {
		n, err = rp.Reflect(buf, len(b))
	}
	if err != nil {
		panic(err)
	}
	if l.replySSID != 0 {
		binary.BigEndian.PutUint16(buf[14:], l.replySSID)
	}
	if l.tamper != nil {
		l.tamper(buf[:n])
	}
	l.deliverStepped(buf[:n], reflectorAddr, t3.Add(bh.rev), bh.step)
	if bh.reverseDup {
		l.deliverStepped(buf[:n], reflectorAddr, t3.Add(bh.rev+time.Millisecond), bh.step)
	}
}

// deliver makes b arrive from from at at.
func (l *link) deliver(b []byte, from netip.AddrPort, at time.Time) {
	l.deliverStepped(b, from, at, 0)
}

// deliverStepped is deliver with the arrival stamped step later.
func (l *link) deliverStepped(b []byte, from netip.AddrPort, at time.Time, step time.Duration) {
	time.AfterFunc(time.Until(at), func() { l.in <- datagram{b: b, from: from, at: time.Now().Add(step)} })
}

func (l *link) ReadFrom(b []byte) (int, netip.AddrPort, tstamp.RxMeta, error) {
	if l.readErr != nil {
		return 0, netip.AddrPort{}, tstamp.RxMeta{}, l.readErr
	}
	for {
		l.mu.Lock()
		deadline := l.deadline
		l.mu.Unlock()
		var expired <-chan time.Time
		if !deadline.IsZero() {
			d := time.Until(deadline)
			if d <= 0 {
				return 0, netip.AddrPort{}, tstamp.RxMeta{}, os.ErrDeadlineExceeded
			}
			timer := time.NewTimer(d)
			defer timer.Stop()
			expired = timer.C
		}
		select {
		case dg := <-l.in:
			n := copy(b, dg.b)
			return n, dg.from, tstamp.RxMeta{At: dg.at.Round(0), TTL: 252, TOS: l.tos}, nil
		case <-expired:
		case <-l.wake:
		}
	}
}

func (l *link) SetReadDeadline(t time.Time) error {
	l.mu.Lock()
	l.deadline = t
	l.mu.Unlock()
	select {
	case l.wake <- struct{}{}:
	default:
	}
	return nil
}

func (l *link) LocalAddr() netip.AddrPort { return senderAddr }
func (l *link) Mode() tstamp.Mode         { return tstamp.ModeUserspace }
func (l *link) Close() error              { return nil }

func (l *link) sentPackets() []sentPacket {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]sentPacket(nil), l.sent...)
}

// recorder collects the hook calls.
type recorder struct {
	packets   []PacketResult
	lost      []LostPacket
	summaries []Summary
}

func (r *recorder) hooks() Hooks {
	return Hooks{
		Packet:  func(p PacketResult) { r.packets = append(r.packets, p) },
		Lost:    func(l LostPacket) { r.lost = append(r.lost, l) },
		Summary: func(s Summary) { r.summaries = append(r.summaries, s) },
	}
}

func (r *recorder) kinds() map[stats.Kind]int {
	m := make(map[stats.Kind]int)
	for _, p := range r.packets {
		m[p.Result.Kind]++
	}
	return m
}

func testConfig(count uint32) Config {
	cfg := DefaultConfig(reflectorAddr)
	cfg.Count = count
	cfg.SpinBefore = -1 // a spinning goroutine never lets synctest time advance
	return cfg
}

func startRun(ctx context.Context, t *testing.T, cfg Config, l *link, opts ...Option) (Summary, *recorder, error) {
	t.Helper()
	rec := &recorder{}
	s, err := New(cfg, append([]Option{WithConn(l), WithHooks(rec.hooks())}, opts...)...)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	sum, err := s.Run(ctx)
	if cerr := s.Close(); cerr != nil {
		t.Errorf("Close: %v", cerr)
	}
	return sum, rec, err
}

func TestCountRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLink()
		t0 := time.Now()
		sum, rec, err := startRun(t.Context(), t, testConfig(10), l)
		if err != nil {
			t.Fatalf("Run: %v", err)
		}

		// Absolute schedule: packet i leaves at t0 + i × 100 ms, carrying
		// that time as T1.
		sent := l.sentPackets()
		if len(sent) != 10 {
			t.Fatalf("sent %d packets", len(sent))
		}
		for i, p := range sent {
			want := t0.Add(time.Duration(i) * defaultInterval)
			if !p.at.Equal(want) || p.pkt.Seq != uint32(i) || !p.pkt.Timestamp.Time(want).Equal(want) {
				t.Errorf("packet %d: seq %d at %v, T1 %v; want %v", i, p.pkt.Seq, p.at.Sub(t0), p.pkt.Timestamp.Time(want).Sub(t0), want.Sub(t0))
			}
			if p.len != wire.SenderHeaderSize+DefaultPadding || !bytes.Equal(p.pkt.Padding, make([]byte, DefaultPadding)) {
				t.Errorf("packet %d: length %d, padding %x", i, p.len, p.pkt.Padding)
			}
			if p.pkt.ErrorEstimate != errest.Unknown {
				t.Errorf("packet %d: error estimate %v without a clock", i, p.pkt.ErrorEstimate)
			}
		}

		if sum.Sent != 10 || sum.Received != 10 || sum.Lost != 0 || sum.Pending != 0 || sum.Aborted {
			t.Errorf("summary = %+v", sum)
		}
		if sum.RTT.Min != 10*time.Millisecond || sum.RTT.Max != 10*time.Millisecond {
			t.Errorf("RTT = %+v", sum.RTT)
		}
		if !sum.LossSplitValid || sum.ReverseHops.Mode != 3 || sum.ForwardHops.Mode != 5 {
			t.Errorf("split %v, hops %+v %+v", sum.LossSplitValid, sum.ForwardHops, sum.ReverseHops)
		}
		// The run ends with the last reply: sent at 900 ms, back 11 ms later.
		if !sum.StartedAt.Equal(t0) || sum.EndedAt.Sub(t0) != 911*time.Millisecond {
			t.Errorf("run %v → %v", sum.StartedAt.Sub(t0), sum.EndedAt.Sub(t0))
		}
		if sum.Local != senderAddr || sum.Remote != reflectorAddr || sum.Timestamping != tstamp.ModeUserspace {
			t.Errorf("endpoints %v %v %v", sum.Local, sum.Remote, sum.Timestamping)
		}
		if len(rec.packets) != 10 || len(rec.summaries) != 1 || len(rec.lost) != 0 || rec.summaries[0] != sum {
			t.Errorf("hooks: %d packets, %d summaries, %d lost", len(rec.packets), len(rec.summaries), len(rec.lost))
		}
		p := rec.packets[3]
		if p.Record.SenderSeq != 3 || p.Record.ReflectorSeq != 3 || p.Result.Metrics.RTTRaw != 11*time.Millisecond ||
			p.Record.ReplyTTL != 252 || p.Record.SenderTTL != 250 || p.TOS != 0 || p.ReflectorErrorEstimate != l.reflectorEst {
			t.Errorf("packet 3 = %+v", p)
		}
	})
}

// TestWithStart: the schedule starts at the time that start returns, once it
// returns; its error ends the run without a packet or a summary.
func TestWithStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLink()
		asked := time.Now()
		t0 := asked.Add(3*time.Second + 25*time.Millisecond)
		sum, _, err := startRun(t.Context(), t, testConfig(3), l, WithStart(func(context.Context) (time.Time, error) {
			time.Sleep(3 * time.Second)
			return t0, nil
		}))
		if err != nil || sum.Received != 3 || !sum.StartedAt.Equal(t0) {
			t.Fatalf("summary = %+v, %v", sum, err)
		}
		for i, p := range l.sentPackets() {
			if want := t0.Add(time.Duration(i) * defaultInterval); !p.at.Equal(want) {
				t.Errorf("packet %d left at %v, want %v", i, p.at.Sub(asked), want.Sub(asked))
			}
		}

		l, no := newLink(), errors.New("no start")
		_, rec, err := startRun(t.Context(), t, testConfig(3), l, WithStart(func(context.Context) (time.Time, error) { return time.Time{}, no }))
		if !errors.Is(err, no) || len(rec.summaries) != 0 || len(l.sentPackets()) != 0 {
			t.Errorf("Run = %v with %d summaries and %d packets", err, len(rec.summaries), len(l.sentPackets()))
		}
	})
}

// TestDepartureTimes: a packet carries the time it left at, not the one it was
// scheduled for, when the packet before it held up the sender, or when it left
// on the second attempt (RFC 5357 §4.1.1).
func TestDepartureTimes(t *testing.T) {
	for _, opts := range [][]Option{nil, {withFull()}} {
		synctest.Test(t, func(t *testing.T) {
			l := newLink()
			l.writeErr = func(seq uint32, attempt int) error {
				switch {
				case seq == 1:
					time.Sleep(250 * time.Millisecond)
				case seq == 5 && attempt == 0:
					time.Sleep(30 * time.Millisecond)
					return syscall.ENOBUFS
				}
				return nil
			}
			t0 := time.Now()
			if _, _, err := startRun(t.Context(), t, testConfig(6), l, opts...); err != nil {
				t.Fatal(err)
			}
			sent := l.sentPackets()
			want := []time.Duration{0, 100, 350, 350, 400, 530} // ms; the schedule is 0, 100, ..., 500
			if len(sent) != len(want) {
				t.Fatalf("sent %d packets", len(sent))
			}
			for i, p := range sent {
				at := t0.Add(want[i] * time.Millisecond)
				if t1 := p.pkt.Timestamp.Time(at); !p.at.Equal(at) || !t1.Equal(at) {
					t.Errorf("packet %d: left after %v with the timestamp %v, want %v", i, p.at.Sub(t0), t1.Sub(t0), at.Sub(t0))
				}
			}
		})
	}
}

// TestExponentialRun checks the send times of an exponential schedule: those
// of the generator of RFC 4656 §5 with the SID as its seed, the first packet
// included, and that the timeout and the summary go by them.
func TestExponentialRun(t *testing.T) {
	sid := wire.SID{0xc0, 0, 2, 1, 0xee, 0x6c, 0x15, 0x80, 0x80, 15: 1}
	synctest.Test(t, func(t *testing.T) {
		l := newLink()
		l.behave = func(seq uint32) behavior {
			if seq == 49 {
				return behavior{drop: true}
			}
			return normal
		}
		cfg := testConfig(50)
		cfg.Poisson = true
		cfg.PaddingFill = PaddingRandom
		cfg.Timeout = time.Second
		t0 := time.Now()
		sum, rec, err := startRun(t.Context(), t, cfg, l, withFull(), withScheduleSeed(sid))
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		src, err := deviate.New(bytes.NewReader(sid[:]))
		if err != nil {
			t.Fatal(err)
		}
		sent := l.sentPackets()
		if len(sent) != 50 {
			t.Fatalf("sent %d packets", len(sent))
		}
		var at ntptime.Timestamp
		for i, p := range sent {
			at += src.Next(ntptime.FromDuration(cfg.Interval))
			if got := p.at.Sub(t0); got != at.Duration() || p.pkt.Seq != uint32(i) {
				t.Errorf("packet %d: seq %d at %v, want %v", i, p.pkt.Seq, got, at.Duration())
			}
		}
		if sum.Sent != 50 || sum.Received != 49 || sum.Lost != 1 || len(rec.lost) != 1 || rec.lost[0].Seq != 49 {
			t.Errorf("summary = %+v, lost %+v", sum, rec.lost)
		}
		// The run starts with its first packet, and the lost last one is
		// decided its timeout after it was sent.
		if !sum.StartedAt.Equal(sent[0].at) || !sum.StartedAt.After(t0) {
			t.Errorf("started at %v, first packet at %v", sum.StartedAt.Sub(t0), sent[0].at.Sub(t0))
		}
		if wait := sum.EndedAt.Sub(sent[49].at); wait < cfg.Timeout || wait > cfg.Timeout+maxExpirePeriod {
			t.Errorf("ended %v after the last packet", wait)
		}
	})
}

// TestExponentialSeed checks where the seed of a Light run comes from: the
// injected source of randomness, after the padding.
func TestExponentialSeed(t *testing.T) {
	octets := func(padding byte) []byte {
		return append(bytes.Repeat([]byte{padding}, DefaultPadding), "0123456789abcdef"...)
	}
	var first []time.Duration
	for _, padding := range []byte{1, 2} {
		synctest.Test(t, func(t *testing.T) {
			l := newLink()
			cfg := testConfig(5)
			cfg.Poisson = true
			cfg.PaddingFill = PaddingRandom
			t0 := time.Now()
			if _, _, err := startRun(t.Context(), t, cfg, l, withRand(bytes.NewReader(octets(padding)))); err != nil {
				t.Fatal(err)
			}
			for i, p := range l.sentPackets() {
				at := p.at.Sub(t0)
				if padding == 1 {
					first = append(first, at)
				} else if at != first[i] {
					t.Errorf("packet %d at %v, with the same seed at %v", i, at, first[i])
				}
			}
		})
	}
	cfg := testConfig(5)
	cfg.Poisson = true
	if _, err := New(cfg, WithConn(newLink()), withRand(bytes.NewReader(make([]byte, 15)))); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("New with a short seed: %v", err)
	}
	if _, err := New(cfg, WithConn(newLink())); err != nil {
		t.Errorf("New with crypto/rand: %v", err)
	}
}

// TestExponentialWindows checks that a window of an exponential schedule
// holds as many packets as one of a fixed schedule, and starts with its
// first.
func TestExponentialWindows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLink()
		cfg := testConfig(0)
		cfg.Poisson = true
		cfg.Window = 2 * time.Second
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		_, rec, err := startRun(ctx, t, cfg, l)
		if !errors.Is(err, context.DeadlineExceeded) || len(rec.summaries) < 5 {
			t.Fatalf("err %v, %d windows", err, len(rec.summaries))
		}
		sent := l.sentPackets()
		for i, s := range rec.summaries[:len(rec.summaries)-1] {
			if s.Window != i || s.Sent != 20 || s.Received != 20 || !s.StartedAt.Equal(sent[20*i].at) {
				t.Errorf("window %d: %d sent, %d received, started at %v, its first packet at %v", s.Window, s.Sent, s.Received, s.StartedAt, sent[20*i].at)
			}
		}
	})
}

// TestExponentialAborted checks a run canceled ahead of its first packet.
func TestExponentialAborted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := testConfig(5)
		cfg.Poisson = true
		cfg.Interval = time.Hour
		ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
		defer cancel()
		l := newLink()
		sum, _, err := startRun(ctx, t, cfg, l, withRand(bytes.NewReader([]byte("0123456789abcdef"))))
		if !errors.Is(err, context.DeadlineExceeded) || !sum.Aborted || sum.Sent != 0 || len(l.sentPackets()) != 0 {
			t.Fatalf("err %v, summary %+v", err, sum)
		}
		if sum.StartedAt.After(sum.EndedAt) {
			t.Errorf("run %v → %v", sum.StartedAt, sum.EndedAt)
		}
	})
}

func TestTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLink()
		l.behave = func(seq uint32) behavior {
			switch seq {
			case 3, 7:
				return behavior{drop: true}
			case 5:
				return behavior{fwd: 5 * time.Millisecond, rev: 600 * time.Millisecond}
			}
			return normal
		}
		cfg := testConfig(10)
		cfg.Timeout = 500 * time.Millisecond
		t0 := time.Now()
		// A new session: the reflector numbers from 0, which the direction
		// of loss needs once packets are lost.
		sum, rec, err := startRun(t.Context(), t, cfg, l, withFull())
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		// Seq 5 is declared lost at 1 s, so its reply at 1.106 s is stray.
		if sum.Received != 7 || sum.Lost != 3 || sum.Stray != 1 || sum.LossRatio != 0.3 {
			t.Errorf("summary = %+v", sum)
		}
		// Seq 5 reached the reflector, so only two are forward losses.
		if !sum.LossSplitValid || sum.LostForward != 2 || sum.LostReverse != 1 {
			t.Errorf("split %v %d %d", sum.LossSplitValid, sum.LostForward, sum.LostReverse)
		}
		want := []LostPacket{
			{Seq: 3, T1: t0.Add(300 * time.Millisecond)},
			{Seq: 5, T1: t0.Add(500 * time.Millisecond)},
			{Seq: 7, T1: t0.Add(700 * time.Millisecond)},
		}
		if len(rec.lost) != 3 || rec.lost[0] != want[0] || rec.lost[1] != want[1] || rec.lost[2] != want[2] {
			t.Errorf("lost hooks = %v", rec.lost)
		}
		if rec.kinds()[stats.KindStray] != 1 {
			t.Errorf("kinds = %v", rec.kinds())
		}
		// Seq 7 times out at 1.2 s; the receiver notices within 100 ms.
		if d := sum.EndedAt.Sub(t0); d < 1200*time.Millisecond || d > 1300*time.Millisecond {
			t.Errorf("run ended at %v", d)
		}
	})
}

func TestDuplicatesAndReordering(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLink()
		l.behave = func(seq uint32) behavior {
			switch seq {
			case 1:
				return behavior{fwd: 5 * time.Millisecond, rev: 5 * time.Millisecond, forwardDup: true}
			case 2:
				return behavior{fwd: 5 * time.Millisecond, rev: 5 * time.Millisecond, reverseDup: true}
			case 6:
				// Overtaken by 7 and 8 on the way back.
				return behavior{fwd: 5 * time.Millisecond, rev: 250 * time.Millisecond}
			}
			return normal
		}
		sum, rec, err := startRun(t.Context(), t, testConfig(10), l)
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if sum.Received != 10 || sum.DupForward != 1 || sum.DupReverse != 1 {
			t.Errorf("summary = %+v", sum)
		}
		if sum.Reordered != 1 || sum.ReorderedReverse != 1 {
			t.Errorf("reordered %d / %d", sum.Reordered, sum.ReorderedReverse)
		}
		k := rec.kinds()
		if k[stats.KindDupForward] != 1 || k[stats.KindDupReverse] != 1 || k[stats.KindAccepted] != 10 {
			t.Errorf("kinds = %v", k)
		}
		var flagged []uint32
		for _, p := range rec.packets {
			if p.Result.Reordered {
				flagged = append(flagged, p.Record.SenderSeq)
			}
		}
		if len(flagged) != 1 || flagged[0] != 6 {
			t.Errorf("reordered packets %v", flagged)
		}
	})
}

func TestDiscards(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLink()
		t0 := time.Now()
		// A reply for a packet never sent, a datagram from elsewhere, one
		// from the right port of another address, and a short one.
		stray := make([]byte, wire.ReflectorHeaderSize)
		stray[27] = 99 // Sender Sequence Number 99
		l.deliver(stray, reflectorAddr, t0.Add(150*time.Millisecond))
		l.deliver(stray, netip.MustParseAddrPort("192.0.2.11:862"), t0.Add(160*time.Millisecond))
		l.deliver(stray, netip.MustParseAddrPort("192.0.2.10:863"), t0.Add(170*time.Millisecond))
		l.deliver(stray[:40], reflectorAddr, t0.Add(180*time.Millisecond))
		// The reflector's own address as an IPv4-mapped IPv6 address is the
		// same peer.
		l.deliver(stray, netip.MustParseAddrPort("[::ffff:192.0.2.10]:862"), t0.Add(190*time.Millisecond))

		sum, rec, err := startRun(t.Context(), t, testConfig(5), l)
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if sum.Received != 5 || sum.Stray != 2 || sum.ForeignSource != 2 || sum.Malformed != 1 {
			t.Errorf("summary = %+v", sum)
		}
		if rec.kinds()[stats.KindStray] != 2 {
			t.Errorf("kinds = %v", rec.kinds())
		}
	})
}

func TestAborted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLink()
		l.behave = func(uint32) behavior { return behavior{fwd: 100 * time.Millisecond, rev: 100 * time.Millisecond} }
		ctx, cancel := context.WithCancel(t.Context())
		t0 := time.Now()
		time.AfterFunc(450*time.Millisecond, cancel)
		sum, rec, err := startRun(ctx, t, testConfig(100), l)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Run error = %v", err)
		}
		// Seq 0–4 were sent; the replies of 0–2 (back after 201 ms) arrived.
		if !sum.Aborted || sum.Sent != 5 || sum.Received != 3 || sum.Pending != 2 || sum.Lost != 0 || sum.LossRatio != 0 {
			t.Errorf("summary = %+v", sum)
		}
		if sum.EndedAt.Sub(t0) != 450*time.Millisecond {
			t.Errorf("ended at %v", sum.EndedAt.Sub(t0))
		}
		if len(rec.summaries) != 1 || len(l.sentPackets()) != 5 {
			t.Errorf("%d summaries, %d packets sent", len(rec.summaries), len(l.sentPackets()))
		}
	})
}

func TestContinuous(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLink()
		l.behave = func(seq uint32) behavior {
			if seq == 15 {
				return behavior{drop: true}
			}
			return normal
		}
		cfg := testConfig(0)
		cfg.Window = time.Second
		cfg.Timeout = 500 * time.Millisecond
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(3050*time.Millisecond, cancel)
		t0 := time.Now()
		sum, rec, err := startRun(ctx, t, cfg, l)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Run error = %v", err)
		}
		if len(rec.summaries) != 4 {
			t.Fatalf("%d summaries", len(rec.summaries))
		}
		for i, s := range rec.summaries[:3] {
			lost := uint64(0)
			if i == 1 {
				lost = 1
			}
			if s.Window != i || s.Aborted || s.Sent != 10 || s.Lost != lost || s.Received != 10-lost {
				t.Errorf("window %d = %+v", i, s)
			}
			if !s.StartedAt.Equal(t0.Add(time.Duration(i) * time.Second)) {
				t.Errorf("window %d started at %v", i, s.StartedAt.Sub(t0))
			}
		}
		// The window of seq 30 was cut short by the cancellation.
		last := rec.summaries[3]
		if last != sum || last.Window != 3 || !last.Aborted || last.Sent != 1 || last.Received != 1 {
			t.Errorf("last window = %+v", last)
		}
		for _, p := range rec.packets {
			if want := int(p.Record.SenderSeq / 10); p.Window != want {
				t.Errorf("seq %d in window %d", p.Record.SenderSeq, p.Window)
			}
		}
		if len(rec.lost) != 1 || rec.lost[0].Window != 1 || rec.lost[0].Seq != 15 {
			t.Errorf("lost = %v", rec.lost)
		}
	})
}

func TestErrorEstimate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLink()
		l.reflectorEst = errest.New(true, false, 0, 0) // Multiplier 0 (CSCwa79808)
		clock := WithClock(func() (bool, time.Duration) { return true, time.Millisecond })
		sum, _, err := startRun(t.Context(), t, testConfig(3), l, clock)
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		want := errest.Compute(time.Millisecond+defaultUserspaceError, true)
		for _, p := range l.sentPackets() {
			if p.pkt.ErrorEstimate != want {
				t.Errorf("error estimate %v, want %v", p.pkt.ErrorEstimate, want)
			}
		}
		// Tolerated by default, with invalid one-way delays.
		if sum.Received != 3 || sum.OWDValid || !sum.SenderSynced {
			t.Errorf("summary = %+v", sum)
		}

		l = newLink()
		l.reflectorEst = errest.New(true, false, 0, 0)
		cfg := testConfig(3)
		cfg.DropZeroMultiplier = true
		cfg.MethodError = time.Millisecond
		cfg.Timeout = 300 * time.Millisecond
		sum, _, err = startRun(t.Context(), t, cfg, l, clock)
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if sum.Received != 0 || sum.Malformed != 3 || sum.Lost != 3 {
			t.Errorf("summary = %+v", sum)
		}
		if got, want := l.sentPackets()[0].pkt.ErrorEstimate, errest.Compute(2*time.Millisecond, true); got != want {
			t.Errorf("error estimate %v, want %v", got, want)
		}
	})
}

func TestPadding(t *testing.T) {
	ones := bytes.Repeat([]byte{0xa5}, 100)
	layout := func(l wire.PaddingLayout) []Option { return []Option{withFull(), withLayout(l, 0)} }
	tests := []struct {
		name string
		fill PaddingFill
		opts []Option
		want byte
		// The padding starts at header, after mbz octets that are zero.
		header, mbz int
	}{
		{"light auto is zero", PaddingAuto, nil, 0, 14, 0},
		{"full auto is random", PaddingAuto, []Option{withFull()}, 0xa5, 14, 0},
		{"explicit random", PaddingRandom, nil, 0xa5, 14, 0},
		{"explicit zero", PaddingZero, []Option{withFull()}, 0, 14, 0},
		// RFC 6038 §5.1.4 and §5.1.5, RFC 7750 §2.2.2.
		{"symmetrical size", PaddingAuto, layout(wire.PaddingLayout{SymmetricalSize: true}), 0xa5, 14 + 27, 27},
		{"symmetrical size, reflect octets", PaddingAuto, layout(wire.PaddingLayout{SymmetricalSize: true, ReflectLength: 8}), 0xa5, 14 + 27, 27},
		{"symmetrical size, dscp ecn", PaddingAuto, layout(wire.PaddingLayout{SymmetricalSize: true, DSCPECN: true}), 0xa5, 14 + 28, 28},
		{"symmetrical size, authenticated", PaddingAuto, append(layout(wire.PaddingLayout{SymmetricalSize: true}), withSecurity(wire.SecurityAuthenticated, wire.TestKeys{})), 0xa5, 48 + 64, 64},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newLink()
				cfg := testConfig(2)
				cfg.Padding = 30
				cfg.PaddingFill = tt.fill
				opts := append([]Option{withRand(bytes.NewReader(ones))}, tt.opts...)
				if _, _, err := startRun(t.Context(), t, cfg, l, opts...); err != nil {
					t.Fatalf("Run: %v", err)
				}
				want := append(make([]byte, tt.mbz), bytes.Repeat([]byte{tt.want}, 30)...)
				for _, p := range l.sentPackets() {
					if p.len != tt.header+30 || !bytes.HasSuffix(p.pkt.Padding, want) {
						t.Errorf("packet %d: length %d, padding %x", p.pkt.Seq, p.len, p.pkt.Padding)
					}
				}
			})
		})
	}
}

func TestSendErrors(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLink()
		l.writeErr = func(seq uint32, attempt int) error {
			switch {
			case seq == 2 && attempt == 0:
				return &net.OpError{Op: "write", Err: os.NewSyscallError("sendmsg", syscall.ENOBUFS)}
			case seq == 3:
				return fmt.Errorf("the first of them: %w", syscall.ENOBUFS)
			case seq == 5:
				return syscall.EPERM
			}
			return nil
		}
		sum, _, err := startRun(t.Context(), t, testConfig(8), l)
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if sum.Sent != 6 || sum.SendErrors != 2 || sum.Received != 6 || sum.Lost != 0 || sum.SendError != "the first of them: no buffer space available" || sum.NothingSent() != nil {
			t.Errorf("summary = %+v", sum)
		}
		l.mu.Lock()
		attempts := []int{l.attempts[2], l.attempts[3], l.attempts[5]}
		l.mu.Unlock()
		// ENOBUFS is retried once; other errors are not.
		if attempts[0] != 2 || attempts[1] != 2 || attempts[2] != 1 {
			t.Errorf("attempts = %v", attempts)
		}
	})
}

// TestSendErrorsWindows: each window tells why its first packet could not be
// sent, and whether none could.
func TestSendErrorsWindows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLink()
		l.writeErr = func(seq uint32, _ int) error {
			if seq >= 5 && seq < 20 {
				return fmt.Errorf("packet %d: %w", seq, syscall.ENOBUFS)
			}
			return nil
		}
		cfg := testConfig(0)
		cfg.Window = time.Second
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(3050*time.Millisecond, cancel)
		_, rec, _ := startRun(ctx, t, cfg, l)
		if len(rec.summaries) != 4 {
			t.Fatalf("%d summaries", len(rec.summaries))
		}
		for i, want := range []struct {
			errors uint64
			cause  string
			none   bool
		}{{5, "packet 5: no buffer space available", false}, {10, "packet 10: no buffer space available", true}, {0, "", false}, {0, "", false}} {
			s := rec.summaries[i]
			if s.SendErrors != want.errors || s.SendError != want.cause || (s.NothingSent() != nil) != want.none {
				t.Errorf("window %d: %d errors, first %q, nothing sent: %v", i, s.SendErrors, s.SendError, s.NothingSent())
			}
			if err := s.NothingSent(); err != nil && err.Error() != "no packet could be sent: "+want.cause {
				t.Errorf("window %d: %v", i, err)
			}
		}
	})
}

// boundLink is a link behind the interface that the socket is bound to, which
// was removed or not.
type boundLink struct {
	*link
	removed bool
}

func (l *boundLink) BindingLost() bool { return l.removed }

// TestInterfaceRemoved: a continuous run ends with the first window that could
// send nothing for want of its interface, so that the next run opens a new
// socket. It goes on while the interface is only down, and a run with an end
// comes to it.
func TestInterfaceRemoved(t *testing.T) {
	for _, tt := range []struct {
		name    string
		count   uint32
		removed bool
		windows int // reported, with the one that the end of the run aborts
		ends    bool
	}{
		{"removed", 0, true, 3, true},
		{"down", 0, false, 4, false},
		{"removed in a run with a count", 20, true, 1, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := &boundLink{newLink(), tt.removed}
				l.writeErr = func(seq uint32, _ int) error {
					if seq < 5 && tt.count == 0 {
						return nil
					}
					return syscall.ENETUNREACH
				}
				cfg := testConfig(tt.count)
				cfg.Window, cfg.Interface = time.Second, "eth7"
				ctx, cancel := context.WithTimeout(t.Context(), 3050*time.Millisecond)
				defer cancel()
				_, rec, err := startRun(ctx, t, cfg, l.link, WithConn(l))
				if ended := err != nil && ctx.Err() == nil; ended != tt.ends || ended && !strings.Contains(err.Error(), "the interface eth7 that the socket is bound to was removed") {
					t.Errorf("the run ended with %v", err)
				}
				if len(rec.summaries) != tt.windows {
					t.Errorf("%d summaries, want %d", len(rec.summaries), tt.windows)
				}
			})
		})
	}
}

// mtuLink is a link behind an interface with an MTU: as the kernel does, it
// refuses the packets of the numbers refuse gives and tells the MTU.
type mtuLink struct {
	*link
	mtu   int
	asked int
}

func newMTULink(refuse func(seq uint32) bool) *mtuLink {
	l := &mtuLink{link: newLink(), mtu: 1500}
	l.writeErr = func(seq uint32, _ int) error {
		if refuse(seq) {
			return &net.OpError{Op: "write", Err: os.NewSyscallError("sendmsg", syscall.EMSGSIZE)}
		}
		return nil
	}
	return l
}

func (l *mtuLink) RefusingMTU(to netip.AddrPort, from netip.Addr, tos, size int) (int, error) {
	l.asked++
	if to != reflectorAddr || from.IsValid() || tos >= 0 || size != wire.SenderHeaderSize+DefaultPadding {
		return 0, errors.New("asked for another packet")
	}
	if l.mtu == 0 {
		return 0, errors.New("not known")
	}
	return l.mtu, nil
}

// TestNotSentForSize: with DontFragment a packet that the host refuses for its
// size is lost after the timeout, and counted; the run goes on.
func TestNotSentForSize(t *testing.T) {
	all := func(uint32) bool { return true }
	some := func(seq uint32) bool { return seq == 1 || seq == 4 }
	for _, tc := range []struct {
		name           string
		refuse         func(uint32) bool
		fragment       bool
		mtu            int
		sent, received uint64
		lost, notSent  uint64
		sendErrors     uint64
	}{
		{"some", some, false, 1500, 5, 3, 2, 2, 0},
		{"all", all, false, 1500, 5, 0, 5, 5, 0},
		{"mtu not known", all, false, 0, 5, 0, 5, 5, 0},
		{"none", func(uint32) bool { return false }, false, 1500, 5, 5, 0, 0, 0},
		{"without the option", some, true, 1500, 3, 3, 0, 0, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newMTULink(tc.refuse)
				l.mtu = tc.mtu
				cfg := testConfig(5)
				cfg.DontFragment = !tc.fragment
				t0 := time.Now()
				sum, rec, err := startRun(t.Context(), t, cfg, l.link, WithConn(l))
				if err != nil {
					t.Fatalf("Run: %v", err)
				}
				if sum.Sent != tc.sent || sum.Received != tc.received || sum.Lost != tc.lost || sum.Pending != 0 || sum.SendErrors != tc.sendErrors ||
					sum.NotSentTooLarge != tc.notSent || uint64(len(rec.lost)) != tc.lost {
					t.Errorf("summary = %+v, %d lost events", sum, len(rec.lost))
				}
				wantMTU, wantAsked := tc.mtu, 1
				if tc.notSent == 0 {
					wantMTU, wantAsked = 0, 0
				}
				if sum.NotSentMTU != wantMTU || l.asked != wantAsked {
					t.Errorf("MTU %d, asked %d times; want %d, %d", sum.NotSentMTU, l.asked, wantMTU, wantAsked)
				}
				if tc.lost > 0 {
					// Packet 4 leaves at 400 ms and times out 2 s later.
					if d := sum.EndedAt.Sub(t0); d < 2400*time.Millisecond || d > 2500*time.Millisecond {
						t.Errorf("the run took %v", d)
					}
				}
			})
		})
	}
}

// TestNotSentForSizeWindows: each window has its own count and MTU, and an
// aborted one counts what has not timed out yet.
func TestNotSentForSizeWindows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newMTULink(func(seq uint32) bool { return seq >= 10 && seq%2 == 0 })
		cfg := testConfig(0)
		cfg.Window, cfg.Timeout, cfg.DontFragment = time.Second, 500*time.Millisecond, true
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(2350*time.Millisecond, cancel)
		_, rec, _ := startRun(ctx, t, cfg, l.link, WithConn(l))
		if len(rec.summaries) != 3 {
			t.Fatalf("%d summaries", len(rec.summaries))
		}
		for i, want := range []struct {
			notSent, lost, pending uint64
			mtu                    int
		}{{0, 0, 0, 0}, {5, 5, 0, 1500}, {2, 0, 2, 1500}} {
			if s := rec.summaries[i]; s.NotSentTooLarge != want.notSent || s.Lost != want.lost || s.Pending != want.pending || s.NotSentMTU != want.mtu {
				t.Errorf("window %d = %+v", i, s)
			}
		}
		if l.asked != 2 {
			t.Errorf("asked for the MTU %d times, want once per window with refusals", l.asked)
		}
	})
}

func TestReadError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLink()
		l.readErr = net.ErrClosed
		sum, rec, err := startRun(t.Context(), t, testConfig(10), l)
		if !errors.Is(err, net.ErrClosed) {
			t.Fatalf("Run error = %v", err)
		}
		if !sum.Aborted || len(rec.summaries) != 1 {
			t.Errorf("summary = %+v", sum)
		}
	})
}

func TestRunOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := testConfig(1)
		cfg.LockOSThread = true
		s, err := New(cfg, WithConn(newLink()))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Run(t.Context()); err != nil {
			t.Fatalf("first Run: %v", err)
		}
		if _, err := s.Run(t.Context()); err == nil {
			t.Error("second Run succeeded")
		}
	})
}

func TestSpin(t *testing.T) {
	// Real time: the last stretch before each send is spun.
	l := newLink()
	cfg := testConfig(3)
	cfg.Interval = 2 * time.Millisecond
	cfg.SpinBefore = time.Millisecond
	t0 := time.Now()
	if _, _, err := startRun(t.Context(), t, cfg, l); err != nil {
		t.Fatalf("Run: %v", err)
	}
	for i, p := range l.sentPackets() {
		if p.at.Before(t0.Add(time.Duration(i) * cfg.Interval)) {
			t.Errorf("packet %d sent %v early", i, t0.Add(time.Duration(i)*cfg.Interval).Sub(p.at))
		}
	}
}

func TestReceivePathAllocations(t *testing.T) {
	l := newLink()
	r := newRun(testConfig(1), l, make([]byte, wire.SenderHeaderSize), nil, Hooks{})
	w := r.newWindow(0, 0, time.Now())
	r.windows = []*window{w}
	t1 := time.Now()
	w.acc.Sent(0, t1)

	b := make([]byte, 41)
	rp := wire.ReflectorPacket{Seq: 0, Timestamp: ntptime.FromTime(t1), ReceiveTimestamp: ntptime.FromTime(t1)}
	pkt := make([]byte, wire.SenderHeaderSize)
	_ = (&wire.SenderPacket{Timestamp: ntptime.FromTime(t1)}).PutHeader(pkt)
	copy(b, pkt)
	n, _ := rp.Reflect(b, len(pkt))
	copy(r.rbuf, b[:n])
	meta := tstamp.RxMeta{At: t1.Add(time.Millisecond), TTL: 60, TOS: -1}

	var got PacketResult
	r.hooks.Packet = func(p PacketResult) { got = p }
	if allocs := testing.AllocsPerRun(100, func() { r.handle(n, reflectorAddr, meta) }); allocs != 0 {
		t.Errorf("handle allocates %v times per reply", allocs)
	}
	if got.Result.Kind != stats.KindDupReverse {
		t.Errorf("last reply = %+v", got)
	}
	if allocs := testing.AllocsPerRun(100, func() { r.expire(meta.At) }); allocs != 0 {
		t.Errorf("expire allocates %v times", allocs)
	}
}

func TestWithConnIsNotClosed(t *testing.T) {
	l := &closeCounter{link: newLink()}
	s, err := New(DefaultConfig(reflectorAddr), WithConn(l))
	if err != nil {
		t.Fatal(err)
	}
	if s.LocalAddr() != senderAddr {
		t.Errorf("LocalAddr = %v", s.LocalAddr())
	}
	if err := s.Close(); err != nil || l.closed != 0 {
		t.Errorf("Close: %v, conn closed %d times", err, l.closed)
	}
}

type closeCounter struct {
	*link
	closed int
}

func (c *closeCounter) Close() error { c.closed++; return nil }

func TestTimestampingErrors(t *testing.T) {
	clock := WithClock(func() (bool, time.Duration) { return true, time.Millisecond })
	cases := []struct {
		name string
		set  func(*Config)
		want time.Duration
	}{
		{"default userspace", func(*Config) {}, time.Millisecond + defaultUserspaceError},
		{"configured userspace", func(c *Config) { c.UserspaceError = 300 * time.Microsecond }, 1300 * time.Microsecond},
		{"kernel error unused by a userspace socket", func(c *Config) { c.KernelError = 900 * time.Microsecond }, time.Millisecond + defaultUserspaceError},
		{"method error overrides", func(c *Config) { c.UserspaceError, c.MethodError = time.Second, 2*time.Millisecond }, 3 * time.Millisecond},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l := newLink()
			cfg := testConfig(1)
			tc.set(&cfg)
			if _, _, err := startRun(t.Context(), t, cfg, l, clock); err != nil {
				t.Fatalf("Run: %v", err)
			}
			if got, want := l.sentPackets()[0].pkt.ErrorEstimate, errest.Compute(tc.want, true); got != want {
				t.Errorf("error estimate %v, want %v", got, want)
			}
		})
	}
}

// TestOWDValidity: one-way delays are valid only when both ends are
// synchronized (SPEC §7.4), in the summary and in every packet result.
func TestOWDValidity(t *testing.T) {
	cases := []struct {
		name         string
		senderSynced bool
		reflector    errest.Estimate
		want         bool
	}{
		{"both synchronized", true, errest.Compute(10*time.Microsecond, true), true},
		{"sender unsynchronized", false, errest.Compute(10*time.Microsecond, true), false},
		{"reflector unsynchronized", true, errest.Compute(10*time.Microsecond, false), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newLink()
				l.reflectorEst = tc.reflector
				clock := WithClock(func() (bool, time.Duration) { return tc.senderSynced, time.Millisecond })
				sum, rec, err := startRun(t.Context(), t, testConfig(3), l, clock)
				if err != nil {
					t.Fatal(err)
				}
				if sum.OWDValid != tc.want || sum.SenderSynced != tc.senderSynced {
					t.Errorf("summary OWDValid %v, SenderSynced %v", sum.OWDValid, sum.SenderSynced)
				}
				if ee := l.sentPackets()[0].pkt.ErrorEstimate; ee.Synchronized() != tc.senderSynced {
					t.Errorf("sent Error Estimate %v, want synchronized %v", ee, tc.senderSynced)
				}
				for _, p := range rec.packets {
					if p.Result.Metrics.OWDValid != tc.want || p.Result.Metrics.Forward != 5*time.Millisecond {
						t.Errorf("seq %d: OWDValid %v, forward %v", p.Record.SenderSeq, p.Result.Metrics.OWDValid, p.Result.Metrics.Forward)
					}
				}
			})
		})
	}
}

// TestTransmitPanic: a panic on the send path fails the run, not the
// process (SPEC §12.2).
func TestTransmitPanic(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLink()
		l.writeErr = func(seq uint32, _ int) error {
			if seq == 2 {
				panic("boom")
			}
			return nil
		}
		sum, rec, err := startRun(t.Context(), t, testConfig(10), l)
		if err == nil || !strings.Contains(err.Error(), "transmit panicked: boom") {
			t.Fatalf("Run error = %v", err)
		}
		if !sum.Aborted || len(rec.summaries) != 1 {
			t.Errorf("summary = %+v", sum)
		}
	})
}

type wildcardConn struct{ *link }

func (wildcardConn) LocalAddr() netip.AddrPort { return netip.MustParseAddrPort("0.0.0.0:5000") }

func TestLocalAddr(t *testing.T) {
	c := wildcardConn{newLink()}
	got := localAddr(c, netip.MustParseAddrPort("127.0.0.1:9"), "")
	if got != netip.MustParseAddrPort("127.0.0.1:5000") {
		t.Errorf("localAddr = %v", got)
	}
	if got := localAddr(newLink(), netip.MustParseAddrPort("127.0.0.1:9"), ""); got != senderAddr {
		t.Errorf("bound address replaced: %v", got)
	}
	// The route is that of the interface the socket is bound to: without one
	// to ask, the address stays as it is, and is not that of another route.
	if got := localAddr(c, netip.MustParseAddrPort("127.0.0.1:9"), "nosuchif0"); got != c.LocalAddr() {
		t.Errorf("localAddr on an interface that does not exist = %v, want %v", got, c.LocalAddr())
	}
}

// TestSequenceWrap: where the Sender Sequence Number wraps, a new window
// starts, and nothing is taken for reordering (review m2).
func TestSequenceWrap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLink()
		cfg := testConfig(0)
		cfg.Window = time.Second
		cfg.Timeout = 500 * time.Millisecond
		rec := &recorder{}
		r := newRun(cfg, l, make([]byte, 41), nil, rec.hooks())
		r.seqBase = 1<<32 - 3
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(650*time.Millisecond, cancel)
		if _, err := r.execute(ctx, time.Now()); !errors.Is(err, context.Canceled) {
			t.Fatalf("execute: %v", err)
		}
		if len(rec.summaries) != 2 {
			t.Fatalf("%d summaries", len(rec.summaries))
		}
		first, second := rec.summaries[0], rec.summaries[1]
		if first.Sent != 3 || first.Received != 3 || first.Aborted || first.Reordered != 0 {
			t.Errorf("window before the wrap = %+v", first)
		}
		if second.Sent != 4 || second.Reordered != 0 || second.Window != 1 {
			t.Errorf("window after the wrap = %+v", second)
		}
	})
}

// TestWindowsOfOneSession: the windows of a continuous run are parts of one
// reflected session, and the direction of loss holds across their
// boundaries.
func TestWindowsOfOneSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLink()
		l.behave = func(seq uint32) behavior {
			switch seq {
			case 10: // the first packet of window 1, lost forward
				return behavior{drop: true}
			case 19: // the last of window 1, back during window 2
				return behavior{fwd: 5 * time.Millisecond, rev: 150 * time.Millisecond}
			case 35: // window 3: reflected, lost on the way back
				return behavior{fwd: 5 * time.Millisecond, rev: 2 * time.Second}
			case 40: // window 4: the first packet, lost forward
				return behavior{drop: true}
			}
			return normal
		}
		cfg := testConfig(0)
		cfg.Window = time.Second
		cfg.Timeout = 500 * time.Millisecond
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(5050*time.Millisecond, cancel)
		_, rec, err := startRun(ctx, t, cfg, l, withFull())
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Run: %v", err)
		}
		want := []struct {
			valid          bool
			lost, fwd, rev uint64
		}{
			{true, 0, 0, 0},  // window 0: a new session counts from 0; every reflection seen
			{true, 1, 1, 0},  // window 1: base from window 0; head loss is forward
			{true, 0, 0, 0},  // window 2: window 1 lost a packet, so its end is unsure; no loss here
			{true, 1, 0, 1},  // window 3: base from window 2; a reflection lost back
			{false, 1, 0, 0}, // window 4: window 3 lost a packet, and this one does too
			{true, 0, 0, 0},  // window 5: no loss
		}
		if len(rec.summaries) < len(want) {
			t.Fatalf("%d summaries", len(rec.summaries))
		}
		for i, w := range want {
			s := rec.summaries[i]
			if s.LossSplitValid != w.valid || s.Lost != w.lost || s.LostForward != w.fwd || s.LostReverse != w.rev {
				t.Errorf("window %d: valid %v lost %d forward %d reverse %d; want %+v",
					i, s.LossSplitValid, s.Lost, s.LostForward, s.LostReverse, w)
			}
		}
	})
}

// lateCopyLink is a link that delivers a second copy of the packet seq to the
// reflector after a delay.
type lateCopyLink struct {
	*link
	seq   uint32
	delay time.Duration
}

func (l *lateCopyLink) WriteTo(b []byte, to netip.AddrPort, tos int) (time.Time, error) {
	at, err := l.link.WriteTo(b, to, tos)
	if binary.BigEndian.Uint32(b) == l.seq {
		b := bytes.Clone(b)
		time.AfterFunc(l.delay, func() { l.reflect(b, time.Now(), l.behave(l.seq)) })
	}
	return at, err
}

// TestCopyAfterWindow: a copy of the last packet of a window whose reply comes
// when the window has closed took a number that the next window counts from, or
// one of its own. The loss of that one is then not split, rather than reported
// in the wrong direction. The windows after it have a base again.
func TestCopyAfterWindow(t *testing.T) {
	for _, tc := range []struct {
		name       string
		way, delay time.Duration
	}{
		{"reflected before the next window", 60 * time.Millisecond, 61 * time.Millisecond},
		{"reflected in the next window", 5 * time.Millisecond, 130 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := &lateCopyLink{link: newLink(), seq: 9, delay: tc.delay}
				l.behave = func(seq uint32) behavior {
					return behavior{fwd: tc.way, rev: tc.way, drop: seq == 15 || seq == 35}
				}
				cfg := testConfig(0)
				cfg.Window, cfg.Timeout = time.Second, 500*time.Millisecond
				ctx, cancel := context.WithCancel(t.Context())
				time.AfterFunc(5*time.Second, cancel)
				_, rec, _ := startRun(ctx, t, cfg, l.link, WithConn(l), withFull())
				for i, want := range []struct{ stray, lost, fwd, rev uint64 }{{}, {stray: 1, lost: 1}, {}, {lost: 1, fwd: 1}} {
					s := rec.summaries[i]
					if s.LossSplitValid != (want.stray == 0) || s.Stray != want.stray || s.Lost != want.lost || s.LostForward != want.fwd || s.LostReverse != want.rev {
						t.Errorf("window %d: valid %v stray %d lost %d forward %d reverse %d; want %+v",
							i, s.LossSplitValid, s.Stray, s.Lost, s.LostForward, s.LostReverse, want)
					}
				}
			})
		})
	}
}

// TestLaterWindowBetween: a packet of the next window that is reflected before
// the last packet of a window, or before a copy of it, took a number that would
// count as a reply lost. The forward loss of the window is then not split, also
// when the next window was summarized before it.
func TestLaterWindowBetween(t *testing.T) {
	const last = 19 // of window 1, which loses packet 15
	for _, tc := range []struct {
		name    string
		drop    bool          // the packet itself, so that only the copy arrives
		delay   time.Duration // of the copy of the last packet
		timeout time.Duration
		valid   bool
	}{
		{"a copy before the next window", false, 50 * time.Millisecond, 600 * time.Millisecond, true},
		{"a copy in the next window", false, 130 * time.Millisecond, 600 * time.Millisecond, false},
		{"overtaken", true, 130 * time.Millisecond, 600 * time.Millisecond, false},
		{"overtaken, and the next window ends first", true, 130 * time.Millisecond, 3 * time.Second, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := &lateCopyLink{link: newLink(), seq: last, delay: tc.delay}
				l.behave = func(seq uint32) behavior {
					return behavior{fwd: 5 * time.Millisecond, rev: 5 * time.Millisecond, drop: seq == 15 || tc.drop && seq == last}
				}
				cfg := testConfig(0)
				cfg.Window, cfg.Timeout = time.Second, tc.timeout
				ctx, cancel := context.WithCancel(t.Context())
				time.AfterFunc(6*time.Second, cancel)
				_, rec, _ := startRun(ctx, t, cfg, l.link, WithConn(l), withFull())
				s := rec.summaries[slices.IndexFunc(rec.summaries, func(s Summary) bool { return s.Window == 1 })]
				if s.Lost != 1 || s.LossSplitValid != tc.valid || s.LostReverse != 0 || tc.valid && s.LostForward != 1 {
					t.Errorf("valid %v lost %d forward %d reverse %d, %d copies", s.LossSplitValid, s.Lost, s.LostForward, s.LostReverse, s.DupForward)
				}
			})
		})
	}
}

// TestBlockingHook: hooks run on the receive path, so a hook that blocks
// holds the run, cancellation included, until it returns; then the run
// ends at once: the daemon must queue its stream sends.
func TestBlockingHook(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLink()
		release := make(chan struct{})
		var blocked sync.Once
		entered := make(chan struct{})
		hooks := Hooks{Packet: func(PacketResult) {
			blocked.Do(func() {
				close(entered)
				<-release
			})
		}}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() {
			s, err := New(testConfig(100), WithConn(l), WithHooks(hooks))
			if err != nil {
				done <- err
				return
			}
			_, err = s.Run(ctx)
			done <- err
		}()
		<-entered
		cancel()
		time.Sleep(time.Second)
		synctest.Wait()
		select {
		case err := <-done:
			t.Fatalf("Run returned while a hook blocked: %v", err)
		default:
		}
		start := time.Now()
		close(release)
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("Run: %v", err)
		}
		if d := time.Since(start); d > 100*time.Millisecond {
			t.Errorf("Run took %v to end after the hook returned", d)
		}
	})
}

// TestRepliesReadLate: a receiver that falls behind, here in a hook, and as
// after a stall of the host, finds the replies in the socket with the time
// they arrived. Those that came within the timeout are not lost, and those
// that did not are late.
func TestRepliesReadLate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLink()
		l.behave = func(seq uint32) behavior {
			switch seq {
			case 4:
				return behavior{drop: true}
			case 6:
				return behavior{fwd: 5 * time.Millisecond, rev: 600 * time.Millisecond}
			}
			return normal
		}
		cfg := testConfig(10)
		cfg.Timeout = 500 * time.Millisecond
		var kinds [stats.KindStray + 1]int
		var lost []uint32
		snd, err := New(cfg, WithConn(l), WithHooks(Hooks{
			Packet: func(p PacketResult) {
				kinds[p.Result.Kind]++
				if p.Record.SenderSeq == 0 {
					time.Sleep(3 * time.Second)
				}
			},
			Lost: func(p LostPacket) { lost = append(lost, p.Seq) },
		}))
		if err != nil {
			t.Fatal(err)
		}
		sum, err := snd.Run(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if sum.Received != 8 || sum.Lost != 2 || !slices.Equal(lost, []uint32{4, 6}) {
			t.Errorf("received %d, lost %d %v; want 8, and packets 4 and 6 lost", sum.Received, sum.Lost, lost)
		}
		if kinds[stats.KindAccepted] != 8 || kinds[stats.KindLate]+kinds[stats.KindStray] != 1 {
			t.Errorf("replies by kind: %v", kinds)
		}
	})
}

// TestCanceledBeforeTimeout: a packet whose timeout has not passed when the run
// is canceled is not lost, although it would be by the next look at the
// timeouts.
func TestCanceledBeforeTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLink()
		l.behave = func(uint32) behavior { return behavior{drop: true} }
		cfg := testConfig(5)
		cfg.Timeout = 60 * time.Millisecond
		ctx, cancel := context.WithCancel(t.Context())
		t0 := time.Now()
		time.AfterFunc(50*time.Millisecond, cancel)
		sum, rec, err := startRun(ctx, t, cfg, l)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Run: %v", err)
		}
		if sum.Sent != 1 || sum.Lost != 0 || len(rec.lost) != 0 || sum.EndedAt.Sub(t0) != 50*time.Millisecond {
			t.Errorf("sent %d, lost %d %v, ended after %v", sum.Sent, sum.Lost, rec.lost, sum.EndedAt.Sub(t0))
		}
	})
}

// TestLastReplyLate: the late reply that decides the last packet of a run does
// not keep the loss of that packet from being reported.
func TestLastReplyLate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLink()
		l.behave = func(uint32) behavior { return behavior{fwd: 5 * time.Millisecond, rev: 570 * time.Millisecond} }
		cfg := testConfig(1)
		cfg.Timeout = 550 * time.Millisecond // the receiver looks for timeouts at 500 and 600 ms
		sum, rec, err := startRun(t.Context(), t, cfg, l)
		if err != nil {
			t.Fatal(err)
		}
		if sum.Lost != 1 || sum.Late != 1 || len(rec.lost) != 1 {
			t.Errorf("lost %d, late %d, reported lost %v; want one of each", sum.Lost, sum.Late, rec.lost)
		}
	})
}

// TestDSCPECNMonitoring: the DSCP and ECN the reflector saw (RFC 7750).
// TestClockStep: a step of the wall clock with packets in flight does not
// decide when they are given up. The clock of the bubble cannot be stepped, so
// the arrival times are: those of the replies to packets that were sent before
// the step and come back after it. A reply across a step forward by more than
// the timeout is late by its timestamps.
func TestClockStep(t *testing.T) {
	const step = 10 * time.Second
	for _, tc := range []struct {
		name  string
		steps map[uint32]time.Duration // by packet
		count uint32

		received, late, invalid uint64
		lost                    []uint32
	}{
		{"none", nil, 10, 9, 0, 0, []uint32{1}},
		{"forward", map[uint32]time.Duration{2: step, 3: step, 4: step}, 10, 6, 3, 0, []uint32{1, 2, 3, 4}},
		{"forward, the last packets", map[uint32]time.Duration{2: step, 3: step, 4: step}, 5, 1, 3, 0, []uint32{1, 2, 3, 4}},
		{"forward and back", map[uint32]time.Duration{2: step}, 10, 8, 1, 0, []uint32{1, 2}},
		{"forward by less than the timeout", map[uint32]time.Duration{2: 200 * time.Millisecond}, 10, 9, 0, 0, []uint32{1}},
		{"back", map[uint32]time.Duration{2: -step, 3: -step, 4: -step}, 10, 9, 0, 3, []uint32{1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newLink()
				l.behave = func(seq uint32) behavior { // packets 1 to 4 are in flight at 450 ms
					return behavior{drop: seq == 1, fwd: 5 * time.Millisecond, rev: 250 * time.Millisecond, step: tc.steps[seq]}
				}
				cfg := testConfig(tc.count)
				cfg.Timeout = 500 * time.Millisecond
				t0 := time.Now()
				rec := &recorder{}
				hooks := rec.hooks()
				var given time.Duration // when packet 1 was given up
				hooks.Lost = func(p LostPacket) {
					rec.lost = append(rec.lost, p)
					if p.Seq == 1 {
						given = time.Since(t0)
					}
				}
				sum, _, err := startRun(t.Context(), t, cfg, l, WithHooks(hooks))
				if err != nil {
					t.Fatal(err)
				}
				var lost []uint32
				for _, p := range rec.lost {
					lost = append(lost, p.Seq)
				}
				if sum.Received != tc.received || sum.Late != tc.late || sum.Stray != 0 || sum.InvalidRTT != tc.invalid || sum.Lost != uint64(len(tc.lost)) || !slices.Equal(lost, tc.lost) {
					t.Errorf("received %d, late %d, stray %d, invalid RTT %d, lost %d, reported lost %v; want %+v",
						sum.Received, sum.Late, sum.Stray, sum.InvalidRTT, sum.Lost, lost, tc)
				}
				// Sent at 100 ms, looked for at least every 100 ms.
				if given < 600*time.Millisecond || given > 700*time.Millisecond {
					t.Errorf("the packet without a reply was given up after %v", given)
				}
			})
		})
	}
}

// TestClockStepWhileBehind: a reply whose arrival time is from another clock
// than the one the receiver reads does not tell when it arrived, and the
// replies behind it in the socket may be in time. The receiver is held up from
// 10 ms to 405 ms. Packet 1 has until 400 ms and its reply arrived at 360 ms,
// behind the reply to packet 2, whose arrival is stamped 10 s later.
func TestClockStepWhileBehind(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLink()
		l.behave = func(seq uint32) behavior {
			switch seq {
			case 1:
				return behavior{fwd: 5 * time.Millisecond, rev: 255 * time.Millisecond}
			case 2:
				return behavior{fwd: 5 * time.Millisecond, rev: 45 * time.Millisecond, step: 10 * time.Second}
			}
			return behavior{fwd: 5 * time.Millisecond, rev: 5 * time.Millisecond}
		}
		cfg := testConfig(6)
		cfg.Timeout = 300 * time.Millisecond
		rec := &recorder{}
		hooks := rec.hooks()
		hooks.Packet = func(p PacketResult) {
			if p.Record.SenderSeq == 0 {
				time.Sleep(395 * time.Millisecond)
			}
		}
		sum, _, err := startRun(t.Context(), t, cfg, l, WithHooks(hooks))
		if err != nil {
			t.Fatal(err)
		}
		var lost []uint32
		for _, p := range rec.lost {
			lost = append(lost, p.Seq)
		}
		if sum.Received != 5 || sum.Late != 1 || sum.Stray != 0 || !slices.Equal(lost, []uint32{2}) {
			t.Errorf("received %d, late %d, stray %d, reported lost %v; want 5, 1, 0 and packet 2", sum.Received, sum.Late, sum.Stray, lost)
		}
	})
}

// TestClockStepWindows: the windows of a continuous session hold what they
// held without a step, but for the packets in flight, and none ends before it
// started.
func TestClockStepWindows(t *testing.T) {
	for _, tc := range []struct {
		name                          string
		step                          time.Duration
		received, late, invalid, lost uint64 // in the window of the step
	}{
		{"forward", 10 * time.Second, 7, 3, 0, 3},
		{"back", -10 * time.Second, 10, 0, 3, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newLink()
				l.behave = func(seq uint32) behavior {
					bh := behavior{fwd: 5 * time.Millisecond, rev: 250 * time.Millisecond}
					if seq >= 7 && seq <= 9 { // in flight at 950 ms
						bh.step = tc.step
					}
					return bh
				}
				cfg := testConfig(0)
				cfg.Window, cfg.Timeout = time.Second, 500*time.Millisecond
				ctx, cancel := context.WithCancel(t.Context())
				time.AfterFunc(3550*time.Millisecond, cancel)
				_, rec, err := startRun(ctx, t, cfg, l)
				if !errors.Is(err, context.Canceled) || len(rec.summaries) != 4 {
					t.Fatalf("Run: %v, %d windows", err, len(rec.summaries))
				}
				for i, s := range rec.summaries[:3] {
					received, late, invalid, lost := uint64(10), uint64(0), uint64(0), uint64(0)
					if i == 0 {
						received, late, invalid, lost = tc.received, tc.late, tc.invalid, tc.lost
					}
					if s.Sent != 10 || s.Received != received || s.Late != late || s.Stray != 0 || s.InvalidRTT != invalid || s.Lost != lost {
						t.Errorf("window %d: %+v", i, s.Summary)
					}
					if s.EndedAt.Round(0).Before(s.StartedAt.Round(0)) {
						t.Errorf("window %d ended at %v, before its start at %v", i, s.EndedAt, s.StartedAt)
					}
				}
				if len(rec.lost) != int(tc.lost) { //nolint:gosec // G115: a few packets
					t.Errorf("reported lost: %v", rec.lost)
				}
			})
		})
	}
}

// beforeStep returns the reading of the clock t as it would be if the wall
// clock had been set forward by step since: with the same monotonic reading and
// an earlier wall time. Package time has no way to make one.
func beforeStep(t *testing.T, now time.Time, step time.Duration) time.Time {
	t.Helper()
	before := now
	(*struct { // time.Time with a monotonic reading
		wall uint64
		ext  int64
		loc  *time.Location
	})(unsafe.Pointer(&before)).ext += int64(step)
	before = before.Add(-step)
	if d := now.Round(0).Sub(before.Round(0)); d != step || now.Sub(before) != 0 {
		t.Fatalf("the layout of time.Time has changed: %v and %v apart", d, now.Sub(before))
	}
	return before
}

// TestClockStepTimes: the windows after a step of the wall clock are reported
// in its time, although the schedule is from before the step, and without one
// they start at their scheduled time to the nanosecond. It runs in real time,
// as the clock of a synctest bubble has no monotonic reading.
func TestClockStepTimes(t *testing.T) {
	const tolerance = minClockStep / 2
	for _, step := range []time.Duration{0, time.Hour, -time.Hour, time.Second, -time.Second} {
		t.Run(step.String(), func(t *testing.T) {
			t.Parallel()
			l := newLink()
			l.behave = func(seq uint32) behavior { // window 1 ends with a timeout
				return behavior{drop: seq == 19, fwd: time.Millisecond, rev: time.Millisecond}
			}
			cfg := testConfig(0)
			cfg.Interval, cfg.Window, cfg.Timeout = 5*time.Millisecond, 50*time.Millisecond, 200*time.Millisecond
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var t0 time.Time
			windows := 0
			snd, err := New(cfg, WithConn(l), WithStart(func(context.Context) (time.Time, error) {
				t0 = time.Now()
				return beforeStep(t, t0, step), nil
			}), WithHooks(Hooks{Summary: func(s Summary) {
				now := time.Now().Round(0)
				windows++
				if windows == 5 {
					cancel()
				}
				want := t0.Round(0).Add(time.Duration(s.Window) * cfg.Window)
				started, ended := s.StartedAt.Round(0), s.EndedAt.Round(0)
				if d := started.Sub(want).Abs(); d > tolerance || step == 0 && d != 0 {
					t.Errorf("window %d started at %v, want %v", s.Window, started, want)
				}
				if ended.Before(started) || ended.After(now.Add(tolerance)) {
					t.Errorf("window %d from %v to %v, reported at %v", s.Window, started, ended, now)
				}
				if !s.Aborted && ended.Sub(started) < 9*cfg.Interval-tolerance/10 {
					t.Errorf("window %d took %v", s.Window, ended.Sub(started))
				}
			}}))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := snd.Run(ctx); !errors.Is(err, context.Canceled) || windows < 5 {
				t.Errorf("Run: %v, %d windows", err, windows)
			}
		})
	}
}

// TestClockStepInWindow: a window with a step in it ends on the clock as it is
// then, and its start is told by the same clock. A difference that is no step
// changes nothing, to the nanosecond.
func TestClockStepInWindow(t *testing.T) {
	const tolerance = minClockStep / 2
	now := time.Now()
	scheduled := now.Add(-2 * time.Second)
	for _, tc := range []struct {
		name  string
		step  time.Duration
		ended time.Time
	}{
		{"reply after a step forward", time.Hour, now.Round(0)},
		{"reply after a step back", -time.Hour, now.Round(0)},
		{"timeout across a step forward", time.Hour, beforeStep(t, now, time.Hour)},
		{"timeout across a step back", -time.Hour, beforeStep(t, now, -time.Hour)},
		{"small step", 2 * minClockStep, now},
	} {
		r := newRun(testConfig(0), newLink(), nil, nil, Hooks{})
		r.emit(r.newWindow(0, 0, beforeStep(t, scheduled, tc.step)), tc.ended, false)
		started, ended := r.last.StartedAt.Round(0).Sub(scheduled.Round(0)), r.last.EndedAt.Round(0).Sub(now.Round(0))
		if started.Abs() > tolerance || ended.Abs() > tolerance {
			t.Errorf("%s: started %v and ended %v off", tc.name, started, ended)
		}
	}
	for _, step := range []time.Duration{0, minClockStep / 2, -minClockStep / 2} {
		start := beforeStep(t, scheduled, step)
		r := newRun(testConfig(0), newLink(), nil, nil, Hooks{})
		if r.emit(r.newWindow(0, 0, start), now, false); r.last.StartedAt != start || r.last.EndedAt != now {
			t.Errorf("%v apart: %v to %v, want %v to %v", step, r.last.StartedAt, r.last.EndedAt, start, now)
		}
	}
}

func TestDSCPECNMonitoring(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLink()
		l.dscpecn = func(seq uint32) wire.DSCPECN {
			if seq == 1 {
				return wire.NewDSCPECN(10, 3) // remarked and congestion marked
			}
			return wire.NewDSCPECN(46, 0)
		}
		cfg := testConfig(3)
		cfg.DSCP = 46
		cfg.DSCPECNMonitoring = true
		sum, rec, err := startRun(t.Context(), t, cfg, l)
		if err != nil {
			t.Fatal(err)
		}
		want := stats.DSCPReflected{Count: 3, Mode: 46, Remarked: 1, CE: 1}
		if sum.DSCPReflected != want || sum.Malformed != 0 {
			t.Errorf("summary DSCPReflected %+v, malformed %d", sum.DSCPReflected, sum.Malformed)
		}
		assumed := Negotiation{State: NegotiationConfigured, AssumesDSCPECN: true}
		if sum.Negotiation != assumed {
			t.Errorf("negotiation %+v, want %+v", sum.Negotiation, assumed)
		}
		if p := rec.packets[1]; !p.Record.HasDSCPECN || p.Record.DSCPECN != 10<<2|3 {
			t.Errorf("packet 1 = %+v", p.Record)
		}

		// A reflector without RFC 7750 sends 41-octet replies: malformed.
		l = newLink()
		cfg.Timeout = 300 * time.Millisecond
		sum, _, err = startRun(t.Context(), t, cfg, l)
		if err != nil {
			t.Fatal(err)
		}
		if sum.Malformed != 3 || sum.Received != 0 || sum.DSCPReflected.Count != 0 || sum.Negotiation != assumed {
			t.Errorf("summary = %+v", sum)
		}
	})
}

// authLink is an in-memory tstamp.Conn whose peer is an authenticated or
// encrypted Session-Reflector. Replies to the sequence numbers in forge are
// sealed with other keys.
type authLink struct {
	crypto, forger *wire.TestCrypto
	forge          map[uint32]bool
	sizes          []int
	in             chan datagram
	mu             sync.Mutex
	deadline       time.Time
	rseq           uint32
}

func (l *authLink) WriteTo(b []byte, _ netip.AddrPort, _ int) (time.Time, error) {
	now := time.Now()
	buf := make([]byte, max(len(b), wire.AuthReflectorHeaderSize))
	copy(buf, b)
	if err := l.crypto.OpenSender(buf[:len(b)]); err != nil {
		panic(err)
	}
	var sp wire.AuthSenderPacket
	_ = sp.Decode(buf[:len(b)])
	l.mu.Lock()
	l.sizes = append(l.sizes, len(b))
	rp := wire.AuthReflectorPacket{
		Seq: l.rseq, Timestamp: ntptime.FromTime(now.Add(2 * time.Millisecond)), ErrorEstimate: errest.Compute(time.Microsecond, true),
		ReceiveTimestamp: ntptime.FromTime(now.Add(time.Millisecond)), SenderTTL: 255,
	}
	l.rseq++
	l.mu.Unlock()
	n, _ := rp.Reflect(buf, len(b))
	seal := l.crypto
	if l.forge[sp.Seq] {
		seal = l.forger
	}
	_ = seal.SealReflector(buf[:n])
	time.AfterFunc(3*time.Millisecond, func() { l.in <- datagram{b: buf[:n], from: reflectorAddr} })
	return now, nil
}

func (l *authLink) ReadFrom(b []byte) (int, netip.AddrPort, tstamp.RxMeta, error) {
	l.mu.Lock()
	d := l.deadline
	l.mu.Unlock()
	var timeout <-chan time.Time
	if !d.IsZero() {
		timeout = time.After(time.Until(d))
	}
	select {
	case dg := <-l.in:
		return copy(b, dg.b), dg.from, tstamp.RxMeta{At: time.Now(), TTL: 255, TOS: -1}, nil
	case <-timeout:
		return 0, netip.AddrPort{}, tstamp.RxMeta{}, os.ErrDeadlineExceeded
	}
}

func (l *authLink) SetReadDeadline(t time.Time) error {
	l.mu.Lock()
	l.deadline = t
	l.mu.Unlock()
	return nil
}

func (l *authLink) LocalAddr() netip.AddrPort { return senderAddr }
func (l *authLink) Mode() tstamp.Mode         { return tstamp.ModeUserspace }
func (l *authLink) Close() error              { return nil }

// TestAuthenticatedRun runs the Session-Sender in the authenticated and
// encrypted modes: it seals its packets, opens the replies, and counts the
// replies that fail their HMAC apart from the malformed ones (RFC 4656 §4.2).
func TestAuthenticatedRun(t *testing.T) {
	for _, mode := range []wire.SecurityMode{wire.SecurityAuthenticated, wire.SecurityEncrypted} {
		t.Run(mode.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				keys := wire.DeriveTestKeys(wire.SessionKeys{AES: [16]byte{1}}, wire.SID{2})
				other := keys
				other.HMAC[0] ^= 1
				c, _ := wire.NewTestCrypto(mode, keys)
				f, _ := wire.NewTestCrypto(mode, other)
				l := &authLink{crypto: c, forger: f, forge: map[uint32]bool{2: true}, in: make(chan datagram, 64)}
				cfg := testConfig(5)
				cfg.Timeout = 200 * time.Millisecond
				cfg.Padding = 64
				rec := &recorder{}
				s, err := New(cfg, WithConn(l), WithHooks(rec.hooks()), withFull(), withSecurity(mode, keys))
				if err != nil {
					t.Fatal(err)
				}
				sum, err := s.Run(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if sum.Sent != 5 || sum.Received != 4 || sum.AuthFailed != 1 || sum.Malformed != 0 || sum.Lost != 1 {
					t.Errorf("summary %+v", sum)
				}
				if l.sizes[0] != wire.AuthSenderHeaderSize+64 {
					t.Errorf("packets of %d octets", l.sizes[0])
				}
				for _, p := range rec.packets {
					if r := p.Record; r.T2.Sub(r.T1) != time.Millisecond || r.T3.Sub(r.T2) != time.Millisecond || r.SenderTTL != 255 {
						t.Errorf("record %+v", r)
					}
				}
			})
		})
	}
	// Mixed mode keeps the unauthenticated 14-octet header.
	synctest.Test(t, func(t *testing.T) {
		l := newLink()
		if _, _, err := startRun(t.Context(), t, testConfig(1), l, withSecurity(wire.SecurityMixed, wire.TestKeys{})); err != nil {
			t.Fatal(err)
		}
		if n := l.sentPackets()[0].len; n != wire.SenderHeaderSize+DefaultPadding {
			t.Errorf("mixed: packets of %d octets", n)
		}
	})
}

// modeLink is a link whose socket reports another timestamping mode.
type modeLink struct {
	*link
	mode tstamp.Mode
}

func (l modeLink) Mode() tstamp.Mode { return l.mode }

// TestMethodErrorByMode checks the timestamping error the Error Estimate
// adds for each mode: a hardware socket is at least as good as the kernel's
// (it used to get the user-space error).
func TestMethodErrorByMode(t *testing.T) {
	for _, tt := range []struct {
		name     string
		mode     tstamp.Mode
		hardware time.Duration
		want     time.Duration
	}{
		{"userspace", tstamp.ModeUserspace, time.Microsecond, defaultUserspaceError},
		{"kernel", tstamp.ModeKernel, time.Microsecond, defaultKernelError},
		{"hardware", tstamp.ModeHardware, time.Microsecond, time.Microsecond},
		{"hardware without its own error", tstamp.ModeHardware, 0, defaultKernelError},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testConfig(1)
			cfg.HardwareError = tt.hardware
			r := newRun(cfg, modeLink{newLink(), tt.mode}, make([]byte, wire.SenderHeaderSize), nil, Hooks{})
			if r.methodError != tt.want {
				t.Errorf("method error %v, want %v", r.methodError, tt.want)
			}
		})
	}
}

// TestSTAMPSender sends STAMP packets (RFC 8762, RFC 8972): the SSID at
// offset 14 and the padding as an Extra Padding TLV after the 44-octet base.
// Replies with zero or the session's SSID are taken; another SSID is not.
func TestSTAMPSender(t *testing.T) {
	for _, tt := range []struct {
		name      string
		replySSID uint16
		received  uint64
	}{
		{"twamp reflector", 0, 3},
		{"stamp reflector", 7, 3},
		{"another session", 8, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newLink()
				l.replySSID = tt.replySSID
				cfg := testConfig(3)
				cfg.Timeout = 200 * time.Millisecond
				cfg.STAMP, cfg.SSID, cfg.Padding = true, 7, 12
				sum, _, err := startRun(t.Context(), t, cfg, l)
				if err != nil {
					t.Fatal(err)
				}
				if sum.Received != tt.received || sum.ForeignSource != 3-tt.received {
					t.Errorf("received %d, foreign %d", sum.Received, sum.ForeignSource)
				}
				packets := l.sentPackets()
				if len(packets) != 3 {
					t.Errorf("sent %d packets", len(packets))
				}
				for i, p := range packets {
					if p.len != wire.STAMPBaseSize+12 || p.pkt.Seq != uint32(i) {
						t.Errorf("sent %+v", p)
					}
					sent := p.pkt.Padding // the octets after offset 14
					if !bytes.Equal(sent[:2], []byte{0, 7}) || !bytes.Equal(sent[30:34], []byte{0x80, 1, 0, 8}) {
						t.Errorf("packet %d: SSID or TLV header wrong: %x", i, sent)
					}
				}
			})
		})
	}
}

// TestReflectedMismatch counts replies whose padding lacks the octets to be
// reflected (RFC 6038).
func TestReflectedMismatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLink()
		cfg := testConfig(4)
		cfg.Padding = 40
		packet := make([]byte, wire.SenderHeaderSize+40)
		sum, err := runSession(t.Context(), runParams{cfg: cfg, conn: l, packet: packet, reflected: []byte{0, 0}})
		if err != nil || sum.ReflectedMismatch != 0 || sum.Received != 4 {
			t.Errorf("kept padding: %+v, %v", sum, err)
		}
		l = newLink()
		sum, err = runSession(t.Context(), runParams{cfg: cfg, conn: l, packet: packet, reflected: []byte{0xbe, 0xef}})
		if err != nil || sum.ReflectedMismatch != 4 || sum.Received != 4 {
			t.Errorf("other padding: mismatches %d, received %d, %v", sum.ReflectedMismatch, sum.Received, err)
		}
	})
}

// Even when two windows finish in the same pass, the second needs the
// first one's reflector base to classify loss.
func TestWindowsDecidedTogether(t *testing.T) {
	r := newRun(testConfig(0), newLink(), nil, nil, Hooks{})
	now := time.Now()
	first := r.newWindow(0, 0, now)
	second := r.newWindow(1, 1, now)
	r.windows = []*window{first, second}
	first.acc.Sent(0, now)
	first.acc.Add(stats.PacketRecord{SenderSeq: 0, ReflectorSeq: 10, T4: now})
	second.acc.Sent(1, now)
	second.acc.Sent(2, now)
	second.acc.Add(stats.PacketRecord{SenderSeq: 2, ReflectorSeq: 11, T4: now})
	first.sendDone, second.sendDone = true, true
	r.expire(now.Add(r.cfg.Timeout))
	if s := r.last; s.Window != 1 || !s.LossSplitValid || s.LostForward != 1 || s.LostReverse != 0 {
		t.Errorf("window %d: split %v, forward %d, reverse %d", s.Window, s.LossSplitValid, s.LostForward, s.LostReverse)
	}
}

func TestReflectedMismatchAcrossWindows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLink()
		l.behave = func(seq uint32) behavior {
			if seq == 0 {
				return behavior{fwd: 5 * time.Millisecond, rev: 150 * time.Millisecond}
			}
			return normal
		}
		cfg := testConfig(0)
		cfg.Window = cfg.Interval
		cfg.Padding = 40
		rec := &recorder{}
		ctx, cancel := context.WithTimeout(t.Context(), 190*time.Millisecond)
		defer cancel()
		_, err := runSession(ctx, runParams{
			cfg: cfg, conn: l, hooks: rec.hooks(),
			packet: make([]byte, wire.SenderHeaderSize+40), reflected: []byte{0xbe, 0xef},
		})
		if !errors.Is(err, context.DeadlineExceeded) || len(rec.summaries) != 2 {
			t.Fatalf("got %d summaries, %v", len(rec.summaries), err)
		}
		for _, s := range rec.summaries {
			if s.Received != 1 || s.ReflectedMismatch != 1 {
				t.Errorf("window %d: %d received, %d mismatches", s.Window, s.Received, s.ReflectedMismatch)
			}
		}
	})
}
