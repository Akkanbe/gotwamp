#!/bin/sh
# Builds teaparty of cerfcast/teaparty from the pinned commit and installs it
# into the directory given:
#
#   test/interop/stamp/teaparty/build.sh DIR
#
# The Dockerfile runs this script, and so can a host that has git, a C
# toolchain and Rust. The commit pins the submodules (the peer's forks of nix
# and libc, and insta-cmd) as well, and the dependencies are those of its
# Cargo.lock; ipv6toolkit is left out, as only the peer's own tests use it. The
# sources, the build and, unless CARGO_HOME is set, what cargo downloads stay
# in a scratch directory.
#
# teaparty is GPL-3.0. It is fetched and run as a program of its own, for tests
# only: nothing of it belongs into this repository.
set -eu

repository=https://github.com/cerfcast/teaparty.git
commit=7fb2bdea48d42875e3237b97718f3c2149995b40 # main on 2026-07-06; the peer has no releases

[ $# -eq 1 ] || { echo "usage: $0 DIR" >&2; exit 2; }
mkdir -p "$1"
out="$(cd "$1" && pwd)"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
export CARGO_HOME="${CARGO_HOME:-$work/cargo}"
git init -q "$work/src"
cd "$work/src"
git remote add origin "$repository"
git fetch -q --depth 1 origin "$commit"
git checkout -q --detach "$commit"
git submodule update -q --init --depth 1 nix third_party/insta-cmd
git -C nix submodule update -q --init --depth 1

cargo build --locked --release --target-dir "$work/target"
install -m 755 "$work/target/release/teaparty" "$out/"
