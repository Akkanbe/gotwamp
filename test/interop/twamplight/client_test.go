//go:build interop

package twamplight_test

import (
	"bytes"
	"net/netip"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/reflector"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
)

// startReflector runs gotwampd's Light reflector with cfg on a tapped socket
// at f's loopback address until the test ends.
func startReflector(t *testing.T, f family, cfg reflector.Config) (*reflector.Light, *tap) {
	t.Helper()
	cfg.Listeners = []netip.AddrPort{netip.AddrPortFrom(f.loopback, reflectorPort)}
	var conn *tap
	l, err := reflector.ListenLight(cfg, reflector.Deps{
		Listen: func(network string, local netip.AddrPort, opts tstamp.Options) (tstamp.Conn, error) {
			var err error
			conn, err = listenTap(network, local, opts)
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
		conn.save(t, "twamp-light-client")
	})
	return l, conn
}

// checkReflected checks that l received count packets and answered each of
// them. It counts a reply after sending it, so the client may have it first.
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

// I-16: twamp-light-client → gotwampd Light reflector. The least payload the
// client sends is 42 octets, a padding of 28, so paddings 0 and 27 do not
// exist in this direction.
func TestClientToGotwampd(t *testing.T) {
	const count = 100
	const ef = 46 << 2
	cases := []struct {
		name    string
		cfg     reflector.Config
		payload int // 0: the client's default mix of 50 to 1400 octets
		tos     int
		// What the client must see in the replies.
		replyLen, octet41, replyTOS int
	}{
		{name: "payload 42", payload: 42, replyLen: 42},
		{name: "payload 1414", payload: 1414, replyLen: 1414},
		{name: "largest payload 1472", payload: 1472, replyLen: 1472},
		{name: "default payloads"},
		// dscp_policy copy, the default. Octet 41 is the first of the
		// client's zero padding, which gotwampd sends back: the client
		// prints it as FW_TOS 0.
		{name: "dscp ef", payload: 42, tos: ef, replyLen: 42, replyTOS: ef},
		{name: "dscp ef, fixed policy", cfg: reflector.Config{DSCPPolicy: reflector.DSCPFixed, DSCPFixed: 10}, payload: 42, tos: ef, replyLen: 42, replyTOS: 40},
		// With dscp_ecn_monitoring the client reads the TOS it looks for at
		// octet 41, from a reply 2 octets longer than its request.
		{name: "dscp ef, dscp_ecn_monitoring", cfg: reflector.Config{DSCPECNMonitoring: true}, payload: 42, tos: ef, replyLen: 44, octet41: ef, replyTOS: ef},
		{name: "copy_sender", cfg: reflector.Config{Sequence: reflector.SequenceCopySender}, payload: 42, replyLen: 42},
	}
	eachFamily(t, func(t *testing.T, f family) {
		t.Log(peerVersion(t))
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				l, conn := startReflector(t, f, c.cfg)
				args := []string{"-n", strconv.Itoa(count)}
				if c.payload != 0 {
					args = append(args, "-l", strconv.Itoa(c.payload))
				}
				if c.tos != 0 {
					args = append(args, "-T", strconv.Itoa(c.tos))
				}
				rows := runClient(t, l.Addrs()[0], args...)
				checkReflected(t, l, count)
				replies, requests := conn.capture()
				if len(rows) != count {
					t.Fatalf("the client printed %d replies of %d", len(rows), count)
				}

				index := func(i int) int { return i }
				value := func(v int) func(int) int { return func(int) int { return v } }
				checkColumn(t, rows, "Snd#", index)
				checkColumn(t, rows, "Rcv#", index)
				checkColumn(t, rows, "SndPort", value(clientPort))
				checkColumn(t, rows, "RscPort", value(reflectorPort))
				checkColumn(t, rows, "FW_TTL", value(255))
				checkColumn(t, rows, "SW_TTL", value(255))
				checkColumn(t, rows, "SndTOS", value(c.tos))
				checkColumn(t, rows, "FW_TOS", value(c.octet41))
				checkColumn(t, rows, "SW_TOS", value(c.replyTOS))
				rtts := make([]float64, 0, count)
				for _, row := range rows {
					ms, err := strconv.ParseFloat(row["RTT"], 64)
					if err != nil {
						t.Fatalf("RTT %q: %v", row["RTT"], err)
					}
					rtts = append(rtts, ms)
				}
				slices.Sort(rtts)
				if median := rtts[count/2]; median <= 0 || median > 20 {
					t.Errorf("median RTT %v ms", median)
				}

				pairs := matchReplies(t, requests, replies, count)
				for seq, p := range pairs {
					q, r := p[0].data, p[1].data
					// The request: RFC 5357 §4.1.2 with S = 1, Multiplier 1
					// and zero padding.
					if c.payload != 0 && len(q) != c.payload || p[0].ttl != 255 || p[0].tos != c.tos ||
						!bytes.Equal(q[12:14], []byte{0x80, 0x01}) || !bytes.Equal(q[14:], make([]byte, len(q)-14)) {
						t.Fatalf("request %d: %d octets, TTL %d, TOS %d: % x", seq, len(q), p[0].ttl, p[0].tos, q)
					}
					want := c.replyLen
					if want == 0 {
						want = len(q)
					}
					if len(r) != want || rows[seq]["PLEN"] != strconv.Itoa(want) {
						t.Fatalf("reply %d: %d octets, the client read %s, want %d", seq, len(r), rows[seq]["PLEN"], want)
					}
				}
				t.Logf("client: rtt min/median/max %.3f/%.3f/%.3f ms", rtts[0], rtts[count/2], rtts[count-1])
			})
		}
	})
}

// twamp-light-client's raw and clockcorrected formats, and the statistics
// made of them, take the Reflector Sequence Number for that of the request.
// It counts from 0 in every run, so a second run from the same port, which to
// gotwampd continues the flow of the first (sequence: per_flow), pairs no
// reply. sequence: copy_sender gives the client what it expects (CMP-10).
func TestClientSequencePolicy(t *testing.T) {
	const count = 10
	eachFamily(t, func(t *testing.T, f family) {
		for _, c := range []struct {
			name     string
			sequence reflector.Sequence
			paired   [2]int // replies paired in each run
		}{
			{"per_flow", reflector.SequencePerFlow, [2]int{count, 0}},
			{"copy_sender", reflector.SequenceCopySender, [2]int{count, count}},
		} {
			t.Run(c.name, func(t *testing.T) {
				l, _ := startReflector(t, f, reflector.Config{Sequence: c.sequence})
				for run, want := range c.paired {
					rows := runClient(t, l.Addrs()[0], "-n", strconv.Itoa(count), "-l", "42", "--print-format", "raw")
					paired := 0
					for _, row := range rows {
						if row["client_send_epoch_nanoseconds"] != "0" && row["client_receive_epoch_nanoseconds"] != "0" {
							paired++
						}
					}
					if paired != want {
						t.Errorf("run %d: the client paired %d replies, want %d: %v", run+1, paired, want, rows)
					}
				}
				checkReflected(t, l, 2*count)
			})
		}
	})
}
