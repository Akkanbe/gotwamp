#!/usr/bin/env bash
# verify-package.sh FILE COMMIT: install the deb or rpm FILE, run gotwampd under
# the systemd of this host, measure, and remove the package again. COMMIT is the
# short hash that the programs have to report. Run as root in the repository, on a
# host that may be changed: a runner of CI, or the container of verify-rpm.sh.
#
# It uses nothing but systemd, util-linux, shadow and the package manager, so that
# a minimal host can run it.
set -euo pipefail

file="${1:?usage: verify-package.sh FILE COMMIT}"
commit="${2:?usage: verify-package.sh FILE COMMIT}"
config=/etc/gotwamp/gotwampd.yaml
cli=gotwamp-cli # a user of the CLI, in the group gotwamp

finish() {
	local rc=$?
	if [[ $rc -ne 0 ]]; then
		echo "::error::the package $file failed at: $step"
		systemctl status gotwampd --no-pager --full || true
		journalctl -u gotwampd --no-pager -n 200 || true
	fi
}
trap finish EXIT
step=
step() {
	step="$1"
	echo "== $step"
}
die() {
	echo "$1"
	exit 1
}
same() { # FILE FILE: without cmp, which a minimal host lacks
	[[ "$(sha256sum <"$1")" == "$(sha256sum <"$2")" ]] || die "$2 is not $1"
}
as() { runuser -u "$1" -- "${@:2}"; }

step "Install"
case "$file" in
*.deb)
	apt-get install -y "$(realpath "$file")"
	licenses=(/usr/share/doc/gotwamp/copyright /usr/share/doc/gotwamp/THIRD_PARTY_LICENSES)
	kept="$config"
	;;
*.rpm)
	# Without repositories: the package must need nothing but the base system.
	dnf install -y --disablerepo='*' "$file"
	licenses=(/usr/share/licenses/gotwamp/LICENSE /usr/share/licenses/gotwamp/THIRD_PARTY_LICENSES)
	kept="$config.rpmsave"
	;;
*) die "neither a deb nor an rpm: $file" ;;
esac
same LICENSE "${licenses[0]}"
same THIRD_PARTY_LICENSES "${licenses[1]}"
version="$(gotwamp version)"
echo "$version"
[[ "$version" == *"(commit $commit,"* ]] || die "the commit is not $commit"
[[ "$(stat -c '%U:%G %a' "$config")" == "root:gotwamp 640" ]] || die "wrong owner or mode of $config"
if systemctl is-active --quiet gotwampd; then die "installing the package started the service"; fi
if systemctl is-enabled --quiet gotwampd; then die "installing the package enabled the service"; fi

step "Start the service"
echo "# changed by the operator" >>"$config"
useradd --groups gotwamp "$cli"
systemctl enable --now gotwampd # returns when the daemon is ready (Type=notify)
systemctl is-active gotwampd
as "$cli" gotwamp status
if as nobody gotwamp status; then die "a user outside the group gotwamp reaches the API socket"; fi

step "Port 862 and the privileges of the process"
pid="$(systemctl show -P MainPID gotwampd)"
[[ "$(stat -c %U "/proc/$pid")" == gotwamp ]] || die "gotwampd does not run as gotwamp"
owned=
while read -r inode; do
	if [[ -n "$(find "/proc/$pid/fd" -lname "socket:\[$inode\]")" ]]; then owned=yes; fi
done < <(cat /proc/net/tcp /proc/net/tcp6 2>/dev/null | awk '$2 ~ /:035E$/ && $4 == "0A" { print $10 }')
[[ -n "$owned" ]] || die "gotwampd does not listen on 862/tcp"
# CAP_NET_BIND_SERVICE is capability 10, and the only one.
grep '^Cap' "/proc/$pid/status"
for set in CapPrm CapEff CapBnd CapAmb; do
	grep -qE "^$set:[[:space:]]0000000000000400\$" "/proc/$pid/status" || die "$set has another capability"
done

step "Measure over loopback"
as "$cli" gotwamp ping -q -c 10 -i 20ms --fail-on 'loss>0%' 127.0.0.1
as "$cli" gotwamp ping --light -q -c 10 -i 20ms --fail-on 'loss>0%' 127.0.0.1

step "The sandbox of the unit refuses nothing the daemon needs"
# SystemCallFilter= refuses with EPERM, which the daemon logs; a failed adjtimex
# is "cannot read the clock state".
journal="$(journalctl -u gotwampd --no-pager)"
echo "$journal"
[[ "$journal" == *gotwampd* ]] || die "the journal has nothing of gotwampd"
if grep -iE 'adjtimex|cannot read the clock state|seccomp|operation not permitted|permission denied' <<<"$journal"; then
	die "gotwampd failed on a call that the systemd unit does not allow"
fi

step "Stop and remove"
systemctl stop gotwampd
[[ "$(systemctl show -P Result gotwampd)" == success ]] || die "gotwampd did not stop cleanly"
systemctl start gotwampd
userdel "$cli"
# Removing the package stops and disables the running service.
case "$file" in
*.deb) apt-get remove -y gotwamp ;;
*.rpm) dnf remove -y gotwamp ;;
esac
if systemctl is-active --quiet gotwampd; then die "the service still runs"; fi
for gone in /usr/bin/gotwamp /usr/bin/gotwampd /usr/lib/systemd/system/gotwampd.service \
	/etc/systemd/system/multi-user.target.wants/gotwampd.service; do
	if [[ -e "$gone" || -L "$gone" ]]; then die "$gone is still there"; fi
done
# The configuration belongs to the operator.
grep -qx '# changed by the operator' "$kept" || die "the changed configuration is gone"

echo "ok: $file"
