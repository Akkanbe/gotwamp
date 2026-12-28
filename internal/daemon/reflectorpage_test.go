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

// pageFlows returns n flows in random order, three of which start at a time.
func pageFlows(n int) []reflector.Flow {
	flows := make([]reflector.Flow, n)
	for i := range flows {
		at := pageEpoch.Add(time.Duration(i/3) * time.Second)
		flows[i] = reflector.Flow{
			Source: pageAddr(i), Destination: pageAddr(0), Interface: strings.Repeat("i", 15), NextSeq: math.MaxUint32,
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
	slow(t, "pages of 10,000 flows")
	t.Parallel()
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
		if n := proto.Size(resp); n > maxPageOctets {
			t.Errorf("page %d takes %d octets, want at most %d", pages, n, maxPageOctets)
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

// TestReflectorPageInterfaces: flows of the same addresses in several VRFs are
// told apart by the interface, also across pages.
func TestReflectorPageInterfaces(t *testing.T) {
	names := []string{"", "vrf-a", "vrf-b"}
	var flows []reflector.Flow
	for _, n := range []string{"vrf-b", "", "vrf-a"} {
		flows = append(flows, reflector.Flow{Source: pageAddr(1), Destination: pageAddr(0), Interface: n, FirstReceived: pageEpoch})
	}
	req := &gotwampv1.ListReflectorSessionsRequest{Limit: 1}
	for i, want := range names {
		resp, err := reflectorPage(req, nil, slices.Clone(flows))
		if err != nil {
			t.Fatal(err)
		}
		if lf := resp.GetLightFlows(); len(lf) != 1 || lf[0].GetInterface() != want {
			t.Fatalf("page %d = %v, want the flow on %q", i, lf, want)
		}
		req.PageToken = resp.GetNextPageToken()
	}
	if req.PageToken != "" {
		t.Error("a page follows the last flow")
	}
}

// TestReflectorPageSSIDs: STAMP sessions of the same addresses are told apart
// by the SSID, also across pages.
func TestReflectorPageSSIDs(t *testing.T) {
	var flows []reflector.Flow
	for _, ssid := range []uint16{65535, 0, 7} {
		flows = append(flows, reflector.Flow{Source: pageAddr(1), Destination: pageAddr(0), SSID: ssid, FirstReceived: pageEpoch})
	}
	req := &gotwampv1.ListReflectorSessionsRequest{Limit: 1}
	for i, want := range []uint32{0, 7, 65535} {
		resp, err := reflectorPage(req, nil, slices.Clone(flows))
		if err != nil {
			t.Fatal(err)
		}
		if lf := resp.GetLightFlows(); len(lf) != 1 || lf[0].GetSsid() != want {
			t.Fatalf("page %d = %v, want the flow with SSID %d", i, lf, want)
		}
		req.PageToken = resp.GetNextPageToken()
	}
	if req.PageToken != "" {
		t.Error("a page follows the last flow")
	}
}

// TestReflectorPageToken: a token that no response had is refused.
func TestReflectorPageToken(t *testing.T) {
	for _, token := range []string{
		"x", "!", strings.Repeat("A", 4*maxPageToken),
		encodePageToken("full", unixNano(pageEpoch)),
		encodePageToken("full", unixNano(pageEpoch), "0102"),
		encodePageToken("full", unixNano(pageEpoch), "not hexadecimal"),
		encodePageToken("light", unixNano(pageEpoch), "192.0.2.1:1"),
		encodePageToken("light", unixNano(pageEpoch), "192.0.2.1:1", "192.0.2.5:862"),
		encodePageToken("light", unixNano(pageEpoch), "192.0.2.1:1", "192.0.2.5:862", ""), // without an SSID
		encodePageToken("light", unixNano(pageEpoch), "192.0.2.1:1", "192.0.2.5:862", "", "65536"),
		encodePageToken("light", unixNano(pageEpoch), "192.0.2.1", "192.0.2.5:862", "", "0"),
		encodePageToken("light", unixNano(pageEpoch), "192.0.2.1:1", "x", "", "0"),
		encodePageToken("other", unixNano(pageEpoch), "a", "b"),
	} {
		if _, err := reflectorPage(&gotwampv1.ListReflectorSessionsRequest{PageToken: token}, nil, nil); status.Code(err) != codes.InvalidArgument {
			t.Errorf("page_token %.40q: %v, want InvalidArgument", token, err)
		}
	}
}

// FuzzReflectorPageToken: a page token comes from the client. Whatever it
// holds is refused or read as the key of an entry, and a key that was read
// makes the token of the same key again.
func FuzzReflectorPageToken(f *testing.F) {
	f.Add("")
	f.Add("!")
	f.Add(sessionPageToken(server.SessionInfo{AcceptedAt: pageEpoch, SID: wire.SID{1, 2, 3}}))
	f.Add(flowPageToken(reflector.Flow{
		FirstReceived: pageEpoch, Source: netip.MustParseAddrPort("192.0.2.1:1"),
		Destination: netip.MustParseAddrPort("[2001:db8::5%eth0]:862"), Interface: "eth0", SSID: 7,
	}))
	f.Add(encodePageToken("light", "-1", "192.0.2.1:1", "192.0.2.5:862", "", "65536"))
	f.Fuzz(func(t *testing.T, token string) {
		s, flow, err := parsePageToken(token)
		switch {
		case err != nil:
			return
		case (s == nil) == (flow == nil):
			t.Fatalf("token %q is the key of a session (%v) and of a flow (%v), or of neither", token, s, flow)
		case s != nil:
			again, _, err := parsePageToken(sessionPageToken(*s))
			if err != nil || !again.AcceptedAt.Equal(s.AcceptedAt) || again.SID != s.SID {
				t.Fatalf("token %q read as %+v, whose token reads as %+v, %v", token, s, again, err)
			}
		default:
			_, again, err := parsePageToken(flowPageToken(*flow))
			if err != nil || compareFlows(*again, *flow) != 0 {
				t.Fatalf("token %q read as %+v, whose token reads as %+v, %v", token, flow, again, err)
			}
		}
	})
}
