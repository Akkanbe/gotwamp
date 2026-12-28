package mcp

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/cli"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/daemon"
	"github.com/Akkanbe/gotwamp/internal/testpki"
)

const sessions = 7

// site is a gotwampd on loopback that measures itself, and the files of its
// clients, by access: one in read_only_names, one in delegated_names and one
// in allowed_names.
//
//declscope:shared // delegated_test.go runs tests against one
type site struct {
	api, light string
	socket     string
	reader     testpki.Pair
	delegated  testpki.Pair
	admin      testpki.Pair
	logs       lockedBuffer
	//declscope:private
	ca string
}

// lockedBuffer takes the logs of a daemon while a test reads them.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

//declscope:shared // delegated_test.go runs tests against one
func startSite(t *testing.T, change ...func(*config.Config)) *site {
	t.Helper()
	ca := testpki.NewCA(t, "test")
	server := ca.Server("gotwampd")
	s := &site{ca: ca.Path, reader: ca.Client("agent"), delegated: ca.Client("tester"), admin: ca.Client("admin")}
	c := config.Default()
	c.Daemon.API.Socket = filepath.Join(t.TempDir(), "d.sock")
	c.Daemon.API.TCP = config.APITCP{
		Listen: "127.0.0.1:0", CA: ca.Path, Cert: server.Cert, Key: server.Key,
		AllowedNames: []string{"admin"}, DelegatedNames: []string{"tester"}, ReadOnlyNames: []string{"agent"},
	}
	c.Daemon.Delegation.Destinations = []string{"127.0.0.1"}
	// The reflectors of the site have any free port.
	c.Daemon.Delegation.ControlPorts, c.Daemon.Delegation.LightPorts = []string{"1-65535"}, []string{"1-65535"}
	c.Daemon.Delegation.MaxPackets, c.Daemon.Delegation.BudgetPackets = 20, 60
	c.Daemon.Metrics.Listen = ""
	c.Sender.Enabled = true
	c.Reflector.Control.Listen = []string{"127.0.0.1:0"}
	c.Reflector.Light.Listeners = []config.LightListener{{Listen: "127.0.0.1:0"}}
	for _, f := range change {
		f(c)
	}
	ctx, cancel := context.WithCancel(t.Context())
	d, err := daemon.Start(ctx, c, daemon.Options{Logger: slog.New(slog.NewTextHandler(&s.logs, nil))})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		if err := d.Wait(); err != nil {
			t.Errorf("gotwampd: %v", err)
		}
	})
	s.socket = c.Daemon.API.Socket
	s.api, s.light = d.RemoteAddr().String(), fmt.Sprint(d.LightAddrs()[0].Port())

	// The sessions come from an administrator, over the socket. Each runs
	// every two seconds.
	for i := range sessions {
		args := []string{
			"session", "add", fmt.Sprintf("path-%d", i), "--socket", c.Daemon.API.Socket, "--target", "127.0.0.1",
			"-p", fmt.Sprint(d.ControlAddrs()[0].Port()), "-c", "2", "-i", "10ms", "-L", "900ms", "--frequency", "2s",
		}
		var errs bytes.Buffer
		if code := cli.Main(t.Context(), args, cli.BuildInfo{}, cli.Env{Stderr: &errs}); code != cli.ExitOK {
			t.Fatalf("%q: exit %d %s", args, code, errs.String())
		}
	}
	return s
}

// flags connect a command as one of the clients.
//
//declscope:shared // delegated_test.go connects its commands with it
func (s *site) flags(as testpki.Pair) []string {
	return []string{"--server", s.api, "--tls-ca", s.ca, "--tls-cert", as.Cert, "--tls-key", as.Key}
}

// dial connects as one of the clients.
//
//declscope:shared // delegated_test.go records the RPCs of the tools with it
func (s *site) dial(as testpki.Pair, opts ...grpc.DialOption) (*grpc.ClientConn, error) {
	pem, err := os.ReadFile(s.ca)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(pem)
	pair, err := tls.LoadX509KeyPair(as.Cert, as.Key)
	if err != nil {
		return nil, err
	}
	creds := credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS13, RootCAs: pool, Certificates: []tls.Certificate{pair}})
	return grpc.NewClient(s.api, append(opts, grpc.WithTransportCredentials(creds))...)
}

// refused are the RPCs that gotwampd refuses a client whatever it asks for.
// It asks for every RPC of the API.
//
//declscope:shared // delegated_test.go classifies the active tools with it
func (s *site) refused(t *testing.T, as testpki.Pair) map[string]bool {
	t.Helper()
	conn, err := s.dial(as)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	refused := map[string]bool{}
	for _, file := range []protoreflect.FileDescriptor{gotwampv1.File_gotwamp_v1_daemon_proto, gotwampv1.File_gotwamp_v1_sender_proto, gotwampv1.File_gotwamp_v1_reflector_proto} {
		for i := range file.Services().Len() {
			svc := file.Services().Get(i)
			for j := range svc.Methods().Len() {
				m := svc.Methods().Get(j)
				method := fmt.Sprintf("/%s/%s", svc.FullName(), m.Name())
				if callEmpty(t, conn, method, m) == codes.PermissionDenied {
					refused[method] = true
				}
			}
		}
	}
	return refused
}

func callEmpty(t *testing.T, conn *grpc.ClientConn, method string, m protoreflect.MethodDescriptor) codes.Code {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	req, resp := dynamicpb.NewMessage(m.Input()), dynamicpb.NewMessage(m.Output())
	if !m.IsStreamingServer() {
		return status.Code(conn.Invoke(ctx, method, req, resp))
	}
	stream, err := conn.NewStream(ctx, &grpc.StreamDesc{ServerStreams: true}, method)
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.SendMsg(req); err != nil && err != io.EOF {
		t.Fatal(err)
	}
	return status.Code(stream.RecvMsg(resp)) // the sessions give a watch an event soon
}

// recorder notes the RPCs that are called over a connection.
//
//declscope:shared // delegated_test.go classifies the active tools with it
type recorder struct {
	//declscope:private
	mu sync.Mutex
	//declscope:private
	called map[string]bool
}

func (r *recorder) note(method string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.called == nil {
		r.called = map[string]bool{}
	}
	r.called[method] = true
}

// take returns the RPCs called since the last take.
//
//declscope:shared // delegated_test.go classifies the active tools with it
func (r *recorder) take() map[string]bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	called := r.called
	r.called = nil
	return called
}

//declscope:shared // delegated_test.go classifies the active tools with it
func (r *recorder) options() []grpc.DialOption {
	return []grpc.DialOption{
		grpc.WithChainUnaryInterceptor(func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, next grpc.UnaryInvoker, opts ...grpc.CallOption) error {
			r.note(method)
			return next(ctx, method, req, reply, cc, opts...)
		}),
		grpc.WithChainStreamInterceptor(func(ctx context.Context, desc *grpc.StreamDesc, cc *grpc.ClientConn, method string, next grpc.Streamer, opts ...grpc.CallOption) (grpc.ClientStream, error) {
			r.note(method)
			return next(ctx, desc, cc, method, opts...)
		}),
	}
}

// client talks to a running "gotwamp mcp".
//
//declscope:shared // delegated_test.go calls run_test with it
type client struct {
	t   *testing.T
	in  io.Writer
	out *bufio.Reader
	//declscope:private
	id int
}

// startMCP runs "gotwamp mcp" with flags until the test ends.
//
//declscope:shared // delegated_test.go calls run_test with it
func startMCP(t *testing.T, env cli.Env, flags ...string) *client {
	t.Helper()
	in, inW := io.Pipe()
	out, outW := io.Pipe()
	env.Stdin, env.Stdout, env.Stderr = in, outW, t.Output()
	env.Getenv = func(string) string { return "" }
	end := make(chan int, 1)
	// t.Context ends before the cleanup does, and the server has to end with
	// its input.
	ctx := context.WithoutCancel(t.Context())
	go func() {
		code := cli.Main(ctx, append([]string{"mcp"}, flags...), cli.BuildInfo{}, env)
		_, _ = in.Close(), outW.Close() // a test that still talks to it fails
		end <- code
	}()
	t.Cleanup(func() {
		_ = inW.Close()
		_ = out.Close()
		if code := <-end; code != cli.ExitOK {
			t.Errorf("gotwamp mcp: exit %d", code)
		}
	})
	c := &client{t: t, in: inW, out: bufio.NewReader(out)}
	c.request("initialize", `{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1"}}`, nil)
	if _, err := io.WriteString(inW, `{"jsonrpc":"2.0","method":"notifications/initialized"}`+"\n"); err != nil {
		t.Fatal(err)
	}
	return c
}

// request sends a request and decodes its result into result. It returns the
// message of an error.
//
//declscope:shared // delegated_test.go makes calls that fail
func (c *client) request(method, params string, result any) string {
	c.t.Helper()
	c.id++
	if _, err := fmt.Fprintf(c.in, `{"jsonrpc":"2.0","id":%d,"method":%q,"params":%s}`+"\n", c.id, method, params); err != nil {
		c.t.Fatal(err)
	}
	line, err := c.out.ReadBytes('\n')
	if err != nil {
		c.t.Fatal(err)
	}
	var r struct {
		ID     int             `json:"id"`
		Result json.RawMessage `json:"result"`
		Error  struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(line, &r); err != nil || r.ID != c.id {
		c.t.Fatalf("%v in the answer %s", err, line)
	}
	if result != nil && r.Result != nil {
		if err := json.Unmarshal(r.Result, result); err != nil {
			c.t.Fatal(err)
		}
	}
	return r.Error.Message
}

// call calls a tool that must succeed, and decodes its result.
//
//declscope:shared // delegated_test.go calls run_test with it
func (c *client) call(tool, args string, result any) {
	c.t.Helper()
	var r struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		Structured json.RawMessage `json:"structuredContent"`
		IsError    bool            `json:"isError"`
	}
	if err := c.request("tools/call", fmt.Sprintf(`{"name":%q,"arguments":%s}`, tool, args), &r); err != "" || r.IsError || len(r.Content) == 0 {
		c.t.Fatalf("%s %s: %s %+v", tool, args, err, r.Content)
	}
	if err := json.Unmarshal(r.Structured, result); err != nil {
		c.t.Fatal(err)
	}
}

// tools returns the names of the tools, and whether each is read-only.
//
//declscope:shared // delegated_test.go looks for the active tools
func (c *client) tools() (names []string, readOnly map[string]bool) {
	c.t.Helper()
	var list struct {
		Tools []struct {
			Name        string `json:"name"`
			Annotations struct {
				ReadOnly bool `json:"readOnlyHint"`
			} `json:"annotations"`
		} `json:"tools"`
	}
	c.request("tools/list", "{}", &list)
	readOnly = map[string]bool{}
	for _, t := range list.Tools {
		names = append(names, t.Name)
		readOnly[t.Name] = t.Annotations.ReadOnly
	}
	return names, readOnly
}

// arguments has a call of every read-only tool that succeeds.
//
//declscope:shared // delegated_test.go calls the tools with them
func (s *site) arguments() map[string]string {
	return map[string]string{
		"get_status":              `{}`,
		"get_capabilities":        `{}`,
		"list_sessions":           `{"limit":2}`,
		"get_session":             `{"name":"path-0"}`,
		"get_session_stats":       `{"name":"path-0"}`,
		"watch_results":           `{"max_events":1}`,
		"resolve_test":            fmt.Sprintf(`{"target":"127.0.0.1","mode":"MODE_LIGHT","receiver_port":%s}`, s.light),
		"get_reflector_status":    `{}`,
		"list_reflector_sessions": `{}`,
	}
}

// TestToolsCallReadOnlyRPCs: whatever a tool calls, gotwampd allows it to a
// read-only client. A new tool fails here until it has arguments above.
func TestToolsCallReadOnlyRPCs(t *testing.T) {
	t.Parallel()
	s := startSite(t)
	refused := s.refused(t, s.reader)
	if !refused[gotwampv1.SenderService_RunTest_FullMethodName] || !refused[gotwampv1.SenderService_DeleteSession_FullMethodName] {
		t.Fatalf("this client is not read-only; it is refused %v", slices.Collect(maps.Keys(refused)))
	}
	rec := &recorder{}
	c := startMCP(t, cli.Env{Dial: func(string) (*grpc.ClientConn, error) { return s.dial(s.reader, rec.options()...) }})
	tools, readOnly := c.tools()
	args := s.arguments()
	if want := slices.Sorted(maps.Keys(args)); !slices.Equal(slices.Sorted(slices.Values(tools)), want) {
		t.Fatalf("the server offers %q, this test knows %q", tools, want)
	}
	for _, tool := range tools {
		if !readOnly[tool] {
			t.Errorf("%s is not announced as read-only", tool)
		}
		rec.take()
		c.call(tool, args[tool], new(map[string]any))
		called := rec.take()
		// Each tool is named after its RPC.
		own := false
		for method := range called {
			if refused[method] {
				t.Errorf("%s calls %s, which a read-only client may not", tool, method)
			}
			own = own || strings.EqualFold(method[strings.LastIndex(method, "/")+1:], strings.ReplaceAll(tool, "_", ""))
		}
		if !own {
			t.Errorf("%s called %v", tool, slices.Collect(maps.Keys(called)))
		}
	}
}

// TestReadOnlyClient is what PLAN P3 asks for: with a certificate in
// read_only_names, an MCP client lists the sessions across pages, reads their
// statistics, and cannot send packets.
func TestReadOnlyClient(t *testing.T) {
	t.Parallel()
	s := startSite(t)
	c := startMCP(t, cli.Env{}, s.flags(s.reader)...)

	var names []string
	for token, pages := "", 1; ; pages++ {
		var page struct {
			Sessions []struct {
				Spec struct {
					Name string `json:"name"`
				} `json:"spec"`
			} `json:"sessions"`
			Total int    `json:"sessions_total"`
			Next  string `json:"next_page_token"`
		}
		c.call("list_sessions", fmt.Sprintf(`{"limit":3,"page_token":%q}`, token), &page)
		for _, x := range page.Sessions {
			names = append(names, x.Spec.Name)
		}
		if token = page.Next; token == "" {
			if pages != 3 || page.Total != sessions || len(names) != sessions || !slices.IsSorted(names) {
				t.Errorf("%d pages with %q of %d", pages, names, page.Total)
			}
			break
		}
	}

	var watched struct {
		Events []struct {
			Session string         `json:"session"`
			Summary map[string]any `json:"summary"`
		} `json:"events"`
		EndedBy string `json:"ended_by"`
	}
	c.call("watch_results", `{"sessions":["path-3"],"max_events":1,"max_seconds":60}`, &watched)
	if len(watched.Events) != 1 || watched.Events[0].Session != "path-3" || watched.Events[0].Summary["sent"] != 2.0 || watched.EndedBy != "max_events" {
		t.Errorf("watch_results: %+v", watched)
	}
	var stats struct {
		Summaries []struct {
			Session  string `json:"session"`
			Received int    `json:"received"`
		} `json:"summaries"`
	}
	c.call("get_session_stats", `{"name":"path-3"}`, &stats)
	if len(stats.Summaries) == 0 || stats.Summaries[0].Session != "path-3" || stats.Summaries[0].Received != 2 {
		t.Errorf("get_session_stats: %+v", stats)
	}

	// Nothing starts a test. resolve_test is about one against the Light
	// reflector, which no session uses: it stays without packets.
	for _, tool := range []string{"run_test", "stop_test", "create_session", "update_session", "delete_session", "start_session", "stop_session", "reload_config"} {
		if err := c.request("tools/call", fmt.Sprintf(`{"name":%q,"arguments":{}}`, tool), nil); !strings.Contains(err, "Unknown tool") {
			t.Errorf("%s: %q", tool, err)
		}
	}
	c.call("resolve_test", s.arguments()["resolve_test"], new(map[string]any))
	var reflector struct {
		Counters []struct {
			Kind     string `json:"kind"`
			Received string `json:"packets_received"`
		} `json:"counters"`
	}
	c.call("get_reflector_status", `{}`, &reflector)
	light := slices.IndexFunc(reflector.Counters, func(x struct {
		Kind     string `json:"kind"`
		Received string `json:"packets_received"`
	},
	) bool {
		return x.Kind == "REFLECTOR_KIND_LIGHT"
	})
	if light < 0 || reflector.Counters[light].Received != "0" {
		t.Errorf("the Light reflector got packets: %+v", reflector)
	}

	// The certificate has no more rights than the tools.
	if strings.Contains(s.logs.String(), "API call refused") {
		t.Errorf("gotwampd refused a call:\n%s", s.logs.String())
	}
	var errs bytes.Buffer
	if code := cli.Main(t.Context(), append(s.flags(s.reader), "ping", "-c", "1", "127.0.0.1"), cli.BuildInfo{}, cli.Env{Stderr: &errs}); code != cli.ExitFailure || !strings.Contains(errs.String(), "PermissionDenied") {
		t.Errorf("ping with the same certificate: exit %d %s", code, errs.String())
	}
}

// TestWatchTimeLimit: without results, watch_results ends in time and says
// so.
func TestWatchTimeLimit(t *testing.T) {
	t.Parallel()
	s := startSite(t)
	c := startMCP(t, cli.Env{}, s.flags(s.reader)...)
	var watched map[string]any
	start := time.Now()
	c.call("watch_results", `{"sessions":["unknown"],"max_seconds":1}`, &watched)
	if took := time.Since(start); len(watched["events"].([]any)) != 0 || watched["ended_by"] != "max_seconds" || took < time.Second || took > 20*time.Second {
		t.Errorf("after %v: %v", took, watched)
	}
}
