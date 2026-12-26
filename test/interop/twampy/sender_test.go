//go:build interop

package twampy_test

import (
	"net/netip"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/reflector"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
)

// startReflector runs gotwampd's Light reflector with cfg on a tapped socket
// at f's loopback address until the test ends. lose, when set, picks the
// packets that are lost before or after it.
func startReflector(t *testing.T, f family, cfg reflector.Config, lose func(datagram) bool) (*reflector.Light, *tap) {
	t.Helper()
	cfg.Listeners = []netip.AddrPort{f.at(reflectorPort)}
	var conn *tap
	l, err := reflector.ListenLight(cfg, reflector.Deps{
		Listen: func(network string, local netip.AddrPort, opts tstamp.Options) (tstamp.Conn, error) {
			var err error
			conn, err = listenTap(network, local, opts)
			if err == nil {
				conn.lose = lose
			}
			return conn, err
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- l.Serve(t.Context()) }()
	t.Cleanup(func() {
		_ = l.Close()
		if err := <-done; err != nil {
			t.Errorf("Serve: %v", err)
		}
		if lose == nil {
			conn.save(t, "twampy sender")
		}
	})
	return l, conn
}

// checkReflected checks that l received count packets and answered each of
// them. It counts a reply after sending it, so twampy may have it first.
func checkReflected(t *testing.T, l *reflector.Light, count uint64) {
	t.Helper()
	n := l.Status().Counters
	for deadline := time.Now().Add(2 * time.Second); n.Reflected < count && time.Now().Before(deadline); n = l.Status().Counters {
		time.Sleep(10 * time.Millisecond)
	}
	if n.Received != count || n.Reflected != count {
		t.Errorf("gotwampd counted %+v, want %d packets answered", n, count)
	}
}

// I-14: twampy sender → gotwampd Light reflector.
func TestSenderToGotwampd(t *testing.T) {
	const count = 100
	eachFamily(t, func(t *testing.T, f family) {
		t.Log(peerVersion(t))
		for _, c := range []struct {
			name string
			args []string
			cfg  reflector.Config
			tos  int // of the packets that arrive
		}{
			// 14 octets with DSCP AF41, answered by 41.
			{name: "defaults", tos: defaultTOS},
			{name: "padding 27", args: []string{"--padding", "27"}, tos: defaultTOS},
			{name: "padding 1000", args: []string{"--padding", "1000"}, tos: defaultTOS},
			// A random mix of 8, 534 and 1458 octets, over IPv6 of 0, 514
			// and 1438.
			{name: "mixed padding", args: []string{"--padding", "-1"}, tos: defaultTOS},
			{name: "tos 184", args: []string{"--tos", "184"}, tos: 184},
			// A defect of the peer: it takes the DSCP for the TOS octet, so
			// the packets carry DSCP 11 and ECT(0) instead of EF.
			{name: "dscp ef", args: []string{"--dscp", "ef"}, tos: 46},
			{name: "copy_sender", cfg: reflector.Config{Sequence: reflector.SequenceCopySender}, tos: defaultTOS},
		} {
			t.Run(c.name, func(t *testing.T) {
				l, conn := startReflector(t, f, c.cfg, nil)
				args := append([]string{"sender", "-i", "10"}, c.args...)
				r := runPeer(t, append(args, l.Addrs()[0].String(), f.at(twampyPort).String())...)
				r.checkMeasured(t, count, 0)
				checkReflected(t, l, count)
				_, requests := conn.capture()
				for i, q := range requests {
					if q.ttl != 64 || q.tos != c.tos {
						t.Fatalf("request %d arrived with TTL %d, TOS %d, want 64 and %d", i, q.ttl, q.tos, c.tos)
					}
				}
				// Loopback has no hop, and twampy sends with 64, not with the
				// 255 a reflector reports that cannot read the TTL.
				for i, p := range r.received {
					if p[40] != 64 {
						t.Fatalf("reply %d has the Sender TTL %d, want 64", i, p[40])
					}
				}
			})
		}
	})
}

// twampy tells on which way packets were lost by gotwampd's Sequence Number.
// With sequence: copy_sender (CMP-10) it takes them all for lost on the way
// back.
func TestSenderLossDirection(t *testing.T) {
	eachFamily(t, func(t *testing.T, f family) {
		run := func(t *testing.T, sequence reflector.Sequence) report {
			l, _ := startReflector(t, f, reflector.Config{Sequence: sequence}, loseSome(true))
			return runPeer(t, "sender", "-i", "10", "-c", "20", l.Addrs()[0].String(), f.at(twampyPort).String())
		}
		t.Run("per_flow", func(t *testing.T) { run(t, reflector.SequencePerFlow).checkLossSplit(t) })
		t.Run("copy_sender", func(t *testing.T) {
			r := run(t, reflector.SequenceCopySender)
			if want := (lossTable{inbound: 15, roundtrip: 15}); r.loss != want || len(r.replies) != 17 {
				t.Errorf("twampy got %d replies and reports the loss %+v, want 17 and %+v", len(r.replies), r.loss, want)
			}
			for i, reply := range r.replies {
				if reply.reflectorSeq != reply.senderSeq {
					t.Fatalf("reply %d: rseq %d, sseq %d", i, reply.reflectorSeq, reply.senderSeq)
				}
			}
		})
	})
}

// twampy sends from port 20000 unless told otherwise, so its second run within
// flow_timeout continues the flow of the first at gotwampd (sequence:
// per_flow). It expects numbers from 0 and reports a loss of -100% on the way
// out and 100% on the way back. The loss of the round trip is right.
// sequence: copy_sender gives twampy what it expects (CMP-10).
func TestSenderSamePort(t *testing.T) {
	const count = 10
	eachFamily(t, func(t *testing.T, f family) {
		for _, c := range []struct {
			name     string
			sequence reflector.Sequence
			second   int // gotwampd's number in the first reply of the second run
		}{
			{"per_flow", reflector.SequencePerFlow, count},
			{"copy_sender", reflector.SequenceCopySender, 0},
		} {
			t.Run(c.name, func(t *testing.T) {
				l, _ := startReflector(t, f, reflector.Config{Sequence: c.sequence}, nil)
				for _, first := range []int{0, c.second} {
					r := runPeer(t, "sender", "-i", "10", "-c", "10", l.Addrs()[0].String(), f.at(twampyPort).String())
					r.checkMeasured(t, count, first)
				}
				checkReflected(t, l, 2*count)
			})
		}
	})
}
