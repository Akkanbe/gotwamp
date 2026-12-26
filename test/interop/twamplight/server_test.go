//go:build interop

package twamplight_test

import (
	"bytes"
	"net/netip"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/stats"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
)

// reflectorHeaderLen is the RFC 5357 §4.2.1 Session-Reflector header, the
// least a reply may have. The peer's own header has one octet more.
const reflectorHeaderLen = 41

// senderConfig is a run of count packets from the fixed port to server.
func senderConfig(server netip.AddrPort, count uint32) sender.Config {
	cfg := sender.DefaultConfig(server)
	cfg.Source = netip.AddrPortFrom(server.Addr(), senderPort)
	cfg.Count = count
	cfg.Interval = 10 * time.Millisecond
	cfg.Timeout = time.Second
	return cfg
}

// measure runs gotwamp's Session-Sender with cfg on a tapped socket that marks
// the packets with tos, which stands for the DSCP the network delivers them
// with. It returns the summary and the accepted replies along with the tap.
func measure(t *testing.T, cfg sender.Config, tos int, lose func(datagram) bool) (sender.Summary, []sender.PacketResult, *tap) {
	t.Helper()
	network := "udp4"
	if cfg.Target.Addr().Is6() {
		network = "udp6"
	}
	conn, err := listenTap(network, cfg.Source, tstamp.Options{TTL: cfg.TTL, TOS: tos})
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
		conn.save(t, "twamp-light-server")
	}
	return sum, results, conn
}

// checkMeasured checks a run in which the peer answered every packet.
func checkMeasured(t *testing.T, sum sender.Summary) {
	t.Helper()
	if sum.Received != sum.Sent || sum.Lost+sum.DupForward+sum.DupReverse+sum.Reordered != 0 || sum.Malformed+sum.ForeignSource+sum.Stray+sum.Late != 0 {
		t.Errorf("sent %d received %d lost %d dup %d/%d reordered %d malformed %d foreign %d stray %d late %d",
			sum.Sent, sum.Received, sum.Lost, sum.DupForward, sum.DupReverse, sum.Reordered, sum.Malformed, sum.ForeignSource, sum.Stray, sum.Late)
	}
	if sum.RTT.Median <= 0 || sum.RTT.Median > 20*time.Millisecond || sum.ReflectorDelay.Min < 0 {
		t.Errorf("rtt %+v reflector delay %+v", sum.RTT, sum.ReflectorDelay)
	}
	if sum.ForwardHops.Max != 0 || sum.ReverseHops.Max != 0 {
		t.Errorf("hops forward %+v reverse %+v on loopback", sum.ForwardHops, sum.ReverseHops)
	}
}

// checkServerReply checks the octets of one reply of twamp-light-server
// against its request, sent with ttl and tos. The offsets are those of RFC
// 5357 §4.2.1; at 41, where the padding starts there, the peer puts the TOS
// octet it received (sender_tos in its packets.h).
func checkServerReply(t *testing.T, req, rep datagram, ttl, tos int) {
	t.Helper()
	q, p := req.data, rep.data
	if len(p) != len(q) || len(p) < reflectorHeaderLen {
		t.Fatalf("reply of %d octets to a request of %d", len(p), len(q))
	}
	for _, f := range []struct {
		name      string
		got, want []byte
	}{
		// The reflector sequence policy: it copies the sender's number.
		{"Sequence Number", p[0:4], q[0:4]},
		// S = 1, Scale 0, Multiplier 1, whatever the state of its clock.
		{"Error Estimate", p[12:14], []byte{0x80, 0x01}},
		{"MBZ at 14", p[14:16], []byte{0, 0}},
		{"Sender Sequence Number", p[24:28], q[0:4]},
		{"Sender Timestamp", p[28:36], q[4:12]},
		{"Sender Error Estimate", p[36:38], q[12:14]},
		{"MBZ at 38", p[38:40], []byte{0, 0}},
		{"Sender TTL", p[40:41], []byte{byte(ttl)}},
	} {
		if !bytes.Equal(f.got, f.want) {
			t.Errorf("%s = % x, want % x", f.name, f.got, f.want)
		}
	}
	if rest := p[reflectorHeaderLen:]; len(rest) > 0 {
		if rest[0] != byte(tos) {
			t.Errorf("octet 41 = %#02x, want the received TOS %#02x", rest[0], tos)
		}
		// The RFC's SHOULD is to send back the padding of the request.
		if n := len(rest) - 1; !bytes.Equal(rest[1:], make([]byte, n)) {
			t.Errorf("the padding of the reply is not zero: % x", rest[1:])
		}
	}
}

// I-16: gotwamp Light sender → twamp-light-server.
func TestGotwampToServer(t *testing.T) {
	const count = 100
	cases := []struct {
		name               string
		padding, dscp, ttl int
		fill               sender.PaddingFill
		serverArgs         []string
		replyTOS           int
	}{
		{name: "padding 27", padding: 27, ttl: 255},
		{name: "padding 1400", padding: 1400, ttl: 255},
		{name: "largest, padding 1458", padding: 1458, ttl: 255},
		// TTL 64 tells a TTL that is read from the 255 of a reflector that
		// cannot read it; random padding tells copied padding from zeros.
		{name: "dscp ef, ttl 64, random padding", padding: 64, dscp: 46, ttl: 64, fill: sender.PaddingRandom},
		{name: "server tos", padding: 27, dscp: 46, ttl: 255, serverArgs: []string{"-T", "40"}, replyTOS: 40},
	}
	eachFamily(t, func(t *testing.T, f family) {
		t.Log(peerVersion(t))
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				cfg := senderConfig(startServer(t, f, c.serverArgs...), count)
				cfg.Padding, cfg.PaddingFill, cfg.DSCP, cfg.TTL = c.padding, c.fill, c.dscp, c.ttl
				cfg.StatelessReflector = true
				tos := c.dscp << 2
				sum, results, conn := measure(t, cfg, tos, nil)
				checkMeasured(t, sum)
				if !sum.ReflectorSynced {
					t.Error("the peer's Error Estimate has S clear")
				}
				requests, replies := conn.capture()
				for _, p := range matchReplies(t, requests, replies, count) {
					if n := len(p[0].data); n != 14+c.padding {
						t.Fatalf("request of %d octets with padding %d", n, c.padding)
					}
					checkServerReply(t, p[0], p[1], c.ttl, tos)
					// The peer does not copy the DSCP to its replies: they
					// carry its own -T, 0 by default, and TTL 255.
					if p[1].ttl != 255 || p[1].tos != c.replyTOS {
						t.Errorf("reply with TTL %d TOS %d, want 255 and %d", p[1].ttl, p[1].tos, c.replyTOS)
					}
				}
				for _, r := range results {
					if r.Record.ReflectorSeq != r.Record.SenderSeq || int(r.Record.SenderTTL) != c.ttl {
						t.Fatalf("gotwamp read %+v", r.Record)
					}
				}
				t.Logf("rtt min/median/max %v/%v/%v", sum.RTT.Min, sum.RTT.Median, sum.RTT.Max)
			})
		}
	})
}

// I-16, padding 0, fails for a defect of the peer: twamp-light-server cuts its
// reply to the length of the request even below the 41 octets RFC 5357 §4.2.1
// needs, and gotwamp discards what is left as malformed (CMP-12). This test
// records the failure. It fails once the peer answers such requests in full:
// then padding 0 moves to TestGotwampToServer.
func TestServerCutsShortReplies(t *testing.T) {
	const count = 10
	eachFamily(t, func(t *testing.T, f family) {
		cfg := senderConfig(startServer(t, f), count)
		for _, c := range []struct {
			name    string
			padding int
		}{
			{"padding 0", 0},
			{"padding 26", 26},
		} {
			t.Run(c.name, func(t *testing.T) {
				cfg.Padding = c.padding
				sum, results, conn := measure(t, cfg, 0, nil)
				if sum.Received != 0 || sum.Lost != count || sum.Malformed != count || len(results) != 0 {
					t.Errorf("received %d lost %d malformed %d, want every reply malformed", sum.Received, sum.Lost, sum.Malformed)
				}
				requests, replies := conn.capture()
				if len(requests) != count || len(replies) != count {
					t.Fatalf("captured %d requests and %d replies", len(requests), len(replies))
				}
				for i, rep := range replies {
					if len(rep.data) != 14+c.padding {
						t.Fatalf("reply %d has %d octets, the request %d", i, len(rep.data), 14+c.padding)
					}
				}
				t.Logf("reply to padding %d: % x", c.padding, replies[0].data)
			})
		}
	})
}

// The octet twamp-light-server puts at offset 41 is where RFC 7750 has
// S-DSCP-ECN, so gotwamp's dscp_ecn_monitoring reads from it the DSCP with
// which the packets arrived. The peer does not claim RFC 7750: its header has
// 42 octets instead of 44, which shows below a padding of 30.
func TestServerSenderTOS(t *testing.T) {
	const count = 20
	const ef, af11 = 46 << 2, 10 << 2
	const ce = 3
	eachFamily(t, func(t *testing.T, f family) {
		cfg := senderConfig(startServer(t, f), count)
		cfg.DSCPECNMonitoring = true
		cfg.DSCP = ef >> 2
		for _, c := range []struct {
			name    string
			padding int
			tos     int // the DSCP and ECN the packets reach the peer with
		}{
			{"padding 30", 30, ef},
			{"padding 1400", 1400, ef},
			// The network changed the DSCP: the octet is the one received,
			// not one the peer took from elsewhere.
			{"remarked to af11", 30, af11},
			{"remarked to 0", 30, 0},
			{"congestion experienced", 30, ef | ce},
		} {
			t.Run(c.name, func(t *testing.T) {
				cfg.Padding = c.padding
				sum, results, conn := measure(t, cfg, c.tos, nil)
				checkMeasured(t, sum)
				want := stats.DSCPReflected{Count: count, Mode: uint8(c.tos >> 2)}
				if c.tos>>2 != cfg.DSCP {
					want.Remarked = count
				}
				if c.tos&3 == ce {
					want.CE = count
				}
				if sum.DSCPReflected != want {
					t.Errorf("dscp reflected %+v, want %+v", sum.DSCPReflected, want)
				}
				for _, r := range results {
					if !r.Record.HasDSCPECN || int(r.Record.DSCPECN) != c.tos {
						t.Fatalf("gotwamp read %+v", r.Record)
					}
				}
				requests, replies := conn.capture()
				pairs := matchReplies(t, requests, replies, count)
				for _, p := range pairs {
					checkServerReply(t, p[0], p[1], cfg.TTL, c.tos)
				}
				t.Logf("octets 38 to 43 of a reply: % x", pairs[0][1].data[38:44])
			})
		}
		// RFC 7750 §2.2.1 needs 44 octets, so the default padding of 27 and
		// anything up to 29 loses every reply.
		for _, padding := range []int{27, 29} {
			cfg.Padding = padding
			sum, _, conn := measure(t, cfg, ef, nil)
			if _, replies := conn.capture(); len(replies) != count || len(replies[0].data) != 14+padding {
				t.Fatalf("padding %d: %d replies captured", padding, len(replies))
			}
			if sum.Received != 0 || sum.Malformed != count {
				t.Errorf("padding %d: received %d malformed %d, want every reply malformed", padding, sum.Received, sum.Malformed)
			}
		}
	})
}

// twamp-light-server copies the Sender Sequence Number, so its replies do not
// tell on which way a packet was lost: gotwamp must not claim to know, either
// told so (reflector_sequence: copy_sender) or by default.
func TestServerLossHasNoDirection(t *testing.T) {
	const count = 20
	eachFamily(t, func(t *testing.T, f family) {
		cfg := senderConfig(startServer(t, f), count)
		for name, stateless := range map[string]bool{"stateful": false, "copy_sender": true} {
			t.Run(name, func(t *testing.T) {
				cfg.StatelessReflector = stateless
				sum, _, _ := measure(t, cfg, 0, func(d datagram) bool {
					seq := d.senderSeq(0)
					return seq == 3 || seq == 7
				})
				if sum.Received != count-2 || sum.Lost != 2 || sum.LossSplitValid || sum.LostForward+sum.LostReverse != 0 {
					t.Errorf("received %d lost %d, split valid %v forward %d reverse %d",
						sum.Received, sum.Lost, sum.LossSplitValid, sum.LostForward, sum.LostReverse)
				}
			})
		}
	})
}
