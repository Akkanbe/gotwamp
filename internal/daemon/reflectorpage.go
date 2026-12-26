package daemon

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/control/server"
	"github.com/Akkanbe/gotwamp/internal/reflector"
	"github.com/Akkanbe/gotwamp/internal/testrun"
)

const (
	// maxPageEntries caps the entries of one ListReflectorSessions response.
	// The largest entry, a Full session with IPv6 zones, takes less than 300
	// octets, so a page stays below 3 MB; gRPC clients refuse more than 4 MiB
	// by default.
	maxPageEntries = 10_000
	// maxPageToken bounds the page_token of a request. The longest one, for a
	// flow between two IPv6 addresses with zones, is well below it.
	maxPageToken = 512
)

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
			return nil, invalid("page_token is not the next_page_token of a response")
		case session != nil:
			sessions = pageAfter(sessions, *session, compareSessions)
		default:
			sessions = nil
			flows = pageAfter(flows, *flow, compareFlows)
		}
	}

	limit := maxPageEntries
	if n := req.GetLimit(); n > 0 && n < maxPageEntries {
		limit = int(n)
	}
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

// pageAfter returns the entries of the sorted list after last, which need not
// be in the list any more.
func pageAfter[E any](list []E, last E, compare func(a, b E) int) []E {
	i, found := slices.BinarySearchFunc(list, last, compare)
	if found {
		i++
	}
	return list[i:]
}

// compareSessions orders sessions by AcceptedAt and SID, neither of which
// changes.
func compareSessions(a, b server.SessionInfo) int {
	return cmp.Or(cmp.Compare(a.AcceptedAt.UnixNano(), b.AcceptedAt.UnixNano()), bytes.Compare(a.SID[:], b.SID[:]))
}

// compareFlows orders flows by FirstReceived and their addresses, none of
// which changes.
func compareFlows(a, b reflector.Flow) int {
	return cmp.Or(cmp.Compare(a.FirstReceived.UnixNano(), b.FirstReceived.UnixNano()),
		a.Source.Compare(b.Source), a.Destination.Compare(b.Destination))
}

// A page token is the sort key of the last entry of a page, in base64 since
// clients are not to read it: full/TIME/SID or light/TIME/SOURCE/DESTINATION,
// with TIME in Unix nanoseconds.

func sessionPageToken(s server.SessionInfo) string {
	return encodePageToken("full", s.AcceptedAt, hex.EncodeToString(s.SID[:]))
}

func flowPageToken(f reflector.Flow) string {
	return encodePageToken("light", f.FirstReceived, f.Source.String(), f.Destination.String())
}

func encodePageToken(kind string, at time.Time, key ...string) string {
	fields := append([]string{kind, strconv.FormatInt(at.UnixNano(), 10)}, key...)
	return base64.RawURLEncoding.EncodeToString([]byte(strings.Join(fields, "/")))
}

// parsePageToken returns the sort key of token as a session or a flow with
// nothing else set.
func parsePageToken(token string) (*server.SessionInfo, *reflector.Flow, error) {
	if len(token) > maxPageToken {
		return nil, nil, errors.New("too long")
	}
	b, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return nil, nil, err
	}
	fields := strings.Split(string(b), "/")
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
	case fields[0] == "light" && len(fields) == 4:
		src, err := netip.ParseAddrPort(fields[2])
		if err != nil {
			return nil, nil, err
		}
		dst, err := netip.ParseAddrPort(fields[3])
		if err != nil {
			return nil, nil, err
		}
		return nil, &reflector.Flow{FirstReceived: at, Source: src, Destination: dst}, nil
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
		NextSeq:          f.NextSeq,
		PacketsReceived:  f.Received,
		PacketsReflected: f.Reflected,
		FirstReceivedAt:  timestamppb.New(f.FirstReceived),
		LastReceivedAt:   timestamppb.New(f.LastReceived),
	}
}
