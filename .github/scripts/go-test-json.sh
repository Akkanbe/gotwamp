#!/usr/bin/env bash
# go-test-json.sh: read the events of `go test -json`.
#
#   go-test-json.sh log                    from standard input to standard
#       output: what `go test` would print without -json, that is the lines of
#       the packages and everything of the tests that failed. Lines that are
#       no events pass as they are. go-test-report.sh reads the result.
#   go-test-json.sh skipped FILE           the tests that did not run, with
#       their reasons, to standard output and to the step summary.
set -euo pipefail

# decode turns a line into its event, and one that is none into an output
# event without a package.
decode='def decode: . as $line | (fromjson? | objects | select(has("Action"))) // {Action: "output", Output: ($line + "\n")};'

case "${1:-}" in
log)
	# $held has the output of each test that still runs: printed when it
	# fails, or its package does before the test ends; dropped otherwise.
	exec jq --unbuffered -nRj "$decode"'
		foreach (inputs | decode) as $e ({held: {}, out: ""};
			.out = ""
			| ($e.Package // "") as $p | ($e.Test // "") as $t
			| if ($e.Action == "output" or $e.Action == "build-output") then
				if $t == "" then .out = ($e.Output | if test("^(PASS|coverage: .*)\n$") then "" else . end)
				elif ($e.Output | test("^=== (RUN|PAUSE|CONT|NAME) ")) then .
				else .held[$p][$t] += [$e.Output] end
			elif $t != "" and $e.Action == "fail" then
				.out = (.held[$p][$t] // [] | join("")) | del(.held[$p][$t])
			elif $t != "" and ($e.Action == "pass" or $e.Action == "skip") then
				del(.held[$p][$t])
			elif $t == "" and $e.Action == "fail" and $p != "" then
				.out = ([.held[$p] // {} | .[] | join("")] | join("")) | del(.held[$p])
			else . end;
			.out)'
	;;
skipped)
	file="${2:?usage: go-test-json.sh skipped FILE}"
	[[ -f "$file" ]] || { echo "no events at $file: the tests did not start"; exit 0; }
	jq -nRr "$decode"'
		reduce (inputs | decode | select(.Test)) as $e ({reason: {}, skip: [], pass: 0, fail: 0};
			($e.Package + " " + $e.Test) as $k
			| if $e.Action == "output" then
				# The reason is the last thing a test logs before it skips.
				if ($e.Output | test("^ *(===|---) ")) then . else .reason[$k] = ($e.Output | gsub("^\\s+|\\s+$"; "")) end
			elif $e.Action == "skip" then
				.skip += [{p: ($e.Package | sub("^github.com/[^/]+/[^/]+/"; "")), t: $e.Test, r: (.reason[$k] // "no reason given")}]
			elif $e.Action == "fail" then .fail += 1
			elif $e.Action == "pass" then .pass += 1
			else . end)
		| "### Tests that did not run", "",
			"\(.pass) tests and subtests passed, \(.fail) failed, \(.skip | length) were skipped.",
			(if .skip == [] then empty else "", "```", (.skip[] | "\(.p) \(.t): \(.r)"), "```" end)' "$file" |
		if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then tee -a "$GITHUB_STEP_SUMMARY"; else cat; fi
	;;
*)
	echo "usage: go-test-json.sh log <EVENTS | go-test-json.sh skipped FILE" >&2
	exit 2
	;;
esac
