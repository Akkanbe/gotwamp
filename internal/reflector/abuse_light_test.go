//declscope:namespace light

package reflector_test

import (
	"bytes"
	"net/netip"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Akkanbe/gotwamp/internal/reflector"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// abuseMaxPacket is the max_packet_size of the reflector fuzz targets.
//
//declscope:shared // shared by the Light and Full fuzz targets
const abuseMaxPacket = 2000

// checkReply checks a reflector's answer to payload against the invariants
// of SPEC §6.4 and §6.6: nothing for a packet outside 14..max_packet_size,
// otherwise one reply of exactly max(n, header) octets, so never more than
// that (the amplification bound), echoing the sender's fields.
//
//declscope:shared // the Full reflector fuzz checks its replies the same way
func checkReply(t *testing.T, payload []byte, out []txPacket, header int) {
	t.Helper()
	n := min(len(payload), abuseMaxPacket+1) // the socket truncates to the buffer
	if n < wire.SenderHeaderSize || n > abuseMaxPacket {
		if len(out) != 0 {
			t.Fatalf("%d-octet packet reflected", n)
		}
		return
	}
	if len(out) != 1 {
		t.Fatalf("%d replies to a valid %d-octet packet", len(out), n)
	}
	r := out[0].b
	if len(r) != max(n, header) {
		t.Fatalf("reply of %d octets to %d, want %d", len(r), n, max(n, header))
	}
	if !bytes.Equal(r[24:28], payload[0:4]) || !bytes.Equal(r[28:36], payload[4:12]) || !bytes.Equal(r[36:38], payload[12:14]) {
		t.Fatalf("sender fields not echoed: request %x reply %x", payload[:14], r[24:38])
	}
	if pad := r[header:]; !bytes.Equal(pad, payload[wire.SenderHeaderSize:wire.SenderHeaderSize+len(pad)]) {
		t.Fatal("reply padding is not the request's, truncated at the end")
	}
}

func FuzzLightReply(f *testing.F) {
	for _, n := range []int{0, 13, 14, 40, 41, 44, 45, 1472, abuseMaxPacket, abuseMaxPacket + 1, 9000} {
		f.Add(bytes.Repeat([]byte{0xa5}, n), int16(-1), int16(64), false)
		f.Add(bytes.Repeat([]byte{0x5a}, n), int16(0xb9), int16(-1), true)
	}
	f.Fuzz(func(t *testing.T, payload []byte, tos, ttl int16, dscpecn bool) {
		synctest.Test(t, func(t *testing.T) {
			h := start(t, reflector.Config{MaxPacketSize: abuseMaxPacket, DSCPECNMonitoring: dscpecn}, reflector.Deps{})
			out := h.send(0, payload, senderA, tstamp.RxMeta{TTL: int(ttl), TOS: int(tos)})
			header := wire.ReflectorHeaderSize
			if dscpecn {
				header = wire.ReflectorDSCPECNHeaderSize
			}
			checkReply(t, payload, out, header)
			if len(out) == 1 {
				if want := byte(ttl); (ttl < 0 || ttl > 255) && out[0].b[40] != 255 || ttl >= 0 && ttl <= 255 && out[0].b[40] != want {
					t.Fatalf("Sender TTL %d for received TTL %d", out[0].b[40], ttl)
				}
			}
		})
	})
}

// amplification is the longest answer to a packet of n octets: the packet's own
// length, or the reply header where that is longer (SPEC §6.6). There is never
// more than one.
//
//declscope:shared // the Full reflector has the same bound
func amplification(t *testing.T, what string, n, header int, out []txPacket) {
	t.Helper()
	if len(out) > 1 || len(out) == 1 && (n < wire.SenderHeaderSize || len(out[0].b) > max(n, header)) {
		t.Fatalf("%s: %d octets got %d replies, the first of %d octets; the bound is %d", what, n, len(out), len(out[0].b), max(n, header))
	}
}

// TestLightAmplification: no packet of any length gets more than
// max(n, header) octets back, in every format of the Light reflector and with
// every set of TLVs, whole, cut off at each octet and with more behind them.
func TestLightAmplification(t *testing.T) {
	requests := []wire.TLVRequest{{}}
	for _, typ := range wire.RequestTLVs {
		for _, r := range requests {
			requests = append(requests, wire.TLVRequest{Types: append(r.Types[:len(r.Types):len(r.Types)], typ), ReplyDSCP: 46})
		}
	}
	for _, r := range requests {
		r.HMAC = true
		requests = append(requests, r)
	}
	for _, c := range []struct {
		name   string
		cfg    reflector.Config
		header int
	}{
		{"TWAMP", reflector.Config{}, wire.ReflectorHeaderSize},
		{"DSCP and ECN", reflector.Config{DSCPECNMonitoring: true}, wire.ReflectorDSCPECNHeaderSize},
		{"STAMP", reflector.Config{STAMP: true}, wire.STAMPBaseSize},
		{"STAMP with keys", reflector.Config{STAMP: true, STAMPKeys: stampKeys}, wire.STAMPBaseSize},
		{"STAMP authenticated", reflector.Config{STAMP: true, STAMPAuthenticated: true, STAMPKeys: stampKeys}, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c.cfg.MaxPacketSize = 400
				h := start(t, c.cfg, reflector.Deps{})
				answered := 0
				try := func(what string, b []byte) {
					out := h.send(0, b, senderA, stampMeta)
					amplification(t, what, len(b), c.header, out)
					answered += len(out)
				}
				for n := range c.cfg.MaxPacketSize + 2 {
					try("zeros", make([]byte, n))
					try("a TLV of 0xffff octets", bytes.Repeat([]byte{0xff}, n))
				}
				for i, r := range requests {
					var whole []byte
					if c.cfg.STAMPAuthenticated {
						whole = stampAuthPacket(stampKey, uint32(i), 0, r)
					} else {
						tlvs := make([]byte, r.Size())
						_ = r.Put(tlvs)
						wire.NewSTAMPAuth(stampKey).SealTLVs(tlvs, uint32(i))
						whole = stampPacket(uint32(i), 0, tlvs)
					}
					whole = append(whole, 0x80, 1, 0, 200, 0x80, 1, 0, 0) // Extra Padding that is cut off
					for n := range len(whole) + 1 {
						try("TLVs", whole[:n:n])
					}
				}
				if answered < len(requests) {
					t.Errorf("only %d replies", answered)
				}
			})
		})
	}
}

// TestFlowTableFlood sends from many more sources than max_flows: memory
// stays bounded, every packet is still answered (statelessly past the
// limit), and the overflow is counted.
func TestFlowTableFlood(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := start(t, reflector.Config{MaxFlows: 100}, reflector.Deps{})
		const sources = 1000
		reflected := 0
		for i := range sources {
			from := netip.AddrPortFrom(netip.AddrFrom4([4]byte{10, 0, byte(i >> 8), byte(i)}), 50000)
			reflected += len(h.send(0, senderPacket(uint32(i), 41), from, tstamp.RxMeta{TTL: 64, TOS: -1}))
		}
		st := h.light.Status()
		if reflected != sources || st.FlowsActive != 100 || st.FlowsOverflow != sources-100 || len(h.light.Flows()) != 100 {
			t.Errorf("reflected %d, status %+v", reflected, st)
		}
		// Expired flows make room for new ones again.
		time.Sleep(reflector.DefaultFlowTimeout + time.Minute)
		synctest.Wait()
		h.send(0, senderPacket(1, 41), netip.MustParseAddrPort("192.0.2.200:1"), tstamp.RxMeta{TTL: 64, TOS: -1})
		if st := h.light.Status(); st.FlowsActive != 1 {
			t.Errorf("flows after expiry = %d, want 1", st.FlowsActive)
		}
	})
}

// TestRateLimitSpoofedFlood sends one packet from each of many spoofed
// sources with a rate limit on: each source gets its burst, and nothing
// grows without bound (the bucket table is capped, ratelimit_test.go).
func TestRateLimitSpoofedFlood(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := start(t, reflector.Config{RateLimitPPS: 1}, reflector.Deps{})
		for i := range 500 {
			from := netip.AddrPortFrom(netip.AddrFrom4([4]byte{10, 1, byte(i >> 8), byte(i)}), 1)
			h.send(0, senderPacket(1, 41), from, tstamp.RxMeta{TTL: 64, TOS: -1})
			h.send(0, senderPacket(2, 41), from, tstamp.RxMeta{TTL: 64, TOS: -1}) // over the 1 pps burst
		}
		st := h.light.Status()
		if st.Counters.Reflected != 500 || st.Counters.Dropped[reflector.DropRateLimit] != 500 {
			t.Errorf("counters %+v", st.Counters)
		}
	})
}

// FuzzLightSTAMPReply feeds arbitrary datagrams to a Light reflector in
// STAMP mode: no panic, nothing below 14 or above max_packet_size answered,
// otherwise one reply of max(n, 44) octets with the SSID copied, the Sender
// fields echoed, and the octets after the base kept: as padding, or as TLVs
// of the same types and lengths.
func FuzzLightSTAMPReply(f *testing.F) {
	f.Add(stampPacket(1, 7, []byte{0x80, 1, 0, 2, 9, 9}))
	f.Add(stampPacket(1, 0, []byte{0, 1, 0xff, 0xff}))
	f.Add(bytes.Repeat([]byte{0xa5}, 14))
	f.Add(bytes.Repeat([]byte{0xa5}, abuseMaxPacket+1))
	f.Fuzz(func(t *testing.T, payload []byte) {
		synctest.Test(t, func(t *testing.T) {
			h := start(t, reflector.Config{MaxPacketSize: abuseMaxPacket, STAMP: true}, reflector.Deps{})
			out := h.send(0, payload, senderA, tstamp.RxMeta{TTL: 64, TOS: 0})
			n := len(payload)
			if n < wire.SenderHeaderSize || n > abuseMaxPacket {
				if len(out) != 0 {
					t.Fatalf("answered %d octets", n)
				}
				return
			}
			if len(out) != 1 || len(out[0].b) != max(n, wire.STAMPBaseSize) {
				t.Fatalf("%d replies to %d octets", len(out), n)
			}
			r := out[0].b
			if wire.STAMPSSID(r) != wire.STAMPSSID(payload) || !bytes.Equal(r[24:38], append(append([]byte{}, payload[0:4]...), payload[4:14]...)) {
				t.Fatalf("fields not echoed: %x for %x", r[:44], payload)
			}
			if n <= wire.STAMPBaseSize {
				return
			}
			tlvs, answer := payload[wire.STAMPBaseSize:], r[wire.STAMPBaseSize:]
			if !wire.HasTLVs(tlvs) {
				if !bytes.Equal(tlvs, answer) {
					t.Fatalf("padding changed from %x to %x", tlvs, answer)
				}
				return
			}
			for {
				var q, a wire.TLV
				q, tlvs = wire.NextTLV(tlvs)
				a, answer = wire.NextTLV(answer)
				if (q == nil) != (a == nil) || q != nil && (q.Type() != a.Type() || len(q) != len(a)) {
					t.Fatalf("tlv %x became %x", q, a)
				}
				if q == nil {
					break
				}
			}
		})
	})
}
