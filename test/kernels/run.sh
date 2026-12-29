#!/usr/bin/env bash
# run.sh [VERSION...]: run the socket tests on other kernels, in QEMU.
#
# VERSION is that of an Ubuntu "generic" kernel, such as 5.4 or 6.8; the
# newest build of it is taken from the archive. Without arguments: the ones in
# DEFAULT_KERNELS below. README.md beside this file says what it is for.
#
# It needs no root, no KVM and no network in the guest, but on the PATH:
# go, curl, xz, dpkg-deb, cpio, zstd, ip and tc (iproute2), a static busybox
# (busybox-static) and qemu-system-x86_64.
#
#   KERNELS_DIR   where downloads, guests and logs go (default: a directory
#                 "gotwamp-kernels" in the cache directory of the user)
set -euo pipefail

DEFAULT_KERNELS=(5.4 5.15 6.5 6.8 7.0)
# Over TLS: the checksums below come from the index, whose signature is not
# checked, so the transport is what vouches for both.
MIRROR=https://archive.ubuntu.com/ubuntu
# The releases whose archives have those kernels.
SUITES=(focal-updates jammy-updates noble-updates)

# NAME PACKAGE ARGUMENTS: the test binaries. Of the CLI, the tests that
# measure: others read files of the repository, which the guest does not have.
# Of the component tests, those without netem: its delays are checked to the
# millisecond, which an emulated CPU cannot keep.
PACKAGES=(
	"tstamp ./internal/tstamp"
	"sender ./internal/sender"
	"reflector ./internal/reflector"
	"server ./internal/control/server"
	"cli ./internal/cli -test.run ^(TestDirect|TestSelftest|TestDoctor)"
	"component ./test/component -component.strict -test.run ^(TestDontFragment|TestFullLoopback)$"
)

here="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "$here/../.." && pwd)"
dir="${KERNELS_DIR:-${XDG_CACHE_HOME:-$HOME/.cache}/gotwamp-kernels}"

die() {
	echo "run.sh: $*" >&2
	exit 1
}

for tool in go curl xz dpkg-deb cpio zstd ip tc busybox qemu-system-x86_64; do
	command -v "$tool" >/dev/null || die "$tool not found (see the head of this file)"
done

mkdir -p "$dir/index"
dir="$(cd "$dir" && pwd)"
# A log of an earlier run is not one of this run, which may end before a guest
# has started.
rm -f "$dir"/*/log
tests="$(mktemp -d)"
trap 'rm -rf "$tests"' EXIT

# fetch VERSION: put the newest kernel of VERSION, its veth module and its
# release into $dir/VERSION. The packages are checked against the checksums of
# the index; the signature of the index is not checked, and nothing of them
# runs outside the guest.
fetch() {
	local version="$1" out="$dir/$1" suite index builds="" build abi pkg path sum
	[[ -f "$out/vmlinuz" ]] && return
	for suite in "${SUITES[@]}"; do
		index="$dir/index/$suite"
		[[ -f "$index" ]] || {
			curl -fsS "$MIRROR/dists/$suite/main/binary-amd64/Packages.xz" | xz -d >"$index.new"
			mv "$index.new" "$index"
		}
		# Lines "ABI INDEX", such as "5.4.0-216 .../focal-updates".
		builds+="$(sed -nE "s|^Package: linux-image-unsigned-(${version//./\\.}\.0-[0-9]+)-generic\$|\1 $index|p" "$index")"$'\n'
	done
	build="$(sort -t- -k2n <<<"$builds" | tail -n 1)"
	[[ -n "$build" ]] || die "no Ubuntu kernel $version in ${SUITES[*]}"
	read -r abi index <<<"$build"
	rm -rf "$out.new"
	mkdir -p "$out.new/root"
	for pkg in "linux-image-unsigned-$abi-generic" "linux-modules-$abi-generic"; do
		read -r path sum < <(awk -v p="$pkg" '
			$1 == "Package:" { hit = $2 == p }
			hit && $1 == "Filename:" { f = $2 }
			hit && $1 == "SHA256:" { print f, $2; exit }' "$index")
		curl -fsS -o "$out.new/$pkg.deb" "$MIRROR/$path"
		echo "$sum  $out.new/$pkg.deb" | sha256sum --check --quiet
		dpkg-deb -x "$out.new/$pkg.deb" "$out.new/root"
	done
	mv "$out.new/root/boot/vmlinuz-$abi-generic" "$out.new/vmlinuz"
	local veth
	veth="$(find "$out.new/root" -name 'veth.ko*')"
	case "$veth" in
	*.zst) zstd -dq "$veth" -o "$out.new/veth.ko" ;;
	*.ko) cp "$veth" "$out.new/veth.ko" ;;
	esac
	rm -rf "$out.new/root" "$out.new"/*.deb
	mv "$out.new" "$out"
}

# with_libs GUEST FILE: copy a program of this host into the directory of the
# initramfs, its libraries into /lib and its loader to where it expects it.
with_libs() {
	local guest="$1" file="$2" lib
	! ldd "$file" | grep 'not found' >&2 || die "$file does not find its libraries"
	cp -L "$file" "$guest/sbin/"
	while read -r lib; do
		case "$lib" in
		*/ld-linux*) install -D "$lib" "$guest/$lib" ;;
		*) cp -L "$lib" "$guest/lib/" ;;
		esac
	done < <(ldd "$file" | grep -oE '/[^ ]+')
}

for spec in "${PACKAGES[@]}"; do
	read -r name pkg args <<<"$spec"
	(cd "$root" && CGO_ENABLED=0 go test -c -tags=integration -o "$tests/$name.test" "$pkg")
	# A test that hangs ends with the stacks of its goroutines, and the packages
	# after it still run.
	echo "-test.v -test.timeout=4m $args" >"$tests/$name.args"
done

accel=tcg,thread=multi
[[ -w /dev/kvm ]] && accel=kvm

failed=0
(($#)) || set -- "${DEFAULT_KERNELS[@]}"
for version in "$@"; do
	fetch "$version"
	guest="$dir/$version/guest"
	log="$dir/$version/log"
	rm -rf "$guest"
	mkdir -p "$guest"/{bin,sbin,lib,tests}
	cp "$(command -v busybox)" "$guest/bin/busybox"
	install -m 755 "$here/init" "$guest/init"
	with_libs "$guest" "$(command -v ip)"
	with_libs "$guest" "$(command -v tc)"
	cp "$tests"/* "$guest/tests/"
	[[ ! -f "$dir/$version/veth.ko" ]] || cp "$dir/$version/veth.ko" "$guest/"
	(cd "$guest" && find . | cpio -o -H newc --quiet) | gzip -1 >"$dir/$version/initramfs.gz"
	rm -rf "$guest"

	timeout 600 qemu-system-x86_64 -accel "$accel" -cpu max -smp 2 -m 2048 \
		-nodefaults -no-reboot -display none -serial stdio -nic none \
		-kernel "$dir/$version/vmlinuz" -initrd "$dir/$version/initramfs.gz" \
		-append "console=ttyS0 quiet panic=-1 rdinit=/init" </dev/null |
		tr -d '\r' >"$log" || true

	echo "== Linux $version: $(sed -n 's/^KERNELS kernel //p' "$log") (log: $log)"
	# The result of each package, then what failed, was skipped or was
	# logged about this kernel.
	awk '
		/^ *--- PASS/ { pass++ } /^ *--- FAIL/ { fail++ } /^ *--- SKIP/ { skip++ }
		/^KERNELS exit/ {
			printf "%-10s exit status %s: %d passed, %d failed, %d skipped\n", $3, $4, pass, fail, skip
			pass = fail = skip = 0
		}' "$log"
	grep -E '^ *--- (FAIL|SKIP)|^panic:|this kernel' "$log" || true
	# Every package has to end with status 0 after a test that passed: a
	# pattern that matches no test any more is not a success.
	good="$(awk '
		/^ *--- PASS/ { pass++ }
		/^KERNELS exit/ { if ($4 == 0 && pass) n++; pass = 0 }
		END { print n + 0 }' "$log")"
	if ! grep -q '^KERNELS done' "$log" || ((good != ${#PACKAGES[@]})); then
		echo "FAILED on Linux $version"
		failed=1
	fi
done
exit "$failed"
