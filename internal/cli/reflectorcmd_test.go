package cli

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// TestReflectorSessionsLimit: gotwamp reflector sessions shows 1,000 entries of
// a full flow table by default and says so, and follows the pages of gotwampd
// for more.
func TestReflectorSessionsLimit(t *testing.T) {
	t.Parallel()
	const flows = 65536
	h := newHarness(t)
	h.fake.lightFlows = flows
	for _, tc := range []struct {
		args []string
		want int
	}{
		{nil, 1000},
		{[]string{"--limit", "3"}, 3},
		{[]string{"--limit", "10000"}, 10_000},
		{[]string{"--limit", "10001"}, 10_001}, // over two pages
		{[]string{"--limit", "65536"}, flows},
		{[]string{"--limit", "0"}, flows},
	} {
		args := append([]string{"reflector", "sessions"}, tc.args...)
		note := "0 of 0 Full sessions and " + strconv.Itoa(tc.want) + " of 65536 Light flows shown; --limit N shows more, --limit 0 all"
		cut := tc.want < flows

		t.Run(strings.Join(tc.args, " ")+" as text", func(t *testing.T) {
			t.Parallel()
			if tc.want == flows {
				slow(t, "a full flow table")
			}
			code, out, errs := h.run(t.Context(), args...)
			if n := strings.Count(out, "192.0.2.1:"); code != ExitOK || n != tc.want || strings.Contains(out, note) != cut {
				t.Errorf("%v: exit %d (%s), %d flows, note %v; want %d flows, note %v", args, code, errs, n, strings.Contains(out, note), tc.want, cut)
			}
		})
		// JSON stays one document; the note goes to the standard error.
		t.Run(strings.Join(tc.args, " ")+" as JSON", func(t *testing.T) {
			t.Parallel()
			if tc.want == flows {
				slow(t, "a full flow table")
			}
			code, out, errs := h.run(t.Context(), slices.Concat(args, []string{"--output", "jsonl"})...)
			var resp gotwampv1.ListReflectorSessionsResponse
			if err := protojson.Unmarshal([]byte(out), &resp); code != ExitOK || err != nil {
				t.Fatalf("%v: exit %d, %v", args, code, err)
			}
			if len(resp.GetLightFlows()) != tc.want || resp.GetLightFlowsTotal() != flows || (resp.GetNextPageToken() != "") != cut || strings.Contains(errs, note) != cut {
				t.Errorf("%v: JSON of %d flows, total %d, next page %q, stderr %q", args, len(resp.GetLightFlows()), resp.GetLightFlowsTotal(), resp.GetNextPageToken(), errs)
			}
		})
	}
}
