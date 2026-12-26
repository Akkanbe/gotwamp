package daemon

import (
	"encoding/binary"
	"math"
	"math/rand/v2"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/control/server"
	"github.com/Akkanbe/gotwamp/internal/reflector"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// pageLimit is what a gRPC client accepts by default.
const pageLimit = 4 << 20

// pageEpoch is the start of the listed sessions and flows, with nanoseconds so
// that they are encoded.
var pageEpoch = time.Unix(1_800_000_000, 999_999_999)

// pageAddr is the i-th of a series of the longest endpoints there are: an IPv6
// address without zeros and a zone of 15 octets.
func pageAddr(i int) netip.AddrPort {
	a := netip.MustParseAddr("fe80:1111:1111:1111:1111:1111:1111:1111").As16()
	binary.BigEndian.PutUint32(a[12:], 0x11111111+uint32(i))
	return netip.AddrPortFrom(netip.AddrFrom16(a).WithZone("interface-name0"), 65535)
}

// pageFlows returns n flows in random order, three of which start at a time.
func pageFlows(n int) []reflector.Flow {
	flows := make([]reflector.Flow, n)
	for i := range flows {
		at := pageEpoch.Add(time.Duration(i/3) * time.Second)
		flows[i] = reflector.Flow{
			Source: pageAddr(i), Destination: pageAddr(0), NextSeq: math.MaxUint32,
			Received: math.MaxUint64, Reflected: math.MaxUint64, FirstReceived: at, LastReceived: at,
		}
	}
	rand.Shuffle(n, func(i, j int) { flows[i], flows[j] = flows[j], flows[i] })
	return flows
}

// pageSessions is pageFlows for Full sessions.
func pageSessions(n int) []server.SessionInfo {
	sessions := make([]server.SessionInfo, n)
	for i := range sessions {
		s := server.SessionInfo{
			ControlPeer: pageAddr(i), Sender: pageAddr(i), Reflector: pageAddr(0), State: 3, Padding: math.MaxUint32, DSCP: 63,
			Timeout: math.MaxInt64, AcceptedAt: pageEpoch.Add(time.Duration(i/3) * time.Second), Security: wire.SecurityMixed,
			Stats: server.SessionStats{Received: math.MaxUint64, Reflected: math.MaxUint64, LastReceived: pageEpoch},
		}
		binary.BigEndian.PutUint32(s.SID[12:], uint32(i))
		sessions[i] = s
	}
	rand.Shuffle(n, func(i, j int) { sessions[i], sessions[j] = sessions[j], sessions[i] })
	return sessions
}

// TestReflectorPageSize: with a full flow table (light.max_flows 65,536) and
// the longest entries possible, every response stays below what gRPC clients
// accept, whatever limit the request has, and the pages hold each entry once,
// in order.
func TestReflectorPageSize(t *testing.T) {
	const nSessions, nFlows = 12_000, 65536
	sessions, flows := pageSessions(nSessions), pageFlows(nFlows)
	req := &gotwampv1.ListReflectorSessionsRequest{Limit: math.MaxUint32}
	var full []*gotwampv1.FullReflectorSession
	var light []*gotwampv1.LightFlow
	pages := 0
	for {
		resp, err := reflectorPage(req, slices.Clone(sessions), slices.Clone(flows))
		if err != nil {
			t.Fatal(err)
		}
		pages++
		if n := proto.Size(resp); n > pageLimit*3/4 {
			t.Errorf("page %d takes %d octets, too close to %d", pages, n, pageLimit)
		}
		if resp.GetFullSessionsTotal() != nSessions || resp.GetLightFlowsTotal() != nFlows {
			t.Errorf("page %d: totals %d, %d", pages, resp.GetFullSessionsTotal(), resp.GetLightFlowsTotal())
		}
		full, light = append(full, resp.GetFullSessions()...), append(light, resp.GetLightFlows()...)
		if req.PageToken = resp.GetNextPageToken(); req.PageToken == "" {
			break
		}
	}
	if pages != 8 { // 77,536 entries, 10,000 a page
		t.Errorf("%d pages, want 8", pages)
	}
	if len(full) != nSessions || len(light) != nFlows {
		t.Fatalf("%d sessions and %d flows listed", len(full), len(light))
	}
	for i, s := range full {
		if got := binary.BigEndian.Uint32(s.GetSid()[12:]); got != uint32(i) {
			t.Fatalf("session %d is at %d", got, i)
		}
	}
	for i, f := range light {
		if f.GetSource().GetAddress() != pageAddr(i).Addr().String() {
			t.Fatalf("flow %v is at %d", f.GetSource(), i)
		}
	}
}

// TestReflectorPageLimit: a page holds limit entries, Full sessions first, and
// one that ends exactly with the list has no next page.
func TestReflectorPageLimit(t *testing.T) {
	for _, tc := range []struct {
		limit       uint32
		full, light int
		more        bool
	}{
		{0, 3, 4, false},
		{1, 1, 0, true},
		{3, 3, 0, true},
		{5, 3, 2, true},
		{7, 3, 4, false},
		{8, 3, 4, false},
	} {
		resp, err := reflectorPage(&gotwampv1.ListReflectorSessionsRequest{Limit: tc.limit}, pageSessions(3), pageFlows(4))
		if err != nil {
			t.Fatal(err)
		}
		if len(resp.GetFullSessions()) != tc.full || len(resp.GetLightFlows()) != tc.light || (resp.GetNextPageToken() != "") != tc.more {
			t.Errorf("limit %d: %d sessions, %d flows, next page %q", tc.limit, len(resp.GetFullSessions()), len(resp.GetLightFlows()), resp.GetNextPageToken())
		}
	}
	resp, err := reflectorPage(&gotwampv1.ListReflectorSessionsRequest{}, nil, nil)
	if err != nil || proto.Size(resp) != 0 {
		t.Errorf("nothing to list: %v, %v", resp, err)
	}
}

// TestReflectorPageChurn: entries that end between two pages, the last one of
// the page included, neither hide nor repeat others.
func TestReflectorPageChurn(t *testing.T) {
	flows := pageFlows(10)
	first, err := reflectorPage(&gotwampv1.ListReflectorSessionsRequest{Limit: 4}, nil, flows)
	if err != nil {
		t.Fatal(err)
	}
	// reflectorPage sorted flows: 1 and 3, the last on the page, end.
	left := slices.Concat(flows[:1], flows[2:3], flows[4:])
	second, err := reflectorPage(&gotwampv1.ListReflectorSessionsRequest{PageToken: first.GetNextPageToken()}, nil, left)
	if err != nil {
		t.Fatal(err)
	}
	if lf := second.GetLightFlows(); len(lf) != 6 || lf[0].GetSource().GetAddress() != pageAddr(4).Addr().String() {
		t.Errorf("second page = %v, want flows 4 to 9", lf)
	}
}

// TestReflectorPageToken: a token that no response had is refused.
func TestReflectorPageToken(t *testing.T) {
	for _, token := range []string{
		"x", "!", strings.Repeat("A", 4*maxPageToken),
		encodePageToken("full", pageEpoch),
		encodePageToken("full", pageEpoch, "0102"),
		encodePageToken("full", pageEpoch, "not hexadecimal"),
		encodePageToken("light", pageEpoch, "192.0.2.1:1"),
		encodePageToken("light", pageEpoch, "192.0.2.1", "192.0.2.5:862"),
		encodePageToken("light", pageEpoch, "192.0.2.1:1", "x"),
		encodePageToken("other", pageEpoch, "a", "b"),
	} {
		if _, err := reflectorPage(&gotwampv1.ListReflectorSessionsRequest{PageToken: token}, nil, nil); status.Code(err) != codes.InvalidArgument {
			t.Errorf("page_token %.40q: %v, want InvalidArgument", token, err)
		}
	}
}
