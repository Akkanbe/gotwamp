#!/usr/bin/env bash
# verify-rpm.sh FILE COMMIT: run verify-package.sh with the rpm FILE, a path in the
# repository, in a container of AlmaLinux 9 that boots systemd. It stands for the
# distributions that use rpm. Needs Docker, and a privileged container: systemd
# sets up the sandbox of the unit in it. The container has no network but its
# loopback. SELinux is not covered, the kernel is that of the host.
set -euo pipefail

file="${1:?usage: verify-rpm.sh FILE COMMIT}"
commit="${2:?usage: verify-rpm.sh FILE COMMIT}"
image=almalinux/9-init:9.9-20261116@sha256:6de7473609dba81c4d4dd93e47deebb7fbb0fa2c5bc79f965b024b67ad8ec5b9
cd "$(dirname "$0")/../.."

id="$(docker run -d --privileged --cgroupns private --network none --tmpfs /run --tmpfs /tmp \
	-v "$PWD:/src:ro" -w /src "$image")"
trap 'docker rm -f "$id" >/dev/null' EXIT

# Until the system has booted. "degraded" is enough: a unit of the image that has
# no use in a container may fail.
state=
for _ in {1..60}; do
	state="$(docker exec "$id" systemctl is-system-running 2>&1)" || true
	case "$state" in running | degraded) break ;; esac
	sleep 1
done
case "$state" in
running | degraded) ;;
*)
	echo "::error::systemd did not start in the container: $state"
	docker logs "$id"
	exit 1
	;;
esac
docker exec "$id" .github/scripts/verify-package.sh "$file" "$commit"
