#!/usr/bin/env bash
# coverage.sh PROFILE: print the statement coverage of a -coverprofile and
# fail when it is below what docs/PLAN.md §9 asks for: 90% in every package of
# internal/twamp and in internal/stats, 70% overall. make cover and make
# cover-json run it.
#
# The total also counts the generated code and the packages that only tests
# use, which have no tests of their own.
set -euo pipefail

profile="${1:?usage: coverage.sh PROFILE}"

# A line of the profile: FILE:RANGE STATEMENTS COUNT.
awk '
	function report(name, limit,    percent) {
		percent = 100 * covered[name] / statements[name]
		printf "coverage of %s: %.1f%% of statements (at least %d%%)\n", name, percent, limit
		# go-test-report.sh annotates lines that start with FAIL.
		if (percent < limit) { printf "FAIL\tcoverage of %s is below %d%%\n", name, limit; failed = 1 }
	}
	/^mode: / { next }
	{
		package = $1
		sub(/\/[^\/]*:.*$/, "", package)
		statements["all packages"] += $2
		if ($3 > 0) covered["all packages"] += $2
		if (package !~ /\/internal\/(twamp\/.+|stats)$/) next
		if (!(package in statements)) strict[++n] = package
		statements[package] += $2
		if ($3 > 0) covered[package] += $2
	}
	END {
		# A pattern that no longer matches must not pass for full coverage.
		if (n == 0) { print "FAIL\tno package of internal/twamp or internal/stats in the profile"; exit 1 }
		for (i = 1; i <= n; i++) report(strict[i], 90)
		report("all packages", 70)
		exit failed
	}' "$profile"
