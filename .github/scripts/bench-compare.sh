#!/usr/bin/env bash
# bench-compare.sh [BASE]: run the benchmarks of this tree and of the commit
# BASE in turns, on this machine, and compare them (make bench-compare).
#
# BASE is a commit, a branch or a tag; without it, the commit where this
# branch left origin/main. Its tree is checked out into a temporary directory
# outside the repository and removed at the end.
#
#   BENCH_OUT       the directory for the results (default: bench/ in the
#                   repository); its base.txt, head.txt and benchstat.txt
#                   are replaced, nothing else in it is touched
#   BENCH_ROUNDS    how often each side runs (default 5)
#   BENCH_TIME      -benchtime of a run (default 0.2s)
#   BENCH_PACKAGES  the packages (default: every package with a benchmark)
#   BENCH_RUN       -bench of a run (default: every benchmark)
#
# The runs alternate, base, head, base, head, so that a change of the load on
# the machine reaches both sides. BENCH_OUT has base.txt and head.txt, the
# output of the runs, and benchstat.txt, their comparison, when benchstat is on
# the PATH (make tools-bench installs it).
#
# A benchmark that fails in some rounds only, such as one that checks that
# nothing was dropped on a machine that is busy, is reported and compared by
# the rounds that passed.
#
# Exit status: that of bench-allocs.sh for the two files (1: a benchmark
# allocates more often), or 2 when the comparison cannot be made.
set -Eeuo pipefail

# Only bench-allocs.sh may return 1. CI permits that result with a label.
trap 'exit 2' ERR

here="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "$here/../.." && pwd)"
cd "$root"

go="${GO:-go}"
rounds="${BENCH_ROUNDS:-5}"
benchtime="${BENCH_TIME:-0.2s}"
pattern="${BENCH_RUN:-.}"
out="${BENCH_OUT:-$root/bench}"

if [[ $# -gt 0 ]]; then
	base="$(git rev-parse --verify --quiet "$1^{commit}")" || { echo "bench-compare.sh: no commit \"$1\"" >&2; exit 2; }
else
	base="$(git merge-base HEAD origin/main)" || { echo "bench-compare.sh: no origin/main to compare with; name a commit" >&2; exit 2; }
fi

tmp="$(mktemp -d)"
cleanup() {
	git worktree remove --force "$tmp/base" 2>/dev/null || true
	rm -rf "$tmp"
}
trap cleanup EXIT
git worktree add --quiet --detach "$tmp/base" "$base"

if [[ -n "${BENCH_PACKAGES:-}" ]]; then
	read -r -a packages <<<"$BENCH_PACKAGES"
else
	mapfile -t packages < <(grep -rl --include='*_test.go' '^func Benchmark' cmd internal test | xargs -n1 dirname | sort -u | sed 's|^|./|')
fi
[[ ${#packages[@]} -gt 0 ]] || { echo "bench-compare.sh: no package has a benchmark" >&2; exit 2; }

mkdir -p "$out" "$tmp/bin/base" "$tmp/bin/head"
out="$(cd "$out" && pwd)"
rm -f "$out/base.txt" "$out/head.txt" "$out/benchstat.txt"

# build SIDE TREE: the test binaries of the packages. A package that the base
# does not have, or whose tests do not build there, has no base.
build() {
	local side="$1" tree="$2" pkg name
	for pkg in "${packages[@]}"; do
		name="${pkg#./}"
		name="${name//\//_}"
		if [[ -d "$tree/$pkg" ]] && (cd "$tree" && "$go" test -c -o "$tmp/bin/$side/$name.test" "$pkg") 2>"$tmp/build.log"; then
			continue
		fi
		if [[ $side == head ]]; then
			cat "$tmp/build.log" >&2
			echo "bench-compare.sh: the tests of $pkg do not build" >&2
			exit 2
		fi
		echo "bench-compare.sh: $pkg has no benchmarks at the base"
	done
}
build base "$tmp/base"
build head "$root"

# bench SIDE TREE: one run of every package, in the directory of the package,
# as go test runs it.
declare -A failures=()
bench() {
	local side="$1" tree="$2" pkg name rc
	for pkg in "${packages[@]}"; do
		name="${pkg#./}"
		name="${name//\//_}"
		[[ -x "$tmp/bin/$side/$name.test" ]] || continue
		rc=0
		(cd "$tree/$pkg" && "$tmp/bin/$side/$name.test" -test.run '^$' -test.bench "$pattern" -test.benchmem \
			-test.benchtime "$benchtime" -test.timeout 30m) >"$tmp/run.txt" 2>&1 || rc=$?
		if [[ $rc -eq 0 ]]; then
			sed -E '/^(PASS|ok)\b/d' "$tmp/run.txt" >>"$out/$side.txt"
		else
			grep -E -A 20 '^(--- FAIL|panic:)' "$tmp/run.txt" >&2 || tail -n 20 "$tmp/run.txt" >&2
			echo "bench-compare.sh: the benchmarks of $pkg failed ($side)" >&2
			failures[$side $pkg]=$((${failures[$side $pkg]:-0} + 1))
		fi
	done
}
echo "bench-compare.sh: base $(git rev-parse --short "$base"), $rounds rounds of ${#packages[@]} packages, -benchtime $benchtime"
for ((round = 1; round <= rounds; round++)); do
	bench base "$tmp/base"
	bench head "$root"
	echo "bench-compare.sh: round $round of $rounds done"
done

for pkg in "${packages[@]}"; do
	for side in base head; do
		if [[ ${failures[$side $pkg]:-0} -eq $rounds ]]; then
			echo "bench-compare.sh: the benchmarks of $pkg failed in every round ($side)" >&2
			exit 2
		fi
	done
done

if command -v benchstat >/dev/null; then
	if ! benchstat "base=$out/base.txt" "head=$out/head.txt" >"$out/benchstat.txt"; then
		echo "bench-compare.sh: benchstat failed" >&2
		exit 2
	fi
	cat "$out/benchstat.txt"
else
	echo "bench-compare.sh: benchstat not found (make tools-bench); the runs are in $out"
fi
trap - ERR
"$here/bench-allocs.sh" "$out/base.txt" "$out/head.txt"
