#!/bin/sh
# Builds stamp-suite of asmie/stamp-suite from the pinned commit and installs
# it into the directory given:
#
#   test/interop/stamp/stampsuite/build.sh DIR
#
# The Dockerfile runs this script, and so can a host that has git and a Rust
# toolchain of at least 1.87. The dependencies are those of the peer's
# Cargo.lock. The sources, the build and, unless CARGO_HOME is set, what cargo
# downloads stay in a scratch directory.
set -eu

repository=https://github.com/asmie/stamp-suite.git
commit=b609e5b2853cdc4b11d4f92bb942fd19d0d15a24 # release v1.1.0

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

cargo build --locked --release --target-dir "$work/target"
install -m 755 "$work/target/release/stamp-suite" "$out/"
