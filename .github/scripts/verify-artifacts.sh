#!/usr/bin/env bash
# Check the actual release files before signing. Without a tag, check the
# snapshot of the package job. Run on Linux amd64 from the repository root.
set -euo pipefail

version=$(jq -er .version dist/metadata.json)
if [[ $# -gt 0 && $1 != "v$version" ]]; then
	echo "Expected $1, got v$version" >&2
	exit 1
fi

# Checking only the entries in checksums.txt would miss an omitted package.
(
	cd dist
	sha256sum --strict -c checksums.txt
	diff -u <(printf '%s\n' "gotwamp_${version}_linux_"{amd64,arm64}.tar.gz \
		"gotwamp_${version}_"{amd64,arm64}.deb "gotwamp-${version}-1."{x86_64,aarch64}.rpm | sort) \
		<(awk '{print $2}' checksums.txt | sort)
)

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
for arch in amd64 arm64; do
	mkdir "$work/$arch"
	tar -xzf "dist/gotwamp_${version}_linux_${arch}.tar.gz" -C "$work/$arch"
	for file in LICENSE THIRD_PARTY_LICENSES README.md CHANGELOG.md deploy/demo.sh \
		deploy/config/gotwampd.yaml deploy/systemd/gotwampd.service; do
		cmp "$file" "$work/$arch/$file"
	done
	test -x "$work/$arch/deploy/demo.sh"
	case $arch in
		amd64) machine=x86-64 ;;
		arm64) machine=aarch64 ;;
	esac
	for file in gotwamp gotwampd; do
		test -x "$work/$arch/$file"
		file "$work/$arch/$file" | grep -F "$machine"
	done
done

want="v$version (commit $(git rev-parse --short HEAD),"
cd "$work/amd64"
check() {
	local out
	out=$("$@")
	echo "$out"
	if ! grep -qF -- " $want" <<<"$out"; then
		echo "::error::$* does not report \"$want\""
		return 1
	fi
}
check ./gotwampd --version
check ./gotwamp version
./gotwamp selftest
./deploy/demo.sh
