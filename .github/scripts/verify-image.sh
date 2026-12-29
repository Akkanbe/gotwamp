#!/usr/bin/env bash
# Exercise both entry points on loopback, without exposing a reflector.
# CI and the release workflow build gotwamp:verify for this check.
set -euo pipefail

version=${1:?usage: verify-image.sh VERSION}
out=$(docker run --rm --network none gotwamp:verify --version)
echo "$out"
grep -qF -- " $version (commit $(git rev-parse --short HEAD)," <<<"$out"
docker run --rm --network none --entrypoint /usr/bin/gotwamp gotwamp:verify selftest

id=$(docker run -d --network none gotwamp:verify)
trap 'docker rm -f "$id" >/dev/null' EXIT
for _ in {1..30}; do
	if docker exec "$id" gotwamp status --rpc-timeout 1s; then
		docker exec "$id" gotwamp ping --light -q -c 5 --fail-on 'loss>0%' 127.0.0.1
		exit 0
	fi
	sleep 1
done
docker logs "$id"
echo "::error::gotwampd in the image does not answer gotwamp status"
exit 1
