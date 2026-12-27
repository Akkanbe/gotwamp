package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// TestReportProgress: a client that gives a token gets growing progress, and
// only until the call has its answer.
func TestReportProgress(t *testing.T) {
	var after context.Context //nolint:contextcheck // used on purpose after the call
	s := &Server{Name: "test", Version: "v1", Tools: []Tool{{Name: "run", Active: true, Call: func(ctx context.Context, _ json.RawMessage) (Result, error) {
		after = ctx
		ReportProgress(ctx, 0, 4, "nothing yet")
		ReportProgress(ctx, 1, 4, "1 of 4")
		ReportProgress(ctx, 1, 4, "again")
		ReportProgress(ctx, 0.5, 4, "back")
		ReportProgress(ctx, 4, 0, "")
		return Result{JSON: json.RawMessage(`{}`)}, nil
	}}}}
	progress := func(token string) string {
		return `{"jsonrpc":"2.0","method":"notifications/progress","params":{"progressToken":` + token + `,"progress":1,"total":4,"message":"1 of 4"}}` + "\n" +
			`{"jsonrpc":"2.0","method":"notifications/progress","params":{"progressToken":` + token + `,"progress":4}}` + "\n"
	}
	for _, tt := range []struct{ meta, want string }{
		{`"_meta":{"progressToken":"a"}`, progress(`"a"`)},
		{`"_meta":{"progressToken":0}`, progress("0")},
		{strings.Replace(stateless, "{", `{"progressToken":7,`, 1), progress("7")},
		{`"_meta":{"progressToken":null}`, ""},
		{`"_meta":{"progressToken":{}}`, ""},
		{`"_meta":{}`, ""},
		{`"x":1`, ""},
	} {
		var out bytes.Buffer
		in := handshake + `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"run",` + tt.meta + `}}`
		if err := s.Serve(t.Context(), strings.NewReader(in), &out); err != nil {
			t.Fatal(err)
		}
		_, got, _ := strings.Cut(out.String(), "\n") // without the answer to initialize
		if !strings.HasPrefix(got, tt.want+`{"jsonrpc":"2.0","id":9,"result":`) {
			t.Errorf("%s: got\n%s\nwant progress\n%s", tt.meta, got, tt.want)
		}
		n := out.Len()
		ReportProgress(after, 9, 9, "late")
		if out.Len() != n {
			t.Errorf("%s: progress after the answer", tt.meta)
		}
	}
	ReportProgress(t.Context(), 1, 1, "outside of a call")
}
