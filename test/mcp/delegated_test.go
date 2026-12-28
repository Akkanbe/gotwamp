package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/cli"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/testpki"
)

// ran is the result of run_test.
type ran struct {
	RunID   string `json:"run_id"`
	Summary struct {
		Sent, Received int
		Thresholds     struct {
			Outcome string `json:"outcome"`
		}
		Quality map[string]any
	}
}

// lightTest are the arguments of a test of the site's own Light reflector. It
// ends with the last reply; the timeout only gives a busy machine time.
func (s *site) lightTest(target string, count int) string {
	return fmt.Sprintf(`{"target":%q,"mode":"MODE_LIGHT","receiver_port":%s,"count":%d,"interval":"0.020s","timeout":"2s"}`, target, s.light, count)
}

// refuse calls run_test, which must fail, and returns the error.
func (c *client) refuse(args string) string {
	c.t.Helper()
	var r struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := c.request("tools/call", `{"name":"run_test","arguments":`+args+`}`, &r); err != "" || !r.IsError || len(r.Content) != 1 {
		c.t.Fatalf("run_test %s: %s %+v", args, err, r)
	}
	return r.Content[0].Text
}

// lightPackets is how many test packets the Light reflector, which no session
// uses, has received.
func (c *client) lightPackets() string {
	c.t.Helper()
	var status struct {
		Counters []struct {
			Kind     string `json:"kind"`
			Received string `json:"packets_received"`
		} `json:"counters"`
	}
	c.call("get_reflector_status", `{}`, &status)
	for _, x := range status.Counters {
		if x.Kind == "REFLECTOR_KIND_LIGHT" {
			return x.Received
		}
	}
	return "?"
}

// TestToolsByAccess: with --allow-tests, a tool that is announced as read-only
// calls only what gotwampd allows to a read-only client, and any other tool
// only what it allows to a delegated one.
func TestToolsByAccess(t *testing.T) {
	t.Parallel()
	s := startSite(t)
	readOnlyRefused, delegatedRefused := s.refused(t, s.reader), s.refused(t, s.delegated)
	const runTest = gotwampv1.SenderService_RunTest_FullMethodName
	for _, method := range []string{gotwampv1.SenderService_CreateSession_FullMethodName, gotwampv1.DaemonService_ReloadConfig_FullMethodName} {
		if !delegatedRefused[method] {
			t.Fatalf("a delegated client may call %s", method)
		}
	}
	rec := &recorder{}
	c := startMCP(t, cli.Env{Dial: func(string) (*grpc.ClientConn, error) { return s.dial(s.delegated, rec.options()...) }}, "--allow-tests")
	args := s.arguments()
	args["resolve_test"] = s.lightTest("127.0.0.1", 1) // the defaults have more packets than the bounds
	args["run_test"] = s.lightTest("127.0.0.1", 1)
	tools, readOnly := c.tools()
	if len(tools) != len(args) {
		t.Fatalf("the server offers %q", tools)
	}
	var active []string
	for _, tool := range tools {
		refused := readOnlyRefused
		if !readOnly[tool] {
			active, refused = append(active, tool), delegatedRefused
		}
		rec.take()
		c.call(tool, args[tool], new(map[string]any))
		called := rec.take()
		for method := range called {
			if refused[method] {
				t.Errorf("%s calls %s, which its access does not allow", tool, method)
			}
		}
		if called[runTest] == readOnly[tool] {
			t.Errorf("%s (read-only: %v) called %v", tool, readOnly[tool], called)
		}
	}
	if !slices.Equal(active, []string{"run_test"}) {
		t.Errorf("active tools: %q", active)
	}
}

// TestDelegatedClient: an MCP client measures within the bounds, learns which
// bound it exceeds, and shares the budget with the others. This holds for a
// certificate in delegated_names, one with full access, and the socket.
func TestDelegatedClient(t *testing.T) {
	t.Parallel()
	s := startSite(t)
	socket := []string{"--allow-tests", "--socket", s.socket}
	with := func(as testpki.Pair) []string { return append(s.flags(as), "--allow-tests") }
	c := startMCP(t, cli.Env{}, with(s.delegated)...)
	local := startMCP(t, cli.Env{}, socket...)
	admin := startMCP(t, cli.Env{}, with(s.admin)...)

	// Nothing refused sends a packet.
	for _, x := range []*client{c, local, admin} {
		for args, want := range map[string]string{
			s.lightTest("127.0.0.2", 1):                            "127.0.0.2 is not an allowed destination of delegated tests (daemon.delegation.destinations: 127.0.0.1/32)",
			s.lightTest("::ffff:127.0.0.2", 1):                     "127.0.0.2 is not an allowed destination",
			s.lightTest("127.0.0.1", 21):                           "21 packets are more than a delegated test may have, 20 (daemon.delegation.max_packets)",
			`{"target":"127.0.0.1","count":1,"interval":"0.001s"}`: "daemon.delegation.max_rate_pps",
			`{"target":"127.0.0.1","count":1,"timeout":"60s"}`:     "daemon.delegation.max_duration",
			`{"target":"127.0.0.1","count":1,"padding":1401}`:      "daemon.delegation.max_padding",
			`{"target":"127.0.0.1","dscp":64}`:                     "dscp",
			`{"target":"127.0.0.1","source_address":"::1"}`:        "source",
		} {
			if got := x.refuse(args); !strings.Contains(got, want) {
				t.Errorf("run_test %s: %q, want %q", args, got, want)
			}
		}
	}
	if n := c.lightPackets(); n != "0" {
		t.Errorf("%s packets were sent for refused tests", n)
	}

	var r ran
	c.call("run_test", strings.Replace(s.lightTest("127.0.0.1", 20), "{", `{"thresholds":"loss>50%",`, 1), &r)
	if r.RunID == "" || r.Summary.Sent != 20 || r.Summary.Received != 20 || len(r.Summary.Quality) == 0 || r.Summary.Thresholds.Outcome != "THRESHOLD_OUTCOME_PASSED" {
		t.Errorf("run_test: %+v", r)
	}
	local.call("run_test", s.lightTest("127.0.0.1", 20), &r)
	// A name counts by the address it resolves to. On a host with IPv6,
	// localhost is ::1 first, which the destinations do not have.
	admin.call("run_test", strings.Replace(s.lightTest("localhost", 15), "{", `{"ipv":"ADDRESS_FAMILY_IPV4",`, 1), &r)
	if n := c.lightPackets(); n != "55" {
		t.Errorf("the reflector got %s packets, want 55", n)
	}
	// The three together have used 55 of 60.
	for _, x := range []*client{c, local, admin} {
		if got := x.refuse(s.lightTest("127.0.0.1", 6)); !strings.Contains(got, "5 of 60 in 1h0m0s for all clients together (daemon.delegation.budget_packets)") {
			t.Errorf("beyond the budget: %q", got)
		}
	}
	var status struct {
		Access struct {
			Level      string `json:"level"`
			Delegation struct {
				Remaining int `json:"budget_remaining"`
			} `json:"delegation"`
		} `json:"access"`
	}
	local.call("get_status", `{}`, &status)
	if status.Access.Level != "ACCESS_LEVEL_DELEGATED" || status.Access.Delegation.Remaining != 5 {
		t.Errorf("get_status: %+v", status)
	}
	logs := s.logs.String()
	for _, w := range []string{
		`msg="delegated test ended" component=audit client=tester`, `msg="delegated test ended" component=audit client=admin`, `msg="delegated test ended" component=audit client=uid:`,
		`msg="delegated test refused" component=audit client=tester`, "reason=destination", "reason=budget",
	} {
		if !strings.Contains(logs, w) {
			t.Errorf("the log lacks %q", w)
		}
	}

	// The certificate alone holds every program to the bounds.
	var out, errs bytes.Buffer
	if code := cli.Main(t.Context(), append(s.flags(s.delegated), "session", "remove", "path-0"), cli.BuildInfo{}, cli.Env{Stdout: &out, Stderr: &errs}); code != cli.ExitFailure || !strings.Contains(errs.String(), "PermissionDenied") {
		t.Errorf("session remove as a delegated client: exit %d %s", code, errs.String())
	}
	errs.Reset()
	if code := cli.Main(t.Context(), append(s.flags(s.delegated), "ping", "-c", "30", "-i", "20ms", "127.0.0.1"), cli.BuildInfo{}, cli.Env{Stdout: &out, Stderr: &errs}); code == cli.ExitOK || !strings.Contains(errs.String(), "daemon.delegation.max_packets") {
		t.Errorf("ping beyond the bounds: exit %d %s", code, errs.String())
	}
}

// TestAgentsWithShares: an agent that has used up its share learns that it is
// its own and not that of all, and another one still measures. Each sees both.
func TestAgentsWithShares(t *testing.T) {
	s := startSite(t, func(c *config.Config) {
		c.Daemon.Delegation.BudgetPacketsPerClient, c.Daemon.Delegation.BudgetPackets = 20, 30
	})
	agent := startMCP(t, cli.Env{}, append(s.flags(s.delegated), "--allow-tests")...)
	local := startMCP(t, cli.Env{}, "--allow-tests", "--socket", s.socket)
	agent.call("run_test", s.lightTest("127.0.0.1", 20), new(ran))
	if got := agent.refuse(s.lightTest("127.0.0.1", 1)); !strings.Contains(got, "0 of 20 in 1h0m0s for this client (daemon.delegation.budget_packets_per_client); there is room for it in 1h0m") {
		t.Errorf("beyond the share: %q", got)
	}
	local.call("run_test", s.lightTest("127.0.0.1", 5), new(ran))
	if got := local.refuse(s.lightTest("127.0.0.1", 6)); !strings.Contains(got, "5 of 30 in 1h0m0s for all clients together (daemon.delegation.budget_packets); there is room for it in ") {
		t.Errorf("beyond the budget of all: %q", got)
	}
	for c, want := range map[*client][2]string{agent: {"tester", "0"}, local: {"uid:", "15"}} {
		var status struct {
			Access struct {
				Delegation struct {
					Remaining int `json:"budget_remaining"`
					Client    struct {
						Name      string `json:"name"`
						Remaining int    `json:"budget_remaining"`
					} `json:"client"`
				} `json:"delegation"`
			} `json:"access"`
		}
		c.call("get_status", `{}`, &status)
		d := status.Access.Delegation
		if d.Remaining != 5 || !strings.HasPrefix(d.Client.Name, want[0]) || fmt.Sprint(d.Client.Remaining) != want[1] {
			t.Errorf("get_status: %+v, want 5 for all and %v", d, want)
		}
	}
}

// TestDelegatedComparison: to the bounds, a comparison is one test with the
// packets of all its values, and its result has them by value.
func TestDelegatedComparison(t *testing.T) {
	s := startSite(t)
	c := startMCP(t, cli.Env{}, append(s.flags(s.delegated), "--allow-tests")...)
	compare := func(count int, dimension, values string) string {
		return strings.Replace(s.lightTest("127.0.0.1", count), "{", `{"compare":{"dimension":"COMPARISON_DIMENSION_`+dimension+`","values":`+values+`},`, 1)
	}
	for args, want := range map[string]string{
		compare(21, "DSCP", "[0,34,46]"):                                      "21 packets are more than a delegated test may have, 20 (daemon.delegation.max_packets)",
		compare(20, "PADDING", "[0,100,1401]"):                                "daemon.delegation.max_padding",
		compare(20, "DSCP", "[46]"):                                           "a comparison has 2 to 8",
		strings.Replace(compare(20, "DSCP", "[0,46]"), "0.020s", "0.001s", 1): "daemon.delegation.max_rate_pps",
	} {
		if got := c.refuse(args); !strings.Contains(got, want) {
			t.Errorf("run_test %s: %q, want %q", args, got, want)
		}
	}
	if n := c.lightPackets(); n != "0" {
		t.Errorf("%s packets were sent for refused tests", n)
	}

	args := strings.Replace(compare(15, "DSCP", "[0,46]"), "{", `{"thresholds":"loss>50%,loss>baseline+50%",`, 1)
	var resolved struct {
		Spec struct{ Compare struct{ Values []int } }
	}
	c.call("resolve_test", args, &resolved)
	if !slices.Equal(resolved.Spec.Compare.Values, []int{0, 46}) {
		t.Errorf("resolve_test: %+v", resolved)
	}
	var r struct {
		RunID      string `json:"run_id"`
		Summary    any
		Comparison struct {
			Sent, Received int
			Outcome        string
			Rows           []struct {
				Value   int
				Summary struct{ Sent, Received int }
			}
		}
	}
	c.call("run_test", args, &r)
	if x := r.Comparison; r.RunID == "" || r.Summary != nil || x.Sent != 15 || x.Received != 15 || x.Outcome != "THRESHOLD_OUTCOME_PASSED" ||
		len(x.Rows) != 2 || x.Rows[0].Summary.Received != 8 || x.Rows[1].Value != 46 || x.Rows[1].Summary.Received != 7 {
		t.Errorf("run_test: %+v", r)
	}
	if n := c.lightPackets(); n != "15" {
		t.Errorf("the reflector got %s packets, want 15", n)
	}
	var status struct {
		Access struct {
			Delegation struct {
				Remaining int `json:"budget_remaining"`
			}
		}
	}
	c.call("get_status", `{}`, &status)
	if status.Access.Delegation.Remaining != 45 {
		t.Errorf("get_status: %+v, want 45 of 60 packets left", status)
	}
	if !strings.Contains(s.logs.String(), `compare="dscp=0,46"`) {
		t.Error("the audit record lacks the comparison")
	}

	var out, errs bytes.Buffer
	if code := cli.Main(t.Context(), append(s.flags(s.delegated), "ping", "-c", "30", "-i", "20ms", "--compare", "dscp=0,34,46", "127.0.0.1"), cli.BuildInfo{}, cli.Env{Stdout: &out, Stderr: &errs}); code != cli.ExitFailure || !strings.Contains(errs.String(), "daemon.delegation.max_packets") {
		t.Errorf("ping --compare beyond the bounds: exit %d %s", code, errs.String())
	}
}

// TestReadOnlyCertificate: --allow-tests gives a read-only client nothing.
func TestReadOnlyCertificate(t *testing.T) {
	s := startSite(t)
	c := startMCP(t, cli.Env{}, append(s.flags(s.reader), "--allow-tests")...)
	if got := c.refuse(s.lightTest("127.0.0.1", 1)); !strings.Contains(got, "read_only_names") {
		t.Errorf("run_test: %q", got)
	}
	if n := c.lightPackets(); n != "0" {
		t.Errorf("%s packets were sent", n)
	}
}

// TestRunTestCanceled: a client that asks for progress gets it, and one that
// cancels the call stops the test.
func TestRunTestCanceled(t *testing.T) {
	s := startSite(t)
	c := startMCP(t, cli.Env{}, append(s.flags(s.delegated), "--allow-tests")...)
	args := strings.Replace(s.lightTest("127.0.0.1", 20), `"0.020s"`, `"2s"`, 1)
	if _, err := fmt.Fprintf(c.in, `{"jsonrpc":"2.0","id":"long","method":"tools/call","params":{"name":"run_test","arguments":%s,"_meta":{"progressToken":"p"}}}`+"\n", args); err != nil {
		t.Fatal(err)
	}
	line, err := c.out.ReadBytes('\n')
	if err != nil {
		t.Fatal(err)
	}
	var n struct {
		Method string `json:"method"`
		Params struct {
			Token           string `json:"progressToken"`
			Progress, Total float64
		} `json:"params"`
	}
	if err := json.Unmarshal(line, &n); err != nil || n.Method != "notifications/progress" || n.Params.Token != "p" || n.Params.Progress != 1 || n.Params.Total != 20 {
		t.Fatalf("first message of a long test: %s", line)
	}
	if _, err := fmt.Fprintln(c.in, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":"long"}}`); err != nil {
		t.Fatal(err)
	}
	waitForLog(t, s, "outcome=stopped")
	c.call("get_status", `{}`, new(map[string]any)) // the next answer is for the next request
}

func waitForLog(t *testing.T, s *site, text string) {
	t.Helper()
	for range 500 {
		if strings.Contains(s.logs.String(), text) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("the log lacks %q", text)
}
