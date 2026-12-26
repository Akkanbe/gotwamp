//declscope:namespace golden

package wire_test

import (
	"bytes"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/twamp/errest"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// TestGoldenPTPv2: test packets with the timestamps of RFC 8186, in both
// directions.
func TestGoldenPTPv2(t *testing.T) {
	format := wire.TimeFormat{PTPv2: true, TAIOffset: 37 * time.Second}
	at := func(ns int) time.Time { return time.Date(2026, 10, 4, 0, 0, 0, ns, time.UTC) }
	t1, t2, t3 := at(500_000_000), at(500_250_000), at(500_300_000)

	sender := readGolden(t, "sender-packet-ptpv2.hex")
	sp := wire.SenderPacket{Seq: 7, Timestamp: format.Encode(t1), ErrorEstimate: errest.New(true, true, 10, 210), Padding: sender[wire.SenderHeaderSize:]}
	if got := sp.Append(nil); !bytes.Equal(got, sender) {
		t.Errorf("sender packet\n got  %x\n want %x", got, sender)
	}

	buf := make([]byte, 128)
	p := wire.ReflectorPacket{Seq: 3, ErrorEstimate: errest.New(false, true, 0, 1), ReceiveTimestamp: format.Encode(t2), SenderTTL: 255}
	m, err := p.Reflect(buf, copy(buf, sender))
	if err != nil {
		t.Fatal(err)
	}
	if err := wire.PutTimestamp(buf[:m], format.Encode(t3)); err != nil {
		t.Fatal(err)
	}
	reply := readGolden(t, "reflector-packet-ptpv2.hex")
	if !bytes.Equal(buf[:m], reply) {
		t.Errorf("reflector packet\n got  %x\n want %x", buf[:m], reply)
	}

	var got wire.ReflectorPacket
	if err := got.Decode(reply); err != nil {
		t.Fatal(err)
	}
	if !got.ErrorEstimate.PTP() || !got.SenderErrorEstimate.PTP() {
		t.Errorf("Z bits: %v, %v", got.ErrorEstimate, got.SenderErrorEstimate)
	}
	ref := t3.Add(time.Millisecond)
	d1, ok1 := format.Decode(got.SenderTimestamp, ref)
	d2, ok2 := format.Decode(got.ReceiveTimestamp, ref)
	d3, ok3 := format.Decode(got.Timestamp, ref)
	if !ok1 || !ok2 || !ok3 || !d1.Equal(t1) || !d2.Equal(t2) || !d3.Equal(t3) {
		t.Errorf("times %v %v %v", d1, d2, d3)
	}
}
