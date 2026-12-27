package daemon

import (
	"bytes"
	"cmp"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/control/server"
	"github.com/Akkanbe/gotwamp/internal/reflector"
	"github.com/Akkanbe/gotwamp/internal/testrun"
)

// maxPageEntries caps the entries of one ListReflectorSessions response.
// The largest entry, a Full session with IPv6 zones, takes less than 300
// octets, so a page stays below 3 MB; gRPC clients refuse more than 4 MiB
// by default.
const maxPageEntries = 10_000

// reflectorPage builds the ListReflectorSessions response to req from all the
// sessions and flows of the kind it asks for, which it sorts. The order is by
// start, so that the flows of long-running measurements come before those of a
// flood that began later, and a page token names the last entry of its page
// rather than an offset, which entries ending in between would shift.
//
//declscope:shared // ListReflectorSessions answers with it
func reflectorPage(req *gotwampv1.ListReflectorSessionsRequest, sessions []server.SessionInfo, flows []reflector.Flow) (*gotwampv1.ListReflectorSessionsResponse, error) {
	resp := &gotwampv1.ListReflectorSessionsResponse{
		FullSessionsTotal: count32(len(sessions)),
		LightFlowsTotal:   count32(len(flows)),
	}
	slices.SortFunc(sessions, compareSessions)
	slices.SortFunc(flows, compareFlows)
	if token := req.GetPageToken(); token != "" {
		session, flow, err := parsePageToken(token)
		switch {
		case err != nil:
			return nil, errPageToken()
		case session != nil:
			sessions = pageAfter(sessions, *session, compareSessions)
		default:
			sessions = nil
			flows = pageAfter(flows, *flow, compareFlows)
		}
	}

	limit := pageLimit(req.GetLimit(), maxPageEntries)
	left := len(sessions) + len(flows) - limit
	sessions = sessions[:min(len(sessions), limit)]
	flows = flows[:min(len(flows), limit-len(sessions))]
	for _, s := range sessions {
		resp.FullSessions = append(resp.FullSessions, fullSessionProto(s))
	}
	for _, f := range flows {
		resp.LightFlows = append(resp.LightFlows, lightFlowProto(f))
	}
	switch {
	case left <= 0:
	case len(flows) > 0:
		resp.NextPageToken = flowPageToken(flows[len(flows)-1])
	default:
		resp.NextPageToken = sessionPageToken(sessions[len(sessions)-1])
	}
	return resp, nil
}

// compareSessions orders sessions by AcceptedAt and SID, neither of which
// changes.
func compareSessions(a, b server.SessionInfo) int {
	return cmp.Or(cmp.Compare(a.AcceptedAt.UnixNano(), b.AcceptedAt.UnixNano()), bytes.Compare(a.SID[:], b.SID[:]))
}

// compareFlows orders flows by FirstReceived, their addresses, their interface
// and their SSID, none of which changes.
func compareFlows(a, b reflector.Flow) int {
	return cmp.Or(cmp.Compare(a.FirstReceived.UnixNano(), b.FirstReceived.UnixNano()),
		a.Source.Compare(b.Source), a.Destination.Compare(b.Destination), cmp.Compare(a.Interface, b.Interface), cmp.Compare(a.SSID, b.SSID))
}

// The page tokens: full/TIME/SID or
// light/TIME/SOURCE/DESTINATION/INTERFACE/SSID, with TIME in Unix nanoseconds.

func sessionPageToken(s server.SessionInfo) string {
	return encodePageToken("full", unixNano(s.AcceptedAt), hex.EncodeToString(s.SID[:]))
}

func flowPageToken(f reflector.Flow) string {
	return encodePageToken("light", unixNano(f.FirstReceived), f.Source.String(), f.Destination.String(), f.Interface, strconv.Itoa(int(f.SSID)))
}

func unixNano(t time.Time) string { return strconv.FormatInt(t.UnixNano(), 10) }

// parsePageToken returns the sort key of token as a session or a flow with
// nothing else set.
func parsePageToken(token string) (*server.SessionInfo, *reflector.Flow, error) {
	fields, err := decodePageToken(token)
	if err != nil {
		return nil, nil, err
	}
	if len(fields) < 3 {
		return nil, nil, errors.New("too few fields")
	}
	ns, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil {
		return nil, nil, err
	}
	at := time.Unix(0, ns)
	switch {
	case fields[0] == "full" && len(fields) == 3:
		s := &server.SessionInfo{AcceptedAt: at}
		sid, err := hex.DecodeString(fields[2])
		if err != nil || len(sid) != len(s.SID) {
			return nil, nil, fmt.Errorf("bad SID %q", fields[2])
		}
		copy(s.SID[:], sid)
		return s, nil, nil
	case fields[0] == "light" && len(fields) == 6:
		src, err := netip.ParseAddrPort(fields[2])
		if err != nil {
			return nil, nil, err
		}
		dst, err := netip.ParseAddrPort(fields[3])
		if err != nil {
			return nil, nil, err
		}
		ssid, err := strconv.ParseUint(fields[5], 10, 16)
		if err != nil {
			return nil, nil, err
		}
		return nil, &reflector.Flow{FirstReceived: at, Source: src, Destination: dst, Interface: fields[4], SSID: uint16(ssid)}, nil
	}
	return nil, nil, errors.New("unknown form")
}

func fullSessionProto(s server.SessionInfo) *gotwampv1.FullReflectorSession {
	return &gotwampv1.FullReflectorSession{
		Sid:              s.SID[:],
		ControlPeer:      testrun.Endpoint(s.ControlPeer),
		Sender:           testrun.Endpoint(s.Sender),
		Reflector:        testrun.Endpoint(s.Reflector),
		State:            gotwampv1.FullSessionState(s.State), //nolint:gosec // G115: the states share their numbers
		Padding:          s.Padding,
		Dscp:             uint32(s.DSCP),
		Timeout:          durationpb.New(s.Timeout),
		AcceptedAt:       timestamppb.New(s.AcceptedAt),
		PacketsReceived:  s.Stats.Received,
		PacketsReflected: s.Stats.Reflected,
		LastReceivedAt:   optTimestamp(s.Stats.LastReceived),
		Security:         sessionSecurity(s.Security),
	}
}

func lightFlowProto(f reflector.Flow) *gotwampv1.LightFlow {
	return &gotwampv1.LightFlow{
		Source:           testrun.Endpoint(f.Source),
		Destination:      testrun.Endpoint(f.Destination),
		Interface:        f.Interface,
		Ssid:             uint32(f.SSID),
		NextSeq:          f.NextSeq,
		PacketsReceived:  f.Received,
		PacketsReflected: f.Reflected,
		FirstReceivedAt:  timestamppb.New(f.FirstReceived),
		LastReceivedAt:   timestamppb.New(f.LastReceived),
	}
}
