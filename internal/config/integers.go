package config

import (
	"fmt"
	"reflect"
	"time"

	"gopkg.in/yaml.v3"
)

// CheckIntegers refuses a number with a fraction or an exponent, such as 99.9
// or 1e3, for every key of the YAML document doc that is an integer in into,
// a struct with yaml tags or a pointer to one. The decoder takes them and cuts
// the fraction without a word. The *Error names each key and value.
//
// It is for a document that was decoded into that type: other mistakes are
// the decoder's to report.
func CheckIntegers(doc []byte, into any) error {
	var n yaml.Node
	if err := yaml.Unmarshal(doc, &n); err != nil {
		return fmt.Errorf("yaml: %w", err)
	}
	if problems := noIntegers("", &n, reflect.TypeOf(into)); len(problems) > 0 {
		return &Error{Problems: problems}
	}
	return nil
}

// noIntegers lists the integers at and below the node n at path that are not
// written as one. n is decoded into a t.
func noIntegers(path string, n *yaml.Node, t reflect.Type) []Problem {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == reflect.TypeFor[time.Duration]() || reflect.PointerTo(t).Implements(reflect.TypeFor[yaml.Unmarshaler]()) {
		return nil // they read the text
	}
	var list []Problem
	switch n.Kind {
	case yaml.DocumentNode:
		return noIntegers(path, n.Content[0], t)
	case yaml.AliasNode:
		return noIntegers(path, n.Alias, t)
	case yaml.SequenceNode:
		if t.Kind() == reflect.Slice {
			for i, item := range n.Content {
				list = append(list, noIntegers(fmt.Sprintf("%s[%d]", path, i), item, t.Elem())...)
			}
		}
	case yaml.MappingNode:
		if t.Kind() == reflect.Struct {
			for i := 0; i < len(n.Content); i += 2 {
				list = append(list, noIntegersOfKey(path, n.Content[i], n.Content[i+1], t)...)
			}
		}
	case yaml.ScalarNode:
		if v := reflect.Zero(t); (v.CanInt() || v.CanUint()) && n.ShortTag() == "!!float" {
			list = []Problem{{Path: path, Message: n.Value + " is not an integer: write it without a fraction or an exponent"}}
		}
	}
	return list
}

// noIntegersOfKey is noIntegers for one key of the mapping at path, which is
// decoded into the struct t. A merge key ("<<") stands for the keys of the
// mappings it merges.
func noIntegersOfKey(path string, key, value *yaml.Node, t reflect.Type) []Problem {
	if key.ShortTag() == "!!merge" {
		if value.Kind != yaml.SequenceNode {
			return noIntegers(path, value, t)
		}
		var list []Problem
		for _, m := range value.Content {
			list = append(list, noIntegers(path, m, t)...)
		}
		return list
	}
	var name string
	if key.Decode(&name) != nil { // which also follows an alias
		return nil
	}
	ft, ok := schemaFieldType(t, name)
	if !ok {
		return nil
	}
	if path != "" {
		name = path + "." + name
	}
	return noIntegers(name, value, ft)
}
