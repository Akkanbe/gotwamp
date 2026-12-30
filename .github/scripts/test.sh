#!/usr/bin/env bash
# test.sh: test the scripts that guard CI and the release (make test-scripts):
# actions-pinned.sh, apt-install.sh, bench-allocs.sh, bench-compare.sh,
# checkout-credentials.sh, ci-passed.sh, race-detector.sh and release-notes.sh. Commands in a directory at
# the front of PATH stand in for gh, git, go, benchstat and sudo.
set -euo pipefail

cd "$(dirname "$0")/../.."
scripts="$PWD/.github/scripts"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
failed=0

# expect NAME STATUS TEXT COMMAND...: the command must end with STATUS and
# print TEXT.
expect() {
	local name="$1" status="$2" text="$3" out rc=0
	shift 3
	out="$("$@" 2>&1)" || rc=$?
	if [[ $rc -eq $status && "$out" == *"$text"* ]]; then
		echo "ok    $name"
	else
		echo "FAIL  $name: status $rc, want $status and \"$text\" in:"
		echo "$out"
		failed=1
	fi
}

# stub NAME: a command NAME with the body on standard input.
mkdir "$tmp/bin"
stub() {
	{ echo '#!/usr/bin/env bash'; cat; } >"$tmp/bin/$1"
	chmod +x "$tmp/bin/$1"
}

### actions-pinned.sh

sha=0123456789abcdef0123456789abcdef01234567
pinned() { # NAME STATUS LINE: a workflow with LINE
	printf 'jobs:\n  a:\n    steps:\n%s\n' "$3" >"$tmp/workflow.yml"
	local text=""
	if [[ $2 -ne 0 ]]; then text="workflow.yml:4: not pinned"; fi
	expect "actions-pinned: $1" "$2" "$text" "$scripts/actions-pinned.sh" "$tmp/workflow.yml"
}
pinned "commit and version" 0 "      - uses: actions/checkout@$sha # v7.0.1"
pinned "action in a directory, under a name" 0 "        uses: a/b/c/d@$sha # v1"
pinned "of the repository" 0 "      - uses: ./.github/actions/build"
pinned "in a comment" 0 "      # uses: actions/checkout@v7"
pinned "tag" 1 "      - uses: actions/checkout@v7"
pinned "tag, commit in the comment" 1 "      - uses: actions/checkout@v7 # $sha"
pinned "short commit" 1 "      - uses: actions/checkout@${sha:0:12} # v7.0.1"
pinned "more digits than a commit has" 1 "      - uses: actions/checkout@${sha}0 # v7.0.1"
pinned "branch that begins like a commit" 1 "      - uses: actions/checkout@$sha-main # v7.0.1"
pinned "no version" 1 "      - uses: actions/checkout@$sha"
pinned "no ref" 1 "      - uses: actions/checkout"
pinned "quoted" 1 "      - uses: \"actions/checkout@v7\""
pinned "flow mapping" 1 "      - {name: x, uses: actions/checkout@v7}"
pinned "value on the next line" 1 "      - uses:"
pinned "container" 1 "      - uses: docker://alpine:3"

### checkout-credentials.sh

credentials() { # NAME STATUS STEPS [LINE]: a workflow with the steps, the first on line 8
	printf 'on:\n  push:\n    tags:\n      - v*\njobs:\n  a:\n    steps:\n%b\n' "$3" >"$tmp/workflow.yml"
	local text=""
	if [[ $2 -ne 0 ]]; then text="workflow.yml:${4:-8}: actions/checkout without"; fi
	expect "checkout-credentials: $1" "$2" "$text" "$scripts/checkout-credentials.sh" "$tmp/workflow.yml"
}
checkout="      - uses: actions/checkout@$sha # v7.0.1"
credentials "not kept" 0 "$checkout\n        with:\n          persist-credentials: false"
credentials "not kept, with other settings" 0 "$checkout\n        with:\n          fetch-depth: 0 # all\n          persist-credentials: false # no token"
credentials "under a name" 0 "      - name: Code\n        uses: actions/checkout@$sha # v7.0.1\n        with:\n          persist-credentials: false"
credentials "another action" 0 "      - uses: actions/setup-go@$sha # v7.1.0"
credentials "kept by default" 1 "$checkout"
credentials "kept by default, last step of a job" 1 "$checkout\n  b:\n    steps:\n      - run: true\n        with:\n          persist-credentials: false"
credentials "kept" 1 "$checkout\n        with:\n          persist-credentials: true"
credentials "set in the next step" 1 "$checkout\n      - uses: actions/setup-go@$sha # v7.1.0\n        with:\n          persist-credentials: false"
credentials "in a comment" 1 "$checkout\n        with:\n          # persist-credentials: false\n          fetch-depth: 0"
credentials "in other letters" 1 "      - uses: Actions/Checkout@$sha # v7.0.1"
credentials "in other letters, not kept" 0 "      - uses: Actions/Checkout@$sha # v7.0.1\n        with:\n          persist-credentials: false"
credentials "in quotes" 1 "      - uses: \"actions/checkout@$sha\" # v7.0.1"
credentials "after a dash on its own line" 1 "      -\n        uses: actions/checkout@$sha # v7.0.1" 9
credentials "after a dash on its own line, not kept" 0 "      -\n        uses: actions/checkout@$sha # v7.0.1\n        with:\n          persist-credentials: false"
credentials "set in the environment" 1 "$checkout\n        env:\n          persist-credentials: false"
credentials "set beside with" 1 "$checkout\n        with:\n          fetch-depth: 0\n        persist-credentials: false"
credentials "with on the line of the dash" 0 "      - with:\n          persist-credentials: false\n        uses: actions/checkout@$sha # v7.0.1"

### ci-passed.sh

export GITHUB_REPOSITORY=o/r
other=ffffffffffffffffffffffffffffffffffffffff
stub gh <<'EOS'
want="api repos/o/r/actions/workflows/ci.yml/runs?head_sha=0123456789abcdef0123456789abcdef01234567&per_page=100"
[[ "$*" == "$want" ]] || { echo "gh $*, want $want" >&2; exit 1; }
[[ "$ANSWER" != error ]] || { echo "gh: HTTP 403" >&2; exit 1; }
printf '%s' "$ANSWER"
EOS
run() { # EVENT STATUS CONCLUSION HOUR [SHA]: a workflow run as the API has it
	local conclusion="\"$3\""
	if [[ $3 == null ]]; then conclusion=null; fi
	printf '{"event":"%s","status":"%s","conclusion":%s,"head_sha":"%s","run_started_at":"2026-12-27T%s:00:00Z","html_url":"https://example.org/%s"}' \
		"$1" "$2" "$conclusion" "${5:-$sha}" "$4" "$4"
}
passed() { # NAME STATUS TEXT RUN...: the answer has the runs RUN
	local name="$1" status="$2" text="$3" IFS=,
	shift 3
	expect "ci-passed: $name" "$status" "$text" \
		env PATH="$tmp/bin:$PATH" ANSWER="{\"total_count\":$#,\"workflow_runs\":[$*]}" "$scripts/ci-passed.sh" "$sha"
}
passed "push passed" 0 "CI passed on $sha" "$(run push completed success 10)"
passed "never ran" 1 "Push the commit to main, wait for CI, then tag"
passed "failed" 1 'ended with "failure"' "$(run push completed failure 10)"
passed "cancelled" 1 'ended with "cancelled"' "$(run push completed cancelled 10)"
passed "still running" 1 "still running" "$(run push in_progress null 10)"
passed "the night failed later" 1 'ended with "failure" (https://example.org/18)' "$(run push completed success 10)" "$(run schedule completed failure 18)"
passed "passed after a failure" 0 "https://example.org/18" "$(run workflow_dispatch completed success 18)" "$(run push completed failure 10)"
passed "passed, and runs again" 0 "https://example.org/10" "$(run schedule in_progress null 18)" "$(run push completed success 10)"
passed "a pull request only" 1 "it never ran there" "$(run pull_request completed success 10)"
passed "another commit" 1 "it never ran there" "$(run push completed success 10 "$other")"
for answer in error "" '{"message":"Not Found"}' "<html>"; do
	expect "ci-passed: the API answers \"$answer\"" 1 "::error" env PATH="$tmp/bin:$PATH" ANSWER="$answer" "$scripts/ci-passed.sh" "$sha"
done

### race-detector.sh

stub sudo <<<'exit 0'
stub go <<'EOS'
case "$*" in
"env GOOS") echo "${PLATFORM%/*}" ;;
"env GOARCH") echo "${PLATFORM#*/}" ;;
"test -race "*) echo "$SAYS"; [[ "$SAYS" == ok* ]] ;;
*) exit 2 ;;
esac
EOS
broken="FATAL: ThreadSanitizer: unexpected memory mapping"
race() { # NAME STATUS TEXT RACE VARIABLE...: whether RACE= is set for the next steps
	local name="$1" status="$2" text="$3" fallback="$4" set=no
	shift 4
	: >"$tmp/env"
	expect "race-detector: $name" "$status" "$text" \
		env -u CI -u GITHUB_ACTIONS PATH="$tmp/bin:$PATH" GITHUB_ENV="$tmp/env" "$@" "$scripts/race-detector.sh"
	if [[ "$(cat "$tmp/env")" == RACE= ]]; then set=yes; fi
	if [[ $set != "$fallback" ]]; then
		echo "FAIL  race-detector: $name: RACE= set: $set, want $fallback"
		failed=1
	fi
}
race "works in CI" 0 "" no CI=true PLATFORM=linux/amd64 SAYS="ok ntptime"
race "broken in CI" 1 "::error" no CI=true PLATFORM=linux/amd64 SAYS="$broken"
race "broken in GitHub Actions on arm64" 1 "::error" no GITHUB_ACTIONS=true PLATFORM=linux/arm64 SAYS="$broken"
race "broken elsewhere" 0 "::warning" yes PLATFORM=linux/amd64 SAYS="$broken"
race "broken elsewhere, no GITHUB_ENV" 0 "::warning" no GITHUB_ENV= PLATFORM=linux/amd64 SAYS="$broken"
race "unsupported platform" 0 "::warning" yes PLATFORM=linux/386 SAYS="-race is not supported on linux/386"
race "unsupported platform in CI" 0 "::warning" yes CI=true PLATFORM=linux/386 SAYS="-race is not supported on linux/386"
race "does not build" 1 "requires cgo" no PLATFORM=linux/amd64 SAYS="go: -race requires cgo"

### bench-allocs.sh

# runs FILE PACKAGE NAME ALLOCS...: add a run of the benchmark NAME for each ALLOCS.
runs() {
	local file="$1" pkg="$2" name="$3" allocs
	shift 3
	echo "pkg: $pkg" >>"$file"
	for allocs in "$@"; do
		echo "Benchmark$name-4   	    1000	      1234 ns/op	     512 B/op	      $allocs allocs/op" >>"$file"
	done
}
allocs() { # NAME STATUS TEXT [TOLERANCE]: compare $tmp/base.txt and $tmp/head.txt, then empty them
	expect "bench-allocs: $1" "$2" "$3" "$scripts/bench-allocs.sh" "$tmp/base.txt" "$tmp/head.txt" ${4:+"$4"}
	: >"$tmp/base.txt"
	: >"$tmp/head.txt"
}
: >"$tmp/base.txt"
: >"$tmp/head.txt"
runs "$tmp/base.txt" example/a Encode 3 3 3
runs "$tmp/head.txt" example/a Encode 3 3 3
allocs "the same" 0 "1 benchmarks compared, 0 rose"
runs "$tmp/base.txt" example/a Encode 3 3 3
runs "$tmp/head.txt" example/a Encode 4 4 4
allocs "one more" 1 "example/a BenchmarkEncode: 3 -> 4 allocs/op (+33.3%)"
runs "$tmp/base.txt" example/a Encode 0 0
runs "$tmp/head.txt" example/a Encode 1 1
allocs "the first allocation" 1 "0 -> 1 allocs/op (from none)"
runs "$tmp/base.txt" example/a Encode 4 4 4
runs "$tmp/head.txt" example/a Encode 3 3 3
allocs "fewer" 0 "0 rose"
runs "$tmp/base.txt" example/a Scrape 10000 10004 10002
runs "$tmp/head.txt" example/a Scrape 10050 10051 10049
allocs "more within the tolerance" 0 "0 rose"
runs "$tmp/base.txt" example/a Scrape 10000 10004 10002
runs "$tmp/head.txt" example/a Scrape 10050 10051 10049
allocs "more, tolerance 0.1" 1 "10002 -> 10050 allocs/op (+0.5%)" 0.1
runs "$tmp/base.txt" example/a Scrape 100 130 100
runs "$tmp/head.txt" example/a Scrape 120 125 140
allocs "more, but the runs overlap" 0 "0 rose"
runs "$tmp/base.txt" example/a Encode 3 3
runs "$tmp/base.txt" example/b Encode 7 7
runs "$tmp/head.txt" example/a Encode 3 3
runs "$tmp/head.txt" example/b Encode 9 9
allocs "the same name in two packages" 1 "example/b BenchmarkEncode: 7 -> 9"
runs "$tmp/base.txt" example/a Encode 3 3
runs "$tmp/base.txt" example/a Old 1 1
runs "$tmp/head.txt" example/a Encode 3 3
runs "$tmp/head.txt" example/a New 50 50
allocs "a new one and a removed one" 0 "1 benchmarks compared, 0 rose, 1 new, 1 gone"
runs "$tmp/base.txt" example/a Old 1 1
runs "$tmp/head.txt" example/a New 50 50
allocs "nothing in both" 2 "no benchmark is in both files"
echo "BenchmarkEncode-4   1000   1234 ns/op" >"$tmp/base.txt"
echo "BenchmarkEncode-4   1000   1234 ns/op" >"$tmp/head.txt"
allocs "without -benchmem" 2 "no benchmark is in both files"
runs "$tmp/base.txt" example/a Encode 3 3
runs "$tmp/head.txt" example/a Encode 3 3
allocs "tolerance that is no number" 2 "is not a number" 1%
{ echo "pkg: example/a"; echo "BenchmarkEncode/size=64-16   1000   1234 ns/op   3 allocs/op"; } >"$tmp/base.txt"
{ echo "pkg: example/a"; echo "BenchmarkEncode/size=64-4   1000   1234 ns/op   5 allocs/op"; } >"$tmp/head.txt"
allocs "another number of CPUs" 1 "BenchmarkEncode/size=64: 3 -> 5"

### test/compat/build-base.sh

# Fail before checkout even with an invalid ref. Never treat a directory
# named gotwamp (possibly the checkout) as an old binary.
mkdir -p "$tmp/dest/gotwamp" "$tmp/other/examples/deploy"
expect "build-base: checkout" 2 "gotwamp is a directory" test/compat/build-base.sh "$tmp/dest" bad-ref
expect "build-base: unrelated examples" 2 "not from a previous build" test/compat/build-base.sh "$tmp/other" bad-ref

### bench-compare.sh

# Run two rounds with a fake package. The first head run prints a result
# before failing. Including it would hide the second run's increase.
stub git <<'EOS'
case "$1 $2" in
"rev-parse "*) echo abc123 ;;
"worktree add") mkdir -p "$5/internal/stats" ;;
"worktree remove") ;;
*) exit 2 ;;
esac
EOS
stub go <<'EOS'
cat >"$4" <<'RUN'
#!/usr/bin/env bash
echo "pkg: example/a"
if [[ $0 == */base/* ]]; then
	[[ $FAIL_BASE != yes ]] || exit 1
	echo "BenchmarkEncode 1000 1 allocs/op"
elif [[ ! -e "$BENCH_OUT/first" ]]; then
	touch "$BENCH_OUT/first"
	echo "BenchmarkEncode 1000 0 allocs/op"
	exit 1
else
	echo "BenchmarkEncode 1000 2 allocs/op"
fi
RUN
chmod +x "$4"
EOS
stub benchstat <<'EOS'
exit "${STAT_STATUS:-0}"
EOS
compare() {
	env PATH="$tmp/bin:$PATH" GO=go BENCH_PACKAGES=./internal/stats BENCH_ROUNDS=2 \
		BENCH_OUT="$tmp/results" STAT_STATUS="$1" FAIL_BASE="${2:-no}" "$scripts/bench-compare.sh" HEAD
}
expect "bench-compare: ignore failed runs" 1 "1 -> 2 allocs/op" compare 0
expect "bench-compare: benchstat failure is not an allocation increase" 2 "benchstat failed" compare 1
expect "bench-compare: all base runs failed" 2 "failed in every round (base)" compare 0 yes

### release-notes.sh

printf '%s\n' '# Changelog' '## [Unreleased]' '- new' '## [0.9.0] - 2026-12-31' '- first' '### Fixed' '- bug' \
	'## [0.8.0] - 2026-01-01' '- old' >"$tmp/CHANGELOG.md"
notes() { "$scripts/release-notes.sh" "$1" "$tmp/CHANGELOG.md" | tr '\n' '|'; }
expect "release-notes: the section of the version alone" 0 "- first|### Fixed|- bug|" notes v0.9.0
expect "release-notes: a candidate takes the section of its version" 0 "- first|" notes v0.9.0-rc.1
expect "release-notes: a candidate before the entries have moved" 0 "- new|" notes v0.10.0-rc.1
expect "release-notes: a release without a section" 1 "no section [0.10.0]" notes v0.10.0

### apt-install.sh

# The first mirror is slow: with it in the list, a download takes longer than the
# limit, or fails at once with FAIL=yes.
stub sudo <<'EOS'
exec env "$@"
EOS
stub apt-get <<'EOS'
echo "apt-get $*"
case "$*" in
*--download-only*)
	if [[ "${FAIL:-}" == always ]]; then exit 100; fi
	if grep -q azure "$APT_MIRRORS"; then
		if [[ "${FAIL:-}" == yes ]]; then exit 100; fi
		exec sleep 30
	fi
	;;
esac
EOS
apt_install() { # FAIL MIRROR...
	printf '%s\n' "${@:2}" >"$tmp/mirrors"
	env PATH="$tmp/bin:$PATH" APT_MIRRORS="$tmp/mirrors" APT_LIMIT=1 FAIL="$1" "$scripts/apt-install.sh" tshark
}
azure="http://azure.archive.ubuntu.com/ubuntu/	priority:1" archive="http://archive.ubuntu.com/ubuntu/	priority:2"
installed="apt-get install -y --no-install-recommends tshark"
expect "apt-install: the first attempt" 0 "$installed" apt_install no "$archive"
expect "apt-install: a slow mirror is left" 0 "$installed" apt_install no "$azure" "$archive"
expect "apt-install: a mirror that fails is left" 0 "$installed" apt_install yes "$azure" "$archive"
expect "apt-install: the only mirror stays in the list" 1 "cannot download: tshark" apt_install yes "$azure"
expect "apt-install: the only mirror, afterwards" 0 "azure" cat "$tmp/mirrors"
expect "apt-install: a package that no mirror has" 1 "attempt 3" apt_install always "$archive"

exit "$failed"
