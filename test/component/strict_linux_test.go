//go:build linux

package component

import (
	"flag"
	"testing"
)

var strict = flag.Bool("component.strict", false, "fail, instead of skipping, a test whose privilege or tool is missing (CI)")

// skipUnmet skips a test that cannot run on this machine, for want of a
// privilege, a tool or an address family. With -component.strict it fails
// the test instead: go test reports a package whose tests were all skipped
// as ok, so CI would never notice that nothing ran.
//
//declscope:shared // every precondition of the component tests goes through it
func skipUnmet(t *testing.T, format string, args ...any) {
	t.Helper()
	if *strict {
		t.Fatalf("precondition not met (-component.strict): "+format, args...)
	}
	t.Skipf(format, args...)
}
