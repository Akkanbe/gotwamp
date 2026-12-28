#!/usr/bin/env bash
# release-notes.sh TAG [CHANGELOG]: print the section of CHANGELOG.md for the
# release TAG, which release.yml publishes as its notes.
#
# A release needs the section of its version, "## [0.9.0] - DATE". A release
# candidate (v0.9.0-rc.1) takes that section if it is there, else "Unreleased".
set -euo pipefail

tag="${1:?usage: release-notes.sh TAG [CHANGELOG]}"
file="${2:-$(dirname "$0")/../../CHANGELOG.md}"

# section NAME: the lines below "## [NAME]" up to the next version.
section() {
	awk -v head="## [$1]" '
		/^## / || /^\[[^]]*\]: / { on = 0 }
		on { print }
		index($0, head) == 1 { on = 1 }' "$file" | sed -e '/./,$!d'
}

version="${tag#v}"
notes="$(section "${version%%-*}")"
if [[ -z "$notes" && "$version" == *-* ]]; then
	notes="$(section Unreleased)"
fi
if [[ -z "$notes" ]]; then
	echo "::error::CHANGELOG.md has no section [${version%%-*}]: move the entries of Unreleased there (docs/ops/release.md)" >&2
	exit 1
fi
printf '%s\n' "$notes"
