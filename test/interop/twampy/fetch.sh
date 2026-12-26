#!/bin/sh
# Fetches the pinned commit of nokia/twampy into the directory given, which
# should be outside this repository:
#
#   test/interop/twampy/fetch.sh DIR
#
# The Dockerfile runs this script, and so can a host that has git. Nothing is
# built or installed: twampy is one Python module without dependencies, and the
# tests run it from DIR/src. DIR/VERSION says what was fetched.
set -eu

repository=https://github.com/nokia/twampy.git
commit=885b986d277bfcd7dac2954f96fc9f4d18779b11 # release v1.3.2

[ $# -eq 1 ] || { echo "usage: $0 DIR" >&2; exit 2; }
mkdir -p "$1"
cd "$1"
git init -q .
git fetch -q --depth 1 "$repository" "$commit"
git checkout -q --detach "$commit"
version="$(sed -n 's/^version = "\(.*\)"$/\1/p' pyproject.toml)"
echo "twampy $version, commit $commit" >VERSION
