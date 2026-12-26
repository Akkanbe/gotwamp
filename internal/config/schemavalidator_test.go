package config

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// schemaViolations validates a YAML document against the generated schema and
// returns what is wrong with it.
//
// It implements the part of JSON Schema that the generator writes, and
// nothing else: a keyword it does not know fails the test, so that a new one
// cannot pass unchecked. The module has no dependency for this, and
// needs none for the dozen keywords.
//
//declscope:shared // schema_test.go validates its documents with it
func schemaViolations(t *testing.T, document string) []string {
	t.Helper()
	schema, err := generatedSchema()
	if err != nil {
		t.Fatal(err)
	}
	var v any
	if err := yaml.Unmarshal([]byte(document), &v); err != nil {
		t.Fatalf("not YAML: %v\n%s", err, document)
	}
	return violations(t, schema, "", v)
}

// generatedSchema returns the schema as a reader of the JSON sees it.
//
//declscope:shared // schemadocs_test.go and schema_test.go walk its keys
var generatedSchema = sync.OnceValues(func() (map[string]any, error) {
	b, err := Schema()
	if err != nil {
		return nil, err
	}
	var schema map[string]any
	err = json.Unmarshal(b, &schema)
	return schema, err
})

func violations(t *testing.T, schema map[string]any, at string, v any) (bad []string) {
	t.Helper()
	fail := func(format string, args ...any) { bad = append(bad, at+": "+fmt.Sprintf(format, args...)) }
	object, _ := v.(map[string]any)
	list, _ := v.([]any)
	text, isText := v.(string)
	number, isNumber := numberOf(v)

	for _, keyword := range slices.Sorted(maps.Keys(schema)) {
		arg := schema[keyword]
		limit, _ := arg.(float64)
		switch keyword {
		case "$schema", "title", "description", "default":
		case "type":
			types, ok := arg.([]any)
			if !ok {
				types = []any{arg}
			}
			if !slices.ContainsFunc(types, func(name any) bool { return hasType(t, v, name.(string)) }) {
				fail("%v is not of type %v", v, arg)
			}
		case "enum":
			if !slices.ContainsFunc(arg.([]any), func(e any) bool {
				n, ok := numberOf(e)
				return e == v || ok && isNumber && n == number
			}) {
				fail("%v is not one of %v", v, arg)
			}
		case "anyOf":
			if !slices.ContainsFunc(arg.([]any), func(s any) bool {
				return len(violations(t, s.(map[string]any), at, v)) == 0
			}) {
				fail("%v fits no alternative", v)
			}
		case "pattern":
			if isText && !regexp.MustCompile(arg.(string)).MatchString(text) {
				fail("%q does not match %v", v, arg)
			}
		case "minLength":
			if isText && float64(utf8.RuneCountInString(text)) < limit {
				fail("shorter than %v", arg)
			}
		case "maxLength":
			if isText && float64(utf8.RuneCountInString(text)) > limit {
				fail("longer than %v", arg)
			}
		case "minimum":
			if isNumber && number < limit {
				fail("%v is below %v", v, arg)
			}
		case "maximum":
			if isNumber && number > limit {
				fail("%v is above %v", v, arg)
			}
		case "items":
			for i, item := range list {
				bad = append(bad, violations(t, arg.(map[string]any), fmt.Sprintf("%s[%d]", at, i), item)...)
			}
		case "uniqueItems":
			for i, item := range list {
				if slices.ContainsFunc(list[:i], func(o any) bool { return reflect.DeepEqual(o, item) }) {
					fail("%v is listed twice", item)
				}
			}
		case "required":
			for _, name := range arg.([]any) {
				if _, ok := object[name.(string)]; object != nil && !ok {
					fail("%v is missing", name)
				}
			}
		case "maxProperties":
			if float64(len(object)) > limit {
				fail("more than %v keys", arg)
			}
		case "propertyNames":
			for name := range object {
				bad = append(bad, violations(t, arg.(map[string]any), at+"."+name, name)...)
			}
		case "properties":
			for name, item := range object {
				if s, ok := arg.(map[string]any)[name]; ok {
					bad = append(bad, violations(t, s.(map[string]any), strings.TrimPrefix(at+"."+name, "."), item)...)
				}
			}
		case "additionalProperties":
			known, _ := schema["properties"].(map[string]any)
			for name, item := range object {
				if _, ok := known[name]; ok {
					continue
				}
				if s, ok := arg.(map[string]any); ok {
					bad = append(bad, violations(t, s, at+"."+name, item)...)
				} else {
					fail("unknown key %q", name)
				}
			}
		default:
			t.Fatalf("%s: the schema uses the keyword %q, which this validator does not know", at, keyword)
		}
	}
	return bad
}

func numberOf(v any) (float64, bool) {
	switch v := v.(type) {
	case int:
		return float64(v), true
	case float64:
		return v, true
	}
	return 0, false
}

func hasType(t *testing.T, v any, name string) bool {
	t.Helper()
	n, isNumber := numberOf(v)
	switch name {
	case "null":
		return v == nil
	case "number":
		return isNumber
	case "integer":
		return isNumber && n == math.Trunc(n)
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "string":
		_, ok := v.(string)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	case "object":
		_, ok := v.(map[string]any)
		return ok
	}
	t.Fatalf("unknown type %q in the schema", name)
	return false
}
