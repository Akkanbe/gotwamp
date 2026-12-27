//declscope:namespace run // runs over the in-memory link of run_test.go

package sender

import (
	"errors"
	"net/netip"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"time"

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
		l.writeErr = func(seq uint32, _ int) error {
			if seq == 1 {
				return errors.New("not sent")
			}
			return nil
		}
		l.stamp = func(seq uint32, tlvs []byte) {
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
		// the reflector did not take 34 at all.
		if s.SSIDNotReturned != 0 || s.LocationChanges != 1 || s.ReplyDSCPRefused != 1 || s.ReplyDSCPRemarked != 2 {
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
