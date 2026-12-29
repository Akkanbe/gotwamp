package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// testServer has a tool that answers at once, one that fails, one that waits
// for its context and one with a result that is no JSON.
func testServer() *Server {
	return &Server{
		Name: "test", Title: "Test", Version: "v1", Instructions: "Read.",
		Tools: []Tool{
			{
				Name: "echo", Title: "Echo", Description: "Returns its arguments.", InputSchema: map[string]any{"type": "object"},
				Call: func(_ context.Context, args json.RawMessage) (Result, error) {
					return Result{JSON: args, Notes: []string{"a note"}}, nil
				},
			},
			{Name: "fail", Call: func(context.Context, json.RawMessage) (Result, error) { return Result{}, errors.New("no daemon") }},
			{Name: "wait", Call: func(ctx context.Context, _ json.RawMessage) (Result, error) {
				<-ctx.Done()
				return Result{}, ctx.Err()
			}},
			{Name: "broken", Call: func(context.Context, json.RawMessage) (Result, error) {
				return Result{JSON: json.RawMessage("{")}, nil
			}},
		},
	}
}

// stateless is the _meta of a request of revision 2026-07-28.
//
//declscope:shared // progress_test.go calls a tool in both kinds of revisions
const stateless = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}`

// handshake opens a connection in a revision that has one.
//
//declscope:shared // progress_test.go calls a tool in both kinds of revisions
const handshake = `{"jsonrpc":"2.0","id":"init","method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}` + "\n" +
	`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n"

const serverMeta = `"_meta":{"io.modelcontextprotocol/serverInfo":{"name":"test","title":"Test","version":"v1"}}`

// TestServeAnswers sends one message at a time and compares the whole answer.
func TestServeAnswers(t *testing.T) {
	const (
		tools   = `"tools":[{"name":"echo","title":"Echo","description":"Returns its arguments.","inputSchema":{"type":"object"},"annotations":{"openWorldHint":false,"readOnlyHint":true}},`
		echoed  = `"content":[{"type":"text","text":"{\"a\":[1,2]}"},{"type":"text","text":"a note"}],"structuredContent":{"a":[1,2]}`
		initial = `"capabilities":{"tools":{}},"serverInfo":{"name":"test","title":"Test","version":"v1"},"instructions":"Read."}}`
	)
	for _, tc := range []struct {
		name string
		// open is what the client sent before.
		open, send string
		// want is the start of the answer; empty means none.
		want string
	}{
		// Both kinds of revisions.
		{"initialize", "", `{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`, `{"jsonrpc":"2.0","id":0,"result":{"protocolVersion":"2025-06-18",` + initial},
		{"initialize, latest", "", `{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-11-25"}}`, `{"jsonrpc":"2.0","id":0,"result":{"protocolVersion":"2025-11-25",` + initial},
		{"initialize, old", "", `{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`, `{"jsonrpc":"2.0","id":0,"result":{"protocolVersion":"2025-11-25",` + initial},
		{"initialize, no version", "", `{"jsonrpc":"2.0","id":0,"method":"initialize"}`, `{"jsonrpc":"2.0","id":0,"error":{"code":-32602,`},
		{"ping", "", `{"jsonrpc":"2.0","id":"p","method":"ping"}`, `{"jsonrpc":"2.0","id":"p","result":{}}`},
		{"ping, stateless", "", `{"jsonrpc":"2.0","id":"p","method":"ping","params":{` + stateless + `}}`, `{"jsonrpc":"2.0","id":"p","error":{"code":-32601,`},
		{"list", handshake, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, `{"jsonrpc":"2.0","id":1,"result":{` + tools},
		{"list, null cursor", handshake, `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"cursor":null}}`, `{"jsonrpc":"2.0","id":1,"result":{` + tools},
		{"list, cursor", handshake, `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"cursor":""}}`, `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,`},
		{"list, stateless", "", `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{` + stateless + `}}`, `{"jsonrpc":"2.0","id":1,"result":{"resultType":"complete",` + serverMeta + `,"ttlMs":3600000,"cacheScope":"public",` + tools},
		{"list, too early", "", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,`},
		{"discover", "", `{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{` + stateless + `}}`, `{"jsonrpc":"2.0","id":1,"result":{"resultType":"complete",` + serverMeta + `,"ttlMs":3600000,"cacheScope":"public","supportedVersions":["2026-07-28"],"capabilities":{"tools":{}},"instructions":"Read."}}`},
		{"discover after a handshake", handshake, `{"jsonrpc":"2.0","id":1,"method":"server/discover"}`, `{"jsonrpc":"2.0","id":1,"error":{"code":-32601,`},
		{"unsupported revision", "", `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"1900-01-01"}}}`, `{"jsonrpc":"2.0","id":1,"error":{"code":-32022,"message":"Unsupported protocol version","data":{"requested":"1900-01-01","supported":["2026-07-28"]}}}`},
		{"revision is a number", "", `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":1}}}`, `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,`},
		{"no client capabilities", "", `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`, `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,`},
		{"_meta of a handshake client", handshake, `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{"progressToken":1}}}`, `{"jsonrpc":"2.0","id":1,"result":{` + tools},
		{"_meta is a list", handshake, `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":[]}}`, `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,`},

		// Calls.
		{"call", handshake, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"echo","arguments":{"a": [1, 2]}}}`, `{"jsonrpc":"2.0","id":2,"result":{` + echoed + `}}`},
		{"call, stateless", "", `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"echo","arguments":{"a": [1, 2]},` + stateless + `}}`, `{"jsonrpc":"2.0","id":2,"result":{"resultType":"complete",` + serverMeta + `,` + echoed + `}}`},
		{"no arguments", handshake, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"echo"}}`, `{"jsonrpc":"2.0","id":2,"result":{"content":[{"type":"text","text":"{}"}`},
		{"tool fails", handshake, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"fail"}}`, `{"jsonrpc":"2.0","id":2,"result":{"content":[{"type":"text","text":"no daemon"}],"isError":true}}`},
		{"result is no JSON", handshake, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"broken"}}`, `{"jsonrpc":"2.0","id":2,"error":{"code":-32603,`},
		{"unknown tool", handshake, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"run_test"}}`, `{"jsonrpc":"2.0","id":2,"error":{"code":-32602,"message":"Unknown tool: \"run_test\""}}`},
		{"no tool", handshake, `{"jsonrpc":"2.0","id":2,"method":"tools/call"}`, `{"jsonrpc":"2.0","id":2,"error":{"code":-32602,`},
		{"arguments are a list", handshake, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"echo","arguments":[]}}`, `{"jsonrpc":"2.0","id":2,"error":{"code":-32602,`},

		// What is no request, or none that this server knows.
		{"unknown method", handshake, `{"jsonrpc":"2.0","id":3,"method":"resources/list"}`, `{"jsonrpc":"2.0","id":3,"error":{"code":-32601,`},
		{"unknown notification", handshake, `{"jsonrpc":"2.0","method":"notifications/x"}`, ""},
		{"notification with wrong params", handshake, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":[1]}`, ""},
		{"cancel without an id", handshake, `{"jsonrpc":"2.0","method":"notifications/cancelled"}`, ""},
		{"cancel of an unknown request", handshake, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":99}}`, ""},
		{"a call without an id", handshake, `{"jsonrpc":"2.0","method":"tools/call","params":{"name":"echo"}}`, ""},
		{"response", handshake, `{"jsonrpc":"2.0","id":3,"result":{}}`, ""},
		{"blank line", handshake, " \r", ""},
		{"not JSON", handshake, `{"jsonrpc":`, `{"jsonrpc":"2.0","error":{"code":-32700,`},
		{"not UTF-8", handshake, "{\"jsonrpc\":\"2.0\",\"id\":\"\xff\",\"method\":\"ping\"}", `{"jsonrpc":"2.0","error":{"code":-32700,`},
		{"batch", handshake, `[{"jsonrpc":"2.0","id":3,"method":"ping"}]`, `{"jsonrpc":"2.0","error":{"code":-32600,`},
		{"null id", handshake, `{"jsonrpc":"2.0","id":null,"method":"ping"}`, `{"jsonrpc":"2.0","error":{"code":-32600,`},
		{"fraction as id", handshake, `{"jsonrpc":"2.0","id":1.5,"method":"ping"}`, `{"jsonrpc":"2.0","error":{"code":-32600,`},
		{"object as id", handshake, `{"jsonrpc":"2.0","id":{},"method":"ping"}`, `{"jsonrpc":"2.0","error":{"code":-32600,`},
		{"other JSON-RPC", handshake, `{"jsonrpc":"1.0","id":3,"method":"ping"}`, `{"jsonrpc":"2.0","id":3,"error":{"code":-32600,`},
		{"no method", handshake, `{"jsonrpc":"2.0","id":3}`, `{"jsonrpc":"2.0","id":3,"error":{"code":-32600,`},
		{"method is a number", handshake, `{"jsonrpc":"2.0","id":3,"method":7}`, `{"jsonrpc":"2.0","id":3,"error":{"code":-32600,`},
		{"names differ by case", handshake, `{"jsonrpc":"2.0","id":3,"Method":"ping"}`, `{"jsonrpc":"2.0","id":3,"error":{"code":-32600,`},
		{"params are a list", handshake, `{"jsonrpc":"2.0","id":3,"method":"ping","params":[]}`, `{"jsonrpc":"2.0","id":3,"error":{"code":-32602,`},
		{"too long", handshake, `{"jsonrpc":"2.0","id":3,"method":"` + strings.Repeat("x", maxLine) + `"}`, `{"jsonrpc":"2.0","error":{"code":-32600,`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The ping shows that the server goes on.
			const ping, pong = `{"jsonrpc":"2.0","id":"last","method":"ping"}`, `{"jsonrpc":"2.0","id":"last","result":{}}`
			var out bytes.Buffer
			if err := testServer().Serve(t.Context(), strings.NewReader(tc.open+tc.send+"\n"+ping), &out); err != nil {
				t.Fatal(err)
			}
			var got []string
			for line := range strings.Lines(out.String()) {
				if line = strings.TrimSuffix(line, "\n"); line != pong && (tc.open == "" || !strings.Contains(line, `"id":"init"`)) {
					got = append(got, line)
				}
			}
			if !strings.Contains(out.String(), pong) {
				t.Errorf("no answer to the ping after it:\n%s", out.String())
			}
			if tc.want == "" && len(got) > 0 || tc.want != "" && (len(got) != 1 || !strings.HasPrefix(got[0], tc.want)) {
				t.Errorf("sent %.200s\n got %s\nwant %s", tc.send, got, tc.want)
			}
		})
	}
}

// TestActiveTool: a client must not take an active tool for a read-only one.
func TestActiveTool(t *testing.T) {
	s := testServer()
	s.Tools = s.Tools[:2]
	s.Tools[1].Active = true
	var out bytes.Buffer
	if err := s.Serve(t.Context(), strings.NewReader(handshake+`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`), &out); err != nil {
		t.Fatal(err)
	}
	const read, act = `"annotations":{"openWorldHint":false,"readOnlyHint":true}`, `"annotations":{"destructiveHint":false,"idempotentHint":false,"openWorldHint":true,"readOnlyHint":false}`
	if got := out.String(); strings.Count(got, read) != 1 || strings.Count(got, act) != 1 {
		t.Errorf("tools = %s", got)
	}
}

// client talks to a running Serve.
type client struct {
	t   *testing.T
	in  *io.PipeWriter
	out *bufio.Reader
	end chan error
}

func dialServer(ctx context.Context, t *testing.T, s *Server) *client {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	c := &client{t: t, in: inW, out: bufio.NewReader(outR), end: make(chan error, 1)}
	go func() {
		c.end <- s.Serve(ctx, inR, outW)
		_ = outW.Close()
		_ = inR.Close()
	}()
	return c
}

func (c *client) send(format string, args ...any) {
	c.t.Helper()
	if _, err := fmt.Fprintf(c.in, format+"\n", args...); err != nil {
		c.t.Fatal(err)
	}
}

func (c *client) receive(prefix string) {
	c.t.Helper()
	line, err := c.out.ReadString('\n')
	if err != nil || !strings.HasPrefix(line, prefix) {
		c.t.Fatalf("got %q, %v, want %s", line, err, prefix)
	}
}

const waitCall = `{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"wait",` + stateless + `}}`

// TestCancel: a canceled call ends and gets no answer, and its id is free
// again; the server answers others meanwhile.
func TestCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := dialServer(t.Context(), t, testServer())
		c.send(waitCall, 1)
		c.send(waitCall, 1)
		c.receive(`{"jsonrpc":"2.0","id":1,"error":{"code":-32600,`) // the id is in use
		c.send(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":1,"reason":"enough"}}`)
		c.send(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo",%s}}`, stateless)
		c.receive(`{"jsonrpc":"2.0","id":1,"result":{"resultType":"complete",` + serverMeta + `,"content":[{"type":"text","text":"{}"}`)
		synctest.Wait()
		_ = c.in.Close()
		start := time.Now()
		if err := <-c.end; err != nil || time.Since(start) != 0 {
			t.Errorf("Serve ended with %v after %v", err, time.Since(start))
		}
	})
}

// TestCallLimit: one call too many gets an error that the model sees, and at
// the end of the input the calls in progress have drainTime.
func TestCallLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var log bytes.Buffer
		s := testServer()
		s.Log = slog.New(slog.NewTextHandler(&log, nil))
		c := dialServer(t.Context(), t, s)
		for i := range maxCalls {
			c.send(waitCall, i)
		}
		c.send(waitCall, maxCalls)
		c.receive(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"resultType":"complete",%s,"content":[{"type":"text","text":"too many calls`, maxCalls, serverMeta))
		synctest.Wait()
		if got := log.String(); strings.Count(got, "\n") != 1 || !strings.Contains(got, `msg="tool failed" tool=wait err="too many calls in progress`) {
			t.Errorf("logged %q", got)
		}
		start := time.Now()
		_ = c.in.Close()
		for range maxCalls { // they fail with their context
			c.receive(`{"jsonrpc":"2.0","id":`)
		}
		if err := <-c.end; err != nil || time.Since(start) != drainTime {
			t.Errorf("Serve ended with %v after %v", err, time.Since(start))
		}
	})
}

// TestServeEnds: the ends of Serve other than that of the input.
func TestServeEnds(t *testing.T) {
	broken := errors.New("broken")
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		c := dialServer(ctx, t, testServer())
		c.send(waitCall, 1)
		synctest.Wait()
		cancel()
		_, _ = io.Copy(io.Discard, c.out)
		if err := <-c.end; !errors.Is(err, context.Canceled) {
			t.Errorf("canceled: %v", err)
		}

		c = dialServer(t.Context(), t, testServer())
		_ = c.in.CloseWithError(broken)
		if err := <-c.end; !errors.Is(err, broken) {
			t.Errorf("input fails: %v", err)
		}

		var log bytes.Buffer
		s := testServer()
		s.Log = slog.New(slog.NewTextHandler(&log, nil))
		in, inW := io.Pipe()
		out, outW := io.Pipe()
		_ = out.CloseWithError(broken)
		end := make(chan error, 1)
		go func() { end <- s.Serve(t.Context(), in, outW) }()
		_, _ = io.WriteString(inW, "x\n")
		if err := <-end; !errors.Is(err, broken) {
			t.Errorf("output fails: %v", err)
		}
		_ = inW.Close()
		if !strings.Contains(log.String(), "message refused") {
			t.Errorf("log: %s", log.String())
		}
	})
}

// TestClientStopsReading: a client that no longer reads cannot keep Serve from
// ending, neither with its context nor with the end of the input.
func TestClientStopsReading(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		serve := func(ctx context.Context) (in *io.PipeWriter, end chan error) {
			inR, in := io.Pipe()
			outR, outW := io.Pipe()
			t.Cleanup(func() { _, _ = in.Close(), outR.Close() })
			end = make(chan error, 1)
			go func() { end <- testServer().Serve(ctx, inR, outW) }()
			return in, end
		}
		ctx, cancel := context.WithCancel(t.Context())
		in, end := serve(ctx)
		_, _ = fmt.Fprintln(in, `{"jsonrpc":"2.0","id":"p","method":"ping"}`)
		synctest.Wait()
		start := time.Now()
		cancel()
		if err := <-end; !errors.Is(err, context.Canceled) || time.Since(start) != drainTime {
			t.Errorf("canceled: Serve ended with %v after %v", err, time.Since(start))
		}

		in, end = serve(t.Context())
		_, _ = fmt.Fprintf(in, waitCall+"\n", 1)
		synctest.Wait()
		start = time.Now()
		_ = in.Close()
		if err := <-end; err != nil || time.Since(start) != 2*drainTime {
			t.Errorf("end of input: Serve ended with %v after %v", err, time.Since(start))
		}
	})
}

// FuzzServe: whatever the client sends, the server neither panics nor writes
// anything but responses, at most one for each line.
func FuzzServe(f *testing.F) {
	f.Add([]byte(handshake + `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	f.Add([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo","arguments":{"a":"<\n>"},` + stateless + `}}`))
	f.Add([]byte(`{"jsonrpc":"2.0","id":"a","method":"server/discover","params":{` + stateless + `}}` + "\n[]\nnull\n{}\n\"\n\n"))
	f.Add([]byte(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":[1]}}` + "\r\n" + `{"id":-0,"jsonrpc":"2.0","method":""}`))
	s := testServer()
	s.Tools = s.Tools[:2] // those that return at once
	f.Fuzz(func(t *testing.T, input []byte) {
		var out bytes.Buffer
		if err := s.Serve(t.Context(), bytes.NewReader(input), &out); err != nil {
			t.Fatal(err)
		}
		answers := 0
		for line := range bytes.Lines(out.Bytes()) {
			answers++
			var r struct {
				Version string          `json:"jsonrpc"`
				ID      json.RawMessage `json:"id"`
				Result  json.RawMessage `json:"result"`
				Error   *wireError      `json:"error"`
			}
			dec := json.NewDecoder(bytes.NewReader(line))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&r); err != nil || r.Version != "2.0" || (r.Result == nil) == (r.Error == nil) || r.Result != nil && !isID(r.ID) {
				t.Errorf("%v in the answer %q", err, line)
			}
		}
		if lines := bytes.Count(input, []byte("\n")) + 1; answers > lines {
			t.Errorf("%d answers to %d lines", answers, lines)
		}
	})
}
