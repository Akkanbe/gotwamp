#!/usr/bin/env bash
# ci-passed.sh SHA: fail unless CI (.github/workflows/ci.yml) has passed on
# the commit SHA of this repository. release.yml asks before it builds.
#
# The latest run of the commit that has ended decides, so a nightly run that
# failed later counts too, until it is rerun. Runs of pull requests do not
# count: they test the merge with the base, not the commit.
#
# Needs gh with GH_TOKEN (permission "actions: read"), GITHUB_REPOSITORY, jq.
set -euo pipefail

sha="${1:?usage: ci-passed.sh SHA}"

fail() {
	echo "::error title=CI has not passed::$1"
	exit 1
}

runs="$(gh api "repos/${GITHUB_REPOSITORY:?}/actions/workflows/ci.yml/runs?head_sha=${sha}&per_page=100")" ||
	fail "cannot read the CI runs of $sha from the GitHub API"

# A line for each run that counts, the latest first: STATUS CONCLUSION URL.
runs="$(jq -r --arg sha "$sha" '
	[.workflow_runs[] | select(.head_sha == $sha and (.event | IN("push", "schedule", "workflow_dispatch")))]
	| sort_by(.run_started_at) | reverse[]
	| "\(.status) \(.conclusion // "none") \(.html_url)"' <<<"$runs")" ||
	fail "cannot understand the answer of the GitHub API about the CI runs of $sha"

if [[ -z "$runs" ]]; then
	fail "CI has not passed on $sha: it never ran there. Push the commit to main, wait for CI, then tag"
fi
read -r _ conclusion url < <(grep '^completed ' <<<"$runs" || head -n 1 <<<"$runs")
case "$conclusion" in
success) echo "CI passed on $sha: $url" ;;
none) fail "CI has not passed on $sha: it is still running ($url). Wait until it has passed, then rerun this workflow" ;;
*) fail "CI has not passed on $sha: its latest run ended with \"$conclusion\" ($url). Rerun CI if the failure was transient, and then this workflow; otherwise push a fix to main, wait for CI, then tag" ;;
esac
