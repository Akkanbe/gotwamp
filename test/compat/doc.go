// Package compat holds the tests that gotwampd and gotwamp of this tree, the
// head, work together with those of another commit, the base, and that what
// scripts, dashboards and agents read of the base is still there: the
// commands, their JSON output, the metrics, the configuration files and the
// tools of gotwamp mcp. README.md says what each case protects.
//
// The tests are behind the "compat" build tag and need the binaries of the
// base. They use loopback only, and no privileges:
//
//	test/compat/build-base.sh DIR [REF]
//	go test -tags compat -count=1 -v ./test/compat/ -args -compat.base=DIR
//
// A difference that is intended has a line in accepted-differences.txt.
package compat
