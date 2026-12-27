#!/usr/bin/env bash
# race-detector.sh: prepare a CI runner for go test -race. Where the race
# runtime cannot start, it warns and sets RACE= for the following steps, with
# which make tests without the race detector.
set -euo pipefail

# The race runtime (ThreadSanitizer) can fail to map its shadow memory with
# the 32 random mmap bits of recent runner kernels; 28 is the usual workaround.
sudo sysctl -w vm.mmap_rnd_bits=28

log="$(mktemp)"
trap 'rm -f "$log"' EXIT
if ! CGO_ENABLED=1 go test -race -run '^$' ./internal/twamp/ntptime >"$log" 2>&1; then
	cat "$log"
	grep -qE 'ThreadSanitizer|^FATAL:' "$log" || exit 1
	echo "::warning title=race detector::the race runtime does not start on this runner; testing without -race"
	echo "RACE=" >>"$GITHUB_ENV"
fi
