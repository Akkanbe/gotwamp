package fixtures

import (
	"bytes"
	"cmp"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// datagram is one captured UDP payload.
//
//declscope:shared // the test of each kind of peer checks the datagrams of its captures
type datagram struct {
	received bool // by gotwamp, which otherwise sent it
	ttl, tos int  // of the IP header, when received
	data     []byte
}

// parse reads a capture: for each datagram a line "O" (sent by gotwamp) or
// "I ttl=N tos=N" (received), then lines of an offset and up to 16 octets.
// "#" starts a comment line.
//
//declscope:shared // the test of each kind of peer reads its captures with it
func parse(text string) ([]datagram, error) {
	var ds []datagram
	for i, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || strings.HasPrefix(line, "#") {
			continue
		}
		if f[0] == "O" || f[0] == "I" {
			d := datagram{received: f[0] == "I"}
			if d.received {
				if _, err := fmt.Sscanf(line, "I ttl=%d tos=%d", &d.ttl, &d.tos); err != nil {
					return nil, fmt.Errorf("line %d: %w", i+1, err)
				}
			}
			ds = append(ds, d)
			continue
		}
		if len(ds) == 0 {
			return nil, fmt.Errorf("line %d: octets before the first datagram", i+1)
		}
		d := &ds[len(ds)-1]
		b, err := hex.DecodeString(strings.Join(f[1:], ""))
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", i+1, err)
		}
		if want := fmt.Sprintf("%04x", len(d.data)); f[0] != want {
			return nil, fmt.Errorf("line %d: offset %s, want %s", i+1, f[0], want)
		}
		d.data = append(d.data, b...)
	}
	return ds, nil
}

func TestParse(t *testing.T) {
	ds, err := parse("# c\n\nO\n0000  01 02\nI ttl=64 tos=184\n0000  " + strings.Repeat("00 ", 16) + "\n0010  ff\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(ds) != 2 || ds[0].received || !bytes.Equal(ds[0].data, []byte{1, 2}) ||
		!ds[1].received || ds[1].ttl != 64 || ds[1].tos != 184 || len(ds[1].data) != 17 || ds[1].data[16] != 0xff {
		t.Errorf("parse = %+v", ds)
	}
	for _, s := range []string{"0000  01\n", "O\n0001  01\n", "O\n0000  0g\n", "I\n0000  01\n"} {
		if _, err := parse(s); err == nil {
			t.Errorf("%q was accepted", s)
		}
	}
}

// capture says what one file holds.
type capture struct {
	reply int // octets of each reply
	// seqs are the Sequence Numbers of the replies. nil: the replies are
	// shorter than their header, and gotwamp discards them.
	seqs    []uint32
	ttl     uint8 // Sender TTL
	dscpECN bool  // gotwamp's dscp_ecn_monitoring was on
	octet41 wire.DSCPECN
	tos     int // of the datagrams gotwamp received
	ipTTL   int // of the same ones; 0 stands for 255
}

// twamplight describes the captures of the runs with getCUJO/twamp-light. The
// octet its server puts at offset 41 is its own extension, not RFC 7750.
var twamplight = map[string]capture{
	// gotwamp's Session-Sender with twamp-light-server.
	"TestGotwampToServer-ipv4-padding_27-41":                    {reply: 41, seqs: []uint32{0, 1, 99}, ttl: 255},
	"TestGotwampToServer-ipv4-dscp_ef_ttl_64_random_padding-78": {reply: 78, seqs: []uint32{0, 1, 99}, ttl: 64},
	"TestGotwampToServer-ipv4-server_tos-41":                    {reply: 41, seqs: []uint32{0, 1, 99}, ttl: 255, tos: 40},
	"TestServerCutsShortReplies-ipv4-padding_0-14":              {reply: 14},
	"TestServerCutsShortReplies-ipv4-padding_26-40":             {reply: 40},
	"TestServerSenderTOS-ipv4-41":                               {reply: 41, dscpECN: true},
	"TestServerSenderTOS-ipv4-43":                               {reply: 43, dscpECN: true},
	"TestServerSenderTOS-ipv4-padding_30-44":                    {reply: 44, seqs: []uint32{0, 1, 19}, ttl: 255, dscpECN: true, octet41: 0xb8},
	"TestServerSenderTOS-ipv4-remarked_to_af11-44":              {reply: 44, seqs: []uint32{0, 1, 19}, ttl: 255, dscpECN: true, octet41: 0x28},
	"TestServerSenderTOS-ipv4-remarked_to_0-44":                 {reply: 44, seqs: []uint32{0, 1, 19}, ttl: 255, dscpECN: true},
	"TestServerSenderTOS-ipv4-congestion_experienced-44":        {reply: 44, seqs: []uint32{0, 1, 19}, ttl: 255, dscpECN: true, octet41: 0xbb},
	// twamp-light-client with gotwampd's Light reflector.
	"TestClientToGotwampd-ipv4-payload_42-42":                  {reply: 42, seqs: []uint32{0, 1, 99}, ttl: 255},
	"TestClientToGotwampd-ipv4-dscp_ef-42":                     {reply: 42, seqs: []uint32{0, 1, 99}, ttl: 255, tos: 184},
	"TestClientToGotwampd-ipv4-dscp_ef_fixed_policy-42":        {reply: 42, seqs: []uint32{0, 1, 99}, ttl: 255, tos: 184},
	"TestClientToGotwampd-ipv4-dscp_ef_dscp_ecn_monitoring-42": {reply: 44, seqs: []uint32{0, 1, 99}, ttl: 255, dscpECN: true, octet41: 0xb8, tos: 184},
	"TestClientToGotwampd-ipv4-copy_sender-42":                 {reply: 42, seqs: []uint32{0, 1, 99}, ttl: 255},
	// Two runs of 10 packets from one port: the last request is number 9.
	"TestClientSequencePolicy-ipv4-per_flow-42":    {reply: 42, seqs: []uint32{0, 1, 19}, ttl: 255},
	"TestClientSequencePolicy-ipv4-copy_sender-42": {reply: 42, seqs: []uint32{0, 1, 9}, ttl: 255},
}

// TestTwamplight decodes each capture and checks what it shows.
func TestTwamplight(t *testing.T) { checkCaptures(t, "twamplight", twamplight) }

// checkCaptures decodes each capture in dir and checks that it shows what
// captures says about it.
func checkCaptures(t *testing.T, dir string, captures map[string]capture) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != len(captures) {
		t.Errorf("%d files, %d described: %q", len(files), len(captures), files)
	}
	for name, want := range captures {
		t.Run(name, func(t *testing.T) {
			text, err := os.ReadFile(filepath.Join(dir, name+".txt"))
			if err != nil {
				t.Fatal(err)
			}
			ds, err := parse(string(text))
			if err != nil {
				t.Fatal(err)
			}
			if len(ds) != 6 {
				t.Fatalf("%d datagrams, want 3 requests, each with its reply", len(ds))
			}
			for i := range 3 {
				checkExchange(t, ds[2*i], ds[2*i+1], want, i)
			}
		})
	}
}

// checkExchange checks the exchange number i of a capture.
func checkExchange(t *testing.T, req, rep datagram, want capture, i int) {
	t.Helper()
	if req.received == rep.received {
		t.Fatalf("exchange %d: both datagrams went the same way", i)
	}
	in := rep
	if req.received {
		in = req
	}
	if ttl := cmp.Or(want.ipTTL, 255); in.ttl != ttl || in.tos != want.tos {
		t.Errorf("exchange %d: received with TTL %d, TOS %d, want %d and %d", i, in.ttl, in.tos, ttl, want.tos)
	}

	var q wire.SenderPacket
	if err := q.Decode(req.data); err != nil {
		t.Fatalf("request %d: %v", i, err)
	}
	if !bytes.Equal(q.Append(nil), req.data) {
		t.Errorf("request %d is not what its fields encode to", i)
	}
	if len(rep.data) != want.reply {
		t.Errorf("reply %d has %d octets, want %d", i, len(rep.data), want.reply)
	}
	p := wire.ReflectorPacket{HasDSCPECN: want.dscpECN}
	if err := p.Decode(rep.data); want.seqs == nil {
		if !errors.Is(err, wire.ErrShortBuffer) {
			t.Errorf("reply %d: Decode = %v, want a short buffer", i, err)
		}
		return
	} else if err != nil {
		t.Fatalf("reply %d: %v", i, err)
	}
	if !bytes.Equal(p.Append(nil), rep.data) {
		t.Errorf("reply %d is not what its fields encode to", i)
	}
	if p.SenderSeq != q.Seq || p.SenderTimestamp != q.Timestamp || p.SenderErrorEstimate != q.ErrorEstimate {
		t.Errorf("reply %d copies %d, %v, %v of the request, want %d, %v, %v", i,
			p.SenderSeq, p.SenderTimestamp, p.SenderErrorEstimate, q.Seq, q.Timestamp, q.ErrorEstimate)
	}
	if p.Seq != want.seqs[i] || p.SenderTTL != want.ttl || p.DSCPECN != want.octet41 {
		t.Errorf("reply %d: Sequence Number %d, Sender TTL %d, octet 41 %#02x, want %d, %d, %#02x", i,
			p.Seq, p.SenderTTL, uint8(p.DSCPECN), want.seqs[i], want.ttl, uint8(want.octet41))
	}
	if !p.ErrorEstimate.Valid() || p.Timestamp.Sub(p.ReceiveTimestamp) < 0 {
		t.Errorf("reply %d: Error Estimate %v, received %v, sent %v", i, p.ErrorEstimate, p.ReceiveTimestamp, p.Timestamp)
	}
}
