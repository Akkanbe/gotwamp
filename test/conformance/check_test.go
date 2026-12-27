package conformance

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// checker collects what is wrong with an inventory.
type checker struct {
	inv      *inventory
	tree     *tree
	problems []string

	units map[string][]unit // by requirement ID
}

var (
	requirementID = regexp.MustCompile(`^RFC([0-9]+)-([0-9]+(?:\.[0-9]+)*|[A-Z])-([0-9]{2})$`)
	recordID      = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	commitID      = regexp.MustCompile(`^[0-9a-f]{7,40}$`)
)

// check returns what is wrong with inv: malformed data, references to things
// that do not exist, and evidence that claims more than its run can show.
//
//declscope:shared // the test of the repository's data reports the result
func check(inv *inventory, tr *tree) []string {
	c := &checker{inv: inv, tree: tr, units: map[string][]unit{}}
	rfcs := map[int]bool{}
	for _, f := range inv.files {
		if rfcs[f.RFC] {
			c.failf(f.name, "RFC %d has two files", f.RFC)
		}
		rfcs[f.RFC] = true
		c.file(f)
	}
	for _, u := range inv.scope.Unreviewed {
		if rfcs[u.RFC] || u.RFC == 0 || u.Title == "" || u.Note == "" {
			c.failf("scope.yaml", "RFC %d needs a title and a note, and must have no file of its own", u.RFC)
		}
		rfcs[u.RFC] = true
	}
	ids := map[string]bool{}
	for _, r := range inv.evidence.Records {
		if ids[r.ID] || !recordID.MatchString(r.ID) {
			c.failf("evidence.yaml", "the record ID %q is malformed or used twice", r.ID)
		}
		ids[r.ID] = true
		c.record(r)
	}
	return c.problems
}

func (c *checker) failf(where, format string, args ...any) {
	c.problems = append(c.problems, where+": "+fmt.Sprintf(format, args...))
}

// known reports the values that are not in the vocabulary, or are repeated.
func (c *checker) known(where, what string, vocabulary []string, values ...string) {
	for i, v := range values {
		if !slices.Contains(vocabulary, v) {
			c.failf(where, "unknown %s %q", what, v)
		}
		if slices.Contains(values[:i], v) {
			c.failf(where, "%s %q is there twice", what, v)
		}
	}
}

func (c *checker) file(f *rfcFile) {
	if f.name != fmt.Sprintf("rfc%d.yaml", f.RFC) || f.Title == "" {
		c.failf(f.name, "the name must give the RFC (%d), and the title must not be empty", f.RFC)
	}
	errata := map[int]erratum{}
	for _, e := range f.Errata {
		c.known(f.name, "erratum status", []string{"verified", "held", "rejected"}, e.Status)
		if _, ok := errata[e.ID]; ok || e.ID == 0 || e.Section == "" || e.Effect == "" {
			c.failf(f.name, "erratum %d needs a unique ID, a section and an effect", e.ID)
		}
		errata[e.ID] = e
	}
	sections := map[string]string{}
	for _, s := range f.Sections {
		c.known(f.name, "review state", reviews, s.Review)
		if _, ok := sections[s.Section]; ok || s.Section == "" {
			c.failf(f.name, "section %q is empty or there twice", s.Section)
		}
		if s.Review != reviewReviewed && s.Note == "" {
			c.failf(f.name, "section %s is not reviewed in full and needs a note", s.Section)
		}
		sections[s.Section] = s.Review
	}
	for _, r := range f.Requirements {
		m := requirementID.FindStringSubmatch(r.ID)
		if m == nil || m[1] != fmt.Sprint(f.RFC) || m[2] != r.Section {
			c.failf(f.name, "the ID %q does not have the form RFC%d-%s-NN", r.ID, f.RFC, r.Section)
		}
		if _, ok := c.units[r.ID]; ok {
			c.failf(r.ID, "the ID is used twice")
		}
		if rv, ok := sections[r.Section]; !ok || rv == reviewUnreviewed {
			c.failf(r.ID, "section %s is not listed as reviewed", r.Section)
		}
		for _, id := range r.Errata {
			if e, ok := errata[id]; !ok || e.Status == "rejected" {
				c.failf(r.ID, "erratum %d is not listed, or was rejected", id)
			}
		}
		if r.Corrected != "" && len(r.Errata) == 0 {
			c.failf(r.ID, "a corrected text needs the erratum")
		}
		c.units[r.ID] = r.units(f)
		c.requirement(r)
	}
}

func (c *checker) requirement(r *requirement) {
	c.known(r.ID, "level", levels, r.Level)
	if strings.TrimSpace(r.Text) == "" {
		c.failf(r.ID, "no text")
	}
	c.known(r.ID, "security mode", securityModes, r.When.Security...)
	c.known(r.ID, "feature", features, r.When.Features...)
	c.known(r.ID, "setting", slices.Collect(maps.Keys(c.inv.evidence.Settings)), r.When.Settings...)
	c.known(r.ID, "role", roles, slices.Collect(maps.Keys(r.Full))...)
	// TWAMP Light has no TWAMP-Control, so none of its roles.
	c.known(r.ID, "role of TWAMP Light", roles[2:], slices.Collect(maps.Keys(r.Light))...)
	c.known(r.ID, "role of STAMP", roles[2:], slices.Collect(maps.Keys(r.STAMP))...)
	if len(r.Full)+len(r.Light)+len(r.STAMP) == 0 {
		c.failf(r.ID, "it binds no role")
	}
	for _, u := range c.units[r.ID] {
		c.binding(u)
	}
}

func (c *checker) binding(u unit) {
	where, b := fmt.Sprintf("%s, %s %s", u.req.ID, u.profile, u.role), u.binding
	c.known(where, "status", statuses, b.Status)
	if b.Status != statusImplemented && b.Note == "" {
		c.failf(where, "%s needs a note that says why", b.Status)
	}
	if b.Status == statusImplemented && (len(b.Code) == 0 || len(b.Spec) == 0) {
		c.failf(where, "implemented needs the SPEC section and the code")
	}
	if b.Status == statusNotApplicable && len(b.Code)+len(b.Tests) > 0 {
		c.failf(where, "not applicable, but it names code or tests")
	}
	for _, s := range b.Spec {
		if !c.tree.sections[s] {
			c.failf(where, "docs/SPEC.md has no section %s", s)
		}
	}
	for _, ref := range b.Code {
		if err := c.tree.checkCode(ref); err != nil {
			c.failf(where, "%v", err)
		}
	}
	c.tests(where, b.Tests)
}

func (c *checker) tests(where string, refs []string) {
	for _, ref := range refs {
		if c.tree.test(ref) == nil {
			c.failf(where, "there is no test function %s", ref)
		}
	}
}

func (c *checker) record(r *record) {
	c.known(r.ID, "evidence level", evidenceLevels, r.Level)
	c.known(r.ID, "outcome", outcomes, r.Outcome)
	c.known(r.ID, "direction", directions, r.Direction)
	// A run of STAMP is one of TWAMP Light with a setting (record.ran).
	c.known(r.ID, "profile", []string{profileFull, profileLight}, r.Profile)
	c.known(r.ID, "address family", families, r.Families...)
	c.known(r.ID, "security mode", securityModes, r.Security...)
	c.known(r.ID, "feature", features, r.Features...)
	c.known(r.ID, "setting", slices.Collect(maps.Keys(c.inv.evidence.Settings)), r.Settings...)
	if _, err := time.Parse(time.DateOnly, r.Date); err != nil {
		c.failf(r.ID, "the date %q is not YYYY-MM-DD", r.Date)
	}
	if r.Commit != "" && !commitID.MatchString(r.Commit) {
		c.failf(r.ID, "%q is not a commit", r.Commit)
	}
	if r.Peer.Name == "" || r.Peer.Platform == "" || r.Observed == "" || len(r.Families) == 0 || len(r.Security) == 0 {
		c.failf(r.ID, "the peer, its platform, the address families, the security modes and the observation are required")
	}
	self := strings.HasPrefix(strings.ToLower(r.Peer.Name), "gotwamp")
	if loopback := r.Level == evidenceLoopback; loopback != self || loopback != (r.Direction == directionBoth) {
		c.failf(r.ID, "loopback, the peer gotwamp and the direction both go together")
	}
	c.tests(r.ID, r.Tests)
	for _, l := range r.Links {
		if !strings.HasPrefix(l, "https://") && !c.tree.exists(l) {
			c.failf(r.ID, "the link %q is neither https nor a file of the repository", l)
		}
	}
	if r.independent() {
		if r.Commit == "" || r.Peer.Version == "" || len(r.Links) == 0 {
			c.failf(r.ID, "a passed run against other software needs the commit, the version of the peer and a link")
		}
		if r.Peer.Digest == "" && r.Unrecorded == "" {
			c.failf(r.ID, "give the digest of the peer, or say under unrecorded what is missing")
		}
	}
	c.verifies(r)
}

func (c *checker) verifies(r *record) {
	if len(r.Verifies) > 0 && !r.independent() {
		c.failf(r.ID, "level %s with outcome %s verifies nothing", r.Level, r.Outcome)
	}
	for i, id := range r.Verifies {
		units := c.units[id]
		if len(units) == 0 || slices.Contains(r.Verifies[:i], id) {
			c.failf(r.ID, "verifies %s: no such requirement, or there twice", id)
			continue
		}
		var why []string
		exercised := false
		for _, u := range units {
			reason := r.mismatch(u)
			if reason == "" {
				exercised = true
				if u.binding.Status != statusImplemented {
					c.failf(r.ID, "verifies %s, but it is %s in the role %s", id, u.binding.Status, u.role)
				}
			} else if !slices.Contains(why, reason) {
				why = append(why, reason)
			}
		}
		if !exercised {
			c.failf(r.ID, "verifies %s, but the run did not exercise it: %s", id, strings.Join(why, "; "))
		}
	}
}

func TestCheck(t *testing.T) {
	inv, tr := sampleInventory()
	if p := check(inv, tr); len(p) != 0 {
		t.Fatalf("the sample is not valid: %q", p)
	}
	req := func(inv *inventory, i int) *requirement { return inv.files[0].Requirements[i] }
	bind := func(inv *inventory, edit func(*binding)) {
		b := req(inv, 0).Full["control-client"]
		edit(&b)
		req(inv, 0).Full["control-client"] = b
	}
	run := func(inv *inventory) *record { return inv.evidence.Records[0] }
	tests := []struct {
		name, want string
		edit       func(*inventory)
	}{
		{"file name", "must give the RFC", func(inv *inventory) { inv.files[0].name = "rfc1.yaml" }},
		{"two files", "has two files", func(inv *inventory) { inv.files = append(inv.files, inv.files[0]) }},
		{"scope repeats a file", "no file of its own", func(inv *inventory) { inv.scope.Unreviewed[0].RFC = 9000 }},
		{"ID form", "does not have the form", func(inv *inventory) { req(inv, 0).ID = "RFC9000-2-1" }},
		{"ID of another section", "does not have the form", func(inv *inventory) { req(inv, 0).ID = "RFC9000-1-01" }},
		{"ID twice", "used twice", func(inv *inventory) { req(inv, 1).ID = "RFC9000-2-01" }},
		{"unreviewed section", "not listed as reviewed", func(inv *inventory) { inv.files[0].Sections[1].Review = reviewUnreviewed }},
		{"unexplained section", "needs a note", func(inv *inventory) { inv.files[0].Sections[0].Note = "" }},
		{"review state", "unknown review state", func(inv *inventory) { inv.files[0].Sections[1].Review = "skimmed" }},
		{"level", "unknown level", func(inv *inventory) { req(inv, 0).Level = "SHALL" }},
		{"text", "no text", func(inv *inventory) { req(inv, 0).Text = " " }},
		{"erratum", "erratum 8", func(inv *inventory) { req(inv, 0).Errata = []int{8} }},
		{"rejected erratum", "erratum 7", func(inv *inventory) { inv.files[0].Errata[0].Status = "rejected" }},
		{"corrected without erratum", "needs the erratum", func(inv *inventory) { req(inv, 0).Errata = nil }},
		{"condition", `unknown security mode "open"`, func(inv *inventory) { req(inv, 0).When.Security = []string{"open"} }},
		{"role", `unknown role "sender"`, func(inv *inventory) { req(inv, 0).Full["sender"] = binding{} }},
		{"control role in Light", "unknown role of TWAMP Light", func(inv *inventory) { req(inv, 1).Light["server"] = binding{} }},
		{"control role in STAMP", "unknown role of STAMP", func(inv *inventory) {
			req(inv, 1).STAMP = map[string]binding{"control-client": {}}
		}},
		{"no role", "binds no role", func(inv *inventory) { req(inv, 1).Light = nil }},
		{"status", "unknown status", func(inv *inventory) { bind(inv, func(b *binding) { b.Status = "done" }) }},
		{"unexplained status", "needs a note", func(inv *inventory) { bind(inv, func(b *binding) { b.Status = statusPartial }) }},
		{"no code", "needs the SPEC section and the code", func(inv *inventory) { bind(inv, func(b *binding) { b.Code = nil }) }},
		{"SPEC section", "no section 5.2", func(inv *inventory) { bind(inv, func(b *binding) { b.Spec = []string{"5.2"} }) }},
		{"code file", "no such file", func(inv *inventory) { bind(inv, func(b *binding) { b.Code = []string{"a/b.go#T"} }) }},
		{"code symbol", "no such declaration", func(inv *inventory) { bind(inv, func(b *binding) { b.Code = []string{"a/a.go#U"} }) }},
		{"test", "no test function a.TestB", func(inv *inventory) { bind(inv, func(b *binding) { b.Tests = []string{"a.TestB"} }) }},

		{"record ID", "malformed or used twice", func(inv *inventory) { run(inv).ID = "Peer Run" }},
		{"record twice", "malformed or used twice", func(inv *inventory) { inv.evidence.Records = append(inv.evidence.Records, run(inv)) }},
		{"evidence level", "unknown evidence level", func(inv *inventory) { run(inv).Level = "software" }},
		{"outcome", "unknown outcome", func(inv *inventory) { run(inv).Outcome = "ok" }},
		{"STAMP as the profile of a record", `unknown profile "stamp"`, func(inv *inventory) { run(inv).Profile = profileSTAMP }},
		{"setting", `unknown setting "mtu"`, func(inv *inventory) { run(inv).Settings = append(run(inv).Settings, "mtu") }},
		{"date", "not YYYY-MM-DD", func(inv *inventory) { run(inv).Date = "yesterday" }},
		{"commit", "not a commit", func(inv *inventory) { run(inv).Commit = "main" }},
		{"no observation", "are required", func(inv *inventory) { run(inv).Observed = "" }},
		{"test of a record", "no test function a.TestB", func(inv *inventory) { run(inv).Tests = []string{"a.TestB"} }},
		{"link", "neither https nor a file", func(inv *inventory) { run(inv).Links = []string{"docs/missing.md"} }},
		{"version", "needs the commit, the version", func(inv *inventory) { run(inv).Peer.Version = "" }},
		{"digest", "give the digest", func(inv *inventory) { run(inv).Peer.Digest = "" }},
		{"itself as a peer", "go together", func(inv *inventory) { run(inv).Peer.Name = "gotwampd" }},
		{"loopback verifies", "verifies nothing", func(inv *inventory) {
			r := run(inv)
			r.Level, r.Peer.Name, r.Direction = evidenceLoopback, "gotwamp", directionBoth
		}},
		{"skipped verifies", "verifies nothing", func(inv *inventory) { run(inv).Outcome = "skipped" }},
		{"fallback verifies", "verifies nothing", func(inv *inventory) { run(inv).Outcome = "fallback" }},
		{"missing peer verifies", "verifies nothing", func(inv *inventory) { run(inv).Outcome = "no-peer" }},
		{"unknown requirement", "no such requirement", func(inv *inventory) { run(inv).Verifies = []string{"RFC9000-2-09"} }},
		{"requirement twice", "or there twice", func(inv *inventory) { run(inv).Verifies = []string{"RFC9000-2-01", "RFC9000-2-01"} }},
		{"other profile", "did not exercise it: it ran the other profile", func(inv *inventory) { run(inv).Verifies = []string{"RFC9000-2-02"} }},
		{"other security mode", "used none of the security modes", func(inv *inventory) { run(inv).Security = []string{"mixed"} }},
		{"feature not negotiated", "a feature was not negotiated", func(inv *inventory) { req(inv, 0).When.Features = []string{"reflect-octets"} }},
		{"setting not used", "a setting was not used", func(inv *inventory) { run(inv).Settings = nil }},
		{"partial requirement", "but it is partial in the role server", func(inv *inventory) { run(inv).Direction = directionFromPeer }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inv, tr := sampleInventory()
			tt.edit(inv)
			p := check(inv, tr)
			if !slices.ContainsFunc(p, func(s string) bool { return strings.Contains(s, tt.want) }) {
				t.Errorf("problems %q, want one with %q", p, tt.want)
			}
		})
	}
}
