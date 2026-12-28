package daemon

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/profile"
	"github.com/Akkanbe/gotwamp/internal/schedule"
)

// sessionPageName is the name of the i-th session, of the longest there are.
func sessionPageName(i int) string { return fmt.Sprintf("%s%08d", strings.Repeat("s", 55), i) }

// pagedSessions returns n sessions as the scheduler lists them, by name.
func pagedSessions(n int) []schedule.Status {
	l := make([]schedule.Status, n)
	for i := range l {
		l[i].Spec.Name = sessionPageName(i)
	}
	return l
}

// namedView is a view with nothing but the name.
func namedView(s schedule.Status) *gotwampv1.Session {
	return &gotwampv1.Session{Spec: &gotwampv1.SessionSpec{Name: s.Spec.Name}}
}

// sessionPageStrings are the longest values of the strings and octets of a
// Session. Those of message have no limit; it holds a target twice.
var sessionPageStrings = map[protoreflect.Name]string{
	"name":           sessionPageName(0),
	"session":        sessionPageName(0),
	"target":         strings.Repeat(strings.Repeat("t", 49)+".", 5) + "ttt",
	"source_address": "1111:1111:1111:1111:1111:1111:255.255.255.255",
	"address":        pageAddr(0).Addr().String(),
	"profile":        slices.MaxFunc(profile.Names(), func(a, b string) int { return len(a) - len(b) }),
	"interface":      strings.Repeat("i", 15),
	"key_id":         strings.Repeat("k", 80),
	"run_id":         strings.Repeat("R", 26),
	"sid":            strings.Repeat("S", 16),
	"control_group":  strings.Repeat("g", 63),
	"group":          strings.Repeat("g", 63),
	"detail":         strings.Repeat("d", 640),
	"message":        strings.Repeat("m", 640),
	"thresholds":     strings.Repeat("t", 256),
	"condition":      strings.Repeat("c", 256/sessionPageThresholds),
	"metric":         "jitter.pdv_rtt_p999",
	"source_mac":     strings.Repeat("M", 8),
}

// sessionPageThresholds is the most conditions a session can have.
const sessionPageThresholds = 16

// fillSession sets every field of m to the value that takes the most octets,
// those of fields added later included.
//
//declscope:shared // the tests of the stats pages fill a summary with it
func fillSession(t *testing.T, m protoreflect.Message) {
	t.Helper()
	switch d := m.Interface().(type) {
	case *durationpb.Duration:
		proto.Merge(d, durationpb.New(math.MinInt64))
		return
	case *timestamppb.Timestamp:
		proto.Merge(d, timestamppb.New(pageEpoch))
		return
	}
	fields := m.Descriptor().Fields()
	for i := range fields.Len() {
		f := fields.Get(i)
		switch {
		case f.IsMap(): // the labels
			labels := m.Mutable(f).Map()
			for k := range 8 {
				key := protoreflect.ValueOfString(fmt.Sprintf("label_%057d", k)).MapKey()
				labels.Set(key, protoreflect.ValueOfString(strings.Repeat("v", 256)))
			}
		case f.IsList() && f.Message() != nil:
			// The outcomes of the thresholds, or the STAMP TLVs of the
			// summary: one for each value of the enum.
			n := sessionPageThresholds
			if f.Message() == (&gotwampv1.StampSummary_Tlv{}).ProtoReflect().Descriptor() {
				n = gotwampv1.StampTlv(0).Descriptor().Values().Len() - 1
			}
			for range n {
				fillSession(t, m.Mutable(f).List().AppendMutable().Message())
			}
		case f.IsList() && f.Name() == "reasons": // those of an unusable one-way delay
			for range 5 {
				m.Mutable(f).List().Append(protoreflect.ValueOfEnum(f.Enum().Values().Get(1).Number()))
			}
		case f.IsList() && f.Name() == "sessions": // those on the same control connection
			for range maxListedPeers {
				m.Mutable(f).List().Append(protoreflect.ValueOfString(strings.Repeat("s", 63)))
			}
		case f.IsList(): // the extensions, each at most once
			list := m.Mutable(f).List()
			for v := 1; v < f.Enum().Values().Len(); v++ {
				list.Append(protoreflect.ValueOfEnum(f.Enum().Values().Get(v).Number()))
			}
		case f.Name() == "compare": // refused in a session (TestCheckSessionRequest)
		case f.Message() != nil:
			fillSession(t, m.Mutable(f).Message())
		default:
			m.Set(f, sessionPageValue(t, f))
		}
	}
}

// sessionPageValue is the longest value of the scalar field f.
func sessionPageValue(t *testing.T, f protoreflect.FieldDescriptor) protoreflect.Value {
	t.Helper()
	switch f.Kind() {
	case protoreflect.BoolKind:
		return protoreflect.ValueOfBool(true)
	case protoreflect.EnumKind:
		return protoreflect.ValueOfEnum(f.Enum().Values().Get(1).Number())
	case protoreflect.Uint32Kind:
		return protoreflect.ValueOfUint32(math.MaxUint32)
	case protoreflect.Uint64Kind:
		return protoreflect.ValueOfUint64(math.MaxUint64)
	case protoreflect.Int64Kind:
		return protoreflect.ValueOfInt64(-1)
	case protoreflect.DoubleKind:
		return protoreflect.ValueOfFloat64(1)
	case protoreflect.StringKind, protoreflect.BytesKind:
		s, ok := sessionPageStrings[f.Name()]
		if !ok {
			t.Fatalf("no longest value of %s", f.FullName())
		}
		if f.Kind() == protoreflect.BytesKind {
			return protoreflect.ValueOfBytes([]byte(s))
		}
		return protoreflect.ValueOfString(s)
	default:
		t.Fatalf("%s: unexpected kind %v", f.FullName(), f.Kind())
		return protoreflect.Value{}
	}
}

// shallowCopy returns a message with the values of the fields of m, which it
// shares with m.
func shallowCopy[M proto.Message](m M) M {
	c := m.ProtoReflect().New()
	m.ProtoReflect().Range(func(f protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		c.Set(f, v)
		return true
	})
	return c.Interface().(M)
}

// TestSessionPageSize: with as many sessions as daemon.limits.max_sessions
// allows by default, each with the longest definition and a full last result,
// every response but the last is full, by its sessions or its octets, and stays well below what gRPC clients accept,
// and the pages hold each session once, in order.
func TestSessionPageSize(t *testing.T) {
	slow(t, "10,000 sessions of the largest size")
	t.Parallel()
	longest := &gotwampv1.Session{}
	fillSession(t, longest.ProtoReflect())
	def := config.Default().Sender.Defaults
	if err := config.ValidateSession(&config.Session{
		Name: longest.GetSpec().GetName(), Target: longest.GetSpec().GetSpec().GetTarget(), Source: longest.GetSpec().GetSpec().GetSourceAddress(),
		Labels: longest.GetSpec().GetLabels(), Schedule: config.Schedule{Type: "continuous", Window: time.Minute}, TestParams: def,
	}); err != nil {
		t.Fatalf("the longest session is not a valid one: %v", err)
	}
	t.Logf("the longest session takes %d octets", proto.Size(longest))

	total := config.Default().Daemon.Limits.MaxSessions
	sessions := pagedSessions(total)
	req := &gotwampv1.ListSessionsRequest{Limit: math.MaxUint32}
	view := func(s schedule.Status) *gotwampv1.Session {
		v := shallowCopy(longest) // a deep one takes most of the time
		v.Spec = shallowCopy(longest.GetSpec())
		v.Spec.Name = s.Spec.Name
		return v
	}
	longestSize, listed := proto.Size(longest), 0
	for more := true; more; {
		resp, err := sessionPage(req, sessions, view)
		if err != nil {
			t.Fatal(err)
		}
		octets := proto.Size(resp)
		if octets > maxPageOctets {
			t.Errorf("the page after %d sessions takes %d octets, want at most %d", listed, octets, maxPageOctets)
		}
		// A page ends early only when the next session might not fit.
		n, want := len(resp.GetSessions()), min(maxPageSessions, total-listed)
		full := octets+longestSize+pageFraming+n*sessionFraming > maxPageOctets
		if n > want || n < want && !full || resp.GetSessionsTotal() != uint32(total) {
			t.Fatalf("the page after %d sessions holds %d of %d, want %d of %d", listed, n, resp.GetSessionsTotal(), want, total)
		}
		for _, s := range resp.GetSessions() {
			if s.GetSpec().GetName() != sessionPageName(listed) {
				t.Fatalf("session %s is at %d", s.GetSpec().GetName(), listed)
			}
			listed++
		}
		req.PageToken = resp.GetNextPageToken()
		more = req.PageToken != ""
	}
	if listed != total {
		t.Errorf("%d sessions listed, want %d", listed, total)
	}
}

// TestSessionPageOversized: sessions with values that have no limit, such as
// label names, end a page early instead of exceeding its size, and one that
// exceeds it alone is still listed.
func TestSessionPageOversized(t *testing.T) {
	sizes := []int{1 << 20, 1 << 20, 1 << 20, 10, maxPageOctets, 10}
	view := func(s schedule.Status) *gotwampv1.Session {
		v := namedView(s)
		i := slices.IndexFunc(pagedSessions(len(sizes)), func(o schedule.Status) bool { return o.Spec.Name == s.Spec.Name })
		v.Spec.Labels = map[string]string{strings.Repeat("l", sizes[i]): ""}
		return v
	}
	req := &gotwampv1.ListSessionsRequest{}
	var pages []int
	for more := true; more; {
		resp, err := sessionPage(req, pagedSessions(len(sizes)), view)
		if err != nil {
			t.Fatal(err)
		}
		if n := proto.Size(resp); n > maxPageOctets && len(resp.GetSessions()) > 1 {
			t.Errorf("page %d takes %d octets", len(pages), n)
		}
		pages = append(pages, len(resp.GetSessions()))
		req.PageToken = resp.GetNextPageToken()
		more = req.PageToken != ""
	}
	if want := []int{2, 2, 1, 1}; !slices.Equal(pages, want) {
		t.Errorf("sessions per page %v, want %v", pages, want)
	}
}

// TestSessionPageLimit: a page holds limit sessions, and one that ends exactly
// with the list has no next page.
func TestSessionPageLimit(t *testing.T) {
	for _, tc := range []struct {
		sessions, want int
		limit          uint32
		more           bool
	}{
		{3, 3, 0, false},
		{3, 1, 1, true},
		{3, 3, 3, false},
		{3, 3, 4, false},
		{maxPageSessions, maxPageSessions, 0, false},
		{maxPageSessions + 1, maxPageSessions, 0, true},
		{maxPageSessions + 1, maxPageSessions, maxPageSessions + 1, true},
	} {
		viewed := 0
		resp, err := sessionPage(&gotwampv1.ListSessionsRequest{Limit: tc.limit}, pagedSessions(tc.sessions), func(s schedule.Status) *gotwampv1.Session {
			viewed++
			return namedView(s)
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(resp.GetSessions()) != tc.want || viewed != tc.want || (resp.GetNextPageToken() != "") != tc.more {
			t.Errorf("limit %d of %d: %d sessions, %d views, next page %q", tc.limit, tc.sessions, len(resp.GetSessions()), viewed, resp.GetNextPageToken())
		}
	}
	resp, err := sessionPage(&gotwampv1.ListSessionsRequest{}, nil, namedView)
	if err != nil || proto.Size(resp) != 0 {
		t.Errorf("nothing to list: %v, %v", resp, err)
	}
}

// TestSessionPageChurn: sessions deleted between two pages, the last one of
// the page included, neither hide nor repeat others.
func TestSessionPageChurn(t *testing.T) {
	sessions := pagedSessions(10)
	first, err := sessionPage(&gotwampv1.ListSessionsRequest{Limit: 4}, sessions, namedView)
	if err != nil {
		t.Fatal(err)
	}
	left := slices.Concat(sessions[:1], sessions[2:3], sessions[4:]) // 1 and 3, the last on the page, go
	second, err := sessionPage(&gotwampv1.ListSessionsRequest{PageToken: first.GetNextPageToken()}, left, namedView)
	if err != nil {
		t.Fatal(err)
	}
	if l := second.GetSessions(); len(l) != 6 || l[0].GetSpec().GetName() != sessionPageName(4) || second.GetSessionsTotal() != 8 {
		t.Errorf("second page = %v, want sessions 4 to 9 of 8", second)
	}
}

// TestSessionPageToken: a token that no response had is refused.
func TestSessionPageToken(t *testing.T) {
	for _, token := range []string{
		"x", "!", strings.Repeat("A", 4*maxPageToken),
		encodePageToken("session"),
		encodePageToken("session", ""),
		encodePageToken("session", "Not A Name"),
		encodePageToken("session", "a", "b"),
		encodePageToken("light", "a"),
	} {
		if _, err := sessionPage(&gotwampv1.ListSessionsRequest{PageToken: token}, nil, namedView); status.Code(err) != codes.InvalidArgument {
			t.Errorf("page_token %.40q: %v, want InvalidArgument", token, err)
		}
	}
}
