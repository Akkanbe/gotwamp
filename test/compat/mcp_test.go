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
	Name        string    `json:"name"`
	InputSchema mcpSchema `json:"inputSchema"`
}

// mcpSchema covers the argument types and bounds emitted by gotwamp mcp.
// Descriptions, examples and defaults may change independently.
type mcpSchema struct {
	Type       string               `json:"type"`
	Properties map[string]mcpSchema `json:"properties"`
	Required   []string             `json:"required"`
	Items      *mcpSchema           `json:"items"`
	Enum       []string             `json:"enum"`
	Minimum    *int64               `json:"minimum"`
	Maximum    *int64               `json:"maximum"`
}

// compare reports arguments of the base that the new schema no longer takes.
func (b mcpSchema) compare(h mcpSchema, path string, report func(string, string)) {
	if b.Type != h.Type {
		report(path, fmt.Sprintf("type changed from %q to %q", b.Type, h.Type))
		return
	}
	if h.Minimum != nil && (b.Minimum == nil || *h.Minimum > *b.Minimum) ||
		h.Maximum != nil && (b.Maximum == nil || *h.Maximum < *b.Maximum) {
		report(path, "the numeric range narrowed")
	}
	if len(h.Enum) > 0 && (len(b.Enum) == 0 || slices.ContainsFunc(b.Enum, func(v string) bool { return !slices.Contains(h.Enum, v) })) {
		report(path, "the allowed values narrowed")
	}
	if b.Items != nil && h.Items != nil {
		b.Items.compare(*h.Items, path+"[]", report)
	} else if h.Items != nil {
		report(path, "array elements now have a required type")
	}
	for _, p := range slices.Sorted(maps.Keys(b.Properties)) {
		if child, ok := h.Properties[p]; ok {
			b.Properties[p].compare(child, path+"."+p, report)
		} else {
			report(path+"."+p, "the argument is missing")
		}
	}
	for _, p := range h.Required {
		if !slices.Contains(b.Required, p) {
			report(path+"."+p, "the argument is now required")
		}
	}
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
	if o.exit != 0 || len(want) == 0 {
		t.Fatalf("tools/list failed with the base: exit status %d\n%s%s", o.exit, o.stdout, o.stderr)
	}
	got, o := listMCPTools(t, head)
	if o.exit != 0 || len(got) == 0 {
		accepted.differCase(t, "tools/list failed: exit status %d\n%s%s", o.exit, o.stdout, o.stderr)
		return
	}
	for _, name := range slices.Sorted(maps.Keys(want)) {
		b, h := want[name].InputSchema, got[name].InputSchema
		if _, ok := got[name]; !ok {
			accepted.differ(t, "mcp "+name, "the base has the tool, and here it is missing")
			continue
		}
		b.compare(h, name, func(path, reason string) {
			accepted.differ(t, "mcp "+path, "%s", reason)
		})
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

func TestMCPArguments(t *testing.T) {
	schema := func(properties string) mcpSchema {
		var s mcpSchema
		if err := json.Unmarshal([]byte(properties), &s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	base := schema(`{"type":"object","properties":{
		"count":{"type":"integer","maximum":10},
		"options":{"type":"object","properties":{"mode":{"type":"string","enum":["a","b"]}}},
		"targets":{"type":"array","items":{"type":"string"}}}}`)
	for _, tt := range []struct{ head, want string }{
		{`{"type":"object","properties":{
			"count":{"type":"integer","maximum":20},
			"options":{"type":"object","properties":{"mode":{"type":"string","enum":["b","a","c"]}}},
			"targets":{"type":"array","items":{"type":"string"}},"extra":{"type":"boolean"}}}`, ""},
		{
			`{"type":"object","required":["new"],"properties":{
			"count":{"type":"integer","maximum":9},
			"options":{"type":"object","properties":{"mode":{"type":"string","enum":["b"]}}},
			"targets":{"type":"array","items":{"type":"integer"}},"new":{"type":"boolean"}}}`,
			"run.count run.options.mode run.targets[] run.new",
		},
		{`{"type":"object","properties":{"options":{"type":"object"}}}`, "run.count run.options.mode run.targets"},
	} {
		var paths []string
		base.compare(schema(tt.head), "run", func(path, _ string) { paths = append(paths, path) })
		if got := strings.Join(paths, " "); got != tt.want {
			t.Errorf("changes %q, want %q", got, tt.want)
		}
	}
}
