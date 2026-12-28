# Tests on other kernels

`run.sh` boots Ubuntu kernels in QEMU and runs the tests that open sockets on them: `internal/tstamp`, `internal/sender`,
`internal/reflector`, `internal/control/server`, the measuring tests of `internal/cli`, and the component tests of
`dont_fragment` and TWAMP Full on loopback. The guests have IPv6, so the IPv6 tests run as well:
`GOTWAMP_REQUIRE_IPV6` is set, and a test that finds none fails.

Use it after a change of a socket option, of the timestamps or of `dont_fragment`, whose kernel behavior changed over
time (SPEC §6.1.2, §8.2). CI runs it every night, and for a pull request that changes the packages above (the CLI
excepted), the protocol packages or this directory (`.github/workflows/kernels.yml`).

```sh
sudo apt-get install qemu-system-x86 busybox-static cpio zstd xz-utils curl iproute2
make test-kernels                        # the kernels named in run.sh: before and after Linux 6.8
make test-kernels KERNELS="5.4 6.8"      # these only
```

It needs no root and no KVM: less than a minute per kernel without KVM. The first run downloads the kernels (up to
200 MB for the newest one) from archive.ubuntu.com into `~/.cache/gotwamp-kernels` (`KERNELS_DIR` names another
directory) and checks them against the checksums of the package index, but not the signature of the index; they run in
the guest only. The log of a guest is `KERNEL/log` there.

The guest is the kernel, an initramfs with busybox, `ip`, `tc`, the module `veth` and the test binaries, and
[init](init), which runs them. It has no other modules (no netem, no VRFs), no network device but those that the tests
create, and an emulated CPU: a test that measures to the millisecond does not belong in it.

## Results

Run on 2026-12-27 with QEMU 8.2.2 without KVM. Every test passed, over IPv4 and IPv6. One case is skipped: `TestNumberingAfterFailedSends/packet_filter` needs `nft`, which the guest does not have.
"Counts" says whether the kernel counts a packet that it refused for its size among those it numbers for
`SOF_TIMESTAMPING_OPT_ID`; "tells" is the MTU it reports for a refusal on loopback, whose MTU is 65536
(`TestKernelNumbersRefusedPacket` logs both).

| Kernel | Counts | Tells, IPv4 | Tells, IPv6 |
|--------|--------|-------------|-------------|
| 5.4.0-216-generic | Yes | 65536 | 65536 |
| 5.15.0-217-generic | Yes | 65536 | 65536 |
| 6.5.0-45-generic | Yes | 65536 | 65536 |
| 6.8.0-163-generic | No | 65536 | 65536 |
| 7.0.0-56-generic | No | 65535 | 65536 |
