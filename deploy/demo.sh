#!/usr/bin/env bash
# Run from an unpacked release with ./deploy/demo.sh or from source with make demo.
set -euo pipefail

bin=${1:-.}
command -v jq >/dev/null || { echo 'The demo needs jq to read the listener addresses.' >&2; exit 1; }
# Keep the socket path short and independent of the checkout and TMPDIR.
work=$(mktemp -d /tmp/gotwamp-demo.XXXXXXXX)
pid=
cleanup() {
	if [[ -n $pid ]]; then
		kill "$pid" 2>/dev/null || true
		wait "$pid" || true
	fi
	rm -rf "$work"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

cat >"$work/gotwampd.yaml" <<EOF
daemon:
  api:
    socket: $work/api.sock
    socket_group: ""
  metrics:
    listen: ""
reflector:
  enabled: true
  control:
    listen: ["127.0.0.1:0"]
  light:
    listeners:
      - listen: "127.0.0.1:0"
EOF
"$bin/gotwampd" --config "$work/gotwampd.yaml" 2>"$work/daemon.log" &
pid=$!

# Port zero lets the kernel choose free ports, even for simultaneous demos.
status=
for _ in {1..100}; do
	if [[ -S $work/api.sock ]] && status=$("$bin/gotwamp" --socket "$work/api.sock" --rpc-timeout 1s reflector status --json); then
		break
	fi
	kill -0 "$pid" 2>/dev/null || break
	sleep 0.05
done
if [[ -z $status ]]; then
	echo "The demo reflector did not start." >&2
	cat "$work/daemon.log" >&2
	exit 1
fi
port() {
	jq -er --arg kind "REFLECTOR_KIND_$1" '.listeners[] | select(.kind == $kind) | .address | split(":")[1] | tonumber' <<<"$status"
}
full=$(port FULL)
light=$(port LIGHT)

echo 'TWAMP Full: compare three traffic classes on loopback'
"$bin/gotwamp" ping --direct -p "$full" -q -c 15 --dscp-ecn --compare dscp=be,af41,ef 127.0.0.1
echo
echo 'TWAMP Light: check for packet loss on loopback'
"$bin/gotwamp" ping --direct --light -r "$light" -q -c 5 --fail-on 'loss>0%' 127.0.0.1
