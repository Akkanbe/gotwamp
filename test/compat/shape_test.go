//go:build compat

package compat

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// shape is what a reader of a JSON document relies on: the paths of its
// values, such as events[].summary.lost, and what is there.
type shape map[string]shapeValue

type shapeValue struct {
	kind string // of JSON, or "" when there is only null
	set  bool   // one of the values is not zero, empty or unspecified
}

// compareJSON reports what readers of the document ref miss in got: values
// that are gone, have another type, or are not filled in any more. What got
// has besides does not matter (ADR 0022). command names the document.
//
//declscope:shared // the outputs of the API and of the wire cases are compared with it
func compareJSON(t *testing.T, accepted *acceptedDifferences, command string, ref, got []byte) {
	t.Helper()
	want, err := shapeOf(ref)
	if err != nil {
		t.Fatalf("the base: %v in %s", err, ref)
	}
	have, err := shapeOf(got)
	if err != nil {
		accepted.differCase(t, "the output is not JSON: %v in %s", err, got)
		return
	}
	for _, d := range want.missing(have) {
		accepted.differ(t, "json "+command+": "+d.path, "%s", d.what)
	}
}

type shapeDifference struct{ path, what string }

// missing lists what s has and got lacks. Of a value that is gone it does not
// list the parts.
func (s shape) missing(got shape) []shapeDifference {
	var list []shapeDifference
	gone := func(path string) bool {
		return slices.ContainsFunc(list, func(d shapeDifference) bool {
			rest, ok := strings.CutPrefix(path, d.path)
			return ok && (strings.HasPrefix(rest, ".") || strings.HasPrefix(rest, "["))
		})
	}
	// A path sorts after those it is part of.
	for _, path := range slices.Sorted(maps.Keys(s)) {
		want := s[path]
		have, ok := got[path]
		switch {
		case gone(path):
		case !ok:
			list = append(list, shapeDifference{path, "the base has it, and here it is missing"})
		case want.kind != "" && have.kind == "":
			list = append(list, shapeDifference{path, "a " + want.kind + " with the base, and here always null"})
		case want.kind != "" && want.kind != have.kind:
			list = append(list, shapeDifference{path, fmt.Sprintf("a %s with the base, and here a %s", want.kind, have.kind)})
		case want.set && !have.set && !shapeVolatile.MatchString(path):
			list = append(list, shapeDifference{path, "filled in with the base, and here always zero, empty or unspecified"})
		}
	}
	return list
}

// shapeVolatile are the values that can be zero in one run and not in the
// next, as the load of the host decides them. running tells whether a test of
// a session is going on just now.
var shapeVolatile = regexp.MustCompile(`(^|\.)(t1_from_kernel|tx_timestamps|tx_timestamp_missing|tx_timestamp_invalid|negative_owd|invalid_rtt|running|runs_skipped)$`)

var shapeZero = regexp.MustCompile(`^(|-?0(\.0+)?s?|[A-Z][A-Z0-9_]*_UNSPECIFIED)$`)

// shapeOf reads one or more JSON documents.
func shapeOf(docs []byte) (shape, error) {
	s := shape{}
	dec := json.NewDecoder(bytes.NewReader(docs))
	dec.UseNumber()
	for {
		var v any
		if err := dec.Decode(&v); errors.Is(err, io.EOF) && len(s) > 0 {
			return s, nil
		} else if err != nil {
			return nil, err
		}
		s.add("", v)
	}
}

func (s shape) add(path string, v any) {
	var kind string
	var set bool
	switch v := v.(type) {
	case map[string]any:
		kind, set = "object", len(v) > 0
		for k, x := range v {
			s.add(strings.TrimPrefix(path+"."+k, "."), x)
		}
	case []any:
		kind, set = "list", len(v) > 0
		for _, x := range v {
			s.add(path+"[]", x)
		}
	case bool:
		kind, set = "boolean", v
	case json.Number:
		kind, set = "number", !shapeZero.MatchString(v.String())
	case string:
		kind, set = "string", !shapeZero.MatchString(v)
	}
	if old, ok := s[path]; ok {
		set = set || old.set
		// A later array element or record can introduce a different type.
		if kind == "" {
			kind = old.kind
		} else if old.kind != "" && kind != old.kind {
			kind = "mixture of types"
		}
	}
	s[path] = shapeValue{kind, set}
}

func TestShapeMissing(t *testing.T) {
	const base = `{"a": {"b": 1, "c": "0s"}, "l": [{"x": "1"}, {"y": null}], "e": "KIND_RUN", "tx_timestamps": true}`
	for name, tt := range map[string]struct{ got, want string }{
		"same":            {base, ""},
		"more":            {`{"a": {"b": 2, "c": "1s", "d": 1}, "l": [{"x": "1", "y": 3}, {"z": 1}], "e": "KIND_NEW", "tx_timestamps": false, "f": 1}`, ""},
		"field gone":      {`{"a": {"c": "0s"}, "l": [{"x": "1"}, {"y": null}], "e": "KIND_RUN", "tx_timestamps": true}`, "a.b"},
		"object gone":     {`{"l": [{"x": "1"}, {"y": null}], "e": "KIND_RUN", "tx_timestamps": true}`, "a"},
		"list empty":      {`{"a": {"b": 1, "c": "0s"}, "l": [], "e": "KIND_RUN", "tx_timestamps": true}`, "l"},
		"other type":      {`{"a": {"b": "1", "c": "0s"}, "l": [{"x": "1"}, {"y": null}], "e": "KIND_RUN", "tx_timestamps": true}`, "a.b"},
		"not filled":      {`{"a": {"b": 0, "c": "0s"}, "l": [{"x": "0"}, {"y": null}], "e": "KIND_UNSPECIFIED", "tx_timestamps": true}`, "a.b e l[].x"},
		"value gone null": {`{"a": null, "l": [{"x": "1"}, {"y": null}], "e": "KIND_RUN", "tx_timestamps": true}`, "a"},
	} {
		want, err := shapeOf([]byte(base))
		if err != nil {
			t.Fatal(err)
		}
		got, err := shapeOf([]byte(tt.got))
		if err != nil {
			t.Fatal(err)
		}
		var paths []string
		for _, d := range want.missing(got) {
			paths = append(paths, d.path)
		}
		if s := strings.Join(paths, " "); s != tt.want {
			t.Errorf("%s: %q, want %q", name, s, tt.want)
		}
	}
	for _, bad := range []string{"", "usage", `{"a": 1`} {
		if s, err := shapeOf([]byte(bad)); err == nil {
			t.Errorf("%q has the shape %v", bad, s)
		}
	}
}

func TestShapeTypes(t *testing.T) {
	for _, tt := range []struct {
		base, head string
		changed    bool
	}{
		{`{"n":0}`, `{"n":null}`, true},
		{`{"n":false}`, `{"n":null}`, true},
		{`{"n":[0,1]}`, `{"n":[0,"1"]}`, true},
		{"{\"n\":1}\n{\"n\":2}", "{\"n\":1}\n{\"n\":\"2\"}", true},
		{`{"n":null}`, `{"n":1}`, false},
		{`{"n":[0,1]}`, `{"n":[1,0]}`, false},
	} {
		base, err := shapeOf([]byte(tt.base))
		if err != nil {
			t.Fatal(err)
		}
		head, err := shapeOf([]byte(tt.head))
		if err != nil {
			t.Fatal(err)
		}
		if diff := base.missing(head); (len(diff) != 0) != tt.changed {
			t.Errorf("%s to %s: differences %v, want change %t", tt.base, tt.head, diff, tt.changed)
		}
	}
}
