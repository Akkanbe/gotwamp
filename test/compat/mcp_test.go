//go:build compat

package compat

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
)

// mcpTool is what an agent, and the prompts written for it, know of a tool.
type mcpTool struct {
	Name        string `json:"name"`
	InputSchema struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
	} `json:"inputSchema"`
}

// testMCP checks that gotwamp mcp of the head has the tools of the base, that
// they take the same arguments, and that they need no others. The list of the
// tools needs no gotwampd.
//
//declscope:shared // TestCompat runs it
func testMCP(t *testing.T, accepted *acceptedDifferences, base, head version) {
	want, o := listMCPTools(t, base)
	if o.exit == exitUsage {
		t.Skipf("the base does not have gotwamp mcp --allow-tests: %s", o.stderr)
	}
	if len(want) == 0 {
		t.Fatalf("the base alone lists no tools: exit status %d\n%s%s", o.exit, o.stdout, o.stderr)
	}
	got, o := listMCPTools(t, head)
	if len(got) == 0 {
		accepted.differCase(t, "gotwamp mcp lists no tools: exit status %d\n%s%s", o.exit, o.stdout, o.stderr)
		return
	}
	for _, name := range slices.Sorted(maps.Keys(want)) {
		b, h := want[name].InputSchema, got[name].InputSchema
		if _, ok := got[name]; !ok {
			accepted.differ(t, "mcp "+name, "the base has the tool, and here it is missing")
			continue
		}
		for _, p := range slices.Sorted(maps.Keys(b.Properties)) {
			if _, ok := h.Properties[p]; !ok {
				accepted.differ(t, "mcp "+name+"."+p, "the tool takes the argument with the base, and here it does not")
			}
		}
		for _, p := range h.Required {
			if !slices.Contains(b.Required, p) {
				accepted.differ(t, "mcp "+name+"."+p, "the tool needs the argument here, and not with the base")
			}
		}
	}
}

// listMCPTools asks gotwamp mcp of v for its tools, by name, with those that
// --allow-tests adds.
func listMCPTools(t *testing.T, v version) (map[string]mcpTool, outcome) {
	t.Helper()
	const list = 2 // the id of tools/list
	o := v.runWith(t, strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"compat","version":"0"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/list"}`, list),
	}, "\n")+"\n", "mcp", "--allow-tests")
	tools := map[string]mcpTool{}
	for line := range strings.Lines(string(o.stdout)) {
		var answer struct {
			ID     int `json:"id"`
			Result struct {
				Tools []mcpTool `json:"tools"`
			} `json:"result"`
		}
		if json.Unmarshal([]byte(line), &answer) != nil || answer.ID != list {
			continue
		}
		for _, tool := range answer.Result.Tools {
			tools[tool.Name] = tool
		}
	}
	return tools, o
}
