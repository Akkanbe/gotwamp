//go:build compat

package compat

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
)

// acceptedDifferences are the active entries of accepted-differences.txt:
// those that the file of the base does not have. The change that an entry of
// the base is about is in the base too, so there is nothing left to accept.
//
//declscope:shared // every group of cases reports its differences to it
type acceptedDifferences struct {
	//declscope:private
	entries []*acceptedEntry
	//declscope:private
	mu sync.Mutex // guards used of the entries
}

// acceptedEntry is a line of the file: the differences it accepts, and why.
type acceptedEntry struct {
	line    int
	text    string
	matches *regexp.Regexp
	reason  string
	used    bool
}

// acceptedFile is the file with the entries, here and in the directory of the
// base, where build-base.sh leaves that of the base.
const acceptedFile = "accepted-differences.txt"

// readAccepted reads the file, and logs the entries that are not active.
//
//declscope:shared // TestCompat starts with it
func readAccepted(t *testing.T, base version) *acceptedDifferences {
	t.Helper()
	text, err := os.ReadFile(acceptedFile)
	if err != nil {
		t.Fatal(err)
	}
	// Without one, as in a base older than the file, every entry is active.
	old, err := os.ReadFile(filepath.Join(base.dir, acceptedFile))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	a, inactive, err := parseAccepted(string(text), string(old))
	if err != nil {
		t.Fatalf("%s:%v", acceptedFile, err)
	}
	if len(inactive) > 0 {
		t.Logf("%s: the base has these entries too, so they accept nothing and can be removed:\n%s", acceptedFile, strings.Join(inactive, "\n"))
	}
	return a
}

// differ reports a difference between the base and the head: an error, unless
// the file accepts it. id names it as an entry of the file does.
//
//declscope:shared // every group of cases reports its differences with it
func (a *acceptedDifferences) differ(t *testing.T, id, format string, args ...any) {
	t.Helper()
	what := fmt.Sprintf(format, args...)
	if reason := a.accept(id); reason != "" {
		t.Logf("accepted difference: %s: %s (%s)", id, what, reason)
		return
	}
	t.Errorf("%s: %s\nIf this is intended, add to test/compat/accepted-differences.txt:\n%s -- REASON", id, what, id)
}

// differCase is differ for a case that fails as a whole, the running test.
//
//declscope:shared // the cases of the API and of the wire end with it
func (a *acceptedDifferences) differCase(t *testing.T, format string, args ...any) {
	t.Helper()
	a.differ(t, "case "+strings.TrimPrefix(t.Name(), "TestCompat/Cases/"), format, args...)
}

// checkUsed fails for each active entry that matched no difference.
//
//declscope:shared // TestCompat ends with it
func (a *acceptedDifferences) checkUsed(t *testing.T) {
	for _, name := range []string{"test.run", "test.skip"} {
		if v := flag.Lookup(name).Value.String(); v != "" && v != "TestCompat" && v != "^TestCompat$" {
			t.Skipf("-%s %s leaves out cases, so an entry may be for one of them", name, v)
		}
	}
	for _, e := range a.unused() {
		t.Errorf("%s:%d: %q matches no difference between the base and the head: remove the line, or correct it. "+
			"The base may also lack what it is about", acceptedFile, e.line, e.text)
	}
}

// accept returns why the file accepts the difference id, or "".
func (a *acceptedDifferences) accept(id string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	reason := ""
	for _, e := range a.entries {
		if e.matches.MatchString(id) {
			e.used, reason = true, e.reason
		}
	}
	return reason
}

func (a *acceptedDifferences) unused() []*acceptedEntry {
	a.mu.Lock()
	defer a.mu.Unlock()
	var unused []*acceptedEntry
	for _, e := range a.entries {
		if !e.used {
			unused = append(unused, e)
		}
	}
	return unused
}

// acceptedKind is how the name of a difference begins.
var acceptedKind = regexp.MustCompile(`^(case|json|config|metric|mcp) \S`)

// parseAccepted reads the entries of text. It returns the lines that base, the
// text of the file of the base, has too apart from the active entries.
func parseAccepted(text, base string) (a *acceptedDifferences, inactive []string, err error) {
	old := map[string]bool{}
	for line := range strings.Lines(base) {
		old[strings.TrimSpace(line)] = true
	}
	a = &acceptedDifferences{}
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		id, reason, _ := strings.Cut(line, " -- ")
		id, reason = strings.TrimSpace(id), strings.TrimSpace(reason)
		if reason == "" || reason == "REASON" {
			return nil, nil, fmt.Errorf("%d: %q has no reason: write DIFFERENCE -- REASON", i+1, line)
		}
		if !acceptedKind.MatchString(id) {
			return nil, nil, fmt.Errorf("%d: %q begins with none of case, json, config, metric and mcp", i+1, id)
		}
		if old[line] {
			inactive = append(inactive, line)
			continue
		}
		a.entries = append(a.entries, &acceptedEntry{
			line: i + 1, text: id, reason: reason,
			matches: regexp.MustCompile("^" + strings.ReplaceAll(regexp.QuoteMeta(id), `\*`, ".*") + "$"),
		})
	}
	return a, inactive, nil
}

func TestParseAccepted(t *testing.T) {
	const merged = `metric gotwamp_old -- gone`
	a, inactive, err := parseAccepted("# comment\n\n"+
		"metric gotwamp_x{stat=\"p95\"} -- nobody can compute it\n"+
		"json *: *.summary.rtt.p99 -- see the CHANGELOG -- really\n"+
		"mcp get_status -- gone\n"+
		merged+"\n",
		"# comment\n"+merged+"\r\nmetric gotwamp_removed_since -- gone\nmcp get_status -- another reason\n")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(inactive, []string{merged}) {
		t.Errorf("inactive entries: %q, want %q", inactive, merged)
	}
	for id, want := range map[string]string{
		`metric gotwamp_x{stat="p95"}`:        "nobody can compute it",
		`metric gotwamp_x{stat="p951"}`:       "",
		`metric gotwamp_x`:                    "",
		`metric gotwamp_old`:                  "",
		`json ping: events[].summary.rtt.p99`: "see the CHANGELOG -- really",
		`json ping: events[].summary.rtt.p95`: "",
	} {
		if got := a.accept(id); got != want {
			t.Errorf("%s is accepted for %q, want %q", id, got, want)
		}
	}
	if u := a.unused(); len(u) != 1 || u[0].line != 5 {
		t.Errorf("unused entries: %+v, want that of line 5", u)
	}
	for _, bad := range []string{"metric gotwamp_x", "metric gotwamp_x -- ", "metric gotwamp_x -- REASON", "gotwamp_x -- gone", "* -- all", "metric  -- all"} {
		if _, _, err := parseAccepted(bad, ""); err == nil {
			t.Errorf("%q is taken for an entry", bad)
		}
	}
}
