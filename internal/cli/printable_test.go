package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

func TestPrintable(t *testing.T) {
	for in, want := range map[string]string{
		"":                       "",
		`plain "text" \ 100% µs`: `plain "text" \ 100% µs`,
		"東京 🗼":                   "東京 🗼",
		"a\x1b[31mb":             `a\x1b[31mb`,
		"a\nb\r\tc\x00":          `a\nb\r\tc\x00`,
		"\x7f\u0080\u009b\u00a0": `\x7f\u0080\u009b` + "\u00a0",
		"octet \x9b2J":           `octet \x9b2J`,
		"\ufffd":                 "\ufffd",
		// The bidirectional controls, and the neighbors of their ranges.
		"\u061b\u061c\u061d":                                     "\u061b" + `\u061c` + "\u061d",
		"\u200d\u200e\u200f\u2010":                               "\u200d" + `\u200e\u200f` + "\u2010",
		"\u2027\u2028\u2029\u202a\u202b\u202c\u202d\u202e\u202f": "\u2027" + `\u2028\u2029\u202a\u202b\u202c\u202d\u202e` + "\u202f",
		"\u2065\u2066\u2067\u2068\u2069\u206a":                   "\u2065" + `\u2066\u2067\u2068\u2069` + "\u206a",
	} {
		if got := printable(in); got != want || printable(got) != want {
			t.Errorf("printable(%q) = %q, want %q", in, got, want)
		}
	}
	if got := printableLines("two problems:\n  \x1b[2J\n"); got != "two problems:\n  \\x1b[2J\n" {
		t.Errorf("printableLines: %q", got)
	}
}

// hostileText has an escape sequence, a line of its own, a C1 character (which
// some terminals take for ESC [), a tab, DEL, and bidirectional controls that
// turn the text after them around. A JSON encoder need not escape U+2028.
const hostileText = "x\x1b[2J\nforged\u009b31m\t\x7f\u0085\u202egnp.exe\u2066\u200f\u061c\u2028東京"

// hostileIn reports whether v, a decoded JSON document, has hostileText.
//
//declscope:shared // mcptools_test.go reads the results of tools with it
func hostileIn(v any) bool {
	switch v := v.(type) {
	case string:
		return strings.Contains(v, hostileText)
	case []any:
		return slices.ContainsFunc(v, hostileIn)
	case map[string]any:
		for k, e := range v {
			if hostileIn(k) || hostileIn(e) {
				return true
			}
		}
	}
	return false
}

// fillHostile sets every string in m to hostileText, and creates the messages
// and sets the enums that m lacks, so that the test covers fields that are added
// later.
func fillHostile(m protoreflect.Message) {
	switch m.Interface().(type) {
	case *durationpb.Duration, *timestamppb.Timestamp:
		return
	}
	hostile := protoreflect.ValueOfString(hostileText)
	fields := m.Descriptor().Fields()
	for i := range fields.Len() {
		f := fields.Get(i)
		optional := f.ContainingOneof() != nil && !f.ContainingOneof().IsSynthetic() || f.Name() == "compare"
		switch {
		case f.Name() == "next_page_token", optional && !m.Has(f):
		case f.IsMap():
			if f.MapKey().Kind() == protoreflect.StringKind && f.MapValue().Kind() == protoreflect.StringKind {
				m.Mutable(f).Map().Set(hostile.MapKey(), hostile)
			}
		case f.IsList() && f.Kind() == protoreflect.StringKind:
			m.Mutable(f).List().Append(hostile)
		case f.IsList() && f.Message() != nil:
			list := m.Mutable(f).List()
			if list.Len() == 0 {
				list.AppendMutable()
			}
			for j := range list.Len() {
				fillHostile(list.Get(j).Message())
			}
		case f.IsList():
		case f.Enum() != nil:
			if !m.Has(f) {
				values := f.Enum().Values()
				m.Set(f, protoreflect.ValueOfEnum(values.Get(values.Len()-1).Number()))
			}
		case f.Kind() == protoreflect.StringKind:
			m.Set(f, hostile)
		case f.Message() != nil:
			fillHostile(m.Mutable(f).Message())
		}
	}
}

// hostileStream fills the messages of a stream.
type hostileStream struct{ grpc.ServerStream }

func (s hostileStream) SendMsg(m any) error {
	c := proto.Clone(m.(proto.Message))
	fillHostile(c.ProtoReflect())
	return s.ServerStream.SendMsg(c)
}

// hostileDaemon serves fake on a socket, with hostileText wherever its answers
// have text, or, if refuses is set, in the error of every RPC. An older
// gotwampd lets such text through, in the labels of a session for example.
//
//declscope:shared // mcptools_test.go calls the tools against it
func hostileDaemon(t *testing.T, fake *fakeDaemon, refuses bool) (socket string) {
	t.Helper()
	refusal := status.Error(codes.FailedPrecondition, hostileText)
	srv := grpc.NewServer(
		grpc.UnaryInterceptor(func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
			if refuses {
				return nil, refusal
			}
			resp, err := handler(ctx, req)
			if _, ok := req.(*gotwampv1.GetCapabilitiesRequest); ok { // which the fake does not know
				resp, err = &gotwampv1.GetCapabilitiesResponse{}, nil
			}
			if err == nil {
				fillHostile(resp.(proto.Message).ProtoReflect())
			}
			return resp, err
		}),
		grpc.StreamInterceptor(func(s any, stream grpc.ServerStream, _ *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
			if refuses {
				return refusal
			}
			return handler(s, hostileStream{stream})
		}),
	)
	gotwampv1.RegisterDaemonServiceServer(srv, fake)
	gotwampv1.RegisterSenderServiceServer(srv, fake)
	gotwampv1.RegisterReflectorServiceServer(srv, fake)
	socket = filepath.Join(t.TempDir(), "d.sock")
	lis, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	return socket
}

// TestHostileText: text of gotwampd cannot act on the terminal, nor pass for
// lines of the output, in any command. A reader of the JSON output gets it as it
// is.
func TestHostileText(t *testing.T) {
	fake := newFakeDaemon()
	fake.resolve = func(s *gotwampv1.TestSpec) *gotwampv1.ResolveTestResponse {
		return &gotwampv1.ResolveTestResponse{Spec: s}
	}
	run := []*gotwampv1.TestEvent{
		{Event: &gotwampv1.TestEvent_Started{Started: &gotwampv1.RunStarted{}}},
		{Event: &gotwampv1.TestEvent_Summary{Summary: &gotwampv1.RunSummary{Sent: 1, Received: 1}}},
		{Event: &gotwampv1.TestEvent_Error{Error: &gotwampv1.RunError{}}},
	}
	compare := &gotwampv1.TestComparison{Dimension: gotwampv1.ComparisonDimension_COMPARISON_DIMENSION_DSCP, Values: []uint32{0, 46}}
	comparison := []*gotwampv1.TestEvent{
		{Row: proto.Uint32(0), Event: &gotwampv1.TestEvent_Started{Started: &gotwampv1.RunStarted{}}},
		{Row: proto.Uint32(1), Event: &gotwampv1.TestEvent_Started{Started: &gotwampv1.RunStarted{}}},
		{Row: proto.Uint32(1), Event: &gotwampv1.TestEvent_Error{Error: &gotwampv1.RunError{}}},
		{Event: &gotwampv1.TestEvent_Comparison{Comparison: &gotwampv1.ComparisonSummary{
			Spec: &gotwampv1.TestSpec{Compare: compare}, Rows: []*gotwampv1.ComparisonRow{{}, {}},
		}}},
	}
	fake.watch = run
	answers, refuses := hostileDaemon(t, fake, false), hostileDaemon(t, fake, true)
	for _, tc := range []struct {
		args   []string
		events []*gotwampv1.TestEvent
	}{
		{args: []string{"status"}},
		{args: []string{"capabilities"}},
		{args: []string{"config", "reload"}},
		{args: []string{"doctor"}},
		{args: []string{"session", "list"}},
		{args: []string{"session", "show", "tokyo"}},
		{args: []string{"session", "add", "a", "--target", "192.0.2.10"}},
		{args: []string{"stats", "tokyo"}},
		{args: []string{"watch"}},
		{args: []string{"reflector", "status"}},
		{args: []string{"reflector", "sessions"}},
		{args: []string{"ping", "--dry-run", "192.0.2.10"}},
		{args: []string{"ping", "192.0.2.10"}, events: run},
		{args: []string{"ping", "-M", "192.0.2.10"}, events: run},
		{args: []string{"ping", "--compare", "dscp=be,ef", "192.0.2.10"}, events: comparison},
	} {
		fake.events = tc.events
		twping := slices.Contains(tc.args, "-M") // its format has tabs
		for _, socket := range []string{answers, refuses} {
			for _, output := range outputFormats {
				if twping && output != "table" {
					continue
				}
				var out, errb bytes.Buffer
				Main(t.Context(), append([]string{"--socket", socket, "--output", output}, tc.args...), BuildInfo{},
					Env{Stdout: &out, Stderr: &errb, Getenv: func(string) string { return "" }})
				raw := func(r rune) bool { return actsOnTerminal(r) && r != '\n' && (r != '\t' || !twping) }
				all := out.String() + errb.String()
				if output == "table" && !strings.Contains(all, `x\x1b[2J`) {
					t.Errorf("%v: the text is not there:\n%q", tc.args, all)
				}
				if output != "table" {
					if strings.ContainsRune(out.String(), '\u2028') {
						t.Errorf("%v --output %s: U+2028 as it is:\n%q", tc.args, output, out.String())
					}
					found := false
					for dec := json.NewDecoder(&out); dec.More(); {
						var doc any
						if err := dec.Decode(&doc); err != nil {
							t.Errorf("%v --output %s: %v", tc.args, output, err)
							break
						}
						found = found || hostileIn(doc)
					}
					if socket == answers && !found {
						t.Errorf("%v --output %s: the text does not read back:\n%q", tc.args, output, all)
					}
				}
				// An error can have several lines, so refusals keep theirs.
				if strings.ContainsFunc(all, raw) || socket == answers && strings.Contains(all, "\nforged") {
					t.Errorf("%v --output %s:\n%q", tc.args, output, all)
				}
			}
		}
	}
}

// TestHelpHostileEnvironment: the help shows the defaults that come from the
// environment, quoted like the other text.
func TestHelpHostileEnvironment(t *testing.T) {
	env := map[string]string{}
	for _, name := range []string{"GOTWAMP_SOCKET", "GOTWAMP_SERVER", "GOTWAMP_TLS_CA", "GOTWAMP_TLS_CERT", "GOTWAMP_TLS_KEY", "GOTWAMP_KEYS_FILE"} {
		env[name] = hostileText
	}
	raw := func(r rune) bool { return actsOnTerminal(r) && r != '\n' }
	for _, args := range [][]string{{"--help"}, {"ping", "--help"}, {"session", "add", "--help"}, {"mcp", "--help"}} {
		o := gotwamp(t.Context(), nil, env, args...)
		if text := o.stdout + o.stderr; o.code != ExitOK || strings.ContainsFunc(text, raw) || !strings.Contains(text, `x\x1b[2J\nforged\u009b31m`) {
			t.Errorf("%v: exit %d\n%q", args, o.code, text)
		}
	}
}
