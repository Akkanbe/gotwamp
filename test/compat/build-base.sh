#!/usr/bin/env bash
# build-base.sh DIR [REF]: build gotwampd and gotwamp of the commit REF into
# DIR, for the tests in test/compat. Without REF, or with an empty one, it is
# the commit where this branch left origin/main.
#
# DIR/examples gets its example configurations, and DIR its
# accepted-differences.txt if it has one, for the same tests.
#
# The commit is checked out in a worktree in a temporary directory outside of
# the repository, where the linters do not find it, and the worktree is removed
# at the end. The branch, the index and the files of this tree stay as they are.
set -euo pipefail

if [[ $# -lt 1 || $# -gt 2 || -z "$1" ]]; then
	echo "usage: build-base.sh DIR [REF]" >&2
	exit 2
fi
mkdir -p "$1"
dir="$(cd "$1" && pwd)"
ref="${2:-}"
cd "$(dirname "$0")/../.."
if [[ "$dir" -ef test/compat ]]; then
	echo "build-base.sh: $dir has the accepted-differences.txt of this tree, which that of the base would replace: name another directory" >&2
	exit 2
fi

# DIR can be the parent of the checkout itself, also named gotwamp.
# Refuse a directory in place of an output file before removing anything.
for file in gotwampd gotwamp accepted-differences.txt; do
	if [[ -d "$dir/$file" ]]; then
		echo "build-base.sh: $dir/$file is a directory: name another output directory" >&2
		exit 2
	fi
done
if [[ -L "$dir/examples" || ( -e "$dir/examples/deploy" && ! ( -x "$dir/gotwamp" && -x "$dir/gotwampd" ) ) ]]; then
	echo "build-base.sh: $dir/examples is not from a previous build: name another output directory" >&2
	exit 2
fi

if [[ -z "$ref" ]]; then
	ref="$(git merge-base HEAD origin/main)" || {
		echo "build-base.sh: no common commit with origin/main: fetch it (git fetch origin main), or name the commit to compare with" >&2
		exit 1
	}
fi
commit="$(git rev-parse --verify --quiet "$ref^{commit}")" || {
	echo "build-base.sh: $ref is not a commit of this repository: is its history here (git fetch --unshallow)?" >&2
	exit 1
}

tmp="$(mktemp -d)"
cleanup() {
	git worktree remove --force "$tmp/base" 2>/dev/null || true
	rm -rf "$tmp"
}
trap cleanup EXIT
git worktree add --quiet --detach "$tmp/base" "$commit"

# Leave no old binaries if the build fails. Only examples/deploy belongs
# to this build, not the rest of the examples directory.
rm -f "$dir/gotwampd" "$dir/gotwamp" "$dir/accepted-differences.txt"
rm -rf "$dir/examples/deploy"
mkdir -p "$dir/examples"
version="$(git rev-parse --short "$commit")"
(
	cd "$tmp/base"
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$version -X main.commit=$version" \
		-o "$dir/" ./cmd/gotwampd ./cmd/gotwamp
	git ls-files -z 'deploy/*.yaml' | xargs -0 -r cp --parents -t "$dir/examples"
	if [[ -f test/compat/accepted-differences.txt ]]; then
		cp test/compat/accepted-differences.txt "$dir/"
	fi
)
echo "built $(git log -1 --format='%h %s' "$commit") into $dir"
