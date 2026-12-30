package reflector_test

import (
	"bytes"
	"errors"
	"log/slog"
	"net/netip"
	"reflect"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Akkanbe/gotwamp/internal/control/server"
	"github.com/Akkanbe/gotwamp/internal/reflector"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
	"github.com/Akkanbe/gotwamp/internal/twamp/errest"
	"github.com/Akkanbe/gotwamp/internal/twamp/ntptime"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

var (
	fullLocal  = netip.MustParseAddrPort("198.51.100.2:20000")
	fullSender = netip.MustParseAddrPort("192.0.2.1:50000")
)

// fullHarness opens Full sessions over fake sockets inside a synctest bubble.
type fullHarness struct {
	t     *testing.T
	full  *reflector.Full
	conns []*fakeConn
	nets  []string
}

func newFull(t *testing.T, cfg reflector.FullConfig) *fullHarness {
	t.Helper()
	return newFullDeps(t, cfg, reflector.Deps{})
}

// newFullDeps is newFull with a clock.
func newFullDeps(t *testing.T, cfg reflector.FullConfig, deps reflector.Deps) *fullHarness {
	t.Helper()
	h := &fullHarness{t: t}
	deps.Listen = func(network string, local netip.AddrPort, opts tstamp.Options) (tstamp.Conn, error) {
		c := &fakeConn{local: local, opts: opts, mode: tstamp.ModeUserspace, in: make(chan rxPacket, 64), closed: make(chan struct{})}
		h.conns = append(h.conns, c)
		h.nets = append(h.nets, network)
		return c, nil
	}
	f, err := reflector.NewFull(cfg, deps)
	if err != nil {
		t.Fatal(err)
	}
	h.full = f
	return h
}

func (h *fullHarness) open(spec server.SessionSpec) (server.Session, *fakeConn) {
	h.t.Helper()
	if spec.Local == (netip.AddrPort{}) {
		spec.Local = fullLocal
	}
	if spec.Sender == (netip.AddrPort{}) {
		spec.Sender = fullSender
	}
	s, err := h.full.Open(spec)
	if err != nil {
		h.t.Fatal(err)
	}
	c := h.conns[len(h.conns)-1]
	h.t.Cleanup(func() { _ = s.Close() })
	return s, c
}

// send delivers a datagram arriving now and returns the replies.
func send(c *fakeConn, b []byte, from netip.AddrPort) []txPacket {
	c.in <- rxPacket{b: b, from: from, meta: tstamp.RxMeta{At: time.Now(), TTL: 64, TOS: -1}}
	synctest.Wait()
	return c.sent()
}

func TestFullLifecycle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newFull(t, reflector.FullConfig{})
		s, c := h.open(server.SessionSpec{DSCP: 46, Timeout: 2 * time.Second})
		if c.opts.TOS != 46<<2 || c.opts.TTL != 255 || h.nets[0] != "udp4" || c.local != fullLocal {
			t.Errorf("socket %s %v opts %+v", h.nets[0], c.local, c.opts)
		}
		if out := send(c, senderPacket(1, 41), fullSender); len(out) != 0 {
			t.Error("reflected before Start")
		}
		s.Start(time.Now())
		for i := range uint32(3) {
			out := send(c, senderPacket(100+i, 41), fullSender)
			if len(out) != 1 {
				t.Fatalf("packet %d: %d replies", i, len(out))
			}
			var p wire.ReflectorPacket
			_ = p.Decode(out[0].b)
			if p.Seq != i || p.SenderSeq != 100+i || out[0].tos != -1 || out[0].to != fullSender {
				t.Errorf("reply %d: %+v tos %d to %v", i, p, out[0].tos, out[0].to)
			}
		}
		stopAt := time.Now().Add(2 * time.Second)
		s.Stop(stopAt)
		time.Sleep(2 * time.Second)
		if out := send(c, senderPacket(9, 41), fullSender); len(out) != 1 {
			t.Error("not reflected just at the end of Timeout")
		}
		time.Sleep(time.Nanosecond)
		if out := send(c, senderPacket(10, 41), fullSender); len(out) != 0 {
			t.Error("reflected after Timeout")
		}
		st := s.Stats()
		if st.Received != 4 || st.Reflected != 4 || !st.LastReceived.Equal(stopAt) {
			t.Errorf("stats = %+v", st)
		}
		cnt := h.full.Counters()
		if cnt.Received != 6 || cnt.Reflected != 4 || cnt.Dropped[reflector.DropNotStarted] != 1 || cnt.Dropped[reflector.DropDrained] != 1 {
			t.Errorf("counters = %+v", cnt)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		select {
		case <-c.closed:
		default:
			t.Error("socket not closed")
		}
	})
}

// TestFullStartTime checks the Start Time of a request against the
// reflector's clock: by default the session reflects from Start-Sessions,
// as the Start Time is on the sender's clock (twping's runs 5 ms ahead
// where the kernel still slews an NTP offset, which dropped its first
// packets as not_started); with EnforceStartTime it waits for the Start Time.
func TestFullStartTime(t *testing.T) {
	t.Run("sender clock ahead", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newFull(t, reflector.FullConfig{})
			s, c := h.open(server.SessionSpec{StartTime: time.Now().Add(5 * time.Millisecond)})
			s.Start(time.Now())
			// The sender's first packet, sent at its Start Time by its clock.
			if out := send(c, senderPacket(1, 41), fullSender); len(out) != 1 {
				t.Error("first packet dropped before the Start Time by the reflector's clock")
			}
			if d := h.full.Counters().Dropped[reflector.DropNotStarted]; d != 0 {
				t.Errorf("not_started = %d", d)
			}
		})
	})
	t.Run("enforced", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newFull(t, reflector.FullConfig{EnforceStartTime: true})
			s, c := h.open(server.SessionSpec{StartTime: time.Now().Add(time.Second)})
			s.Start(time.Now())
			if out := send(c, senderPacket(1, 41), fullSender); len(out) != 0 {
				t.Error("reflected before the Start Time")
			}
			time.Sleep(time.Second)
			if out := send(c, senderPacket(2, 41), fullSender); len(out) != 1 {
				t.Error("not reflected at the Start Time")
			}
		})
	})
	t.Run("before Start-Sessions", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newFull(t, reflector.FullConfig{})
			_, c := h.open(server.SessionSpec{})
			if out := send(c, senderPacket(1, 41), fullSender); len(out) != 0 {
				t.Error("reflected before Start-Sessions")
			}
		})
	})
}

func TestFullVerifySender(t *testing.T) {
	samePortOther := netip.MustParseAddrPort("192.0.2.1:50001")
	otherAddr := netip.MustParseAddrPort("192.0.2.9:50000")
	mapped := netip.MustParseAddrPort("[::ffff:192.0.2.1]:50000")
	tests := []struct {
		name   string
		verify reflector.VerifySender
		from   []netip.AddrPort
		want   []bool
	}{
		{"address", reflector.VerifyAddress, []netip.AddrPort{fullSender, samePortOther, mapped, otherAddr}, []bool{true, true, true, false}},
		{"address_port", reflector.VerifyAddressPort, []netip.AddrPort{fullSender, samePortOther, mapped, otherAddr}, []bool{true, false, true, false}},
		{"none locks to the first source", reflector.VerifyNone, []netip.AddrPort{otherAddr, otherAddr, fullSender}, []bool{true, true, false}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newFull(t, reflector.FullConfig{VerifySender: tt.verify})
				s, c := h.open(server.SessionSpec{})
				s.Start(time.Now())
				var dropped uint64
				for i, from := range tt.from {
					got := len(send(c, senderPacket(1, 41), from)) == 1
					if got != tt.want[i] {
						t.Errorf("packet %d from %v: reflected %v, want %v", i, from, got, tt.want[i])
					}
					if !tt.want[i] {
						dropped++
					}
				}
				if got := h.full.Counters().Dropped[reflector.DropUnknownSession]; got != dropped {
					t.Errorf("unknown_session drops = %d, want %d", got, dropped)
				}
			})
		})
	}
}

func TestFullMalformedAndErrors(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newFull(t, reflector.FullConfig{MaxPacketSize: 100})
		s, c := h.open(server.SessionSpec{})
		s.Start(time.Now())
		for _, n := range []int{13, 101} {
			if out := send(c, senderPacket(1, n), fullSender); len(out) != 0 {
				t.Errorf("%d octets reflected", n)
			}
		}
		if got := h.full.Counters().Dropped[reflector.DropMalformed]; got != 2 {
			t.Errorf("malformed drops = %d", got)
		}
		c.writeErrs = []error{syscall.EPERM}
		send(c, senderPacket(1, 41), fullSender)
		c.in <- rxPacket{err: errors.New("transient")}
		synctest.Wait()
		time.Sleep(time.Second)
		if out := send(c, senderPacket(2, 41), fullSender); len(out) != 1 {
			t.Error("session stopped after errors")
		}
		if cnt := h.full.Counters(); cnt.Dropped[reflector.DropSendFailed] != 1 || cnt.Reflected != 1 {
			t.Errorf("counters = %+v", cnt)
		}
		if st := s.Stats(); st.Received != 2 || st.Reflected != 1 {
			t.Errorf("stats = %+v", st)
		}
	})
}

// TestFullLoop: a client may name the address and port of the session itself
// as the Sender's.
func TestFullLoop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newFull(t, reflector.FullConfig{})
		s, c := h.open(server.SessionSpec{Sender: fullLocal})
		s.Start(time.Now())
		if out := send(c, senderPacket(1, 41), fullLocal); len(out) != 0 {
			t.Error("the session answered itself")
		}
		if n := h.full.Counters().Dropped[reflector.DropLoop]; n != 1 {
			t.Errorf("%d packets counted", n)
		}
	})
}

func TestFullOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newFull(t, reflector.FullConfig{Timestamping: tstamp.ModeUserspace, TTL: 64})
		h.open(server.SessionSpec{Local: netip.MustParseAddrPort("[2001:db8::2]:20000")})
		h.open(server.SessionSpec{Local: netip.MustParseAddrPort("[::ffff:198.51.100.2]:20001")})
		if h.nets[0] != "udp6" || h.nets[1] != "udp4" || h.conns[1].local != netip.MustParseAddrPort("198.51.100.2:20001") || h.conns[0].opts.TTL != 64 {
			t.Errorf("networks %v, local %v", h.nets, h.conns[1].local)
		}
		if s := h.full.Counters(); s.Received != 0 {
			t.Errorf("counters = %+v", s)
		}
		// Package net would bind the wildcard address with SO_REUSEADDR.
		for _, multicast := range []string{"224.0.0.1:20002", "[::ffff:239.1.2.3]:20002", "[ff02::1]:20002"} {
			_, err := h.full.Open(server.SessionSpec{Local: netip.MustParseAddrPort(multicast)})
			if !errors.Is(err, server.ErrAddressNotLocal) || len(h.conns) != 2 {
				t.Errorf("%s: %v, %d sockets", multicast, err, len(h.conns))
			}
		}
	})
	inUse := func(string, netip.AddrPort, tstamp.Options) (tstamp.Conn, error) { return nil, syscall.EADDRINUSE }
	f, err := reflector.NewFull(reflector.FullConfig{}, reflector.Deps{Listen: inUse})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Open(server.SessionSpec{Local: fullLocal}); !errors.Is(err, syscall.EADDRINUSE) {
		t.Errorf("Open error = %v, want EADDRINUSE kept", err)
	}
}

func TestFullConfig(t *testing.T) {
	for _, c := range []reflector.FullConfig{
		{VerifySender: 3}, {TTL: 300}, {MaxPacketSize: 13}, {RateLimitPPS: -1}, {KernelError: -1},
	} {
		if _, err := reflector.NewFull(c, reflector.Deps{}); err == nil {
			t.Errorf("NewFull(%+v) succeeded", c)
		}
	}
	d := reflector.FullConfig{}.WithDefaults()
	if d.TTL != 255 || d.MaxPacketSize != 9000 || d.VerifySender != reflector.VerifyAddress || d.UserspaceError != reflector.DefaultUserspaceError {
		t.Errorf("defaults = %+v", d)
	}
}

func TestFullDSCPECNMonitoring(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newFull(t, reflector.FullConfig{})
		s, c := h.open(server.SessionSpec{DSCPECNMonitoring: true, DSCP: 34})
		s.Start(time.Now())
		c.in <- rxPacket{b: senderPacket(1, 41), from: fullSender, meta: tstamp.RxMeta{At: time.Now(), TTL: 64, TOS: 10<<2 | 2}}
		synctest.Wait()
		out := c.sent()
		if len(out) != 1 || len(out[0].b) != 44 || out[0].b[41] != 10<<2|2 {
			t.Fatalf("replies %+v", out)
		}
		// The reply has the DSCP of the session, not the one received.
		if c.opts.TOS != 34<<2 || out[0].tos != -1 {
			t.Errorf("reply sent with TOS %d on a socket with %#x", out[0].tos, c.opts.TOS)
		}
	})
}

// TestFullTimestampFormat: the format of a session's replies follows Modes
// bit 9 of its connection, not the Z bit of the Sender (RFC 8186 §2.2), in the
// authenticated mode too.
func TestFullTimestampFormat(t *testing.T) {
	for _, ptpv2 := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			h := newFullDeps(t, reflector.FullConfig{}, reflector.Deps{
				Clock:     func() (bool, time.Duration) { return true, time.Millisecond },
				TAIOffset: func() (time.Duration, bool) { return 37 * time.Second, true },
			})
			format := wire.TimeFormat{PTPv2: ptpv2, TAIOffset: 37 * time.Second}
			s, c := h.open(server.SessionSpec{PTPv2Timestamps: ptpv2})
			s.Start(time.Now())
			for _, in := range [][]byte{senderPacket(1, 41), ptpSenderPacket(2, 41)} {
				want := format.Encode(time.Now())
				out := send(c, in, fullSender)
				var p wire.ReflectorPacket
				if len(out) != 1 || p.Decode(out[0].b) != nil || p.ErrorEstimate.PTP() != ptpv2 || !p.ErrorEstimate.Synchronized() || p.ReceiveTimestamp != want || p.Timestamp != want {
					t.Errorf("PTPv2 %v: reply %+v, want timestamps %x", ptpv2, p, want)
				}
			}
			spec, sc := authSession(t, wire.SecurityAuthenticated, 7)
			spec.PTPv2Timestamps = ptpv2
			s, c = h.open(spec)
			s.Start(time.Now())
			want := format.Encode(time.Now())
			out := send(c, authPacket(sc, 5, 64), fullSender)
			var p wire.AuthReflectorPacket
			if len(out) != 1 || sc.OpenReflector(out[0].b) != nil || p.Decode(out[0].b) != nil || p.ErrorEstimate.PTP() != ptpv2 || p.ReceiveTimestamp != want || p.Timestamp != want {
				t.Errorf("PTPv2 %v, authenticated: reply %+v, want timestamps %x", ptpv2, p, want)
			}
		})
	}
}

// TestFullErrorEstimate: the replies of a session carry the error of the
// reflector's clock, with S set only when it is synchronized (RFC 4656 §4.1.2).
func TestFullErrorEstimate(t *testing.T) {
	for _, synced := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			h := newFullDeps(t, reflector.FullConfig{UserspaceError: 20 * time.Microsecond}, reflector.Deps{
				Clock: func() (bool, time.Duration) { return synced, time.Millisecond },
			})
			s, c := h.open(server.SessionSpec{})
			s.Start(time.Now())
			out := send(c, senderPacket(1, 41), fullSender)
			var p wire.ReflectorPacket
			if want := errest.Compute(1020*time.Microsecond, synced); len(out) != 1 || p.Decode(out[0].b) != nil || p.ErrorEstimate != want {
				t.Errorf("synchronized %v: reply %+v, want Error Estimate %v", synced, p, want)
			}
		})
	}
}

// TestFullDSCPECNMonitoringReflectOctets: a reply grows past its request to
// return all the octets to be reflected, and never past max_packet_size: a
// session whose replies would is refused.
func TestFullDSCPECNMonitoringReflectOctets(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const maxPacket = 200
		h := newFull(t, reflector.FullConfig{MaxPacketSize: maxPacket})
		spec := func(reflect int) server.SessionSpec {
			return server.SessionSpec{
				Local: fullLocal, Sender: fullSender, DSCPECNMonitoring: true,
				Layout: wire.PaddingLayout{ReflectLength: uint16(reflect)}, PaddingLength: uint32(27 + reflect),
			}
		}
		const most = maxPacket - 44 // octets to be reflected that still fit
		// Packets of 198 to 200 octets would fit, but their replies would not.
		for reflect := most + 1; reflect <= most+3; reflect++ {
			if _, err := h.full.Open(spec(reflect)); !errors.Is(err, server.ErrUnsupportedRequest) {
				t.Errorf("reflecting %d octets: err = %v", reflect, err)
			}
		}
		if len(h.conns) != 0 {
			t.Error("a socket was opened for a refused session")
		}
		s, c := h.open(spec(most))
		s.Start(time.Now())
		for n := 14 + 27 + most; n <= maxPacket; n++ { // the packet asked for, and longer ones
			in := senderPacket(uint32(n), n)
			for i := 14; i < n; i++ {
				in[i] = byte(i)
			}
			out := send(c, in, fullSender)
			if len(out) != 1 || len(out[0].b) != maxPacket || !bytes.Equal(out[0].b[44:], in[14:14+most]) {
				t.Fatalf("%d octets: replies %+v", n, out)
			}
		}
	})
}

// TestFullDSCPECNMonitoringSymmetrical: with Symmetrical Size the padding
// starts after 28 MBZ octets in the request and at 44 in the reply (RFC 7750
// §2.2.2), the reflected octets first, and the lengths match.
func TestFullDSCPECNMonitoringSymmetrical(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newFull(t, reflector.FullConfig{})
		s, c := h.open(server.SessionSpec{
			DSCPECNMonitoring: true, Layout: wire.PaddingLayout{SymmetricalSize: true, ReflectLength: 4}, PaddingLength: 8,
		})
		s.Start(time.Now())
		in := senderPacket(3, 42+8)
		clear(in[14:42])
		copy(in[42:], []byte{0xbe, 0xef, 1, 2, 5, 6, 7, 8})
		out := send(c, in, fullSender)
		if len(out) != 1 || len(out[0].b) != len(in) || !bytes.Equal(out[0].b[44:], in[42:48]) {
			t.Fatalf("replies %d: %+v", len(out), out)
		}
		if out := send(c, senderPacket(4, 41), fullSender); len(out) != 0 {
			t.Error("reflected a 41-octet packet")
		}
	})
}

// TestFullDSCPECNMonitoringAuthenticated: the octet is at 81 of the replies
// of the authenticated modes, whose length does not change (RFC 7750 §2.2.1).
func TestFullDSCPECNMonitoringAuthenticated(t *testing.T) {
	for _, mode := range []wire.SecurityMode{wire.SecurityAuthenticated, wire.SecurityEncrypted} {
		t.Run(mode.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newFull(t, reflector.FullConfig{})
				spec, sc := authSession(t, mode, 7)
				spec.DSCPECNMonitoring = true
				s, c := h.open(spec)
				s.Start(time.Now())
				c.in <- rxPacket{b: authPacket(sc, 1, 64), from: fullSender, meta: tstamp.RxMeta{At: time.Now(), TTL: 64, TOS: 46<<2 | 3}}
				synctest.Wait()
				out := c.sent()
				if len(out) != 1 || len(out[0].b) != 112 {
					t.Fatalf("replies %+v", out)
				}
				p := wire.AuthReflectorPacket{HasDSCPECN: true}
				if err := sc.OpenReflector(out[0].b); err != nil || p.Decode(out[0].b) != nil || p.DSCPECN != wire.NewDSCPECN(46, 3) {
					t.Errorf("reply %+v, %v", p, err)
				}
			})
		})
	}
}

// TestFullRefusesPaddingAboveMaxPacket checks that a session whose packets
// would exceed max_packet_size is refused rather than accepted and lost
// (audit W5), and that the server answers it with Accept 3.
func TestFullRefusesPaddingAboveMaxPacket(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newFull(t, reflector.FullConfig{MaxPacketSize: 9000})
		if _, err := h.full.Open(server.SessionSpec{Local: fullLocal, Sender: fullSender, PaddingLength: 8987}); !errors.Is(err, server.ErrUnsupportedRequest) {
			t.Errorf("padding 8987 (9001-octet packets): err = %v", err)
		}
		if len(h.conns) != 0 {
			t.Error("a socket was opened for a refused session")
		}
		h.open(server.SessionSpec{PaddingLength: 8986}) // exactly 9000 octets
	})
}

// authSession returns the spec of a session in mode and a TestCrypto for the
// Session-Sender's side of it.
func authSession(t *testing.T, mode wire.SecurityMode, keyByte byte) (server.SessionSpec, *wire.TestCrypto) {
	t.Helper()
	sid := wire.SID{1, 2, 3, 4}
	keys := wire.DeriveTestKeys(wire.SessionKeys{AES: [16]byte{keyByte}, HMAC: [32]byte{keyByte + 1}}, sid)
	c, err := wire.NewTestCrypto(mode, keys)
	if err != nil {
		t.Fatal(err)
	}
	return server.SessionSpec{SID: sid, Security: mode, TestKeys: keys, Timeout: time.Second}, c
}

// authPacket is a sealed Session-Sender packet with padding octets of padding.
func authPacket(c *wire.TestCrypto, seq uint32, padding int) []byte {
	b := make([]byte, wire.AuthSenderHeaderSize+padding)
	p := wire.AuthSenderPacket{Seq: seq, Timestamp: ntptime.New(0x11223344, 0), ErrorEstimate: errest.New(true, false, 10, 210)}
	_ = p.PutHeader(b)
	for i := wire.AuthSenderHeaderSize; i < len(b); i++ {
		b[i] = byte(i)
	}
	_ = c.SealSender(b)
	return b
}

// TestFullAuthenticated reflects authenticated and encrypted packets and
// discards those that fail their HMAC without counting them for the session
// (RFC 4656 §4.2).
func TestFullAuthenticated(t *testing.T) {
	for _, mode := range []wire.SecurityMode{wire.SecurityAuthenticated, wire.SecurityEncrypted} {
		t.Run(mode.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newFull(t, reflector.FullConfig{})
				spec, sc := authSession(t, mode, 7)
				_, forger := authSession(t, mode, 8) // the same SID, other control keys
				s, c := h.open(spec)
				s.Start(time.Now())

				out := send(c, authPacket(sc, 5, 100), fullSender)
				if len(out) != 1 || len(out[0].b) != 148 {
					t.Fatalf("replies %d, want one of 148 octets", len(out))
				}
				reply := out[0].b
				if err := sc.OpenReflector(reply); err != nil {
					t.Fatalf("reply: %v", err)
				}
				var p wire.AuthReflectorPacket
				_ = p.Decode(reply)
				if p.Seq != 0 || p.SenderSeq != 5 || p.SenderTimestamp != ntptime.New(0x11223344, 0) || p.SenderTTL != 64 || p.Timestamp.IsZero() || p.ReceiveTimestamp.IsZero() {
					t.Errorf("reply %+v", p)
				}
				if len(p.Padding) != 36 || p.Padding[0] != 48 {
					t.Errorf("padding %x, want the sender's from octet 48, truncated by 64", p.Padding)
				}

				before := s.Stats().Received
				for _, bad := range [][]byte{
					authPacket(forger, 6, 0),
					authPacket(sc, 7, 0)[:wire.AuthSenderHeaderSize-1],
					senderPacket(8, 41), // unauthenticated
				} {
					if out := send(c, bad, fullSender); len(out) != 0 {
						t.Errorf("reflected a packet that fails authentication: %x", bad)
					}
				}
				if st := s.Stats(); st.Received != before {
					t.Errorf("forged packets counted for the session: %+v", st)
				}
				// Only a packet of a valid length can fail its HMAC.
				if d := h.full.Counters().Dropped; d[reflector.DropAuth] != 1 || d[reflector.DropMalformed] != 2 {
					t.Errorf("drops: auth %d, malformed %d; want 1 and 2", d[reflector.DropAuth], d[reflector.DropMalformed])
				}
				// The reflector numbers only what it reflects.
				out = send(c, authPacket(sc, 9, 64), fullSender)
				if len(out) != 1 || len(out[0].b) != 112 || sc.OpenReflector(out[0].b) != nil {
					t.Fatalf("second reply: %d", len(out))
				}
				_ = p.Decode(out[0].b)
				if p.Seq != 1 || p.SenderSeq != 9 {
					t.Errorf("second reply %+v", p)
				}
			})
		})
	}
}

// TestFullReplyFields: what TestReplyFields checks for Light, in every mode of
// the test packets, for two sessions, which number their replies apart.
func TestFullReplyFields(t *testing.T) {
	for _, mode := range []wire.SecurityMode{wire.SecurityUnauthenticated, wire.SecurityAuthenticated, wire.SecurityEncrypted} {
		t.Run(mode.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newFullDeps(t, reflector.FullConfig{UserspaceError: 20 * time.Microsecond, KernelError: 30 * time.Microsecond},
					reflector.Deps{Clock: func() (bool, time.Duration) { return true, time.Millisecond }})
				for range 2 {
					var spec server.SessionSpec
					var sc *wire.TestCrypto
					if mode != wire.SecurityUnauthenticated {
						spec, sc = authSession(t, mode, 7)
					}
					s, c := h.open(spec)
					s.Start(time.Now())
					time.Sleep(time.Second)
					for i, ttl := range []struct{ received, want int }{{61, 61}, {-1, 255}} { // -1: it could not be read
						t2 := time.Now().Add(-3 * time.Millisecond)
						in, t1 := senderPacket(100+uint32(i), 41), ntptime.New(0x11223344, 0x55667788)
						if sc != nil {
							in, t1 = authPacket(sc, 100+uint32(i), 64), ntptime.New(0x11223344, 0)
						}
						c.in <- rxPacket{b: in, from: fullSender, meta: tstamp.RxMeta{At: t2, TTL: ttl.received, TOS: -1}}
						synctest.Wait()
						out := c.sent()
						if len(out) != 1 {
							t.Fatalf("%d replies", len(out))
						}
						want := wire.AuthReflectorPacket{
							Seq: uint32(i), Timestamp: ntptime.FromTime(out[0].at), ReceiveTimestamp: ntptime.FromTime(t2),
							// The larger of the two errors: T2 may be the kernel's.
							ErrorEstimate: errest.Compute(time.Millisecond+30*time.Microsecond, true),
							SenderSeq:     100 + uint32(i), SenderTimestamp: t1,
							SenderErrorEstimate: errest.New(true, false, 10, 210), SenderTTL: uint8(ttl.want),
						}
						var got wire.AuthReflectorPacket
						if sc == nil {
							var p wire.ReflectorPacket
							if err := p.Decode(out[0].b); err != nil {
								t.Fatal(err)
							}
							got = wire.AuthReflectorPacket{
								Seq: p.Seq, Timestamp: p.Timestamp, ErrorEstimate: p.ErrorEstimate, ReceiveTimestamp: p.ReceiveTimestamp,
								SenderSeq: p.SenderSeq, SenderTimestamp: p.SenderTimestamp, SenderErrorEstimate: p.SenderErrorEstimate, SenderTTL: p.SenderTTL,
							}
						} else if err := errors.Join(sc.OpenReflector(out[0].b), got.Decode(out[0].b)); err != nil {
							t.Fatal(err)
						}
						got.HMAC, got.Padding = want.HMAC, nil // not looked at here
						if !reflect.DeepEqual(got, want) {
							t.Errorf("reply %+v\nwant  %+v", got, want)
						}
					}
				}
			})
		})
	}
}

// TestFullOthersPacketsNotOpened: a packet that is not from the sender is
// dropped as such before its HMAC is looked at, which is the expensive part
// (SPEC §6.4 steps 2 and 3).
func TestFullOthersPacketsNotOpened(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newFull(t, reflector.FullConfig{})
		spec, sc := authSession(t, wire.SecurityEncrypted, 7)
		s, c := h.open(spec)
		send(c, authPacket(sc, 1, 0), fullSender) // before Start-Sessions
		s.Start(time.Now())
		other := netip.MustParseAddrPort("203.0.113.9:50000")
		for _, b := range [][]byte{make([]byte, 100), authPacket(sc, 1, 0), nil} {
			if out := send(c, b, other); len(out) != 0 {
				t.Errorf("reflected %d octets from %v", len(b), other)
			}
		}
		if d := h.full.Counters().Dropped; d[reflector.DropNotStarted] != 1 || d[reflector.DropUnknownSession] != 3 || d[reflector.DropAuth]+d[reflector.DropMalformed] != 0 {
			t.Errorf("dropped = %v, want 1 not_started and 3 unknown_session", d)
		}
	})
}

// TestFullClockSetBack: receive times are wall-clock times. When the clock is
// set back during a session, to before its start, the session goes on, and the
// time of its last packet, from which the server measures REFWAIT, is not that
// of the packet but what the monotonic clock says.
func TestFullClockSetBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newFull(t, reflector.FullConfig{})
		s, c := h.open(server.SessionSpec{})
		arrive := func(at time.Time) int {
			c.in <- rxPacket{b: senderPacket(1, 41), from: fullSender, meta: tstamp.RxMeta{At: at.Round(0), TTL: 64, TOS: -1}}
			synctest.Wait()
			return len(c.sent())
		}
		s.Start(time.Now())
		if arrive(time.Now().Add(-time.Second)) != 0 {
			t.Error("a packet from before the start was reflected")
		}
		if arrive(time.Now()) != 1 {
			t.Fatal("the first packet was dropped")
		}
		time.Sleep(time.Minute)
		if arrive(time.Now().Add(-time.Hour)) != 1 {
			t.Error("a packet after the clock was set back was dropped")
		}
		if ago := time.Since(s.Stats().LastReceived); ago != 0 {
			t.Errorf("the last packet came %v ago, want now", ago)
		}
	})
}

// TestFullAuthenticatedVerifyNone checks that a forged packet cannot fix the
// source a VerifyNone session follows.
func TestFullAuthenticatedVerifyNone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newFull(t, reflector.FullConfig{VerifySender: reflector.VerifyNone})
		spec, sc := authSession(t, wire.SecurityEncrypted, 7)
		_, forger := authSession(t, wire.SecurityEncrypted, 8)
		s, c := h.open(spec)
		s.Start(time.Now())
		attacker := netip.MustParseAddrPort("203.0.113.9:4000")
		if out := send(c, authPacket(forger, 0, 0), attacker); len(out) != 0 {
			t.Fatal("forged packet reflected")
		}
		if out := send(c, authPacket(sc, 0, 0), fullSender); len(out) != 1 {
			t.Error("the real sender was locked out by a forged packet")
		}
	})
}

func TestFullAuthenticatedOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newFull(t, reflector.FullConfig{MaxPacketSize: 9000})
		spec, _ := authSession(t, wire.SecurityAuthenticated, 1)
		spec.Local, spec.Sender = fullLocal, fullSender
		spec.PaddingLength = 8953 // 48 + 8953 = 9001 octets
		if _, err := h.full.Open(spec); !errors.Is(err, server.ErrUnsupportedRequest) {
			t.Errorf("padding 8953: err = %v", err)
		}
		spec.PaddingLength = 8952
		h.open(spec)
		// A mixed-mode session sends unauthenticated test packets.
		mixed := server.SessionSpec{Security: wire.SecurityMixed}
		s, c := h.open(mixed)
		s.Start(time.Now())
		if out := send(c, senderPacket(1, 41), fullSender); len(out) != 1 || len(out[0].b) != 41 {
			t.Errorf("mixed session: %d replies", len(out))
		}
	})
}

// TestFullSymmetricalSize reflects under RFC 6038 Symmetrical Size: the
// padding stays in place and the reply is as long as the request, the
// reflected octets first (Reflect Octets).
func TestFullSymmetricalSize(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newFull(t, reflector.FullConfig{})
		layout := wire.PaddingLayout{SymmetricalSize: true, ReflectLength: 4}
		s, c := h.open(server.SessionSpec{Layout: layout, PaddingLength: 8})
		s.Start(time.Now())
		in := senderPacket(3, 41+8)
		clear(in[14:41]) // the MBZ octets
		copy(in[41:], []byte{0xbe, 0xef, 1, 2, 5, 6, 7, 8})
		out := send(c, in, fullSender)
		if len(out) != 1 || len(out[0].b) != 49 || !bytes.Equal(out[0].b[41:], in[41:]) {
			t.Fatalf("replies %d: %+v", len(out), out)
		}
		// A packet shorter than the symmetrical header is malformed.
		if out := send(c, senderPacket(4, 40), fullSender); len(out) != 0 {
			t.Error("reflected a 40-octet packet")
		}
	})
}

// TestFullSymmetricalSizeAuthenticated does the same with the 64 MBZ
// octets and 112-octet reply header of the authenticated modes (EID 5549).
func TestFullSymmetricalSizeAuthenticated(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newFull(t, reflector.FullConfig{})
		spec, sc := authSession(t, wire.SecurityEncrypted, 7)
		spec.Layout = wire.PaddingLayout{SymmetricalSize: true}
		spec.PaddingLength = 8
		s, c := h.open(spec)
		s.Start(time.Now())
		in := authPacket(sc, 1, 64+8) // 48-octet header, 64 MBZ, 8 octets of padding
		out := send(c, in, fullSender)
		if len(out) != 1 || len(out[0].b) != 120 || !bytes.Equal(out[0].b[112:], in[112:]) {
			t.Fatalf("reply %d octets", len(out[0].b))
		}
		if err := sc.OpenReflector(out[0].b); err != nil {
			t.Error(err)
		}
		spec.PaddingLength = 9000 - 112 + 1
		if _, err := h.full.Open(spec); !errors.Is(err, server.ErrUnsupportedRequest) {
			t.Errorf("padding past max_packet_size with the symmetrical header: %v", err)
		}
	})
}

// TestFullRepliesTooLarge: with DontFragment, a reply that the kernel refuses for
// its size is dropped with a reason of its own and logged at most once a
// minute, and the reflector goes on.
func TestFullRepliesTooLarge(t *testing.T) {
	for _, dontFragment := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			var logs bytes.Buffer
			h := newFullDeps(t, reflector.FullConfig{DontFragment: dontFragment}, reflector.Deps{Logger: slog.New(slog.NewTextHandler(&logs, nil))})
			s, c := h.open(server.SessionSpec{Timeout: time.Hour})
			s.Start(time.Now())
			repliesTooLarge(t, dontFragment, 3, c, &logs, h.full.Counters, func(seq uint32) []txPacket {
				return send(c, senderPacket(seq, 1473), fullSender)
			})
		})
	}
}
