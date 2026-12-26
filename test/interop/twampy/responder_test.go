//go:build interop

package twampy_test

import (
	"bytes"
	"net/netip"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
)

// reflectorHeaderLen is the RFC 5357 §4.2.1 Session-Reflector header, the
// least a reply may have (CMP-12).
//
//declscope:shared // twampy's reports are checked against it as well
const reflectorHeaderLen = 41

// responderHeaderLen is what twampy responder makes of the header: it stops
// after the Sender Error Estimate, without the MBZ octets and the Sender TTL.
// --padding, 0 by default, adds zeros.
const responderHeaderLen = 38

// defaultTOS is the TOS octet of twampy's packets without --tos.
//
//declscope:shared // both directions see it
const defaultTOS = 0x88

// senderConfig is a run of count packets from the fixed port to addr.
func senderConfig(addr netip.AddrPort, count uint32) sender.Config {
	cfg := sender.DefaultConfig(addr)
	cfg.Source = netip.AddrPortFrom(addr.Addr(), senderPort)
	cfg.Count = count
	cfg.Interval = 10 * time.Millisecond
	cfg.Timeout = time.Second
	return cfg
}

// measure runs gotwamp's Session-Sender with cfg on a tapped socket. It
// returns the summary and the accepted replies along with the tap.
func measure(t *testing.T, cfg sender.Config, lose func(datagram) bool) (sender.Summary, []sender.PacketResult, *tap) {
	t.Helper()
	network := "udp4"
	if cfg.Target.Addr().Is6() {
		network = "udp6"
	}
	conn, err := listenTap(network, cfg.Source, tstamp.Options{TTL: cfg.TTL, TOS: cfg.DSCP << 2})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.lose = lose
	var results []sender.PacketResult
	s, err := sender.New(cfg, sender.WithConn(conn), sender.WithHooks(sender.Hooks{
		Packet: func(r sender.PacketResult) { results = append(results, r) },
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	sum, err := s.Run(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if lose == nil { // the tap records a lost packet like any other
		conn.save(t, "twampy responder")
	}
	return sum, results, conn
}

// checkResponderReply checks the octets of one reply of twampy responder
// against its request.
func checkResponderReply(t *testing.T, req, rep datagram) {
	t.Helper()
	q, p := req.data, rep.data
	if len(p) < responderHeaderLen {
		t.Fatalf("reply of %d octets", len(p))
	}
	for _, f := range []struct {
		name      string
		got, want []byte
	}{
		// Its own count, which starts again with each Sender Sequence Number 0.
		{"Sequence Number", p[0:4], q[0:4]},
		// S = 0, Scale 0, Multiplier 1, whatever the state of its clock.
		{"Error Estimate", p[12:14], []byte{0, 1}},
		{"MBZ at 14", p[14:16], []byte{0, 0}},
		// It takes the time once.
		{"Receive Timestamp", p[16:24], p[4:12]},
		{"Sender Sequence Number, Timestamp and Error Estimate", p[24:38], q[0:14]},
		// Where RFC 5357 has two MBZ octets, the Sender TTL and the padding.
		{"padding", p[38:], make([]byte, len(p)-responderHeaderLen)},
	} {
		if !bytes.Equal(f.got, f.want) {
			t.Errorf("%s = % x, want % x", f.name, f.got, f.want)
		}
	}
}

// I-14: gotwamp Light sender → twampy responder with enough --padding for the
// 41 octets of a reply. The length of its replies does not depend on that of
// the request, and gotwamp accepts both the shorter and the longer (CMP-12).
func TestGotwampToResponder(t *testing.T) {
	const count = 100
	cases := []struct {
		name          string
		args          []string
		padding, dscp int
		fill          sender.PaddingFill
		// What the replies must have.
		length, tos int
	}{
		{name: "responder padding 3", args: []string{"--padding", "3"}, padding: 27, length: 41, tos: defaultTOS},
		{name: "responder padding 3, padding 0", args: []string{"--padding", "3"}, padding: 0, length: 41, tos: defaultTOS},
		{name: "responder padding 3, padding 1000", args: []string{"--padding", "3"}, padding: 1000, fill: sender.PaddingRandom, length: 41, tos: defaultTOS},
		{name: "responder padding 1000", args: []string{"--padding", "1000"}, padding: 27, length: 1038, tos: defaultTOS},
		// The replies carry the TOS octet of the responder, not the one received.
		{name: "dscp ef, responder tos 40", args: []string{"--padding", "3", "--tos", "40"}, padding: 27, dscp: 46, length: 41, tos: 40},
	}
	eachFamily(t, func(t *testing.T, f family) {
		t.Log(peerVersion(t))
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				addr, stop := startResponder(t, f, c.args...)
				cfg := senderConfig(addr, count)
				cfg.Padding, cfg.PaddingFill, cfg.DSCP = c.padding, c.fill, c.dscp
				sum, results, conn := measure(t, cfg, nil)
				checkMeasured(t, sum, count)
				if sum.ReflectorSynced || sum.OWDValid {
					t.Errorf("reflector synced %v, one-way delays valid %v, but twampy sends S = 0", sum.ReflectorSynced, sum.OWDValid)
				}
				requests, replies := conn.capture()
				for _, p := range matchReplies(t, requests, replies, count) {
					checkResponderReply(t, p[0], p[1])
					if len(p[1].data) != c.length || p[1].ttl != 64 || p[1].tos != c.tos {
						t.Fatalf("reply of %d octets with TTL %d TOS %d, want %d, 64 and %d", len(p[1].data), p[1].ttl, p[1].tos, c.length, c.tos)
					}
				}
				for i, r := range results {
					// The octet at 40 is padding to twampy, so there is no
					// Sender TTL.
					if int(r.Record.ReflectorSeq) != i || r.Record.SenderTTL != 0 || r.Record.ReplyTTL != 64 {
						t.Fatalf("reply %d: gotwamp read %+v", i, r.Record)
					}
				}
				checkResponderRead(t, stop(), requests)
				t.Logf("rtt min/median/max %v/%v/%v", sum.RTT.Min, sum.RTT.Median, sum.RTT.Max)
			})
		}
	})
}

// checkMeasured checks a run in which every packet was answered and every
// reply used.
func checkMeasured(t *testing.T, sum sender.Summary, count uint64) {
	t.Helper()
	if sum.Sent != count || sum.Received != count || sum.DupForward+sum.DupReverse+sum.Reordered != 0 || sum.Malformed+sum.ForeignSource+sum.Stray+sum.Late != 0 {
		t.Errorf("sent %d received %d lost %d dup %d/%d reordered %d malformed %d foreign %d stray %d late %d",
			sum.Sent, sum.Received, sum.Lost, sum.DupForward, sum.DupReverse, sum.Reordered, sum.Malformed, sum.ForeignSource, sum.Stray, sum.Late)
	}
	if sum.RTT.Median <= 0 || sum.RTT.Median > 20*time.Millisecond || sum.ReflectorDelay.Max != 0 {
		t.Errorf("rtt %+v reflector delay %+v", sum.RTT, sum.ReflectorDelay)
	}
}

// checkResponderRead checks that the log of twampy responder has the packets
// gotwamp sent, octet by octet.
func checkResponderRead(t *testing.T, log string, requests []datagram) {
	t.Helper()
	_, received, err := packets(log)
	if err != nil {
		t.Fatal(err)
	}
	received = slices.DeleteFunc(received, func(b []byte) bool { return len(b) == 14+probePadding })
	if !slices.EqualFunc(received, requests, func(b []byte, d datagram) bool { return bytes.Equal(b, d.data) }) {
		t.Errorf("twampy logged %d packets, not the %d sent", len(received), len(requests))
	}
}

// I-14 with twampy's defaults fails for a defect of the peer (its issue #17):
// a reply has 38 octets, and gotwamp discards what is below 41 as malformed
// (CMP-12, which has no setting). The padding of the requests does not change
// it, but --padding 3 on the responder does. This test records the failure. It
// fails once the peer sends a whole header: then the defaults move to
// TestGotwampToResponder.
func TestResponderShortReplies(t *testing.T) {
	const count = 10
	eachFamily(t, func(t *testing.T, f family) {
		for _, padding := range []int{0, 2} { // of the responder; 0 is its default
			t.Run("responder padding "+strconv.Itoa(padding), func(t *testing.T) {
				var args []string
				if padding > 0 {
					args = []string{"--padding", strconv.Itoa(padding)}
				}
				addr, _ := startResponder(t, f, args...)
				for _, c := range []int{sender.DefaultPadding, 0, 1000} {
					t.Run("padding "+strconv.Itoa(c), func(t *testing.T) {
						cfg := senderConfig(addr, count)
						cfg.Padding = c
						sum, results, conn := measure(t, cfg, nil)
						if sum.Received != 0 || sum.Lost != count || sum.Malformed != count || len(results) != 0 ||
							sum.AuthFailed+sum.Late+sum.Stray+sum.ForeignSource != 0 {
							t.Errorf("received %d lost %d malformed %d, want every reply malformed", sum.Received, sum.Lost, sum.Malformed)
						}
						requests, replies := conn.capture()
						for _, p := range matchReplies(t, requests, replies, count) {
							checkResponderReply(t, p[0], p[1])
							if len(p[1].data) != responderHeaderLen+padding {
								t.Fatalf("reply of %d octets, want %d", len(p[1].data), responderHeaderLen+padding)
							}
						}
					})
				}
			})
		}
	})
}

// With --padding -1 twampy responder picks the padding of each reply from a mix
// of 8, 534 and 1458 octets over IPv4 and 0, 514 and 1438 over IPv6. gotwamp
// uses the replies that have 41 octets, which over IPv6 are the lesser part.
func TestResponderMixedPadding(t *testing.T) {
	const count = 100
	eachFamily(t, func(t *testing.T, f family) {
		addr, _ := startResponder(t, f, "--padding", "-1")
		sum, _, conn := measure(t, senderConfig(addr, count), nil)
		requests, replies := conn.capture()
		var usable uint64
		lengths := map[int]int{}
		for _, p := range matchReplies(t, requests, replies, count) {
			checkResponderReply(t, p[0], p[1])
			lengths[len(p[1].data)]++
			if len(p[1].data) >= reflectorHeaderLen {
				usable++
			}
		}
		t.Logf("replies by length: %v", lengths)
		if len(lengths) < 2 {
			t.Errorf("replies of one length only: %v", lengths)
		}
		if f.loopback.Is4() && usable != count {
			t.Errorf("%d of %d replies have a whole header", usable, count)
		}
		if sum.Received != usable || sum.Malformed != count-usable || sum.Lost != count-usable {
			t.Errorf("received %d lost %d malformed %d, want %d replies used", sum.Received, sum.Lost, sum.Malformed, usable)
		}
	})
}

// twampy responder numbers its replies itself, and its numbers say that two of
// the lost packets never reached it. gotwamp still gives no split of the loss:
// a Light run cannot know the number the reflector started with (SPEC §7.2).
func TestResponderLossHasNoDirection(t *testing.T) {
	const count = 20
	eachFamily(t, func(t *testing.T, f family) {
		addr, _ := startResponder(t, f, "--padding", "3")
		sum, results, _ := measure(t, senderConfig(addr, count), loseSome(false))
		if sum.Received != count-3 || sum.Lost != 3 || sum.LossSplitValid || sum.LostForward+sum.LostReverse != 0 {
			t.Errorf("received %d lost %d, split valid %v forward %d reverse %d",
				sum.Received, sum.Lost, sum.LossSplitValid, sum.LostForward, sum.LostReverse)
		}
		if last := results[len(results)-1].Record; last.SenderSeq != count-1 || last.ReflectorSeq != count-3 {
			t.Errorf("the last reply is number %d to packet %d", last.ReflectorSeq, last.SenderSeq)
		}
	})
}
