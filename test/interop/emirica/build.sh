#!/bin/sh
# Builds client and server of emirica/twamp-protocol from the pinned commit and
# installs them into the directory given:
#
#   test/interop/emirica/build.sh DIR
#
# The Dockerfile runs this script, and so can a host that has git, make, gcc
# and a static libc. The sources stay in a scratch directory.
#
# The peer is GPL-2.0. It is fetched and run as programs of its own, for tests
# only: nothing of it belongs into this repository.
set -eu

repository=https://github.com/emirica/twamp-protocol.git
commit=d682c7d40d67362edc112d68e3ecbd4a84ed654a # master on 2022-09-13; the peer has no releases

[ $# -eq 1 ] || { echo "usage: $0 DIR" >&2; exit 2; }
mkdir -p "$1"
out="$(cd "$1" && pwd)"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
git init -q "$work/src"
cd "$work/src"
git remote add origin "$repository"
git fetch -q --depth 1 origin "$commit"
git checkout -q --detach "$commit"

make client server
install -m 755 client server "$out/"
