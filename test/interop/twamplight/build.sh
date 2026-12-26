#!/bin/sh
# Builds twamp-light-client and twamp-light-server of getCUJO/twamp-light from
# the pinned commit and installs them into the directory given:
#
#   test/interop/twamplight/build.sh DIR
#
# The Dockerfile runs this script, and so can a host that has git, cmake and a
# C++20 compiler. The sources stay in a scratch directory. The commit pins the
# submodules (qoo-c with t-digest-c, CLI11, nlohmann/json) as well; googletest
# is left out, as the peer's own tests are not built.
set -eu

repository=https://github.com/getCUJO/twamp-light.git
commit=fcda9cb58eb9d63a229b62f2e81df54e1bc4a116 # release v1.4.4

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
git submodule update -q --init --depth 1 qoo-c third_party/CLI11 third_party/json
git -C qoo-c submodule update -q --init --depth 1

cmake -S . -B "$work/build" -DCMAKE_BUILD_TYPE=Release \
	-DRUN_TESTS=OFF -DBUILD_TESTS=OFF -DBUILD_SHARED=OFF -DSYSTEMD_UNIT=OFF
cmake --build "$work/build" --parallel --target twamp-light-client twamp-light-server
install -m 755 "$work/build/twamp-light-client" "$work/build/twamp-light-server" "$out/"
