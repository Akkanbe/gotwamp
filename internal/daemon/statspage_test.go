package daemon

import (
	"fmt"
	"math"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/stats"
	"github.com/Akkanbe/gotwamp/internal/store"
	"github.com/Akkanbe/gotwamp/internal/store/sqlite"
)

// statsStart is the time of the first result of the tests of the stats pages.
//
//declscope:shared // sendersvc_test.go asks for the results since then
var statsStart = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

// statsEvent is the i-th result of session s, with Sent = i and with every
// delay statistic, so that it has the size of a usual one.
//
//declscope:shared // sendersvc_test.go fills a store with them
func statsEvent(i int) store.Event {
	at := statsStart.Add(time.Duration(i) * 10 * time.Second)
	ns := time.Duration(1_000_000 + 37*i)
	d := stats.Distribution{Count: 100, Samples: 100, Min: ns, Mean: 2 * ns, Median: 2 * ns, Max: 9 * ns, StdDev: ns, P90: 4 * ns, P95: 5 * ns, P99: 7 * ns, P999: 8 * ns}
	return store.Event{
		Kind: store.EventRunSummary, Time: at, Session: &store.SessionInfo{Name: "s"}, RunID: "01KDDDDDDDDDDDDDDDDDDDDDDD",
		Summary: &sender.Summary{StartedAt: at.Add(-9 * time.Second), EndedAt: at, Summary: stats.Summary{
			Sent: uint64(i), Received: 100, RTT: d, Forward: d, Reverse: d, ReflectorDelay: d, OWDValid: true,
			Jitter: stats.Jitter{IPDVRTT: d, IPDVForward: d, IPDVReverse: d, PDV: d, RFC3550: ns, P95P50: ns},
		}},
	}
}

func statsRunError() store.Event {
	return store.Event{Kind: store.EventRunError, Time: statsStart, Session: &store.SessionInfo{Name: "s"}, Error: &store.RunError{Stage: "connect"}}
}

func statsSent(summaries []*gotwampv1.RunSummary) []uint32 {
	var sent []uint32
	for _, s := range summaries {
		sent = append(sent, s.GetSent())
	}
	return sent
}

// statsPages follows the pages of req to the last one, calling between after
// each other one.
func statsPages(t *testing.T, s store.Store, req *gotwampv1.GetSessionStatsRequest, between func()) (sent []uint32, pages []int) {
	t.Helper()
	req = proto.CloneOf(req)
	for {
		resp, err := statsPage(req, s.Page)
		if err != nil {
			t.Fatal(err)
		}
		sent, pages = append(sent, statsSent(resp.GetSummaries())...), append(pages, len(resp.GetSummaries()))
		if resp.NextPageToken == nil {
			return sent, pages
		}
		req.PageToken = resp.GetNextPageToken()
		if between != nil {
			between()
		}
	}
}

// TestStatsPages: the pages together are the answer without pages, whatever
// is asked for and whatever their size.
func TestStatsPages(t *testing.T) {
	s := store.NewMemory(0, 1)
	rnd := rand.New(rand.NewPCG(5, 6)) //nolint:gosec // G404: a test
	const results = 60
	for i := range results {
		if rnd.IntN(3) == 0 {
			s.Publish(statsRunError())
			continue
		}
		e := statsEvent(i)
		e.Time = statsStart.Add(time.Duration(i/2+rnd.IntN(5)) * time.Second)
		s.Publish(e)
	}
	for _, since := range []*timestamppb.Timestamp{nil, timestamppb.New(statsStart), timestamppb.New(statsStart.Add(15 * time.Second)), {Seconds: -62135596800}} {
		for _, last := range []uint32{0, 1, 10, 20, results, math.MaxUint32} {
			req := &gotwampv1.GetSessionStatsRequest{Name: "s", Since: since, Last: last}
			all, err := statsPage(req, s.Page)
			if err != nil || all.NextPageToken != nil || len(all.GetSummaries()) == 0 {
				t.Fatalf("%v: %d summaries, token %v, %v", req, len(all.GetSummaries()), all.NextPageToken, err)
			}
			want := statsSent(all.GetSummaries())
			for _, size := range []uint32{1, 3, 10, uint32(len(want)), results, math.MaxUint32} {
				req.PageSize = size
				got, pages := statsPages(t, s, req, nil)
				if !slices.Equal(got, want) {
					t.Errorf("%v: %v, want %v", req, got, want)
				}
				if n := (len(want) + int(min(size, results)) - 1) / int(min(size, results)); len(pages) != n {
					t.Errorf("%v: pages of %v, want %d", req, pages, n)
				}
			}
		}
	}
}

// TestStatsPagesChange: results that come and go between two pages neither
// repeat others nor hide any that are kept all along, and last counts from the
// first page.
func TestStatsPagesChange(t *testing.T) {
	for _, since := range []*timestamppb.Timestamp{nil, timestamppb.New(statsStart)} {
		s := store.NewMemory(10, 1)
		next := 0
		publish := func() {
			s.Publish(statsEvent(next))
			next++
		}
		for range 10 {
			publish()
		}
		// Each page of 3 is followed by 2 new results, which push out 2.
		got, _ := statsPages(t, s, &gotwampv1.GetSessionStatsRequest{Name: "s", Since: since, Last: 8, PageSize: 3}, func() { publish(); publish() })
		if want := []uint32{2, 3, 4, 5, 6, 7, 8, 9}; !slices.Equal(got, want) {
			t.Errorf("since %v: %v, want %v", since, got, want)
		}
		// Each is followed by 7: the next page has left the history, and the
		// answer goes on with the oldest that is kept.
		n := 0
		got, _ = statsPages(t, s, &gotwampv1.GetSessionStatsRequest{Name: "s", Since: since, PageSize: 3}, func() {
			if n++; n < 3 {
				for range 7 {
					publish()
				}
			}
		})
		if want := []uint32{4, 5, 6, 11, 12, 13, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27}; !slices.Equal(got, want) {
			t.Errorf("since %v, with a gap: %v, want %v", since, got, want)
		}
	}
}

// TestStatsPageSize: a page has at most 1000 summaries and ends before it
// exceeds maxPageOctets, and the summaries that are not measured cannot reach
// that.
func TestStatsPageSize(t *testing.T) {
	t.Parallel()
	longest := &gotwampv1.RunSummary{}
	fillSession(t, longest.ProtoReflect())
	usual := proto.Size(storeEvent(statsEvent(1)).GetSummary())
	t.Logf("the longest summary takes %d octets, a usual one %d", proto.Size(longest), usual)
	if n := fewSummaries * proto.Size(longest); n > maxPageOctets {
		t.Errorf("%d summaries take up to %d octets, more than a page may", fewSummaries, n)
	}

	const results = 2500
	for _, tc := range []struct {
		name   string
		extra  int // octets
		pages  int
		octets int // the least that the first page has
	}{
		{"usual", 0, 3, 1000 * usual},
		{"long", 6000, 6, maxPageOctets - 7000},
	} {
		s := store.NewMemory(results, 1)
		for i := range results {
			e := statsEvent(i)
			e.SID = make([]byte, tc.extra)
			s.Publish(e)
		}
		req := &gotwampv1.GetSessionStatsRequest{Name: "s", PageSize: math.MaxUint32}
		if _, pages := statsPages(t, s, req, nil); len(pages) != tc.pages || pages[0] > 1000 {
			t.Errorf("%s: pages of %v, want %d", tc.name, pages, tc.pages)
		}
		resp, err := statsPage(req, s.Page)
		if n := proto.Size(resp); err != nil || n > maxPageOctets || n < tc.octets {
			t.Errorf("%s: a page of %d octets, %v", tc.name, proto.Size(resp), err)
		}
	}
	// One that exceeds a page alone is a page.
	s := store.NewMemory(0, 1)
	for i := range 3 {
		e := statsEvent(i)
		e.SID = make([]byte, maxPageOctets)
		s.Publish(e)
	}
	if _, pages := statsPages(t, s, &gotwampv1.GetSessionStatsRequest{Name: "s", PageSize: 1000}, nil); !slices.Equal(pages, []int{1, 1, 1}) {
		t.Errorf("oversized summaries: pages of %v", pages)
	}
}

// TestStatsUnpaged: an answer without pages has at most the 4 MiB that gRPC
// clients accept by default, to the octet; one octet more is refused.
func TestStatsUnpaged(t *testing.T) {
	const results = 200
	summaries := func(last int) store.Store { // the last one with an SID of last octets
		s := store.NewMemory(0, 1)
		for i := range results {
			e := statsEvent(1)
			e.SID = make([]byte, 20_000)
			if i == results-1 {
				e.SID = make([]byte, last)
			}
			s.Publish(e)
		}
		return s
	}
	resp, err := statsPage(&gotwampv1.GetSessionStatsRequest{Name: "s"}, summaries(100_000).Page)
	if err != nil {
		t.Fatal(err)
	}
	fits := 100_000 + maxUnpagedOctets - proto.Size(resp)
	for _, since := range []*timestamppb.Timestamp{nil, timestamppb.New(statsStart)} {
		req := &gotwampv1.GetSessionStatsRequest{Name: "s", Since: since}
		if resp, err := statsPage(req, summaries(fits).Page); err != nil || proto.Size(resp) != 4<<20 || len(resp.GetSummaries()) != results {
			t.Errorf("since %v: %d summaries of %d octets, %v; want 4 MiB", since, len(resp.GetSummaries()), proto.Size(resp), err)
		}
		_, err := statsPage(req, summaries(fits+1).Page)
		if status.Code(err) != codes.ResourceExhausted || !strings.Contains(err.Error(), "ask for them in pages (page_size)") {
			t.Errorf("since %v, one octet more: %v, want ResourceExhausted", since, err)
		}
		req.Last = results - 1
		if _, err := statsPage(req, summaries(100_000).Page); err != nil {
			t.Errorf("since %v, fewer: %v", since, err)
		}
	}
}

// TestStatsPageToken: a token that no response had, or one for the other
// order, is refused.
func TestStatsPageToken(t *testing.T) {
	s := store.NewMemory(0, 1)
	s.Publish(statsEvent(0))
	now := timestamppb.New(statsStart)
	for _, tc := range []struct {
		token string
		since *timestamppb.Timestamp
		ok    bool
	}{
		{encodePageToken("recent", "1", "1", "0"), nil, true},
		{encodePageToken("since", "1", "1", "4294967295"), now, true},
		{encodePageToken("recent", "1", "1", "0"), now, false},
		{encodePageToken("since", "1", "1", "0"), nil, false},
		{encodePageToken("recent", "1", "1"), nil, false},
		{encodePageToken("recent", "1", "1", "0", "0"), nil, false},
		{encodePageToken("recent", "", "1", "0"), nil, false},
		{encodePageToken("recent", "1", "", "0"), nil, false},
		{encodePageToken("recent", "1", "0", "0"), nil, false},
		{encodePageToken("recent", "1", "1", "-1"), nil, false},
		{encodePageToken("recent", "1", "1", "4294967296"), nil, false},
		{encodePageToken("session", "s"), nil, false},
		{"!", nil, false},
		{strings.Repeat("A", 4*maxPageToken), nil, false},
	} {
		for _, size := range []uint32{0, 5} {
			_, err := statsPage(&gotwampv1.GetSessionStatsRequest{Name: "s", Since: tc.since, PageSize: size, PageToken: tc.token}, s.Page)
			if want := map[bool]codes.Code{true: codes.OK, false: codes.InvalidArgument}[tc.ok]; status.Code(err) != want {
				t.Errorf("page_token %.60q, since %v: %v, want %v", tc.token, tc.since, err, want)
			}
		}
	}
}

// BenchmarkStatsPages reads 10,000 summaries in pages of 1,000.
func BenchmarkStatsPages(b *testing.B) {
	const results = 10_000
	db, err := sqlite.Open(sqlite.Config{Path: filepath.Join(b.TempDir(), "results.db"), Retention: -1, History: 1, Buffer: results})
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	for name, s := range map[string]store.Store{"memory": store.NewMemory(results, 1), "sqlite": db} {
		for i := range results {
			s.Publish(statsEvent(i))
		}
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				read := 0
				for req := (&gotwampv1.GetSessionStatsRequest{Name: "s", Since: timestamppb.New(statsStart), PageSize: 1000}); ; {
					resp, err := statsPage(req, s.Page)
					if err != nil {
						b.Fatal(err)
					}
					read += len(resp.GetSummaries())
					if req.PageToken = resp.GetNextPageToken(); req.PageToken == "" {
						break
					}
				}
				if read != results {
					b.Fatal(fmt.Sprint(read, " summaries"))
				}
			}
		})
	}
}
