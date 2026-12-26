package conformance

import (
	"slices"
	"testing"
)

// tally counts units. Every total of the document is one.
//
//declscope:shared // document shows the fields
type tally struct {
	applicable     int // all but notApplicable: the denominator
	implemented    int
	partial        int
	notImplemented int
	unreviewed     int
	notApplicable  int
	tested         int // implemented, and a test of a plain run checks it
	verified       int // implemented, and independent evidence shows it
	virtualNOS     int // of the verified, those shown on a virtual NOS
	hardware       int // of the verified, those shown on hardware
}

// counter counts units against the tests and the evidence there are.
//
//declscope:shared // document builds its tables with it
type counter struct {
	tree    *tree
	records []*record
}

// tested reports whether a test that always runs checks u. A test behind a
// build tag, or one that can skip, does not count: a green run does not show
// that it ran.
//
//declscope:shared // document lists what has no such test
func (c counter) tested(u unit) bool {
	return u.binding.Status == statusImplemented && slices.ContainsFunc(u.binding.Tests, func(ref string) bool {
		t := c.tree.test(ref)
		return t != nil && t.plain && !t.skips
	})
}

// count counts the units keep accepts.
//
//declscope:shared // document builds its tables with it
func (c counter) count(units []unit, keep func(unit) bool) tally {
	var n tally
	for _, u := range units {
		if keep(u) {
			c.add(&n, u)
		}
	}
	return n
}

func (c counter) add(n *tally, u unit) {
	switch u.binding.Status {
	case statusNotApplicable:
		n.notApplicable++
		return
	case statusImplemented:
		n.implemented++
	case statusPartial:
		n.partial++
	case statusNotImplemented:
		n.notImplemented++
	default:
		n.unreviewed++
	}
	n.applicable++
	if c.tested(u) {
		n.tested++
	}
	levels := map[string]bool{}
	for _, r := range c.records {
		if r.verifies(u) {
			levels[r.Level] = true
		}
	}
	if len(levels) > 0 {
		n.verified++
	}
	if levels[evidenceVirtualNOS] {
		n.virtualNOS++
	}
	if levels[evidenceHardware] {
		n.hardware++
	}
}

func TestCount(t *testing.T) {
	inv, tr := sampleInventory()
	c := counter{tree: tr, records: inv.evidence.Records}
	all := func(unit) bool { return true }
	count := func() tally { return c.count(inv.units(), all) }

	want := tally{applicable: 3, implemented: 2, partial: 1, notApplicable: 1, tested: 1, verified: 1}
	if got := count(); got != want {
		t.Fatalf("count = %+v, want %+v", got, want)
	}

	// A second run of the same requirement does not count it twice; a virtual
	// NOS is counted apart as well.
	again := *inv.evidence.Records[0]
	again.Level = evidenceVirtualNOS
	c.records = append(c.records, &again)
	want.virtualNOS = 1
	if got := count(); got != want {
		t.Errorf("with a virtual NOS: %+v, want %+v", got, want)
	}

	// Without a passed run nothing is verified, whatever is recorded.
	c.records = c.records[:1]
	want.virtualNOS, want.verified = 0, 0
	for _, o := range outcomes[1:] {
		c.records[0].Outcome = o
		if got := count(); got != want {
			t.Errorf("outcome %s: %+v, want %+v", o, got, want)
		}
	}

	// A test that needs a tag or can skip does not count.
	want.tested = 0
	for _, tf := range []testFunc{{plain: false}, {plain: true, skips: true}} {
		tr.tests["a.TestA"] = &tf
		if got := count(); got != want {
			t.Errorf("test %+v: %+v, want %+v", tf, got, want)
		}
	}
}
