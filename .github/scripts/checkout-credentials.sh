#!/usr/bin/env bash
# checkout-credentials.sh [FILE...]: fail when a step that uses
# actions/checkout does not set "persist-credentials: false".
#
# By default the action leaves the token of the workflow in .git/config, where
# every later step of the job can read it: the build, the tests, a tool they
# download. No step here uses git with that token after the checkout: the steps
# that need a token get it in their environment. Without arguments it reads
# the workflows and the composite actions of the repository.
set -euo pipefail

if [[ $# -eq 0 ]]; then
	cd "$(dirname "$0")/../.."
	shopt -s nullglob globstar
	set -- .github/workflows/*.yml .github/workflows/*.yaml .github/actions/**/action.yml .github/actions/**/action.yaml
	[[ $# -gt 0 ]] || { echo "checkout-credentials.sh: no workflows found" >&2; exit 1; }
fi

# A step is a list item and the lines indented deeper than its dash.
awk '
	function close_step() {
		if (checkout && !kept_out) {
			printf "%s:%d: actions/checkout without \"persist-credentials: false\"\n", file, line
			failed = 1
		}
		open = checkout = kept_out = 0
	}
	FNR == 1 { close_step(); file = FILENAME }
	/^[[:space:]]*(#.*)?$/ { next }
	{
		match($0, /^ */)
		indent = RLENGTH
		if (open && indent <= dash) close_step()
		if (!open && $0 ~ /^ *- /) { open = 1; dash = indent }
		if (!open) next
		if ($0 ~ /^ *(- +)?uses: +actions\/checkout@/) { checkout = 1; line = FNR }
		if ($0 ~ /^ +persist-credentials: +false *(#.*)?$/) kept_out = 1
	}
	END { close_step(); exit failed }' "$@"
