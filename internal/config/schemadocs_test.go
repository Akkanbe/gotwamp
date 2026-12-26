package config

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// documentedKeys returns the keys that the tables of docs/ops/config.md
// list, by their full path.
//
// A table of keys has "Key" as its first column. The heading above it names
// the section its keys are in ("`reflector.control` (TWAMP Full: ...)"); the
// one of the test parameters stands for two sections, and that of the top
// level names none. A first cell may hold several keys ("`a` / `b`").
func documentedKeys(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile("../../docs/ops/config.md")
	if err != nil {
		t.Fatal(err)
	}
	code := regexp.MustCompile("`([^`]+)`")
	var (
		keys     []string
		sections []string
		inTable  bool
	)
	for line := range strings.Lines(string(b)) {
		cells := strings.Split(line, "|")
		switch {
		case strings.HasPrefix(line, "#"):
			sections, inTable = []string{""}, false
			if m := code.FindStringSubmatch(line); m != nil {
				sections = []string{m[1] + "."}
			}
			if strings.Contains(line, "(`sender.defaults` and Every Session)") {
				sections = append(sections, "sender.sessions[].")
			}
		case !strings.HasPrefix(line, "|"):
			inTable = false
		case strings.TrimSpace(cells[1]) == "Key":
			inTable = true
		case inTable:
			for _, m := range code.FindAllStringSubmatch(cells[1], -1) {
				for _, s := range sections {
					keys = append(keys, s+m[1])
				}
			}
		}
	}
	return keys
}

// schemaPaths returns the paths of the keys below n: those with a value, and
// the sections and lists of sections that hold them.
func schemaPaths(n map[string]any, path string) (values, sections []string) {
	properties, _ := n["properties"].(map[string]any)
	for name, p := range properties {
		at := strings.TrimPrefix(path+"."+name, ".")
		below, name := p.(map[string]any), at
		if items, ok := below["items"].(map[string]any); ok && items["properties"] != nil {
			at, below = at+"[]", items
		}
		if below["properties"] == nil {
			values = append(values, at)
			continue
		}
		v, s := schemaPaths(below, at)
		values, sections = append(values, v...), append(append(sections, name), s...)
	}
	return values, sections
}

// TestSchemaMatchesReference: docs/ops/config.md documents every key of the
// schema that takes a value, once, and no key that does not exist. The
// sections themselves need no row of their own.
func TestSchemaMatchesReference(t *testing.T) {
	root, err := generatedSchema()
	if err != nil {
		t.Fatal(err)
	}
	values, sections := schemaPaths(root, "")
	documented := documentedKeys(t)
	if len(documented) == 0 {
		t.Fatal("no table of keys found in docs/ops/config.md")
	}
	slices.Sort(values)
	for _, k := range values {
		n := 0
		for _, d := range documented {
			if d == k {
				n++
			}
		}
		if n != 1 {
			t.Errorf("%s is documented %d times in docs/ops/config.md, want once", k, n)
		}
	}
	for _, d := range documented {
		if !slices.Contains(values, d) && !slices.Contains(sections, d) {
			t.Errorf("docs/ops/config.md documents %s, which the configuration does not have", d)
		}
	}
}
