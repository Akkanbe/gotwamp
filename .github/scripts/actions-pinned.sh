#!/usr/bin/env bash
# actions-pinned.sh [FILE...]: fail when a workflow uses an action that is not
# pinned by the full SHA of a commit, with its version in a comment:
#
#   uses: OWNER/REPO@0123456789abcdef0123456789abcdef01234567 # v1.2.3
#
# A tag can be moved to other code, which would then run with the token and
# the signing identity of the workflow. Dependabot updates the SHA and the
# comment together (.github/dependabot.yml). Without arguments it reads the
# workflows and the composite actions of the repository. A file of the
# repository itself (uses: ./...) needs no pin.
set -euo pipefail

if [[ $# -eq 0 ]]; then
	cd "$(dirname "$0")/../.."
	shopt -s nullglob globstar
	set -- .github/workflows/*.yml .github/workflows/*.yaml .github/actions/**/action.yml .github/actions/**/action.yaml
	[[ $# -gt 0 ]] || { echo "actions-pinned.sh: no workflows found" >&2; exit 1; }
fi

# Whatever looks like the key "uses" must have the one form above, so that
# another spelling (quotes, a value on the next line) fails instead of passing.
awk '
	/^[[:space:]]*#/ { next }
	!/(^|[[:space:]{,])["\047]?uses["\047]?[[:space:]]*:([[:space:]]|$)/ { next }
	/^[[:space:]]*(-[[:space:]]+)?uses: \.\/[^[:space:]]*[[:space:]]*(#.*)?$/ { next }
	{
		pin = $0
		sub(/^[[:space:]]*(-[[:space:]]+)?uses: [A-Za-z0-9_.-]+(\/[A-Za-z0-9_.-]+)+@/, "", pin)
		if (pin != $0 && match(pin, /^[0-9a-f]+/) && RLENGTH == 40 &&
			substr(pin, 41) ~ /^ +# v[0-9][^[:space:]]*[[:space:]]*$/) next
		line = $0
		sub(/^[[:space:]]+/, "", line)
		printf "%s:%d: not pinned as \"uses: OWNER/REPO@<40-digit commit SHA> # vX.Y.Z\": %s\n", FILENAME, FNR, line
		failed = 1
	}
	END { exit failed }' "$@"
