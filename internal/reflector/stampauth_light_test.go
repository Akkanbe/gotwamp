//declscope:namespace light

package reflector_test

import (
	"bytes"
	"syscall"
	"testing"
	"testing/synctest"

	"github.com/Akkanbe/gotwamp/internal/reflector"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// Keys of the authenticated STAMP tests.
var (
	stampKey   = bytes.Repeat([]byte{0x11}, 32)
	stampKey9  = bytes.Repeat([]byte{0x99}, 32)
	stampKeys  = reflector.STAMPKeys{Default: stampKey, BySSID: map[uint16][]byte{9: stampKey9}}
	stampMeta  = tstamp.RxMeta{TTL: 64, TOS: 10 << 2}
	cosRequest = wire.TLVRequest{Types: []wire.TLVType{wire.TLVClassOfService}, ReplyDSCP: 46, HMAC: true}
)

// stampAuthPacket is an authenticated STAMP Session-Sender packet under key, with
// the TLVs of req.
func stampAuthPacket(key []byte, seq uint32, ssid uint16, req wire.TLVRequest) []byte {
	auth := wire.NewSTAMPAuth(key)
	b := make([]byte, wire.STAMPAuthBaseSize+req.Size())
	p := wire.STAMPSenderPacket{Seq: seq, Timestamp: 0x1122334455667788, ErrorEstimate: 0x8001, SSID: ssid}
	_ = p.PutAuthHeader(b)
	_ = req.Put(b[wire.STAMPAuthBaseSize:])
	auth.SealTLVs(b[wire.STAMPAuthBaseSize:], seq)
	_ = auth.SealBase(b)
	return b
}

// TestLightSTAMPAuthenticated: replies in the authenticated mode of STAMP
// (RFC 8762 §4.3.2), under the key of the SSID.
func TestLightSTAMPAuthenticated(t *testing.T) {
	for _, c := range []struct {
		name string
		ssid uint16
		key  []byte
	}{{"default key", 0, stampKey}, {"default key, with an SSID", 7, stampKey}, {"key of the SSID", 9, stampKey9}} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := start(t, reflector.Config{STAMP: true, STAMPAuthenticated: true, STAMPKeys: stampKeys}, reflector.Deps{})
				auth := wire.NewSTAMPAuth(c.key)
				for i := range uint32(2) {
					in := stampAuthPacket(c.key, 40+i, c.ssid, cosRequest)
					// The first attempt to send fails, so that T3 and the HMAC are
					// written twice.
					h.conns[0].writeErrs = []error{syscall.ENOBUFS}
					out := h.send(0, in, senderA, stampMeta)
					if len(out) != 1 || len(out[0].b) != len(in) || out[0].tos != 46<<2 {
						t.Fatalf("replies %+v", out)
					}
					var p wire.ReflectorPacket
					if err := auth.OpenBase(out[0].b); err != nil || p.DecodeSTAMPAuth(out[0].b) != nil {
						t.Fatal(err)
					}
					if p.Seq != i || p.SenderSeq != 40+i || p.SSID != c.ssid || p.SenderTTL != 64 || p.SenderTimestamp != 0x1122334455667788 || p.Timestamp.IsZero() || p.ReceiveTimestamp.IsZero() {
						t.Errorf("reply fields %+v", p)
					}
					wire.ReadTLVs(in[wire.STAMPAuthBaseSize:], p.Padding, auth, p.Seq, func(typ wire.TLVType, status wire.TLVStatus, _ wire.TLV) {
						if status != wire.TLVAnswered {
							t.Errorf("%v: %v", typ, status)
						}
					})
				}
				if f := h.light.Flows(); len(f) != 1 || f[0].SSID != c.ssid {
					t.Errorf("flows %+v", f)
				}
			})
		})
	}
}

// TestLightSTAMPAuthenticatedDrops: nothing but a genuine packet is reflected,
// and each reason counts by itself.
func TestLightSTAMPAuthenticatedDrops(t *testing.T) {
	changed := stampAuthPacket(stampKey, 1, 0, wire.TLVRequest{})
	changed[50] ^= 1
	noDefault := reflector.STAMPKeys{BySSID: stampKeys.BySSID}
	for _, c := range []struct {
		name string
		keys reflector.STAMPKeys
		in   []byte
		want reflector.DropReason
	}{
		{"changed", stampKeys, changed, reflector.DropAuth},
		{"another key", stampKeys, stampAuthPacket([]byte{1}, 1, 0, wire.TLVRequest{}), reflector.DropAuth},
		{"the default key for an SSID with its own", stampKeys, stampAuthPacket(stampKey, 1, 9, wire.TLVRequest{}), reflector.DropAuth},
		{"no key for the SSID", noDefault, stampAuthPacket(stampKey9, 1, 8, wire.TLVRequest{}), reflector.DropAuth},
		{"unauthenticated packet as long", stampKeys, stampPacket(1, 0, make([]byte, 68)), reflector.DropAuth},
		{"unauthenticated STAMP packet", stampKeys, stampPacket(1, 0, nil), reflector.DropMalformed},
		{"TWAMP Light packet", stampKeys, senderPacket(1, 41), reflector.DropMalformed},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := start(t, reflector.Config{STAMP: true, STAMPAuthenticated: true, STAMPKeys: c.keys}, reflector.Deps{})
				if out := h.send(0, c.in, senderA, stampMeta); len(out) != 0 {
					t.Errorf("reflected %x", out[0].b)
				}
				if h.dropped(c.want) != 1 || len(h.light.Flows()) != 0 {
					t.Errorf("counters %+v, flows %+v", h.light.Status().Counters, h.light.Flows())
				}
			})
		})
	}
}

// TestLightSTAMPIntegrity: the HMAC TLV in the unauthenticated mode (RFC 8972
// §4.8), verified where the session has a key.
func TestLightSTAMPIntegrity(t *testing.T) {
	packet := func(key []byte, ssid uint16) []byte {
		tlvs := make([]byte, cosRequest.Size())
		_ = cosRequest.Put(tlvs)
		wire.NewSTAMPAuth(key).SealTLVs(tlvs, 3)
		return stampPacket(3, ssid, tlvs)
	}
	only9 := reflector.STAMPKeys{BySSID: stampKeys.BySSID}
	const answered, failed, unprocessed = 0, 0xa0, 0x80
	for _, c := range []struct {
		name  string
		keys  reflector.STAMPKeys
		in    []byte
		flags byte
		tos   int
	}{
		{"verified", stampKeys, packet(stampKey, 0), answered, 46 << 2},
		{"key of the SSID", stampKeys, packet(stampKey9, 9), answered, 46 << 2},
		{"another key", stampKeys, packet([]byte{1}, 0), failed, 10 << 2},
		{"no key for the session", only9, packet(stampKey, 0), unprocessed, 10 << 2},
		{"no keys", reflector.STAMPKeys{}, packet(stampKey, 0), unprocessed, 10 << 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := start(t, reflector.Config{STAMP: true, STAMPKeys: c.keys}, reflector.Deps{})
				p, tx := h.reflect(0, c.in, senderA, stampMeta)
				tlvs := tx.b[wire.STAMPBaseSize:]
				if tlvs[0] != c.flags || tlvs[8] != c.flags || tx.tos != c.tos || p.SenderSeq != 3 {
					t.Errorf("tlvs %x, TOS %#x", tlvs, tx.tos)
				}
				// A TWAMP Light sender and a STAMP one without an HMAC TLV are
				// answered as ever.
				if _, tx := h.reflect(0, senderPacket(4, 41), senderA, stampMeta); len(tx.b) != wire.STAMPBaseSize {
					t.Errorf("reply of %d octets to a TWAMP Light packet", len(tx.b))
				}
				_, tx = h.reflect(0, stampPacket(5, 0, everyTLV()), senderA, stampMeta)
				if got := readTLVs(everyTLV(), tx); len(got) != 5 {
					t.Errorf("answered %d TLVs without an HMAC TLV", len(got))
				}
			})
		})
	}
}
