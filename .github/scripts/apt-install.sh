#!/usr/bin/env bash
# apt-install.sh PACKAGE...: install packages on a runner of CI, also on a day when
# its mirror is slow. The runners try azure.archive.ubuntu.com first. apt leaves a
# mirror that does not answer, but not one that sends a few kB a second, and a job
# then waits until its own time limit. Here the download has a limit; after it, the
# next attempt does without that mirror and continues with what has arrived.
#
# Only the download can be stopped: the installation itself runs to its end.
set -euo pipefail

mirrors="${APT_MIRRORS:-/etc/apt/apt-mirrors.txt}" # the mirrors of the runner images, one per line
limit="${APT_LIMIT:-120}"                          # seconds for each of the two steps of an attempt
[[ $# -gt 0 ]] || { echo "usage: apt-install.sh PACKAGE..." >&2; exit 2; }

download() {
	sudo timeout "$limit" apt-get update &&
		sudo timeout "$limit" apt-get install -y --no-install-recommends --download-only "$@"
}

for attempt in 1 2 3; do
	if download "$@"; then
		exec sudo DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends "$@"
	fi
	echo "::warning title=apt::attempt $attempt to download the packages failed or took more than $limit s"
	# Without another mirror in the list there is nothing to change to.
	if grep -q 'azure\.' "$mirrors" 2>/dev/null && grep -v 'azure\.' "$mirrors" | grep -q '^http'; then
		sudo sed -i '/azure\./d' "$mirrors"
		echo "the mirrors from now on:"
		cat "$mirrors"
	fi
done
echo "::error title=apt::cannot download: $*"
exit 1
