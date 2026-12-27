//go:build interop

package stamp_test

import (
	"bytes"
	"testing"

	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
	"github.com/Akkanbe/gotwamp/test/interop/interoptest"
)

// The keys of the tests. teaparty takes its keys as text and stamp-suite in
// hexadecimal, 16 octets or more.
//
//declscope:shared // both directions run with them
const (
	authKey      = "0123456789abcdef"
	otherAuthKey = "fedcba9876543210"
)

// authSSID is the session of the tests, by which gotwampd and teaparty find
// the key.
//
//declscope:shared // both directions run with it
const authSSID = 0x1234

// checkAuthenticated checks one exchange in the authenticated format against
// the figures of RFC 8762 §4.2.2 and §4.3.2, and both HMACs with a
// computation of its own.
//
//declscope:shared // the tests of both directions check what they captured
func checkAuthenticated(t *testing.T, req, rep interoptest.Datagram, seq uint32) {
	t.Helper()
	q, p := req.Data, rep.Data
	if len(q) < wire.STAMPAuthBaseSize || len(p) != len(q) {
		t.Fatalf("reply of %d octets to a request of %d", len(p), len(q))
	}
	auth := wire.NewSTAMPAuth([]byte(authKey))
	if err := auth.OpenBase(q); err != nil {
		t.Errorf("the request: %v", err)
	}
	if err := auth.OpenBase(p); err != nil {
		t.Errorf("the reply: %v", err)
	}
	var in wire.STAMPSenderPacket
	if err := in.DecodeAuth(q); err != nil {
		t.Fatal(err)
	}
	var out wire.ReflectorPacket
	if err := out.DecodeSTAMPAuth(p); err != nil {
		t.Fatal(err)
	}
	if out.Seq != seq || out.SSID != in.SSID || out.SenderSeq != in.Seq || out.SenderTimestamp != in.Timestamp || out.SenderErrorEstimate != in.ErrorEstimate {
		t.Errorf("reply %+v to %+v, want Sequence Number %d", out, in, seq)
	}
	for _, mbz := range [][]byte{q[4:16], q[28:96], p[4:16], p[28:32], p[40:48], p[52:64], p[74:80], p[81:96]} {
		if len(bytes.Trim(mbz, "\x00")) != 0 {
			t.Errorf("MBZ octets % x in\n% x\n% x", mbz, q[:96], p[:96])
		}
	}
}
