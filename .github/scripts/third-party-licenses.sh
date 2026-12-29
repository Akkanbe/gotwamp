#!/usr/bin/env bash
# third-party-licenses.sh: print the licenses and notices of what the released
# binaries contain beside gotwamp: the Go library and every linked module.
# "make licenses" writes them to THIRD_PARTY_LICENSES, which the packages, the
# archives and the image carry; "make lint-licenses" checks that file.
#
# The versions of the modules are left out, so that an update of a module
# changes the file only when its license or notice has changed.
set -euo pipefail

cd "$(dirname "$0")/../.."
go="${GO:-go}"

entry() { # NAME DIRECTORY FILE...: the files are below the directory
	local name="$1" top="$2" file
	shift 2
	printf '\n%s\n%s\n%s\n' "$line" "$name" "$line"
	for file in "$@"; do
		printf '\n--- %s\n\n' "${file#"$top/"}"
		tr -d '\r' <"$file" | sed -e 's/[[:space:]]*$//'
	done
}
line="$(printf '=%.0s' {1..80})"

cat <<'TEXT'
The binaries gotwampd and gotwamp contain the Go library and the modules below.
Their licenses and notices follow. gotwamp itself is under the Apache License,
Version 2.0 (the file LICENSE). The source of a module is at the address that
https://pkg.go.dev/MODULE names; go.mod has its version.

This file is generated: make licenses.
TEXT

# Beside a toolchain that the go command downloaded, or in that of a
# distribution, which may keep the license elsewhere.
root="$("$go" env GOROOT)"
[[ -f "$root/LICENSE" ]] || {
	echo "third-party-licenses.sh: $root has no LICENSE" >&2
	exit 1
}
golicense=("$root/LICENSE")
[[ ! -f "$root/PATENTS" ]] || golicense+=("$root/PATENTS")
entry "Go (https://go.dev)" "$root" "${golicense[@]}"

# MODULE, its directory and that of a package, for both architectures.
packages="$(for arch in amd64 arm64; do
	CGO_ENABLED=0 GOOS=linux GOARCH=$arch "$go" list -deps \
		-f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Dir}} {{$.Dir}}{{end}}{{end}}' ./cmd/gotwampd ./cmd/gotwamp
done | sed '/^$/d' | LC_ALL=C sort -u)"

while read -r module top; do
	# The files of the module, and of what it has copied from others: those
	# in the directories from a linked package up to the module.
	files="$(while read -r path moddir dir; do
		[[ "$path" == "$module" ]] || continue
		while :; do
			find "$dir" -maxdepth 1 -type f \( -iname 'LICENSE*' -o -iname 'LICENCE*' -o -iname 'COPYING*' -o -iname 'NOTICE*' -o -iname 'PATENTS*' \)
			[[ "$dir" != "$moddir" ]] || break
			dir="$(dirname "$dir")"
		done
	done <<<"$packages" | LC_ALL=C sort -u)"
	[[ -n "$files" ]] || {
		echo "third-party-licenses.sh: $module has no license file" >&2
		exit 1
	}
	mapfile -t list <<<"$files"
	entry "$module" "$top" "${list[@]}"
done < <(cut -d' ' -f1,2 <<<"$packages" | uniq)
