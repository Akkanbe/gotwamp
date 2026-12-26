#!/usr/bin/env bash
# fuzz.sh: find and run the fuzz targets of the module, for `make fuzz` and
# the nightly workflow (.github/workflows/fuzz.yml).
#
#   fuzz.sh list                   one line per target: DIRECTORY TARGET
#   fuzz.sh matrix                 the same as a JSON array, for a job matrix
#   fuzz.sh run DIR TARGET TIME    fuzz one target for TIME (-fuzztime)
#   fuzz.sh all TIME               fuzz every target in turn
#
# The targets come from `go test -list`, so they are the ones the build
# really has on this platform. A run appends a line to the job summary.
set -euo pipefail

GO="${GO:-go}"

list() {
	local module out
	module="$("$GO" list -m)"
	# Fail when a package does not build, instead of missing its targets.
	out="$("$GO" test -list '^Fuzz' ./...)" || { echo "$out" >&2; return 1; }
	# The names of a package's targets come before its "ok <package>" line.
	awk -v module="$module/" '
		/^Fuzz/ { names[++n] = $1 }
		$1 == "ok" {
			dir = $2
			if (index(dir, module) == 1) dir = substr(dir, length(module) + 1)
			for (i = 1; i <= n; i++) print dir, names[i]
			n = 0
		}' <<<"$out"
}

matrix() {
	local targets
	targets="$(list)"
	[[ -n "$targets" ]] || { echo "no fuzz targets found" >&2; return 1; }
	awk 'BEGIN { printf "[" }
		{ printf "%s{\"dir\":\"%s\",\"target\":\"%s\"}", (NR > 1 ? "," : ""), $1, $2 }
		END { print "]" }' <<<"$targets"
}

run() {
	local dir="$1" target="$2" time="$3" log rc=0 execs result=pass
	log="$(mktemp)"
	"$GO" test -run '^$' -fuzz "^${target}\$" -fuzztime "$time" "./$dir" 2>&1 | tee "$log" || rc=$?
	# "fuzz: elapsed: 10m0s, execs: 123456 (205/sec), new interesting: ..."
	execs="$(sed -n 's/^fuzz: elapsed: .*execs: \([0-9]*\) .*/\1/p' "$log" | tail -n 1)"
	rm -f "$log"
	if [[ $rc -ne 0 ]]; then
		result="FAIL"
	elif [[ "${execs:-0}" -eq 0 ]]; then
		# go test passes when -fuzz matches nothing.
		result="FAIL (nothing was fuzzed)"
		rc=1
	fi
	echo "fuzz result: $dir $target: ${execs:-0} executions in $time: $result"
	if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then
		echo "- \`$dir\` \`$target\`: ${execs:-0} executions in $time: **$result**" >>"$GITHUB_STEP_SUMMARY"
	fi
	return "$rc"
}

all() {
	local time="$1" targets dir target rc=0
	targets="$(list)"
	[[ -n "$targets" ]] || { echo "no fuzz targets found" >&2; return 1; }
	while read -r dir target; do
		run "$dir" "$target" "$time" </dev/null || rc=1
	done <<<"$targets"
	return "$rc"
}

case "${1:-}" in
list | matrix) "$1" ;;
run) run "${2:?directory}" "${3:?target}" "${4:?fuzztime}" ;;
all) all "${2:?fuzztime}" ;;
*)
	echo "usage: fuzz.sh list | matrix | run DIR TARGET TIME | all TIME" >&2
	exit 2
	;;
esac
