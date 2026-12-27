package conformance

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"
)

// The profiles of a requirement: TWAMP with TWAMP-Control, TWAMP Light, and
// STAMP, which gotwamp has as a switch on TWAMP Light.
//
//declscope:shared // every stage counts and reports per profile
const (
	profileFull  = "full"
	profileLight = "light"
	profileSTAMP = "stamp"
)

// The states of a binding that code tells apart.
//
//declscope:shared // check, tally and document tell them apart
const (
	statusImplemented    = "implemented"
	statusPartial        = "partial"
	statusNotImplemented = "not-implemented"
	statusNotApplicable  = "not-applicable"
)

// The review states of an RFC section.
//
//declscope:shared // check and document tell them apart
const (
	reviewReviewed   = "reviewed"
	reviewPartial    = "partial"
	reviewUnreviewed = "unreviewed"
)

// The vocabularies of the data, in the order the document shows them.
//
//declscope:shared // check validates against them, document iterates over them
var (
	profiles = []string{profileFull, profileLight, profileSTAMP}
	roles    = []string{"control-client", "server", "session-sender", "session-reflector"}
	// levels are the RFC 2119 levels. STATED marks a rule the RFC states
	// without a keyword, such as a packet format.
	levels        = []string{"MUST", "MUST NOT", "SHOULD", "SHOULD NOT", "MAY", "STATED"}
	statuses      = []string{statusImplemented, statusPartial, statusNotImplemented, statusNotApplicable, "unreviewed"}
	reviews       = []string{reviewReviewed, reviewPartial, reviewUnreviewed}
	securityModes = []string{"unauthenticated", "authenticated", "encrypted", "mixed"}
	features      = []string{"individual-session-control", "reflect-octets", "symmetrical-size", "dscp-ecn-monitoring", "ptpv2-timestamp"}
)

// inventory is the content of docs/conformance.
//
//declscope:shared // the model every stage reads
type inventory struct {
	files    []*rfcFile
	scope    scopeFile
	evidence evidenceFile
}

// rfcFile is one rfc*.yaml: the requirements of one RFC.
//
//declscope:shared // the model every stage reads
type rfcFile struct {
	RFC          int            `yaml:"rfc"`
	Title        string         `yaml:"title"`
	Errata       []erratum      `yaml:"errata"`
	Sections     []section      `yaml:"sections"`
	Requirements []*requirement `yaml:"requirements"`

	// name is the name of the file.
	name string
}

// erratum is an RFC Editor erratum.
//
//declscope:shared // the model every stage reads
type erratum struct {
	ID      int    `yaml:"id"`
	Status  string `yaml:"status"`
	Section string `yaml:"section"`
	Effect  string `yaml:"effect"`
}

// section says how far a section of the RFC has been read.
//
//declscope:shared // the model every stage reads
type section struct {
	Section string `yaml:"section"`
	Review  string `yaml:"review"`
	Note    string `yaml:"note"`
}

// requirement is one normative sentence.
//
//declscope:shared // the model every stage reads
type requirement struct {
	ID        string             `yaml:"id"`
	Section   string             `yaml:"section"`
	Level     string             `yaml:"level"`
	Text      string             `yaml:"text"`
	Errata    []int              `yaml:"errata"`
	Corrected string             `yaml:"corrected"`
	Note      string             `yaml:"note"`
	When      condition          `yaml:"when"`
	Full      map[string]binding `yaml:"full"`
	Light     map[string]binding `yaml:"light"`
	STAMP     map[string]binding `yaml:"stamp"`
}

// condition limits a requirement to the runs it applies to: one of the
// security modes, all the features and all the settings.
//
//declscope:shared // the model every stage reads
type condition struct {
	Security []string `yaml:"security"`
	Features []string `yaml:"features"`
	Settings []string `yaml:"settings"`
}

// binding is what gotwamp does about a requirement in one role.
//
//declscope:shared // the model every stage reads
type binding struct {
	Status string   `yaml:"status"`
	Spec   []string `yaml:"spec"`
	Code   []string `yaml:"code"`
	Tests  []string `yaml:"tests"`
	Note   string   `yaml:"note"`
}

// scopeFile is scope.yaml: the RFCs that have no requirement file.
//
//declscope:shared // the model every stage reads
type scopeFile struct {
	Unreviewed []unreviewedRFC `yaml:"unreviewed"`
}

// unreviewedRFC is an RFC whose requirements are in no total.
//
//declscope:shared // the model every stage reads
type unreviewedRFC struct {
	RFC   int    `yaml:"rfc"`
	Title string `yaml:"title"`
	Note  string `yaml:"note"`
}

// unit is what the totals count: a requirement in one role of one profile.
//
//declscope:shared // check, tally and document work on units
type unit struct {
	file          *rfcFile
	req           *requirement
	profile, role string
	binding       binding
}

// units returns the units of r, in the order of profiles and roles.
//
//declscope:shared // check goes through the units of one requirement
func (r *requirement) units(f *rfcFile) []unit {
	var us []unit
	for _, p := range profiles {
		m := map[string]map[string]binding{profileFull: r.Full, profileLight: r.Light, profileSTAMP: r.STAMP}[p]
		for _, role := range roles {
			if b, ok := m[role]; ok {
				us = append(us, unit{file: f, req: r, profile: p, role: role, binding: b})
			}
		}
	}
	return us
}

// units returns the units of all the files.
//
//declscope:shared // tally and document count them
func (inv *inventory) units() []unit {
	var us []unit
	for _, f := range inv.files {
		for _, r := range f.Requirements {
			us = append(us, r.units(f)...)
		}
	}
	return us
}

// loadInventory reads the data in dir.
//
//declscope:shared // the tests of the repository's data start from it
func loadInventory(dir string) (*inventory, error) {
	inv := new(inventory)
	names, err := filepath.Glob(filepath.Join(dir, "rfc*.yaml"))
	if err != nil {
		return nil, fmt.Errorf("list the requirement files: %w", err)
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("no rfc*.yaml in %s", dir)
	}
	slices.Sort(names)
	for _, name := range names {
		f := &rfcFile{name: filepath.Base(name)}
		if err := loadYAML(name, f); err != nil {
			return nil, err
		}
		inv.files = append(inv.files, f)
	}
	if err := loadYAML(filepath.Join(dir, "scope.yaml"), &inv.scope); err != nil {
		return nil, err
	}
	if err := loadYAML(filepath.Join(dir, "evidence.yaml"), &inv.evidence); err != nil {
		return nil, err
	}
	return inv, nil
}

func loadYAML(name string, v any) error {
	b, err := os.ReadFile(name)
	if err != nil {
		return fmt.Errorf("read the inventory: %w", err)
	}
	if err := decodeYAML(b, v); err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(name), err)
	}
	return nil
}

// decodeYAML decodes the one document of b. A field v does not have is an
// error: a misspelled one would otherwise be lost.
func decodeYAML(b []byte, v any) error {
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("decode: %w", err)
	}
	if err := dec.Decode(new(yaml.Node)); !errors.Is(err, io.EOF) {
		return errors.New("more than one YAML document")
	}
	return nil
}

func TestDecodeYAMLIsStrict(t *testing.T) {
	if err := decodeYAML([]byte("rfc: 1\n"), new(rfcFile)); err != nil {
		t.Errorf("a valid file: %v", err)
	}
	for _, s := range []string{"rfc: 1\nstatsu: x\n", "rfc: 1\n---\nrfc: 2\n", "rfc: x\n", ""} {
		if err := decodeYAML([]byte(s), new(rfcFile)); err == nil {
			t.Errorf("%q was accepted", s)
		}
	}
}
