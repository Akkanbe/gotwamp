package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/profile"
)

// TestMCPSchemas: every tool tells a model what it does and what each of its
// arguments is, a new field of the API included.
func TestMCPSchemas(t *testing.T) {
	type schema struct {
		Type        string            `json:"type"`
		Description string            `json:"description"`
		Properties  map[string]schema `json:"properties"`
		Additional  *bool             `json:"additionalProperties"`
		Items       *schema           `json:"items"`
	}
	var check func(path string, s schema)
	check = func(path string, s schema) {
		if s.Type == "object" && (s.Additional == nil || *s.Additional) {
			t.Errorf("%s accepts unknown members", path)
		}
		for name, p := range s.Properties {
			if p.Description == "" {
				t.Errorf("%s.%s has no description: add it to the fields of the tool", path, name)
			}
			if p.Type == "" || p.Type == "array" && (p.Items == nil || p.Items.Type == "") {
				t.Errorf("%s.%s has no type: mcpValueSchema does not know its kind", path, name)
			}
			check(path+"."+name, p)
		}
	}
	for _, tool := range mcpTools(&mcpHost{globals: &globals{}, allowTests: true}) {
		if tool.Title == "" || tool.Description == "" {
			t.Errorf("%s has no title or description", tool.Name)
		}
		b, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		var s schema
		if err := json.Unmarshal(b, &s); err != nil || s.Type != "object" {
			t.Fatalf("%s: %v in %s", tool.Name, err, b)
		}
		check(tool.Name, s)
	}
	// The other way round: nothing is described that is not there.
	for path := range mcpTestFields {
		if !hasField((&gotwampv1.TestSpec{}).ProtoReflect().Descriptor(), path) {
			t.Errorf("TestSpec has no field %s", path)
		}
	}
	// No tool lists the peer profiles, so the argument names them itself.
	for _, name := range profile.Names() {
		if !strings.Contains(mcpTestFields["profile"].doc, name) {
			t.Errorf("the description of profile does not name %s", name)
		}
	}
}

func hasField(m protoreflect.MessageDescriptor, path string) bool {
	for i := range m.Fields().Len() {
		f := m.Fields().Get(i)
		name := string(f.Name())
		if name == path || f.Message() != nil && len(path) > len(name) && path[:len(name)+1] == name+"." && hasField(f.Message(), path[len(name)+1:]) {
			return true
		}
	}
	return false
}
