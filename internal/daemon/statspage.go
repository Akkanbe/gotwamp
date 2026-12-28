package daemon

import (
	"iter"
	"math"
	"strconv"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/store"
)

const (
	// maxPageSummaries caps the summaries of one page of GetSessionStats. A
	// usual one takes about 600 octets, so that a page has about 600 KB; one
	// with many thresholds takes up to 5 KB, so that a page ends earlier, at
	// maxPageOctets.
	maxPageSummaries = 1000
	// maxUnpagedOctets is the largest answer without pages: what gRPC clients
	// accept by default.
	maxUnpagedOctets = 4 << 20
	// fewSummaries is a number of summaries that cannot reach maxPageOctets, so
	// that a short answer, which is the usual one, is not measured: the longest
	// summary takes about 5 KB.
	fewSummaries = 100
	// tokenOctets is the most that next_page_token takes.
	tokenOctets = 128
)

// The page tokens: recent/TIME/ID/LEFT, or since/TIME/ID/LEFT for a request
// with since, which has another order. TIME and ID are the store.Position of
// the last summary of the page. LEFT is how many of the last summaries that the
// request asked for are to come, 0 if it asked for all.
const (
	tokenRecent = "recent"
	tokenSince  = "since"
)

// statsPage builds the GetSessionStats response to req from the summaries of
// its session, which page reads from the store.
//
//declscope:shared // GetSessionStats answers with it
func statsPage(req *gotwampv1.GetSessionStatsRequest, page func(string, store.PageQuery) []store.PageEntry) (*gotwampv1.GetSessionStatsResponse, error) {
	order := tokenRecent
	q := store.PageQuery{Last: int(req.GetLast()), Limit: maxPageSummaries}
	if req.GetSince() != nil {
		order, q.Since = tokenSince, req.GetSince().AsTime()
		if first := time.Unix(0, 0); q.Since.Before(first) {
			q.Since = first // year 1 is the zero Time, which has another meaning
		}
	}
	left := q.Last
	if token := req.GetPageToken(); token != "" {
		var err error
		if q.After, left, err = parseStatsToken(token, order); err != nil {
			return nil, errPageToken()
		}
	}
	paged := req.GetPageSize() > 0
	size := math.MaxInt
	if paged {
		size = pageLimit(req.GetPageSize(), maxPageSummaries)
		q.Limit = size + 1 // one more tells whether there is another page
	}

	resp := &gotwampv1.GetSessionStatsResponse{}
	var last store.Position // of the last summary in resp
	more := func() (*gotwampv1.GetSessionStatsResponse, error) {
		if left > 0 {
			left -= len(resp.GetSummaries())
		}
		resp.NextPageToken = proto.String(encodePageToken(order, strconv.FormatInt(last.Time, 10), strconv.FormatInt(last.ID, 10), strconv.Itoa(left)))
		return resp, nil
	}
	few := size <= fewSummaries || left > 0 && left <= fewSummaries
	octets := 0
	for e := range summariesOf(req.GetName(), page, q, left) {
		if len(resp.GetSummaries()) == size {
			return more()
		}
		s := storeEvent(e.Event).GetSummary()
		if !few {
			octets += protowire.SizeTag(1) + protowire.SizeBytes(proto.Size(s))
		}
		if paged && octets > maxPageOctets-tokenOctets && len(resp.GetSummaries()) > 0 {
			return more()
		}
		if !paged && octets > maxUnpagedOctets {
			return nil, errUnpaged()
		}
		resp.Summaries = append(resp.Summaries, s)
		last = e.Position
	}
	return resp, nil
}

// errUnpaged refuses to answer without pages.
func errUnpaged() error {
	return status.Error(codes.ResourceExhausted, "the summaries take more than the 4 MiB that gRPC clients accept by default: "+
		"ask for them in pages (page_size), as a gotwamp as new as this gotwampd does, or for fewer (last, since)")
}

// summariesOf yields the summaries of session that q selects, at most left of
// them unless it is 0. It reads q.Limit of them at a time.
func summariesOf(session string, page func(string, store.PageQuery) []store.PageEntry, q store.PageQuery, left int) iter.Seq[store.PageEntry] {
	if left == 0 {
		left = math.MaxInt
	}
	return func(yield func(store.PageEntry) bool) {
		for left > 0 {
			q.Limit = min(q.Limit, left)
			entries := page(session, q)
			for _, e := range entries {
				if !yield(e) {
					return
				}
			}
			if len(entries) < q.Limit {
				return
			}
			left -= len(entries)
			q.After = entries[len(entries)-1].Position
		}
	}
}

// parseStatsToken returns what the page token of a request in order says.
func parseStatsToken(token, order string) (after store.Position, left int, err error) {
	fields, err := decodePageToken(token)
	if err != nil {
		return after, 0, err
	}
	if len(fields) != 4 || fields[0] != order {
		return after, 0, strconv.ErrSyntax
	}
	if after.Time, err = strconv.ParseInt(fields[1], 10, 64); err != nil {
		return after, 0, err
	}
	if after.ID, err = strconv.ParseInt(fields[2], 10, 64); err != nil {
		return after, 0, err
	}
	n, err := strconv.ParseUint(fields[3], 10, 32)
	if err != nil {
		return after, 0, err
	}
	if after.ID < 1 {
		return after, 0, strconv.ErrRange
	}
	return after, int(n), nil
}
