// Package profile holds the peer profiles (SPEC §11.4): the settings that a
// test with a given TWAMP implementation needs, the limits of that
// implementation, and what backs them.
//
// A profile is data. The files in data are part of the binary, are written for
// people to review, and are checked by the tests against the configuration
// schema, SPEC §11 and the evidence records. This package only reads them:
// internal/config applies a profile to the parameters of a test, and checks
// the test against its constraints.
package profile

import (
	"bytes"
	"embed"
	"fmt"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

// Profile describes one kind of peer, for the tests that gotwamp sends to it.
type Profile struct {
	Name string `yaml:"name" json:"name"`
	// Version counts the changes of the defaults and constraints.
	Version int    `yaml:"version" json:"version"`
	Summary string `yaml:"summary" json:"summary"`
	Peer    Peer   `yaml:"peer" json:"peer"`
	// Mode is the TWAMP profile a test runs in: full or light. It is a
	// default and a constraint at once.
	Mode string `yaml:"mode" json:"mode"`
	// Defaults are the test parameters the profile sets, under the keys of
	// sender.defaults.
	Defaults []Setting `yaml:"defaults" json:"defaults"`
	// Constraints limit the parameters of a test, whoever set them.
	Constraints []Constraint `yaml:"constraints" json:"constraints"`
	// Reflector lists settings of gotwampd's reflector for tests that this
	// peer sends. Nothing applies them: they belong to a listener, which
	// serves every peer.
	Reflector []Setting `yaml:"reflector" json:"reflector"`
	// Evidence lists the evidence records of this peer. A profile without
	// one comes from documentation only.
	Evidence []Evidence `yaml:"evidence" json:"evidence"`
	// Notes tell what to set up on the peer, or to give on the command line.
	Notes []string `yaml:"notes" json:"notes"`
	// NotVerified lists what neither a test nor the documentation answers.
	NotVerified []string `yaml:"not_verified" json:"not_verified"`
}

// Peer says which implementation a profile describes.
type Peer struct {
	Implementation string `yaml:"implementation" json:"implementation"`
	Platform       string `yaml:"platform" json:"platform"`
	Releases       string `yaml:"releases" json:"releases"`
}

// Setting is a value for one configuration key.
type Setting struct {
	Key    string `yaml:"key" json:"key"`
	Value  any    `yaml:"value" json:"value"`
	Reason string `yaml:"reason" json:"reason"`
	// Source names what the setting is taken from: a row (CMP-04) or section
	// (SPEC §11.3) of the SPEC, a research note, or an evidence record.
	Source []string `yaml:"source" json:"source"`
}

// Constraint lists the values of one configuration key that the peer takes.
type Constraint struct {
	Key string `yaml:"key" json:"key"`
	// Allow holds values, and ranges of numbers such as 49152-65535. For a
	// key that is a list, they are the entries it may have; none at all means
	// that the list must be empty.
	Allow  []string `yaml:"allow" json:"allow"`
	Reason string   `yaml:"reason" json:"reason"`
	Source []string `yaml:"source" json:"source"`
}

// Evidence is the part of an evidence record (docs/conformance/evidence.yaml)
// that a profile shows. It holds for that version and direction only.
type Evidence struct {
	ID        string `yaml:"id" json:"id"`
	Peer      string `yaml:"peer" json:"peer"`
	Version   string `yaml:"version" json:"version"`
	Direction string `yaml:"direction" json:"direction"`
	Date      string `yaml:"date" json:"date"`
	Outcome   string `yaml:"outcome" json:"outcome"`
}

// The directions of the evidence records.
const (
	ToPeer   = "gotwamp-to-peer" // gotwamp sends
	FromPeer = "peer-to-gotwamp" // gotwamp reflects
)

//go:embed data/*.yaml
var files embed.FS

// load reads the profiles once, in the order of their names.
var load = sync.OnceValue(func() []Profile {
	list, err := read(files)
	if err != nil {
		panic(err) // a broken build, which the tests exclude
	}
	return list
})

func read(fsys fs.FS) ([]Profile, error) {
	names, err := fs.Glob(fsys, "data/*.yaml")
	if err != nil {
		return nil, fmt.Errorf("profile: %w", err)
	}
	list := make([]Profile, 0, len(names))
	for _, name := range names {
		b, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, fmt.Errorf("profile: %w", err)
		}
		var p Profile
		dec := yaml.NewDecoder(bytes.NewReader(b))
		dec.KnownFields(true)
		if err := dec.Decode(&p); err != nil {
			return nil, fmt.Errorf("profile %s: %w", name, err)
		}
		list = append(list, p)
	}
	slices.SortFunc(list, func(a, b Profile) int { return strings.Compare(a.Name, b.Name) })
	return list, nil
}

// All returns every profile, sorted by name. The caller must not change them.
func All() []Profile { return load() }

// Names returns the names of the profiles, sorted.
func Names() []string {
	var names []string
	for _, p := range load() {
		names = append(names, p.Name)
	}
	return names
}

// Find returns the profile with the given name.
func Find(name string) (*Profile, bool) {
	list := load()
	i := slices.IndexFunc(list, func(p Profile) bool { return p.Name == name })
	if i < 0 {
		return nil, false
	}
	return &list[i], true
}

// Constraint returns the constraint on key, or nil.
func (p *Profile) Constraint(key string) *Constraint {
	i := slices.IndexFunc(p.Constraints, func(c Constraint) bool { return c.Key == key })
	if i < 0 {
		return nil
	}
	return &p.Constraints[i]
}

// Verified returns the versions of the peer that a passed test in the given
// direction backs, each once; none for a profile made from documentation.
func (p *Profile) Verified(direction string) []string {
	versions := []string{}
	for _, e := range p.Evidence {
		if e.Direction == direction && e.Outcome == "pass" && !slices.Contains(versions, e.Version) {
			versions = append(versions, e.Version)
		}
	}
	return versions
}

// Allows reports whether the peer takes value.
func (c *Constraint) Allows(value string) bool {
	if slices.Contains(c.Allow, value) {
		return true
	}
	n, err := strconv.Atoi(value)
	return err == nil && c.AllowsRange(n, n)
}

// AllowsRange reports whether the peer takes every number from first to last:
// one entry of Allow holds them all.
func (c *Constraint) AllowsRange(first, last int) bool {
	return slices.ContainsFunc(c.Allow, func(s string) bool {
		lo, hi, ok := bounds(s)
		return ok && lo <= first && last <= hi
	})
}

// String lists what the peer takes.
func (c *Constraint) String() string {
	if len(c.Allow) == 0 {
		return "none"
	}
	return strings.Join(c.Allow, ", ")
}

// bounds parses a number, or a range of numbers.
func bounds(s string) (first, last int, ok bool) {
	a, b, isRange := strings.Cut(s, "-")
	if !isRange {
		b = a
	}
	first, err1 := strconv.Atoi(a)
	last, err2 := strconv.Atoi(b)
	return first, last, err1 == nil && err2 == nil
}
