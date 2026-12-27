# Captured exchanges

Datagrams of real interoperability runs, kept so that what a peer sends stays decodable without the peer.
`go test ./test/interop/fixtures` decodes every file with `internal/twamp/wire` and compares it with what the test says
about it. The run itself is described in [docs/ops/interop.md](../../../docs/ops/interop.md), and the evidence it gives in
`docs/conformance/evidence.yaml`.

| Directory | Peer | Date | Captured in |
|-----------|------|------|-------------|
| `stamp-suite/` | asmie/stamp-suite 1.1.0, commit `b609e5b2853cdc4b11d4f92bb942fd19d0d15a24` | 2026-12-26 | `test/interop/stamp`, IPv4 loopback, the peer built natively. gotwamp at commit `eb52f48` with uncommitted changes; the cases with TLVs at commit `468c355` with those that added the TLVs. The cases with `Authenticated` in their name: 2026-12-27, commit `e7e67ea` with the changes that added the mode, key `0123456789abcdef` in ASCII |
| `teaparty/` | cerfcast/teaparty, commit `7fb2bdea48d42875e3237b97718f3c2149995b40` | 2026-12-26 | As `stamp-suite/` |
| `twamplight/` | getCUJO/twamp-light 1.4.4, commit `fcda9cb58eb9d63a229b62f2e81df54e1bc4a116` | 2026-12-26 | `test/interop/twamplight`, IPv4 loopback, the peer built natively. gotwamp at commit `5d15731` with uncommitted changes |
| `twampy/` | nokia/twampy 1.3.2, commit `885b986d277bfcd7dac2954f96fc9f4d18779b11` | 2026-12-26 | `test/interop/twampy`, IPv4 loopback, the peer run from its source with Python 3.13. gotwamp at commit `eb52f48` with uncommitted changes |

## Format

One file for each case, named after its test and the length of its first datagram. A file holds the first two exchanges of
the run and the last one, UDP payloads only. The capture is taken at gotwamp's socket, not on the wire.

- `O` starts a datagram gotwamp sent, `I ttl=N tos=N` one it received, with the TTL and TOS octet of its IP header
- Then come lines of an offset and up to 16 octets, all in hexadecimal
- `#` starts a comment. The first ones name the peer, the case and the date, and the number of a datagram counts all
  those of the run

Cases with packets above 136 octets are left out, and so are those in which the tap drops packets. All addresses were
127.0.0.1. The clock of the host was not synchronized.

## Regenerating

```sh
test/interop/twamplight/build.sh DIR     # git, cmake and a C++20 compiler
TWAMPLIGHT_CAPTURE="$PWD/test/interop/fixtures/twamplight" make interop-twamplight TWAMPLIGHT_BIN=DIR

test/interop/twampy/fetch.sh DIR         # git, and Python 3.11 or later
TWAMPY_CAPTURE="$PWD/test/interop/fixtures/twampy" make interop-twampy TWAMPY_DIR=DIR
```

The timestamps differ in every run, and so do random padding and the HMACs over either; nothing else should. A new case needs a line in
`fixtures_test.go`, or in `twampy_test.go` for twampy. On a host with IPv6 the run writes `ipv6` files as well. Update the table above.

The STAMP peers write to both of their directories in one run, and their cases are described in `stamp_test.go`:

```sh
test/interop/stamp/stampsuite/build.sh DIR   # git and Rust
test/interop/stamp/teaparty/build.sh DIR
STAMP_CAPTURE="$PWD/test/interop/fixtures" make interop-stamp STAMP_BIN=DIR
```

Cases that differ from another one in the Sequence Numbers only are not captured. A file has fewer than three exchanges when
the run had. The captures are what the programs sent; no source of the peers is in this repository.
