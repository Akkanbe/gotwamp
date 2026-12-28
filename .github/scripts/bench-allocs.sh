#!/usr/bin/env bash
# bench-allocs.sh BASE HEAD [TOLERANCE]: fail when a benchmark allocates more
# often per operation in HEAD than in BASE.
#
# BASE and HEAD hold the output of "go test -bench -benchmem", several runs of
# each benchmark. The time of a benchmark depends on the machine and on what
# else runs on it; the number of allocations does not, so it is the figure a
# check can hold. A benchmark rose when every run of HEAD has more allocations
# than every run of BASE, and the median by more than TOLERANCE percent
# (default 1: a table that grows with the load gives a count that moves by a
# few in ten thousand). A benchmark that only one of the files has is listed
# and not compared.
#
# Exit status: 0 nothing rose, 1 a benchmark rose, 2 nothing to compare.
set -euo pipefail

[[ $# -ge 2 && $# -le 3 ]] || { echo "usage: bench-allocs.sh BASE HEAD [TOLERANCE]" >&2; exit 2; }
tolerance="${3:-1}"
[[ "$tolerance" =~ ^[0-9]+(\.[0-9]+)?$ ]] || { echo "bench-allocs.sh: tolerance \"$tolerance\" is not a number" >&2; exit 2; }

# samples FILE: lines "PACKAGE BENCHMARK ALLOCS", the suffix of GOMAXPROCS
# removed from the name.
samples() {
	awk '
		$1 == "pkg:" { pkg = $2; next }
		/^Benchmark/ {
			for (i = 3; i <= NF; i++) {
				if ($i == "allocs/op") {
					name = $1
					sub(/-[0-9]+$/, "", name)
					print (pkg == "" ? "-" : pkg), name, $(i - 1)
				}
			}
		}' "$1"
}

status=0
{ samples "$1" | sed 's/^/base /'; samples "$2" | sed 's/^/head /'; } | LC_ALL=C sort -k2,3 -k1,1 -k4,4n | awk -v tolerance="$tolerance" '
	function flush(   base, head, pct) {
		if (key == "") return
		if (n["base"] == 0) { only_head++; return }
		if (n["head"] == 0) { only_base++; return }
		compared++
		base = median("base"); head = median("head")
		if (min["head"] > max["base"] && head > base * (1 + tolerance / 100)) {
			pct = base > 0 ? sprintf("%+.1f%%", (head - base) / base * 100) : "from none"
			printf "%s %s: %s -> %s allocs/op (%s)\n", pkg, name, base, head, pct
			rose++
		}
	}
	# The values of a side arrive sorted.
	function median(side,   c) {
		c = n[side]
		return c % 2 ? v[side, (c + 1) / 2] : (v[side, c / 2] + v[side, c / 2 + 1]) / 2
	}
	{
		if ($2 " " $3 != key) {
			flush()
			key = $2 " " $3; pkg = $2; name = $3
			n["base"] = n["head"] = 0
		}
		side = $1
		n[side]++
		v[side, n[side]] = $4
		if (n[side] == 1) min[side] = $4
		max[side] = $4
	}
	END {
		flush()
		if (compared == 0) { print "bench-allocs.sh: no benchmark is in both files"; exit 2 }
		printf "allocations per operation: %d benchmarks compared, %d rose", compared, rose
		if (only_head) printf ", %d new", only_head
		if (only_base) printf ", %d gone", only_base
		print ""
		exit rose > 0
	}' || status=$?
exit "$status"
