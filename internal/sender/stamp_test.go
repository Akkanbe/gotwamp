//declscope:namespace run // runs over the in-memory link of run_test.go

package sender

import (
	"bytes"
	"context"
	"errors"
	"net/netip"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Akkanbe/gotwamp/internal/twamp/errest"
	"github.com/Akkanbe/gotwamp/internal/twamp/ntptime"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// TestSTAMPTLVs asks with every TLV and reads the answers of a reflector: in
// each result, and in the summary.
func TestSTAMPTLVs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		nat := netip.MustParseAddr("198.51.100.7")
		sentAt := time.Now().Add(time.Second).Round(0)
		location := func(seq uint32) wire.Location {
			l := wire.Location{DestinationPort: 862, SourcePort: 40000, Destination: reflectorAddr.Addr(), Source: nat}
			if seq >= 2 {
				l.SourcePort = 40001 // the NAT router made another mapping
			}
			return l
		}
		info := wire.TimestampInfo{SyncIn: wire.SyncPTP, MethodIn: wire.TimestampHWAssist, SyncOut: wire.SyncGNSS, MethodOut: wire.TimestampSWLocal}
		l := newLink()
		l.tos = 3 // not the DSCP asked for, and Congestion Experienced
		l.writeErr = func(seq uint32, _ int) error {
			if seq == 1 {
				return errors.New("not sent")
			}
			return nil
		}
		l.stamp = func(seq uint32, tlvs []byte) {
			for v, rest := wire.NextTLV(tlvs); v != nil; v, rest = wire.NextTLV(rest) {
				// Packet 1 was not transmitted.
				if want := (wire.DirectMeasurement{SenderTx: max(seq, 1)}); v.Type() == wire.TLVDirectMeasurement && v.DirectMeasurement() != want {
					t.Errorf("packet %d sent with direct measurement %+v", seq, v.DirectMeasurement())
				}
			}
			f := wire.TLVFacts{Location: location(seq), ReportLocation: true, Timestamps: info, TOS: 10<<2 | 3, OnlyDSCP: -1, Counted: true, Received: 100 + seq, Transmitted: 200 + seq}
			if seq > 0 {
				f.FollowUp = wire.FollowUp{Seq: seq - 1, Timestamp: ntptime.FromTime(sentAt), Method: wire.TimestampHWAssist}
			}
			if seq == 3 {
				f.OnlyDSCP = 0
			}
			f.ReflectTLVs(tlvs)
		}
		cfg := testConfig(4)
		cfg.STAMP, cfg.SSID, cfg.Padding, cfg.DSCP = true, 7, 12, 46
		cfg.STAMPTLVs = wire.TLVRequest{Types: wire.RequestTLVs, ReplyDSCP: 34}
		sum, rec, err := startRun(t.Context(), t, cfg, l)
		if err != nil {
			t.Fatal(err)
		}
		if p := l.sentPackets()[0]; p.len != wire.STAMPBaseSize+cfg.STAMPTLVs.Size()+12 {
			t.Errorf("packets of %d octets", p.len)
		}
		if len(rec.packets) != 3 {
			t.Fatalf("%d replies", len(rec.packets))
		}
		for i, p := range rec.packets {
			seq := p.Record.SenderSeq
			r := p.STAMP
			for j, typ := range wire.RequestTLVs {
				if r.TLVs[j] != (STAMPTLVStatus{typ, wire.TLVAnswered}) {
					t.Errorf("packet %d: %+v", seq, r.TLVs[j])
				}
			}
			if !reflect.DeepEqual(*r.Location, location(seq)) || *r.Timestamps != info {
				t.Errorf("packet %d: location %+v, timestamps %+v", seq, r.Location, r.Timestamps)
			}
			if c := *r.ClassOfService; c.DSCP1 != 34 || c.DSCP2 != 10 || c.ECN != 3 || !p.Record.HasDSCPECN || p.Record.DSCPECN != 10<<2|3 {
				t.Errorf("packet %d: class of service %+v, record %+v", seq, c, p.Record)
			}
			if p.TOS != 3 {
				t.Errorf("packet %d arrived with TOS %d, want 3", seq, p.TOS)
			}
			// Packet 1 was not transmitted.
			if d := *r.DirectMeasurement; d != (wire.DirectMeasurement{SenderTx: uint32(i) + 1, ReflectorRx: 100 + seq, ReflectorTx: 200 + seq}) {
				t.Errorf("packet %d: direct measurement %+v", seq, d)
			}
			if u := r.FollowUp; (u == nil) != (seq == 0) || u != nil && (u.ReflectorSeq != seq-1 || u.SentAt.Sub(sentAt).Abs() > time.Microsecond || u.Method != wire.TimestampHWAssist) {
				t.Errorf("packet %d: follow-up %+v", seq, u)
			}
		}
		s := sum.STAMP
		for i, typ := range wire.RequestTLVs {
			if s.TLVs[i] != (STAMPTLVCount{Type: typ, Answered: 3}) {
				t.Errorf("summary %+v", s.TLVs[i])
			}
		}
		// The replies of the link arrive with DSCP 0, not 34. For packet 3
		// the reflector did not take 34 at all: that one says nothing about
		// the way back.
		if s.SSIDNotReturned != 0 || s.LocationChanges != 1 || s.ReplyDSCPRefused != 1 || s.ReplyDSCPRemarked != 2 || s.ReplyCE != 2 {
			t.Errorf("summary %+v", s)
		}
		last := rec.packets[2].STAMP
		if s.Location != last.Location || s.Timestamps != last.Timestamps || s.DirectMeasurement != last.DirectMeasurement || s.FollowUp != last.FollowUp {
			t.Errorf("summary %+v is not that of the last reply %+v", s, last)
		}
		if d := sum.DSCPReflected; d.Count != 3 || d.Mode != 10 || d.Remarked != 3 || d.CE != 3 {
			t.Errorf("dscp at the reflector %+v", d)
		}
	})
}

// TestSTAMPFollowUpFormat: the Z flag of the base packet tells the format of
// the Follow-Up Timestamp, whatever the sender's own is (RFC 8972 §4.7).
func TestSTAMPFollowUpFormat(t *testing.T) {
	for _, ptpv2 := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			sentAt := time.Now().Add(time.Second).Round(0)
			l := newLink()
			l.replyFormat = wire.TimeFormat{PTPv2: ptpv2, TAIOffset: testTAI}
			l.reflectorEst = errest.New(true, ptpv2, 10, 210)
			l.stamp = func(_ uint32, tlvs []byte) {
				f := wire.TLVFacts{FollowUp: wire.FollowUp{Seq: 1, Timestamp: l.replyFormat.Encode(sentAt)}}
				f.ReflectTLVs(tlvs)
			}
			cfg := testConfig(1)
			cfg.STAMP, cfg.Padding, cfg.PTPv2Timestamps = true, 0, !ptpv2
			cfg.STAMPTLVs.Types = []wire.TLVType{wire.TLVFollowUpTelemetry}
			_, rec, err := startRun(t.Context(), t, cfg, l, WithTAIOffset(func() (time.Duration, bool) { return testTAI, true }))
			if err != nil || len(rec.packets) != 1 {
				t.Fatalf("%d replies, %v", len(rec.packets), err)
			}
			if u := rec.packets[0].STAMP.FollowUp; u == nil || u.SentAt.Sub(sentAt).Abs() > time.Microsecond {
				t.Errorf("ptpv2 %v: follow-up %+v, want sent at %v", ptpv2, u, sentAt)
			}
		})
	}
}

// TestSTAMPTLVsUnanswered: what the summary counts when the reflector sets a
// flag, or is a TWAMP one that returns the TLVs elsewhere.
func TestSTAMPTLVsUnanswered(t *testing.T) {
	first, second := wire.TLVTimestampInformation, wire.TLVLocation
	flags := func(a, b byte) func(uint32, []byte) {
		return func(_ uint32, tlvs []byte) { tlvs[0], tlvs[8] = a, b }
	}
	for _, tt := range []struct {
		name            string
		stamp           func(uint32, []byte)
		want            [2]STAMPTLVCount
		ssidNotReturned uint64
	}{
		{"twamp reflector", nil, [2]STAMPTLVCount{{Type: first, Missing: 2}, {Type: second, Missing: 2}}, 2},
		{"base stamp reflector", func(uint32, []byte) {}, [2]STAMPTLVCount{{Type: first, NotUnderstood: 2}, {Type: second, NotUnderstood: 2}}, 0},
		{"malformed", flags(0x40, 0), [2]STAMPTLVCount{{Type: first, Malformed: 2}, {Type: second, Malformed: 2}}, 0},
		{"integrity", flags(0, 0x20), [2]STAMPTLVCount{{Type: first, NotVerified: 2}, {Type: second, NotVerified: 2}}, 0},
		{"one of them", flags(0x80, 0), [2]STAMPTLVCount{{Type: first, NotUnderstood: 2}, {Type: second, Answered: 2}}, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newLink()
				l.stamp = tt.stamp
				cfg := testConfig(2)
				cfg.STAMP, cfg.SSID, cfg.Padding = true, 7, 0
				cfg.STAMPTLVs.Types = []wire.TLVType{first, second}
				sum, _, err := startRun(t.Context(), t, cfg, l)
				if err != nil {
					t.Fatal(err)
				}
				if s := sum.STAMP; sum.Received != 2 || !slices.Equal(s.TLVs, tt.want[:]) || s.SSIDNotReturned != tt.ssidNotReturned || s.Timestamps != nil {
					t.Errorf("received %d, summary %+v", sum.Received, s)
				}
			})
		})
	}
}

// TestSTAMPPaddingFill: padding_fill chooses what the value of the Extra
// Padding TLV holds (RFC 8972 §4.1).
func TestSTAMPPaddingFill(t *testing.T) {
	for fill, want := range map[PaddingFill]byte{PaddingAuto: 0xa5, PaddingRandom: 0xa5, PaddingZero: 0} {
		synctest.Test(t, func(t *testing.T) {
			l := newLink()
			cfg := testConfig(1)
			cfg.STAMP, cfg.Padding, cfg.PaddingFill = true, 30, fill
			if _, _, err := startRun(t.Context(), t, cfg, l, withRand(bytes.NewReader(bytes.Repeat([]byte{0xa5}, 100)))); err != nil {
				t.Fatal(err)
			}
			tlv := l.sentPackets()[0].pkt.Padding[wire.STAMPBaseSize-wire.SenderHeaderSize:]
			if len(tlv) != 30 || !bytes.Equal(tlv[4:], bytes.Repeat([]byte{want}, 26)) {
				t.Errorf("padding_fill %v: %x", fill, tlv)
			}
		})
	}
}

// TestSTAMPPadding: the Extra Padding TLV of a reply is validated though the
// test asked for no other (RFC 8972 §4), and it is filled with pseudorandom
// octets (§4.1).
func TestSTAMPPadding(t *testing.T) {
	for _, tt := range []struct {
		name  string
		stamp func(uint32, []byte)
		want  STAMPTLVCount
	}{
		{"answered", func(_ uint32, tlvs []byte) { tlvs[0] = 0 }, STAMPTLVCount{Answered: 2}},
		{"copied", func(uint32, []byte) {}, STAMPTLVCount{NotUnderstood: 2}},
		{"malformed", func(_ uint32, tlvs []byte) { tlvs[0] = 0xc0 }, STAMPTLVCount{Malformed: 2}},
		{"integrity", func(_ uint32, tlvs []byte) { tlvs[0] = 0xa0 }, STAMPTLVCount{NotVerified: 2}},
		{"twamp reflector", nil, STAMPTLVCount{Missing: 2}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newLink()
				l.stamp = tt.stamp
				cfg := testConfig(2)
				cfg.STAMP, cfg.Padding = true, 100
				sum, rec, err := startRun(t.Context(), t, cfg, l)
				if err != nil {
					t.Fatal(err)
				}
				tt.want.Type = wire.TLVExtraPadding
				if s := sum.STAMP; sum.Received != 2 || !slices.Equal(s.TLVs, []STAMPTLVCount{tt.want}) || s.Authenticated {
					t.Errorf("received %d, summary %+v", sum.Received, s)
				}
				if r := rec.packets[0].STAMP; len(r.TLVs) != 1 || r.TLVs[0].Type != wire.TLVExtraPadding {
					t.Errorf("reply %+v", r)
				}
				// 14 octets of the header that sentPackets knows, 30 of the
				// base and 4 of the TLV.
				if fill := l.sentPackets()[0].pkt.Padding[34:]; len(fill) != 96 || bytes.Count(fill, []byte{0}) > 48 {
					t.Errorf("padding %x", fill)
				}
			})
		})
	}
}

// TestSTAMPAuthenticated: the authenticated mode of STAMP with a reflector
// that knows the key, and with others.
func TestSTAMPAuthenticated(t *testing.T) {
	key := []byte("0123456789abcdef")
	facts := func(auth *wire.STAMPAuth) func(uint32, []byte) {
		return func(seq uint32, tlvs []byte) {
			f := wire.TLVFacts{TOS: 0, OnlyDSCP: -1, Auth: auth, Authenticated: true, RequestSeq: seq, ReplySeq: seq}
			f.ReflectTLVs(tlvs)
		}
	}
	good, other := wire.NewSTAMPAuth(key), wire.NewSTAMPAuth([]byte("another"))
	cos, hmac, padding := wire.TLVClassOfService, wire.TLVHMAC, wire.TLVExtraPadding
	for _, tt := range []struct {
		name           string
		base, tlvs     *wire.STAMPAuth
		received, auth uint64
		malformed      uint64
		want           [3]STAMPTLVCount
	}{
		{"same key", good, good, 2, 0, 0, [3]STAMPTLVCount{{Type: cos, Answered: 2}, {Type: hmac, Answered: 2}, {Type: padding, Answered: 2}}},
		{"another key for the base", other, good, 0, 2, 0, [3]STAMPTLVCount{{Type: cos}, {Type: hmac}, {Type: padding}}},
		{"another key for the TLVs", good, other, 2, 0, 0, [3]STAMPTLVCount{{Type: cos, NotVerified: 2}, {Type: hmac, NotVerified: 2}, {Type: padding, NotVerified: 2}}},
		{"no key for the TLVs", good, nil, 2, 0, 0, [3]STAMPTLVCount{{Type: cos, NotUnderstood: 2}, {Type: hmac, NotUnderstood: 2}, {Type: padding, NotUnderstood: 2}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newLink()
				l.stamp, l.stampAuth, l.tos = facts(tt.tlvs), tt.base, 46<<2|3
				cfg := testConfig(2)
				cfg.STAMP, cfg.STAMPAuthenticated, cfg.STAMPKey, cfg.SSID, cfg.Padding = true, true, key, 7, 12
				cfg.STAMPTLVs = wire.TLVRequest{Types: []wire.TLVType{cos}, ReplyDSCP: 46}
				sum, _, err := startRun(t.Context(), t, cfg, l)
				if err != nil {
					t.Fatal(err)
				}
				if p := l.sentPackets()[0]; p.len != 112+8+20+12 {
					t.Errorf("packets of %d octets", p.len)
				}
				if sum.Received != tt.received || sum.AuthFailed != tt.auth || sum.Malformed != tt.malformed || sum.STAMP.SSIDNotReturned != 0 {
					t.Errorf("received %d, failed %d, malformed %d", sum.Received, sum.AuthFailed, sum.Malformed)
				}
				if s := sum.STAMP; !s.Authenticated || !slices.Equal(s.TLVs, tt.want[:]) || s.ReplyCE != tt.want[0].Answered {
					t.Errorf("summary %+v", s)
				}
			})
		})
	}
	// A reply of the unauthenticated mode is not one of the session. It has a
	// part of the Sender Sequence Number where the SSID would be, which must
	// not make it one of another session.
	for _, ssid := range []uint16{0, 2} {
		synctest.Test(t, func(t *testing.T) {
			l := newLink()
			l.stamp = func(uint32, []byte) {}
			l.tamper = func(b []byte) { clear(b[26:28]); b[27] = 1 }
			cfg := testConfig(1)
			cfg.STAMP, cfg.STAMPAuthenticated, cfg.STAMPKey, cfg.SSID, cfg.Padding = true, true, key, ssid, 0
			sum, _, err := startRun(t.Context(), t, cfg, l)
			if err != nil || sum.Received != 0 || sum.AuthFailed != 1 || sum.ForeignSource != 0 {
				t.Errorf("SSID %d: %v: received %d, failed %d, foreign %d", ssid, err, sum.Received, sum.AuthFailed, sum.ForeignSource)
			}
		})
	}
}

// TestSTAMPLossDirection: the two sequence numbers of a stateful STAMP
// reflector tell on which way a packet was lost, once a window without loss
// has shown where the reflector stands (RFC 8762 §4).
func TestSTAMPLossDirection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLink()
		l.stamp = func(uint32, []byte) {}
		l.behave = func(seq uint32) behavior {
			switch seq {
			case 12, 14:
				return behavior{drop: true}
			case 16:
				return behavior{fwd: 5 * time.Millisecond, rev: time.Second}
			}
			return normal
		}
		cfg := testConfig(0)
		cfg.STAMP, cfg.Window, cfg.Timeout = true, time.Second, 500*time.Millisecond
		ctx, cancel := context.WithTimeout(t.Context(), 2950*time.Millisecond)
		defer cancel()
		_, rec, _ := startRun(ctx, t, cfg, l)
		if len(rec.summaries) < 2 {
			t.Fatalf("%d windows", len(rec.summaries))
		}
		if s := rec.summaries[1]; s.Lost != 3 || !s.LossSplitValid || s.LostForward != 2 || s.LostReverse != 1 {
			t.Errorf("lost %d: split %v, %d forward, %d back", s.Lost, s.LossSplitValid, s.LostForward, s.LostReverse)
		}
	})
}

// TestSTAMPHMACTLV: an HMAC TLV in the unauthenticated mode, sealed anew for
// each packet and its counter.
func TestSTAMPHMACTLV(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		auth := wire.NewSTAMPAuth([]byte{1})
		l := newLink()
		l.stamp = func(seq uint32, tlvs []byte) {
			f := wire.TLVFacts{TOS: 0, OnlyDSCP: -1, Counted: true, Auth: auth, RequestSeq: seq, ReplySeq: seq}
			f.ReflectTLVs(tlvs)
		}
		cfg := testConfig(3)
		cfg.STAMP, cfg.STAMPKey, cfg.Padding = true, []byte{1}, 0
		cfg.STAMPTLVs = wire.TLVRequest{Types: []wire.TLVType{wire.TLVDirectMeasurement}, HMAC: true}
		sum, _, err := startRun(t.Context(), t, cfg, l)
		want := []STAMPTLVCount{{Type: wire.TLVDirectMeasurement, Answered: 3}, {Type: wire.TLVHMAC, Answered: 3}}
		if err != nil || !slices.Equal(sum.STAMP.TLVs, want) || sum.STAMP.DirectMeasurement.SenderTx != 3 {
			t.Errorf("%v: %+v", err, sum.STAMP)
		}
	})
}

// TestStopOnZeroSSID: the run ends with the first reply without an SSID when
// it is told to (RFC 8972 §3), and only when it sends one.
func TestStopOnZeroSSID(t *testing.T) {
	for _, tt := range []struct {
		name string
		ssid uint16
		stop bool
		err  error
		sent uint64
	}{
		{"stop", 7, true, ErrSSIDNotReturned, 1},
		{"continue", 7, false, nil, 5},
		{"no SSID sent", 0, true, nil, 5},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cfg := testConfig(5)
				cfg.STAMP, cfg.SSID, cfg.StopOnZeroSSID = true, tt.ssid, tt.stop
				sum, rec, err := startRun(t.Context(), t, cfg, newLink())
				if !errors.Is(err, tt.err) || sum.Sent != tt.sent || sum.Aborted != (tt.err != nil) || len(rec.summaries) != 1 {
					t.Errorf("%v, %+v", err, sum)
				}
				if want := min(uint64(tt.ssid), 1) * sum.Received; sum.STAMP.SSIDNotReturned != want {
					t.Errorf("%d replies without the SSID, want %d", sum.STAMP.SSIDNotReturned, want)
				}
			})
		})
	}
}

// TestSTAMPAuthenticationConfig: what New refuses.
func TestSTAMPAuthenticationConfig(t *testing.T) {
	for name, set := range map[string]func(*Config){
		"authenticated without stamp": func(c *Config) { c.STAMPAuthenticated, c.STAMPKey = true, []byte{1} },
		"authenticated without a key": func(c *Config) { c.STAMP, c.STAMPAuthenticated = true, true },
		"hmac tlv without stamp":      func(c *Config) { c.STAMPTLVs.HMAC, c.STAMPKey = true, []byte{1} },
		"hmac tlv without a key":      func(c *Config) { c.STAMP, c.STAMPTLVs.HMAC = true, true },
	} {
		cfg := testConfig(1)
		set(&cfg)
		if _, err := New(cfg, WithConn(newLink())); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
