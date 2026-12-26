# 0016. Count HMAC mismatches as their own reason, and discarded replies by reason

- Status: Accepted
- Date: 2026-12-26
- Related: SPEC §6.4, §6.5, §9.6, ADR 0011, ADR 0014, PLAN §11 #11, RFC 4656 §4.2, RFC 5357 §4.2, [docs/ops/metrics.md](../ops/metrics.md)

## Context

Both ends discard some test packets, and the counters did not tell why.

- The reflector counted a packet of an Authenticated or Encrypted session that failed its HMAC as `malformed`, together with packets of a wrong length.
- The sender had one counter, `gotwamp_sender_packets_stray_total`, for malformed, late and stray replies. Its name was also that of the JSON Lines field `stray`, which counts only one of the three. Datagrams from another source were counted internally but not exported.

A wrong key, a forged packet or a middlebox that changes packets is an operational and security signal. It calls for another action than a truncated packet or a timeout that is too short. Renaming a metric or changing the meaning of a label after v0.1.0 would break dashboards and alerts, and nothing is released yet.

## Decision

- **Reflector**: a new drop reason `auth` (`reflector.DropAuth`, `DROP_REASON_AUTH = 7`, label `reason="auth"`), only for Full Authenticated / Encrypted sessions.
  - The length is checked first. A packet of a wrong length is `malformed`; only one of a valid length can be `auth`.
  - The HMAC is checked before the source and the session state, as before, so a forged packet is `auth` wherever it comes from.
  - HMAC mismatches on control messages are not test packets: they stay out of the counter, close the connection and are logged.
- **Sender**: `gotwamp_sender_replies_discarded_total{reason}` replaces `gotwamp_sender_packets_stray_total`, with no alias. The reasons are a closed set, all always exported:

  | Reason | Cause |
  |--------|-------|
  | `malformed` | Not decodable (too short), or an Error Estimate Multiplier of 0 with `tolerate_zero_multiplier: false` |
  | `auth` | A valid length but an HMAC mismatch |
  | `late` | After the timeout; the packet stays lost |
  | `stray` | Matches no packet in flight |
  | `foreign_source` | Another address or port than the target, or another STAMP session's SSID |

  Duplicates and replies with reordering, invalid delays or mismatched Reflect Octets are measured, not discarded, and keep their own counters.
- `sender.Summary` gets `AuthFailed`; `Malformed` no longer includes those replies. The gRPC `RunSummary` never carried any of these counts and stays as it is, and so do the JSON Lines fields `late` and `stray`.
- `reason` becomes a reserved label name: a user label of that name would clash with the metric's own.

## Options considered

| Option | Pros | Cons |
|--------|------|------|
| Split both now (chosen) | Each cause can be alerted on; the sender and the reflector use the same words; no breaking change after a release | Dashboards built on the unreleased name must change |
| Split and keep `packets_stray_total` as an alias | Nothing breaks | Two names for one thing from the first release on, one of them misleading |
| Keep `malformed` and only log HMAC mismatches | No API change | Logs of forged packets need rate limiting and cannot be alerted on easily |
| Separate SSID mismatches from `foreign_source` | More detail | A rare case with the same meaning: the reply is another session's |

## Consequences

- A wrong key or tampering shows up as `reason="auth"` on both ends, and `malformed` means a length problem only.
- The sum over `reason` is not the old counter: it now includes `foreign_source`. The old value is the sum without it.
- Anyone who can reach a Full test port can raise `auth` with forged packets. An alert on it says that something is wrong with the packets, not that a key was guessed.
- A new reason may be added later; consumers must accept unknown values.
