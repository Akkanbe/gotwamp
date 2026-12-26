package config

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// redacted stands in for a secret value in the output of Resolved.
const redacted = "(redacted)"

// Resolved returns the configuration as gotwampd uses it, as a YAML document
// in the schema of the file: every default is filled in, and every session
// has the test parameters it inherits. Parse reads it back as the same
// configuration, but for the secrets. Comments mark the values that come from
// a peer profile.
//
// The values of export.otlp.headers are the only secrets that the file itself
// can hold, and are redacted. The files with keys and secrets are named, not
// read.
func (c *Config) Resolved() (*yaml.Node, error) {
	r := *c
	r.Reflector.Control.Modes = c.Reflector.Control.OfferedModes()
	r.Export.OTLP.Headers = make(map[string]string, len(c.Export.OTLP.Headers))
	for name := range c.Export.OTLP.Headers {
		r.Export.OTLP.Headers[name] = redacted
	}
	var doc yaml.Node
	if err := doc.Encode(&r); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	defaults := resolvedValue(resolvedValue(&doc, "sender"), "defaults")
	if keys := ProfileKeys(r.Sender.Defaults.Profile); len(keys) > 0 {
		resolvedValue(defaults, "profile").LineComment = "a test takes these from the profile: " + strings.Join(keys, ", ")
	}
	for i, s := range resolvedValue(resolvedValue(&doc, "sender"), "sessions").Content {
		if i < len(c.fromProfile) {
			for _, key := range c.fromProfile[i] {
				resolvedValue(s, key).LineComment = "profile " + r.Sender.Sessions[i].Profile
			}
		}
	}
	if r.Sender.Defaults.Padding == paddingUnset {
		// It has no single value: Resolve picks one for each test.
		for i := 0; i < len(defaults.Content); i += 2 {
			if defaults.Content[i].Value == "padding" {
				defaults.Content = append(defaults.Content[:i], defaults.Content[i+2:]...)
				break
			}
		}
		defaults.Content[0].HeadComment = fmt.Sprintf(
			"padding is not set: a test then takes %d, or %d with security authenticated or encrypted", defaultPadding, defaultAuthPadding)
	}
	return &doc, nil
}

// resolvedValue returns the value of key in the mapping n, which has it.
func resolvedValue(n *yaml.Node, key string) *yaml.Node {
	for i := 0; i < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return &yaml.Node{Kind: yaml.MappingNode}
}
