# Security policy

## Reporting a vulnerability

Report it privately through GitHub: open the repository's **Security** tab and choose **Report a vulnerability**
([direct link](https://github.com/Akkanbe/gotwamp/security/advisories/new)). Only the maintainers see the report.

Please do not put a vulnerability in a public issue, pull request or discussion. If the button is not there, open an
issue that only asks for a private way to report, without any detail.

What helps:

- the version (`gotwampd --version`) and how it was installed
- the role and the relevant part of the configuration, without keys, passphrases and tokens
- what an attacker needs (network position, a key, a client certificate) and what they gain
- the steps, packets or a capture that reproduce it

Fixes are released first and then published as a GitHub security advisory. Say in the report whether and how you want
to be credited.

## Supported versions

| Version | Supported |
|---------|-----------|
| The latest v0.x release | Yes |
| Older v0.x releases | No: update to the latest |

Until the first release, this means the current `main`.

## Scope

In scope is everything built from this repository: `gotwampd`, `gotwamp`, the packages and the container image, and
the workflows that release them. For example:

- a crash, a hang or unbounded memory caused by packets, control messages, API requests or a peer's answers
- a way around an ACL, a rate limit, `verify_sender`, `sender_address: peer`, a security mode or the reflector's limits
- a reply that is longer than documented for the packet it answers
- a way around the mutual TLS of the API, or a read-only client that changes something or sends test packets
- shared secrets, private keys or header values that show up in logs, errors, results or the API

### Known and documented behavior

A reflector answers strangers by design, and parts of that cannot be fixed without breaking the protocol. The following
is documented, with the settings that limit it, in
[docs/ops/troubleshooting.md §1, "Reflector exposure"](docs/ops/troubleshooting.md#1-reflector-exposure) and in
[docs/SPEC.md §12.3](docs/SPEC.md#123-security). It is not a new vulnerability:

- By default the reflector listens on port 862 on every address, for every client, without a rate limit.
- TWAMP Light and the unauthenticated mode of TWAMP Full cannot verify the source of a packet. A TWAMP Light reflector
  answers spoofed packets, with replies up to 2.9 times as long (3.1 times in STAMP mode) for the shortest ones.
- Two reflectors that accept each other can be made to loop by one spoofed packet, and with the default
  `sender_address: any` a client can name a third party as the sender.
- The API socket gives full control to everyone who may write to it, and `allowed_names` gives full control over TCP.
- Client certificates are not checked for revocation.

A way to exceed what is documented there, or a recommended setting that does not protect as described, is in scope.

The keys files in `test/interop/perfsonar/conf/` and `deploy/staging/keys/` hold dummy passphrases for tests, published
on purpose.
