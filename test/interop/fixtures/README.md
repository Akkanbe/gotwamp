# Captured exchanges

Datagrams of real interoperability runs, kept so that what a peer sends stays decodable without the peer.
`go test ./test/interop/fixtures` decodes every file with `internal/twamp/wire` and compares it with what the test says
about it. The run itself is described in [docs/ops/interop.md](../../../docs/ops/interop.md), and the evidence it gives in
`docs/conformance/evidence.yaml`.

| Directory | Peer | Date | Captured in |
|-----------|------|------|-------------|
| `twamplight/` | getCUJO/twamp-light 1.4.4, commit `fcda9cb58eb9d63a229b62f2e81df54e1bc4a116` | 2026-12-26 | `test/interop/twamplight`, IPv4 loopback, the peer built natively. gotwamp at commit `5d15731` with uncommitted changes |

## Format

One file for each case, named after its test and the length of its first datagram. A file holds the first two exchanges of
the run and the last one, UDP payloads only. The capture is taken at gotwamp's socket, not on the wire.

- `O` starts a datagram gotwamp sent, `I ttl=N tos=N` one it received, with the TTL and TOS octet of its IP header
- Then come lines of an offset and up to 16 octets, all in hexadecimal
- `#` starts a comment. The first ones name the peer, the case and the date, and the number of a datagram counts all
  those of the run

Cases with packets above 128 octets are left out, and so are those in which the tap drops packets. All addresses were
127.0.0.1. The clock of the host was not synchronized.

## Regenerating

```sh
test/interop/twamplight/build.sh DIR     # git, cmake and a C++20 compiler
TWAMPLIGHT_CAPTURE="$PWD/test/interop/fixtures/twamplight" make interop-twamplight TWAMPLIGHT_BIN=DIR
```

The timestamps differ in every run, and so does the random padding of one case; nothing else should. A new case needs a line in
`fixtures_test.go`. On a host with IPv6 the run writes `ipv6` files as well. Update the table above.
