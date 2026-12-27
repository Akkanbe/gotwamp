//go:build linux

package component

import (
	"flag"
	"os"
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

// skipWithoutIPv6 skips a test on a host that lacks the IPv6 it needs, as err
// says. Like -component.strict, GOTWAMP_REQUIRE_IPV6 makes it fail instead;
// the variable reaches the tests that go test ./... runs, while sudo drops it.
//
//declscope:shared // the tests with IPv6 cases go through it
func skipWithoutIPv6(t *testing.T, err error) {
	t.Helper()
	if os.Getenv("GOTWAMP_REQUIRE_IPV6") != "" {
		t.Fatalf("GOTWAMP_REQUIRE_IPV6 is set, but this host lacks the IPv6 the test needs: %v", err)
	}
	skipUnmet(t, "this host lacks the IPv6 the test needs: %v", err)
}
