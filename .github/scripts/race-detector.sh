#!/usr/bin/env bash
# race-detector.sh: prepare a runner for go test -race, and check that the
# race detector starts. Where it cannot run, that is an error in CI on the
# platforms CI uses, so that the race tests cannot turn into plain ones
# unnoticed. Elsewhere it warns and sets RACE= for the following steps, with
# which make tests without the race detector.
set -euo pipefail

# The race runtime (ThreadSanitizer) can fail to map its shadow memory with
# the 32 random mmap bits of recent runner kernels; 28 is the usual workaround.
sudo sysctl -w vm.mmap_rnd_bits=28

log="$(mktemp)"
trap 'rm -f "$log"' EXIT
if CGO_ENABLED=1 go test -race -run '^$' ./internal/twamp/ntptime >"$log" 2>&1; then
	exit 0
fi
cat "$log"
# Anything else, such as a missing C compiler, is no matter of the platform.
grep -qE 'ThreadSanitizer|^FATAL:|-race is not supported on ' "$log" || exit 1

platform="$(go env GOOS)/$(go env GOARCH)"
if [[ "${CI:-}" == true || "${GITHUB_ACTIONS:-}" == true ]]; then
	case "$platform" in
	linux/amd64 | linux/arm64)
		echo "::error title=race detector::the race detector does not start on this runner ($platform); CI does not test without it"
		exit 1
		;;
	esac
fi
echo "::warning title=race detector::the race detector does not run here ($platform); testing without -race (RACE=)"
if [[ -n "${GITHUB_ENV:-}" ]]; then
	echo "RACE=" >>"$GITHUB_ENV"
fi
