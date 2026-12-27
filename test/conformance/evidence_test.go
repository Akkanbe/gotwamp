package conformance

import (
	"slices"
	"testing"
)

// The levels of evidence that code tells apart.
//
//declscope:shared // check and document tell them apart
const (
	evidenceLoopback   = "loopback"
	evidenceSoftware   = "independent-software"
	evidenceVirtualNOS = "virtual-nos"
	evidenceHardware   = "hardware"
)

// outcomePass is the only outcome that can count. The others say why a run
// proves nothing.
//
//declscope:shared // check compares with it
const outcomePass = "pass"

// The directions of a run. Both is gotwamp against itself.
//
//declscope:shared // check compares with them
const (
	directionToPeer   = "gotwamp-to-peer"
	directionFromPeer = "peer-to-gotwamp"
	directionBoth     = "both"
)

// The vocabularies of the records, evidence levels from weak to strong.
//
//declscope:shared // check validates against them
var (
	evidenceLevels = []string{"documentation", evidenceLoopback, evidenceSoftware, evidenceVirtualNOS, evidenceHardware}
	outcomes       = []string{outcomePass, "fail", "skipped", "fallback", "no-peer", "not-run"}
	directions     = []string{directionToPeer, directionFromPeer, directionBoth}
	families       = []string{"ipv4", "ipv6"}
)

// evidenceFile is evidence.yaml.
//
//declscope:shared // the model every stage reads
type evidenceFile struct {
	// Settings names the settings records and requirements can refer to.
	Settings map[string]string `yaml:"settings"`
	Records  []*record         `yaml:"records"`
}

// record is what one run against one peer showed.
//
//declscope:shared // the model every stage reads
type record struct {
	ID         string   `yaml:"id"`
	Case       string   `yaml:"case"`
	Level      string   `yaml:"level"`
	Outcome    string   `yaml:"outcome"`
	Date       string   `yaml:"date"`
	Commit     string   `yaml:"commit"`
	Peer       peer     `yaml:"peer"`
	Direction  string   `yaml:"direction"`
	Profile    string   `yaml:"profile"`
	Families   []string `yaml:"families"`
	Security   []string `yaml:"security"`
	Features   []string `yaml:"features"` // negotiated, not only requested
	Settings   []string `yaml:"settings"`
	Tests      []string `yaml:"tests"`
	Links      []string `yaml:"links"`
	Observed   string   `yaml:"observed"`
	Unrecorded string   `yaml:"unrecorded"`
	Verifies   []string `yaml:"verifies"`
}

// peer is the implementation at the other end.
//
//declscope:shared // the model every stage reads
type peer struct {
	Name     string `yaml:"name"`
	Version  string `yaml:"version"`
	Platform string `yaml:"platform"`
	Image    string `yaml:"image"`
	Digest   string `yaml:"digest"`
}

// roles returns the roles gotwamp played in the run.
//
//declscope:shared // compatibility names them
func (r *record) roles() []string {
	switch r.Direction {
	case directionToPeer:
		return []string{"control-client", "session-sender"}
	case directionFromPeer:
		return []string{"server", "session-reflector"}
	case directionBoth:
		return roles
	}
	return nil
}

// independent reports whether the run can verify anything: it passed, and
// the peer was other software than gotwamp.
//
//declscope:shared // check refuses "verifies" on a record that is not
func (r *record) independent() bool {
	return r.Outcome == outcomePass &&
		slices.Index(evidenceLevels, r.Level) >= slices.Index(evidenceLevels, evidenceSoftware)
}

// settingSTAMP is the setting of the runs of TWAMP Light in STAMP mode.
const settingSTAMP = "stamp"

// ran reports whether the run was one of profile p. STAMP is a switch on
// TWAMP Light, so a run of it has the profile light and the setting.
func (r *record) ran(p string) bool {
	if p == profileSTAMP {
		return r.Profile == profileLight && slices.Contains(r.Settings, settingSTAMP)
	}
	return r.Profile == p
}

// mismatch says why the run did not exercise u, or returns "" if it did.
//
//declscope:shared // check reports the reason
func (r *record) mismatch(u unit) string {
	when := u.req.When
	lacks := func(have []string) func(string) bool {
		return func(s string) bool { return !slices.Contains(have, s) }
	}
	switch {
	case !r.ran(u.profile):
		return "it ran the other profile"
	case !slices.Contains(r.roles(), u.role):
		return "gotwamp did not play the role"
	case len(when.Security) > 0 && !slices.ContainsFunc(when.Security, func(s string) bool { return slices.Contains(r.Security, s) }):
		return "it used none of the security modes"
	case slices.ContainsFunc(when.Features, lacks(r.Features)):
		return "a feature was not negotiated"
	case slices.ContainsFunc(when.Settings, lacks(r.Settings)):
		return "a setting was not used"
	}
	return ""
}

// verifies reports whether the record counts as independent verification of
// u: the rule of PLAN §8.5. It does not trust the data to have been checked.
//
//declscope:shared // tally counts with it, compatibility names its evidence
func (r *record) verifies(u unit) bool {
	return u.binding.Status == statusImplemented && slices.Contains(r.Verifies, u.req.ID) && r.independent() && r.mismatch(u) == ""
}

// TestVerifies: only a passed run against other software, in the direction
// and with the settings of the requirement, counts.
func TestVerifies(t *testing.T) {
	base := func() (record, unit) {
		return record{
			Level: evidenceSoftware, Outcome: outcomePass, Direction: directionToPeer, Profile: profileFull,
			Security: []string{"authenticated"}, Features: []string{"reflect-octets"}, Settings: []string{"padding"},
			Verifies: []string{"RFC1-2-01"},
		}, unit{
			profile: profileFull, role: "session-sender", binding: binding{Status: statusImplemented},
			req: &requirement{ID: "RFC1-2-01", When: condition{
				Security: []string{"authenticated", "encrypted"}, Features: []string{"reflect-octets"}, Settings: []string{"padding"},
			}},
		}
	}
	tests := []struct {
		name string
		edit func(*record, *unit)
		want bool
	}{
		{"as recorded", func(*record, *unit) {}, true},
		{"virtual NOS", func(r *record, _ *unit) { r.Level = evidenceVirtualNOS }, true},
		{"hardware", func(r *record, _ *unit) { r.Level = evidenceHardware }, true},
		{"loopback", func(r *record, _ *unit) { r.Level = evidenceLoopback }, false},
		{"documentation", func(r *record, _ *unit) { r.Level = "documentation" }, false},
		{"unknown level", func(r *record, _ *unit) { r.Level = "rumour" }, false},
		{"failed", func(r *record, _ *unit) { r.Outcome = "fail" }, false},
		{"skipped", func(r *record, _ *unit) { r.Outcome = "skipped" }, false},
		{"fell back", func(r *record, _ *unit) { r.Outcome = "fallback" }, false},
		{"no peer", func(r *record, _ *unit) { r.Outcome = "no-peer" }, false},
		{"not run", func(r *record, _ *unit) { r.Outcome = "not-run" }, false},
		{"not listed", func(r *record, _ *unit) { r.Verifies = nil }, false},
		{"other direction", func(r *record, _ *unit) { r.Direction = directionFromPeer }, false},
		{"other role", func(_ *record, u *unit) { u.role = "server" }, false},
		{"other profile", func(r *record, _ *unit) { r.Profile = profileLight }, false},
		{"STAMP without the setting", func(r *record, u *unit) { r.Profile, u.profile = profileLight, profileSTAMP }, false},
		{"STAMP", func(r *record, u *unit) {
			r.Profile, u.profile, r.Settings = profileLight, profileSTAMP, []string{"padding", settingSTAMP}
		}, true},
		{"the setting in the other profile", func(r *record, u *unit) {
			u.profile, r.Settings = profileSTAMP, []string{"padding", settingSTAMP}
		}, false},
		{"TWAMP Light in a run of STAMP", func(r *record, u *unit) {
			r.Profile, u.profile, r.Settings = profileLight, profileLight, []string{"padding", settingSTAMP}
		}, true},
		{"other security mode", func(r *record, _ *unit) { r.Security = []string{"mixed"} }, false},
		{"feature not negotiated", func(r *record, _ *unit) { r.Features = nil }, false},
		{"setting not used", func(r *record, _ *unit) { r.Settings = nil }, false},
		{"partial", func(_ *record, u *unit) { u.binding.Status = statusPartial }, false},
		{"not implemented", func(_ *record, u *unit) { u.binding.Status = statusNotImplemented }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, u := base()
			tt.edit(&r, &u)
			if got := r.verifies(u); got != tt.want {
				t.Errorf("verifies = %v, want %v", got, tt.want)
			}
		})
	}
}
