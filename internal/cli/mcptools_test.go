package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// mcpAnswer is what a client gets from a tool.
//
//declscope:shared // mcprun_test.go calls run_test
type mcpAnswer struct {
	Content []struct {
		Text string `json:"text"`
	} `json:"content"`
	Structured map[string]any `json:"structuredContent"`
	IsError    bool           `json:"isError"`
}

// callMCP calls one tool of "gotwamp mcp", run with run.
//
//declscope:shared // mcprun_test.go calls run_test
func callMCP(t *testing.T, run func(input io.Reader) (int, string, string), tool, args string) mcpAnswer {
	t.Helper()
	code, out, errs := run(strings.NewReader(fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":%q,"arguments":%s,`+
		`"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}`, tool, args)))
	var r struct{ Result mcpAnswer }
	if err := json.Unmarshal([]byte(out), &r); err != nil || code != ExitOK || len(r.Result.Content) == 0 {
		t.Fatalf("%s %s: exit %d, %v in %q\n%s", tool, args, code, err, out, errs)
	}
	return r.Result
}

// notes are the texts after the result.
//
//declscope:shared // mcprun_test.go calls run_test
func (a mcpAnswer) notes() string {
	var texts []string
	for _, c := range a.Content[1:] {
		texts = append(texts, c.Text)
	}
	return strings.Join(texts, "\n")
}

func (h *harness) callMCP(t *testing.T, tool, args string) mcpAnswer {
	t.Helper()
	return callMCP(t, func(input io.Reader) (int, string, string) { return h.runInput(t.Context(), input, "mcp") }, tool, args)
}

// TestMCPRequests: the arguments and the defaults of a tool reach gotwampd.
func TestMCPRequests(t *testing.T) {
	h := newHarness(t)
	for _, tc := range []struct {
		tool, args, rpc string
		want            proto.Message
	}{
		{"list_sessions", `{}`, "ListSessions", &gotwampv1.ListSessionsRequest{Limit: mcpSessionsDefault}},
		{"list_sessions", `{"limit":7,"page_token":"x"}`, "ListSessions", &gotwampv1.ListSessionsRequest{Limit: 7, PageToken: "x"}},
		{"get_session", `{"name":"tokyo"}`, "GetSession", &gotwampv1.GetSessionRequest{Name: "tokyo"}},
		{"get_session_stats", `{"name":"tokyo"}`, "GetSessionStats", &gotwampv1.GetSessionStatsRequest{Name: "tokyo", Last: mcpStatsDefault + 1}},
		{
			"get_session_stats", `{"name":"tokyo","last":100,"since":"2026-12-26T00:00:00Z"}`, "GetSessionStats",
			&gotwampv1.GetSessionStatsRequest{Name: "tokyo", Last: 101, Since: &timestamppb.Timestamp{Seconds: 1798243200}},
		},
		{"list_reflector_sessions", `{"kind":"REFLECTOR_KIND_LIGHT"}`, "ListReflectorSessions", &gotwampv1.ListReflectorSessionsRequest{Kind: gotwampv1.ReflectorKind_REFLECTOR_KIND_LIGHT, Limit: mcpReflectorDefault}},
	} {
		if a := h.callMCP(t, tc.tool, tc.args); a.IsError || a.Structured == nil {
			t.Errorf("%s %s: %+v", tc.tool, tc.args, a)
		}
		if got := h.fake.last(tc.rpc); !proto.Equal(got, tc.want) {
			t.Errorf("%s %s sent %v, want %v", tc.tool, tc.args, got, tc.want)
		}
	}
}

// TestMCPWrongArguments: the model learns what is wrong, and gotwampd is not
// asked.
func TestMCPWrongArguments(t *testing.T) {
	h := newHarness(t)
	for _, tc := range []struct{ tool, args, want string }{
		{"get_status", `{"x":1}`, "unknown field"},
		{"get_session", `{}`, `"name" is required`},
		{"get_session", `{"name":7}`, "invalid value for string field name"},
		{"get_session_stats", `{"name":"tokyo","last":101}`, `"last" is at most 100`},
		{"get_session_stats", `{"name":"tokyo","since":"yesterday"}`, "google.protobuf.Timestamp"},
		{"list_sessions", `{"limit":101}`, `"limit" is at most 100`},
		{"get_session_stats", `{"name":"tokyo","page_size":101}`, `"page_size" is at most 100`},
		{"list_sessions", `{"limit":-1}`, "invalid value for uint32 field limit"},
		{"list_reflector_sessions", `{"limit":1001}`, `"limit" is at most 1000`},
		{"resolve_test", `{"count":1}`, `"target" is required`},
		{"watch_results", `{"packets":true}`, "unknown field"},
		{"watch_results", `{"max_events":101}`, `"max_events" is at most 100`},
		{"watch_results", `{"max_seconds":301}`, `"max_seconds" is at most 300`},
	} {
		a := h.callMCP(t, tc.tool, tc.args)
		if !a.IsError || a.Structured != nil || !strings.Contains(a.Content[0].Text, tc.want) {
			t.Errorf("%s %s: %+v, want %q", tc.tool, tc.args, a, tc.want)
		}
	}
	for _, rpc := range []string{"GetSession", "GetSessionStats", "ListSessions", "ListReflectorSessions", "WatchResults"} {
		if req := h.fake.last(rpc); req != nil {
			t.Errorf("%s was called with %v", rpc, req)
		}
	}
}

// TestMCPPages: a page says that there are more, and its token leads to the
// next one.
func TestMCPPages(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.fake.sessions, h.fake.lightFlows = 1000, 10_001
	if testing.Short() {
		h.fake.sessions, h.fake.lightFlows = 201, 2001 // two full pages and a last entry
	}
	for _, tc := range []struct {
		tool, list   string
		limit, total int
		note         string
	}{
		{"list_sessions", "sessions", 100, h.fake.sessions, fmt.Sprintf(`This page has 100 of %d sessions. There are more: call list_sessions with page_token "100".`, h.fake.sessions)},
		{"list_reflector_sessions", "light_flows", 1000, h.fake.lightFlows, fmt.Sprintf(`This page has 0 of 0 full sessions and 1000 of %d light flows. There are more: call list_reflector_sessions with page_token "1000" and the same kind.`, h.fake.lightFlows)},
	} {
		args := fmt.Sprintf(`{"limit":%d}`, tc.limit)
		for seen := 0; seen < tc.total; {
			a := h.callMCP(t, tc.tool, args)
			if seen == 0 && a.notes() != tc.note {
				t.Errorf("%s: notes %q", tc.tool, a.notes())
			}
			items, ok := a.Structured[tc.list].([]any)
			if want := min(tc.limit, tc.total-seen); !ok || len(items) != want {
				t.Fatalf("%s at %d: %d entries, want %d", tc.tool, seen, len(items), want)
			}
			seen += len(items)
			token, ok := a.Structured["next_page_token"].(string)
			wantToken := ""
			if seen < tc.total {
				wantToken = fmt.Sprint(seen) // the offset in the fake daemon
			}
			if !ok || token != wantToken {
				t.Fatalf("%s after %d entries: unexpected token %q", tc.tool, seen, token)
			}
			if token == "" && a.notes() != "" {
				t.Errorf("%s: the last page has the notes %q", tc.tool, a.notes())
			}
			args = fmt.Sprintf(`{"limit":%d,"page_token":%q}`, tc.limit, token)
		}
	}
}

// TestMCPStatsCut: the summary asked for beyond last only tells that there
// are older ones.
func TestMCPStatsCut(t *testing.T) {
	h := newHarness(t) // it has two summaries, and ignores last
	a := h.callMCP(t, "get_session_stats", `{"name":"tokyo","last":1}`)
	if list := a.Structured["summaries"].([]any); len(list) != 1 || list[0].(map[string]any)["lost"] != 5.0 || !strings.Contains(a.notes(), "There are older ones") {
		t.Errorf("last 1: %v, %q", list, a.notes())
	}
	a = h.callMCP(t, "get_session_stats", `{"name":"tokyo","last":2}`)
	if list := a.Structured["summaries"].([]any); len(list) != 2 || a.notes() != "" {
		t.Errorf("last 2: %d summaries, %q", len(list), a.notes())
	}
}

// TestMCPStatsPages: a page is never larger than an answer without pages,
// which has 100 summaries, whatever its token says, and leads to the next one.
func TestMCPStatsPages(t *testing.T) {
	d := &statsDaemon{n: 2500}
	call := func(args string) mcpAnswer {
		return callMCP(t, func(input io.Reader) (int, string, string) { return d.run(t, input, "mcp") }, "get_session_stats", args)
	}
	args, first := `{"name":"tokyo","last":100,"page_size":40}`, 2400
	for _, want := range []int{40, 40, 20} {
		a := call(args)
		list := a.Structured["summaries"].([]any)
		if len(list) != want {
			t.Fatalf("%s: %d summaries, want %d", args, len(list), want)
		}
		if list[0].(map[string]any)["sent"] != float64(first) {
			t.Fatalf("%s: %d summaries from %v, want %d from %d", args, len(list), list[0], want, first)
		}
		first += want
		token, more := a.Structured["next_page_token"].(string)
		if note := fmt.Sprintf(`This page has 40 summaries. There are more: call get_session_stats with page_token %q and the same other arguments.`, token); more != (want == 40) || more && a.notes() != note || !more && a.notes() != "" {
			t.Errorf("%s: next page %q, notes %q", args, token, a.notes())
		}
		args = fmt.Sprintf(`{"name":"tokyo","last":100,"page_size":40,"page_token":%q}`, token)
	}
	if a := call(`{"name":"tokyo","page_token":"10"}`); len(a.Structured["summaries"].([]any)) != 100 {
		t.Errorf("a token without a page size: %d summaries, want 100", len(a.Structured["summaries"].([]any)))
	}
	if a := call(`{"name":"tokyo"}`); len(a.Structured["summaries"].([]any)) != 5 || a.Structured["next_page_token"] != nil || !strings.HasPrefix(a.notes(), "These are the latest 5 summaries") {
		t.Errorf("without pages: %+v", a)
	}
}

// TestMCPWatch: events that gotwampd dropped are reported, and a stream that
// breaks keeps what came before.
func TestMCPWatch(t *testing.T) {
	h := newHarness(t)
	summary := &gotwampv1.TestEvent{Session: "tokyo", Event: &gotwampv1.TestEvent_Summary{Summary: &gotwampv1.RunSummary{Sent: 10}}}
	dropped := &gotwampv1.TestEvent{Event: &gotwampv1.TestEvent_Dropped{Dropped: &gotwampv1.EventsDropped{Count: 3}}}
	h.fake.watch = []*gotwampv1.TestEvent{summary, dropped, summary, dropped, summary}

	a := h.callMCP(t, "watch_results", `{"sessions":["tokyo"],"max_events":2}`)
	if a.IsError || len(a.Structured["events"].([]any)) != 2 || a.Structured["dropped_events"] != 3.0 || a.Structured["ended_by"] != "max_events" || !strings.HasPrefix(a.notes(), "3 events are missing") {
		t.Errorf("two events: %+v", a)
	}
	if req := h.fake.last("WatchResults").(*gotwampv1.WatchResultsRequest); !slices.Equal(req.GetSessions(), []string{"tokyo"}) || req.GetPackets() {
		t.Errorf("asked for %v", req)
	}
	a = h.callMCP(t, "watch_results", `{}`)
	if a.IsError || len(a.Structured["events"].([]any)) != 3 || a.Structured["dropped_events"] != 6.0 || a.Structured["ended_by"] != "error" || !strings.Contains(a.notes(), "shutting down") {
		t.Errorf("gotwampd ends the stream: %+v", a)
	}
	h.fake.watch = nil
	if a = h.callMCP(t, "watch_results", `{}`); !a.IsError || !strings.Contains(a.Content[0].Text, "shutting down") {
		t.Errorf("gotwampd ends the stream at once: %+v", a)
	}
}

// TestMCPDaemonErrors: a gotwampd that is down, too old or that refuses is an
// error of the tool with the reason, and the server goes on.
func TestMCPDaemonErrors(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "none.sock")
	down := func(input io.Reader) (int, string, string) {
		var out, errb strings.Builder
		code := Main(t.Context(), []string{"mcp", "--socket", socket}, BuildInfo{}, Env{Stdin: input, Stdout: &out, Stderr: &errb, Getenv: func(string) string { return "" }})
		if !strings.Contains(errb.String(), "tool failed") {
			t.Errorf("the log lacks the failure: %q", errb.String())
		}
		return code, out.String(), errb.String()
	}
	for _, tool := range []string{"get_status", "watch_results"} {
		if a := callMCP(t, down, tool, `{}`); !a.IsError || !strings.Contains(a.Content[0].Text, "cannot connect to gotwampd at "+socket) {
			t.Errorf("%s without gotwampd: %+v", tool, a)
		}
	}
	h := newHarness(t)
	if a := h.callMCP(t, "resolve_test", `{"target":"192.0.2.1"}`); !a.IsError || !strings.Contains(a.Content[0].Text, "ResolveTest") {
		t.Errorf("an old gotwampd: %+v", a)
	}
	if a := h.callMCP(t, "get_session", `{"name":"kyoto"}`); !a.IsError || a.Content[0].Text != "no session" {
		t.Errorf("an unknown session: %+v", a)
	}
}

// TestMCPResolveWarnings: resolve_test passes the warnings on.
func TestMCPResolveWarnings(t *testing.T) {
	h := newHarness(t)
	h.fake.resolve = func(spec *gotwampv1.TestSpec) *gotwampv1.ResolveTestResponse {
		return &gotwampv1.ResolveTestResponse{Spec: spec, Warnings: []string{"key_id has no effect"}}
	}
	if a := h.callMCP(t, "resolve_test", `{"target":"192.0.2.1","key_id":"alice"}`); a.IsError || fmt.Sprint(a.Structured["warnings"]) != "[key_id has no effect]" {
		t.Errorf("%+v", a)
	}
}

// TestMCPHostileText: a client may show the texts of a result in a terminal. They
// are escaped there as in the output of the other commands, and the JSON reads
// back as it was.
func TestMCPHostileText(t *testing.T) {
	fake := newFakeDaemon()
	fake.watch = []*gotwampv1.TestEvent{{Event: &gotwampv1.TestEvent_Summary{Summary: &gotwampv1.RunSummary{}}}}
	answers, refuses := hostileDaemon(t, fake, false), hostileDaemon(t, fake, true)
	raw := func(r rune) bool { return actsOnTerminal(r) && r != '\n' }
	for tool, args := range map[string]string{
		"get_status": `{}`, "get_session": `{"name":"tokyo"}`, "get_session_stats": `{"name":"tokyo"}`,
		"watch_results": `{"max_events":1}`, "get_reflector_status": `{}`,
	} {
		for _, socket := range []string{answers, refuses} {
			var line string
			a := callMCP(t, func(input io.Reader) (int, string, string) {
				var out, errb strings.Builder
				code := Main(t.Context(), []string{"--socket", socket, "mcp"}, BuildInfo{}, Env{
					Stdin: input, Stdout: &out, Stderr: &errb, Getenv: func(string) string { return "" },
				})
				line = out.String()
				return code, line, errb.String()
			}, tool, args)
			text := a.Content[0].Text
			if strings.ContainsFunc(line, raw) || strings.ContainsFunc(text, raw) {
				t.Errorf("%s: %q", tool, line)
			}
			if a.IsError != (socket == refuses) {
				t.Fatalf("%s: %+v", tool, a)
			}
			if a.IsError {
				if !strings.Contains(text, `\u009b31m\t\x7f\u0085\u202egnp.exe`) {
					t.Errorf("%s: the error is %q", tool, text)
				}
				continue
			}
			var doc any
			if err := json.Unmarshal([]byte(text), &doc); err != nil || !hostileIn(doc) || !hostileIn(a.Structured) {
				t.Errorf("%s: the text does not read back: %v in %q", tool, err, line)
			}
		}
	}
}
