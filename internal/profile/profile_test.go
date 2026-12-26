package profile

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"gopkg.in/yaml.v3"
)

func readDoc(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("../..", path))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestProfiles checks what a person who reads a profile relies on: it is
// complete, it sets nothing that a profile must not set, and every source it
// names exists and is about the setting.
func TestProfiles(t *testing.T) {
	spec := readDoc(t, "docs/SPEC.md")
	section := regexp.MustCompile(`^SPEC §(\d+\.\d+)$`)
	knob := regexp.MustCompile(`^CMP-\d+$`)
	if len(All()) == 0 {
		t.Fatal("no profiles")
	}
	for i, p := range All() {
		t.Run(p.Name, func(t *testing.T) {
			if !regexp.MustCompile(`^[a-z][a-z0-9-]+$`).MatchString(p.Name) || i > 0 && All()[i-1].Name == p.Name {
				t.Errorf("the name %q is not valid, or not unique", p.Name)
			}
			if _, err := files.Open("data/" + p.Name + ".yaml"); err != nil {
				t.Errorf("the file has another name: %v", err)
			}
			if p.Version < 1 || p.Summary == "" || p.Peer.Implementation == "" || p.Peer.Platform == "" || p.Peer.Releases == "" || len(p.NotVerified) == 0 {
				t.Errorf("incomplete: %+v", p)
			}
			if p.Mode != "full" && p.Mode != "light" {
				t.Errorf("mode %q", p.Mode)
			}
			// They are lists in the JSON output, never null.
			if p.Defaults == nil || p.Constraints == nil || p.Reflector == nil || p.Evidence == nil || p.Notes == nil {
				t.Error("a list is missing: write []")
			}
			evidence := map[string]bool{}
			for _, e := range p.Evidence {
				evidence[e.ID] = true
			}
			sources := func(key, reason string, list []string) {
				if reason == "" || len(list) == 0 {
					t.Errorf("%s: no reason or no source", key)
				}
				for _, s := range list {
					switch {
					case knob.MatchString(s):
						row := regexp.MustCompile(`(?m)^\| ` + s + ` \|.*$`).FindString(spec)
						// A fixed behavior has no key, and CMP-21 is about the
						// Receiver Port too, which follows from its key.
						name := key[strings.LastIndex(key, ".")+1:]
						if row == "" || !strings.Contains(row, "`"+name+"`") && !strings.Contains(row, "."+name+"`") && !strings.Contains(row, "(fixed behavior)") && s != "CMP-21" {
							t.Errorf("%s: %s is not about it: %q", key, s, row)
						}
					case section.MatchString(s):
						if !strings.Contains(spec, "\n### "+section.FindStringSubmatch(s)[1]+" ") {
							t.Errorf("%s: no section for %q", key, s)
						}
					case strings.HasPrefix(s, "docs/research/"):
						readDoc(t, s)
					case !evidence[s]:
						t.Errorf("%s: the source %q is not a CMP row, a section, a research note or an evidence record of the profile", key, s)
					}
				}
			}
			var set []string
			for _, s := range p.Defaults {
				sources(s.Key, s.Reason, s.Source)
				// A profile must not choose the security of a test, and mode has
				// a field of its own.
				if slices.Contains([]string{"profile", "mode", "security", "key_id", "require_extensions"}, s.Key) || slices.Contains(set, s.Key) {
					t.Errorf("sets %s, or twice", s.Key)
				}
				set = append(set, s.Key)
				if c := p.Constraint(s.Key); c != nil && !c.Allows(fmt.Sprint(s.Value)) {
					t.Errorf("%s: %v is excluded by the constraint of the same profile", s.Key, s.Value)
				}
			}
			var limited []string
			for _, c := range p.Constraints {
				sources(c.Key, c.Reason, c.Source)
				if c.Key == "mode" || slices.Contains(limited, c.Key) {
					t.Errorf("limits %s, or twice", c.Key)
				}
				limited = append(limited, c.Key)
			}
			for _, s := range p.Reflector {
				sources(s.Key, s.Reason, s.Source)
			}
		})
	}
}

// TestProfileEvidence: a profile has every evidence record of the peers it
// names, as the inventory has them, and the ones without a passed record say
// that nothing is verified.
func TestProfileEvidence(t *testing.T) {
	var inventory struct {
		Records []struct {
			ID, Outcome, Date, Direction, Profile string
			Peer                                  struct{ Name, Version string }
		}
	}
	if err := yaml.Unmarshal([]byte(readDoc(t, "docs/conformance/evidence.yaml")), &inventory); err != nil {
		t.Fatal(err)
	}
	for _, p := range All() {
		var peers []string
		for _, e := range p.Evidence {
			peers = append(peers, e.Peer)
		}
		var want []Evidence
		for _, r := range inventory.Records {
			if slices.Contains(peers, r.Peer.Name) {
				want = append(want, Evidence{ID: r.ID, Peer: r.Peer.Name, Version: r.Peer.Version, Direction: r.Direction, Date: r.Date, Outcome: r.Outcome})
				if r.Profile != p.Mode {
					t.Errorf("%s is for %s, and cites %s, which is about %s", p.Name, p.Mode, r.ID, r.Profile)
				}
			}
		}
		byID := func(a, b Evidence) int { return strings.Compare(a.ID, b.ID) }
		got := slices.Clone(p.Evidence)
		slices.SortFunc(got, byID)
		slices.SortFunc(want, byID)
		if !slices.Equal(got, want) {
			t.Errorf("%s has the evidence\n%+v\nthe inventory has\n%+v", p.Name, got, want)
		}
		verified := len(p.Verified(ToPeer)) > 0
		if everything := strings.HasPrefix(p.NotVerified[0], "Everything: "); everything == verified {
			t.Errorf("%s: verified %v, but its first item under not_verified is %q", p.Name, verified, p.NotVerified[0])
		}
	}
	for name, version := range map[string]string{"perfsonar": "5.2.6", "twamp-light": "1.4.4", "srlinux": "", "junos": ""} {
		p, ok := Find(name)
		if !ok || strings.Join(p.Verified(ToPeer), " ") != version || strings.Join(p.Verified(FromPeer), " ") != version {
			t.Errorf("%s: %v, verified %v and %v, want %q", name, ok, p.Verified(ToPeer), p.Verified(FromPeer), version)
		}
	}
}

// TestProfileTable: SPEC §11.4 lists every profile with its mode, the keys it
// sets and limits, and whether evidence backs it.
func TestProfileTable(t *testing.T) {
	_, text, _ := strings.Cut(readDoc(t, "docs/SPEC.md"), "\n### 11.4 ")
	text, _, _ = strings.Cut(text, "\n## ")
	rows := map[string][]string{}
	for _, line := range strings.Split(text, "\n") {
		if cells := strings.Split(line, " | "); len(cells) == 5 && strings.HasPrefix(line, "| `") {
			rows[strings.Trim(cells[0], "| `")] = cells
		}
	}
	if len(rows) != len(All()) {
		t.Errorf("%d rows for %d profiles", len(rows), len(All()))
	}
	named := func(cell, key string) bool {
		return strings.Contains(cell, "`"+key) || key == "receiver_port" && strings.Contains(cell, "Receiver Port")
	}
	for _, p := range All() {
		row := rows[p.Name]
		if row == nil {
			t.Errorf("%s has no row", p.Name)
			continue
		}
		if !strings.HasSuffix(strings.ToLower(row[1]), ", "+p.Mode) {
			t.Errorf("%s is for %s: %q", p.Name, p.Mode, row[1])
		}
		for _, s := range p.Defaults {
			if !strings.Contains(row[2], fmt.Sprintf("`%s: %v`", s.Key, s.Value)) {
				t.Errorf("%s sets %s to %v: %q", p.Name, s.Key, s.Value, row[2])
			}
		}
		for _, c := range p.Constraints {
			if !named(row[3], c.Key) {
				t.Errorf("%s limits %s: %q", p.Name, c.Key, row[3])
			}
		}
		if (len(p.Defaults) == 0) != (row[2] == "—") || (len(p.Constraints) == 0) != (row[3] == "—") {
			t.Errorf("%s has %d defaults and %d constraints: %q", p.Name, len(p.Defaults), len(p.Constraints), row)
		}
		want := "Documentation"
		if v := p.Verified(ToPeer); len(v) > 0 {
			want = "Evidence, " + strings.Join(v, ", ")
		}
		if strings.TrimSuffix(row[4], " |") != want {
			t.Errorf("%s: %q, want %q", p.Name, row[4], want)
		}
	}
}

func TestConstraint(t *testing.T) {
	ports := Constraint{Allow: []string{"862", "49152-65535"}}
	for value, want := range map[string]bool{"862": true, "863": false, "49152": true, "65535": true, "49151": false, "x": false, "49152-65535": true} {
		if got := ports.Allows(value); got != want {
			t.Errorf("Allows(%q) = %v", value, got)
		}
	}
	for _, r := range []struct {
		first, last int
		want        bool
	}{{862, 862, true}, {49152, 57343, true}, {862, 49152, false}, {40000, 50000, false}} {
		if got := ports.AllowsRange(r.first, r.last); got != r.want {
			t.Errorf("AllowsRange(%d, %d) = %v", r.first, r.last, got)
		}
	}
	none := Constraint{Allow: []string{}}
	if none.Allows("a") || none.String() != "none" || ports.String() != "862, 49152-65535" {
		t.Errorf("%v allows a: %v; %v", &none, none.Allows("a"), &ports)
	}
	if p, ok := Find("nobody"); ok || p != nil {
		t.Errorf("Find: %v", p)
	}
}

// TestReadRefuses: a file with a key that does not exist is not a profile.
func TestReadRefuses(t *testing.T) {
	for _, text := range []string{"name: a\nsecurity: encrypted\n", "- a\n"} {
		if list, err := read(fstest.MapFS{"data/a.yaml": {Data: []byte(text)}}); err == nil || !strings.Contains(err.Error(), "data/a.yaml") {
			t.Errorf("%q: %v, %v", text, list, err)
		}
	}
}
