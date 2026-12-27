//declscope:namespace light

package reflector

import (
	"github.com/Akkanbe/gotwamp/internal/tstamp"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// This file is what the Light reflector does with STAMP packets beyond the
// base packet (SPEC §6.7): the authenticated mode (RFC 8762 §4.4, ADR 0025),
// the sessions told apart by SSID (RFC 8972 §3) and the answers to the TLVs
// (RFC 8972 §4).

// lightRequest is what the reflector reads of a test packet before it writes
// the reply over it.
type lightRequest struct {
	seq uint32
	// ptpv2 tells the format of the timestamp.
	ptpv2 bool
	// ssid identifies the session beside the addresses.
	ssid uint16
	// key protects the reply; nil when there is no key for the session.
	key *replySealer
}

// stampKeyring holds the keys that one listener goroutine has used, set up for
// computing HMACs.
type stampKeyring struct {
	keys     STAMPKeys
	bySSID   map[uint16]*replySealer
	fallback *replySealer
}

// of returns the key of the session ssid, or nil when it has none.
func (r *stampKeyring) of(ssid uint16) *replySealer {
	if k, ok := r.bySSID[ssid]; ok {
		return k
	}
	if key, ok := r.keys.BySSID[ssid]; ok {
		if r.bySSID == nil {
			r.bySSID = make(map[uint16]*replySealer)
		}
		k := &replySealer{stampAuth: wire.NewSTAMPAuth(key)}
		r.bySSID[ssid] = k
		return k
	}
	if r.fallback == nil && r.keys.Default != nil {
		r.fallback = &replySealer{stampAuth: wire.NewSTAMPAuth(r.keys.Default)}
	}
	return r.fallback
}

// readRequest reads the base packet of the test packet b, which in the
// authenticated mode of STAMP must first pass its HMAC, "verified as early as
// possible" (RFC 8762 §4.4). ok is false for a packet to drop, for reason.
//
//declscope:shared // handle (light.go) calls it for every packet
func (l *Light) readRequest(b []byte, keys *stampKeyring) (req lightRequest, reason DropReason, ok bool) {
	if len(b) > l.cfg.MaxPacketSize {
		return req, DropMalformed, false
	}
	if l.cfg.STAMPAuthenticated {
		var p wire.STAMPSenderPacket
		if p.DecodeAuth(b) != nil {
			return req, DropMalformed, false
		}
		k := keys.of(p.SSID)
		if k == nil || k.stampAuth.OpenBase(b) != nil {
			return req, DropAuth, false
		}
		return lightRequest{seq: p.Seq, ptpv2: p.ErrorEstimate.PTP(), ssid: p.SSID, key: k}, 0, true
	}
	var p wire.SenderPacket
	if p.Decode(b) != nil {
		return req, DropMalformed, false
	}
	req = lightRequest{seq: p.Seq, ptpv2: p.ErrorEstimate.PTP(), ssid: l.sessionSSID(b)}
	req.key = keys.of(req.ssid)
	return req, 0, true
}

// stampBase returns the length of the STAMP base packets.
//
//declscope:shared // handle (light.go) finds the TLVs behind them
func (l *Light) stampBase() int {
	if l.cfg.STAMPAuthenticated {
		return wire.STAMPAuthBaseSize
	}
	return wire.STAMPBaseSize
}

// sessionSSID returns the SSID of an unauthenticated request that identifies its session
// beside the addresses, or 0.
//
// A TWAMP Light sender has padding at the offsets of the SSID, which may
// differ in every packet: taken for an SSID it would start a flow, and a
// sequence, per packet. So the SSID counts only in a packet that is a STAMP
// one for all that can be seen: at least the 44-octet base, with the octets
// after the SSID, which the Session-Sender must zero (RFC 8762 §4.2.1), zero.
func (l *Light) sessionSSID(request []byte) uint16 {
	if !l.cfg.STAMP || len(request) < wire.STAMPBaseSize {
		return 0
	}
	for _, b := range request[wire.SenderHeaderSize+2 : wire.STAMPBaseSize] {
		if b != 0 {
			return 0
		}
	}
	return wire.STAMPSSID(request)
}

// answerTLVs answers the TLVs in b, the octets after the base packet of a
// reply (RFC 8972 §4), and returns the TOS of the reply: tos, or what a Class
// of Service TLV asks for.
//
// The policy for the latter is the DSCP policy: a sender whose DSCP is copied
// chooses the class of the reply already, and with DSCPFixed only the fixed
// DSCP is permitted.
func (l *Light) answerTLVs(b []byte, req lightRequest, k flowKey, p flowPacket, c replyClock, rx tstamp.RxMeta, tos int) int {
	if !wire.HasTLVs(b) {
		return tos
	}
	f := wire.TLVFacts{
		// A UDP socket does not see the source MAC address. dst is the
		// wildcard where the socket could not tell the destination.
		Location:       wire.Location{DestinationPort: k.dst.Port(), SourcePort: k.src.Port(), Source: k.src.Addr()},
		ReportLocation: !l.cfg.STAMPHideLocation,
		// T3 is taken in user space, whatever T2 is.
		Timestamps: wire.TimestampInfo{SyncIn: c.source, MethodIn: wire.TimestampSWLocal, SyncOut: c.source, MethodOut: wire.TimestampSWLocal},
		TOS:        rx.TOS,
		OnlyDSCP:   -1,
		// "In-profile" are the test packets of the session itself. The
		// counters of the TLV wrap at 32 bits. The reply counts itself, as
		// S_TxC counts the packet that carries it.
		Counted:     p.stateful,
		Received:    uint32(p.received),      //nolint:gosec // G115: wraps
		Transmitted: uint32(p.reflected + 1), //nolint:gosec // G115: wraps

		Authenticated: l.cfg.STAMPAuthenticated, RequestSeq: req.seq, ReplySeq: p.seq,
	}
	if req.key != nil {
		f.Auth = req.key.stampAuth
	}
	if a := k.dst.Addr(); !a.IsUnspecified() {
		f.Location.Destination = a
	}
	if rx.Hardware {
		f.Timestamps.MethodIn = wire.TimestampHWAssist
	}
	if l.cfg.DSCPPolicy == DSCPFixed {
		f.OnlyDSCP = int(l.cfg.DSCPFixed)
	}
	// "If the Session-Reflector is in the stateless mode …, it MUST zero the
	// Sequence Number and Follow-Up Timestamp fields" (RFC 8972 §4.7).
	if l.cfg.Sequence != SequenceCopySender && !p.last.at.IsZero() {
		f.FollowUp = wire.FollowUp{Seq: p.last.seq, Timestamp: c.format.Encode(p.last.at), Method: wire.TimestampSWLocal}
	}
	if dscp := f.ReflectTLVs(b); dscp >= 0 && l.cfg.DSCPPolicy != DSCPFixed {
		return dscp << 2
	}
	return tos
}
