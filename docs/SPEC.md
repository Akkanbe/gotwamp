# gotwamp Implementation Specification

| Item | Value |
|------|------|
| Version | 0.23 |
| Created | 2026-10-03 |
| Updated | 2026-12-28 (0.23) |
| Subject | gotwamp (a TWAMP Sender / Reflector implementation in Go) |
| Related documents | [docs/PLAN.md](PLAN.md) implementation plan, [docs/research/](research/) research notes |

This document defines the implementation specification of gotwamp. The primary sources for the protocol are RFC 5357 and RFC 4656, which it references;
this document describes "how gotwamp behaves", mapping each behaviour to the RFC requirements (MUST / SHOULD).
Where the RFCs and this document disagree, the RFCs take precedence and this document is corrected.

Notation:

- "MUST / SHOULD / MAY" are used in the sense of RFC 2119 and express requirements on gotwamp itself
- `FR-xx` denotes a functional requirement, `NFR-xx` a non-functional requirement, and `CMP-xx` a compatibility knob (a setting that absorbs vendor differences)
- Offsets in octet tables are 0-based and lengths are in octets. All multi-octet integers are in network byte order (big endian)

Version history:

| Version | Date | Summary of changes |
|----|------|----------|
| 0.1 | 2026-10-03 | Initial version (draft) |
| 0.2 | 2026-10-04 | Reflects the audit's SPEC fix proposals (9 from audit-fixes-base, 2 from audit-fixes-wire) and the "align the specification with the implementation" items of audit audit-spec §2.2. Implemented behaviour is taken as authoritative; where there was a choice, the implemented option was adopted (W5: (b), B23: (a)). The changes are listed in the table below |
| 0.3 | 2026-10-04 | Reflects M7 (authenticated modes, hardware timestamping, TCP + mTLS) and the results of maintenance reviews A / B. The changes are listed in the "Changes in 0.3" table |
| 0.4 | 2026-10-05 | (Same-day correction: aligned the SQLite storage format (version 2 compression) and the read range of `--since` in §9.4 and §13 with the implementation.) Reflects the rest of M7 (RFC 5938 / RFC 6038 / STAMP, the SQLite result store) and the completed wiring into the daemon / CLI (A / E / M, hardware, daily rotation), and removes the "pending wiring" notes of 0.3. The Full reflector does not enforce Start Time by default (`enforce_start_time`, CMP-26). The changes are listed in the "Changes in 0.4" table |
| 0.5 | 2026-11-15 | §5.6: loss of the control connection ends the `end_delay` wait; the summary of a bounded Full run is reported after Stop-Sessions, and is invalid when the control connection was lost or Stop-Sessions failed (the fixes taken from pull request #1). No other section changes |
| 0.6 | 2026-12-26 | Reflects the next phase of the plan (N1, N4, N5, N6): `reflector.control.enforce_start_time` is wired, the default padding of the Authenticated / Encrypted modes is 64 (ADR 0015), HMAC mismatches are their own reason `auth` and the sender's discards are counted by reason (ADR 0016), rejected hardware timestamps are exported, OTLP export (ADR 0018), `gotwamp ping --direct` and the `internal/testrun` layer (ADR 0019). The "pending wiring" notes of 0.4 are removed. The changes are listed in the "Changes in 0.6" table |
| 0.7 | 2026-12-26 | (Second update of the day.) Reflects the follow-ups to the next phase: DSCP and ECN monitoring (RFC 7750) in TWAMP Full with Modes bit 8, the receive buffer settings `reflector.read_buffer` / `sender.read_buffer`, the exporters in `GetStatus` and `gotwamp status`, and the memory target of §12.1 restated as a sizing formula (the default `result_history` stays 1440). The changes are listed in the "Changes in 0.7" table |
| 0.8 | 2026-12-26 | (Third update of the day.) Reflects the fixes that followed an independent review and a security review of the code merged on 2026-12-26: the padding lower bound of DSCP and ECN Monitoring with Reflect Octets is the 27 + L of RFC 6038 and the reply is never cut into the octets to reflect; `reflector.control.setup_timeout`, `max_connections_per_source` and `sender_address`, with the reflection loop between TWAMP Full reflectors described; an unknown KeyID costs the same as a wrong passphrase; key store errors quote neither column; every OTLP result carries the failure and packet counters; the fragmentation warnings use the header size of the mode. The changes are listed in the "Changes in 0.8" table |
| 0.9 | 2026-12-26 | (Fourth update of the day.) `ListReflectorSessions` answers in pages and `gotwamp reflector sessions` has `--limit`; `daemon.limits.max_sessions` (5,000) caps the monitoring sessions, configured and API-created together; four corrections to the fixes of 0.8 (set-up deadline, link-local Sender Address, fragmentation warnings, what a skipped run carries over OTLP). The changes are listed under "Changes in 0.9" |
| 0.10 | 2026-12-26 | (Fifth update of the day.) `ListSessions` answers in pages and `daemon.limits.max_sessions` defaults to 10,000; `daemon.api.tcp.read_only_names` gives client certificates a read-only level, and a reload re-reads the certificate files of `daemon.api.tcp`; OTLP error texts are searched for header values in their first 8KiB only; corrections to §9.4 after a review of the result store. The changes are listed under "Changes in 0.10" |
| 0.11 | 2026-12-26 | (Sixth update of the day.) Reflects the first items of the value phase of the plan (P3): runs report what was negotiated (`Negotiation`), extensions can be required (`require_extensions`, `--require-extension`), run errors have a reason code (`RunErrorReason`); `gotwamp config schema` prints a JSON Schema of the configuration file; the gRPC API offers server reflection, classified as read-only; compatibility notes for getCUJO/twamp-light (§11); the corrections that followed the RFC inventory (§5, §6); discarded replies in summaries, `gotwamp selftest` and `gotwamp doctor`; the exponential send schedule and twping's output formats; `gotwamp capabilities`, `config resolve` and `ping --dry-run`; binding to an interface or VRF; PTPv2 timestamps (RFC 8186). The changes are listed under "Changes in 0.11" |
| 0.12 | 2026-12-26 | (Seventh update of the day.) Reflects the decisions on PLAN §11 #34–#38 and further items of the value phase: a packet-rate limit for each Full session (off by default), a configurable maximum Count, the stability rule of the JSON output (ADR 0022); `gotwamp mcp`, a read-only MCP server (new §10.8, ADR 0020); peer profiles (new §11.4, ADR 0021); nokia/twampy, stamp-suite and teaparty as peers in §11, with the knobs verified against them. Corrections: the sections of RFC 8972 cited in §6.7, and what offsets 41–43 hold for a STAMP sender with an SSID |
| 0.13 | 2026-12-26 | (Eighth update of the day.) Reflects the decisions on PLAN §11 #25, #28 and #30: quality per metric in every summary and thresholds on the results (`--fail-on`, `thresholds`, exit statuses 5 and 6), the per-packet records of the store follow the latest summary, and STAMP TLVs and sessions by SSID (RFC 8972, without the authenticated mode). See the table of changes below |
| 0.14 | 2026-12-27 | Reflects the decision on PLAN §11 #31 and the rest of #28: delegated measurements with `gotwamp mcp --allow-tests` (ADR 0026), the STAMP authenticated mode and HMAC TLV with keys by SSID (ADR 0025), `stamp_zero_ssid`, and the gaps the requirement inventory found. The threshold log tells changes; `jitter_rfc3550` is undefined below two samples in every output. Details in "Changes in 0.14" |
| 0.15 | 2026-12-27 | Second update of the day. Reflects the decision on PLAN §11 #32 and the rest of P3 item 1: monitoring sessions that share a TWAMP-Control connection (`control_group`, ADR 0027), and comparisons of DSCP values or packet sizes in one ad hoc test with conditions against a baseline (`ping --compare`, ADR 0028). Details in "Changes in 0.15" |
| 0.16 | 2026-12-27 | Third update of the day. Test packets that are never fragmented: `dont_fragment` for the sender and `reflector.dont_fragment` for the replies, with which a comparison of paddings finds the path MTU (ADR 0029). Details in "Changes in 0.16" |
| 0.17 | 2026-12-27 | Fourth update of the day. No change of behaviour: what the requirement files of RFC 8186 and RFC 8545, a new peer for RFC 6038 and RFC 7750, and runs on Linux 5.4 to 7.0 showed. Details in "Changes in 0.17" |
| 0.18 | 2026-12-27 | Fifth update of the day. Delegated measurements are bounded per client and by port (ADR 0030), and a comparison in TWAMP Full uses one control connection (ADR 0031). Details in "Changes in 0.18" |
| 0.19 | 2026-12-27 | Sixth update of the day. An audit of the whole implementation: no new key, flag or API field. Where the implementation did not do what this document says it is fixed, and this document says what it left open (clock steps, a full send buffer, broadcast addresses, what counts as a corrupt database, the buffer of a subscription, two exit codes). Details in "Changes in 0.19" |
| 0.20 | 2026-12-27 | Seventh update of the day. What the audit of 0.19 left for a decision (docs/PLAN.md §11 #42–#49), and the document against the implementation. New: limits per source of the reflector and IPv6 sources counted by prefix, `GetSessionStats` in pages, time limits of the metrics server. Refused now: flags that had no effect, fractions for integer keys, control characters in free text, secret files that are not regular files. Clock steps no longer reach the sender's timeouts, the times of its windows and the Light flows. Sentences that the implementation did not match are corrected. Details in "Changes in 0.20" |
| 0.21 | 2026-12-28 | What 0.20 found and left (docs/PLAN.md §11 #50–#52). New: `warnings` in the answers of `ResolveTest`, `CreateSession` and `UpdateSession` for settings without effect, which the configuration check, `gotwamp ping`, `session add\|update` and `gotwamp mcp` report. Refused now: `--light` with `--control-timeout`, `--zero-addresses` or `--start-time`, `--rpc-timeout 0`, a `--tls-key` that others can read. The outputs escape bidirectional controls, and the JSON output DEL and the C1 characters. `gotwamp stats` has `--rpc-timeout` for each page. `SESSION_STATE_CREATED` is deprecated and `Store.Range` is gone. The cost of a large scrape is corrected. Details in "Changes in 0.21" |
| 0.22 | 2026-12-28 | Second update of the day. What 0.21 found and left (docs/PLAN.md §11 #53). Free text may not have bidirectional controls, U+2028 or U+2029 either, and the table output escapes U+2028 and U+2029 like the JSON output. `gotwamp session list` and `reflector sessions` have `--rpc-timeout` for each page. The time limit of a Light test leaves out `end_delay`. The answer to a scrape is written in pieces of 64 KiB. Details in "Changes in 0.22" |
| 0.23 | 2026-12-28 | Third update of the day: what an audit of the whole implementation before v0.9.0 found (docs/PLAN.md §11 #55). New: packets that the host could not send are counted and take the quality of the loss; the drop reasons `loop` and `send_failed`; a session on a shared connection starts anew after a long silence; refused Receiver Addresses; bounds on what one API request costs; what the JSON Lines output does with FIFOs, devices and sockets; `Type=notify`. Details in "Changes in 0.23" |

Changes in 0.2:

| Section | Summary of changes | Source |
|----|----------|------|
| §5.1 | DSCP of the control connection: the Server uses a fixed value of 0 in v0.x. `reflector.control.dscp` is reserved (not implemented) | base proposal 3 (B18) |
| §5.3 | Accept in Server-Start: non-zero only for an invalid Mode. ACL refusal and exceeding the connection limit are signalled by a Greeting with Modes=0 | wire proposal 2 (W9) |
| §5.5 | Removed "ACL refusal (Server-Start)" from Accept 1. Added Full's `14 + Padding Length > max_packet_size` to Accept 3 | wire proposals 1, 2 (W5 (b), W9) |
| §5.6 | Timeout failure message changed to `control timeout in <stage> (after <timeout>)` | wire W6 |
| §5.10 / §6.4 | `max_padding` is at least 1. Full refuses, with Accept 3 at Request time, padding that does not fit within max_packet_size | base proposal 2, wire proposal 1 (W5 (b)) |
| §6.5 | Discarded replies are split into malformed / late / stray, with the total in `packets_stray_total`. Duplicates after the timeout are late or stray | audit-spec U5, U6 |
| §7.1 / §7.6 | If either end has Multiplier 0, `max_clock_error_unknown` is set (`max_clock_error` is the sum over the known ends only) | audit-spec U7 |
| §7.2 | Added `pending`, `late` / `stray`, `loss_split_valid`. The denominator of `loss_ratio` is now sent − pending. Stated the baseline and computation conditions of the forward/reverse path breakdown, aligned with the implementation | consistency with the implementation (accompanies U1) |
| §8.4 | `method_error` config keys `kernel_error` / `userspace_error`, and the handling of 0 = default. The Reflector's kernel mode uses max(userspace, kernel). When the clock cannot be read, the error is encoded as 16s (Scale 63 / Multiplier 255 are not used) | base proposals 1, 7 (B23 (a)), audit-spec U9, wire W3 |
| §9.1 | Even when `--config` is given explicitly, the daemon starts with defaults if the file does not exist. Exit code 3. RPCs during shutdown return Aborted | base proposal 6 |
| §9.2 | Added `daemon.clock.kernel_error`, `daemon.limits.max_concurrent_tests` / `max_watchers`, `sender.defaults.reflector_sequence` / `dscp_ecn_monitoring`, `reflector.light.dscp_ecn_monitoring`. `max_padding` ≥ 1, `pbkdf2_count` is a power of 2, list of reserved label names, `reflector.control.dscp` is reserved | base proposals 1, 2, 3 |
| §9.3 | continuous divides one run into windows (Full also does not reconnect per window). There is no `created` state | audit-spec U1, U3 |
| §9.4 | run_error is kept in the same ring as summary. Per-packet records use a 64-octet compressed format (the retained fields are listed) | audit-spec U2, U4 |
| §9.5 | Proto additions (`StopTest`, `RunStage.INTERNAL`, `ReflectorSequence`, `TestSpec.dscp_ecn_monitoring`, PacketResult 22–24, RunSummary 30–36, ClockInfo additions, `DscpReflected`). The `RunTest` count takes the default when unspecified (1–100,000) | base proposal 4 (B11, B21) |
| §9.6 | Full's `listener` label is the comma-separated addresses of the control listeners. Added the implemented counters (stray, negative_owd, invalid_rtt, missing TX timestamps, PTP, RFC 7750, jsonl_dropped) | base proposal 8 (B28), consistency with the implementation |
| §9.7 | Additional fields of summary / packet records, and shutdown with a deadline | consistency with the implementation (U7, RFC 7750) |
| §10.3 | `--reflector-sequence`, `--dscp-ecn`, `--rpc-timeout`. `--ttl 0` / `-p 0` are not allowed. The fragmentation warning is decided from the resolved values in RunStarted. The unsync note goes on both lines, and an unknown error is shown as "max error unknown" | base proposal 5 (B20) |
| §10.4 | Aborted from a daemon that is shutting down yields exit code 1 | base proposal 6 |
| §12.4 | `/healthz` returns 200 if it can connect to the API socket | base proposal 9 |
| Appendix A | Added the defaults above | — |

Changes in 0.3 (2026-10-04. Reflects M7-1 authenticated modes, M7-4 hardware timestamping, M7-5 TCP + mTLS, and the results of maintenance reviews A / B. What is implemented is taken as authoritative; items whose wiring into the daemon / CLI remains are marked "pending wiring"):

| Section | Summary of changes | Source |
|----|----------|------|
| §5.2 | Encryption of A / E / M control messages (CBC chaining per direction) and HMAC verification; on mismatch, disconnect + Warn. Coverage of the first HMAC | m7-auth proposal 2 |
| §5.3 | Described Greeting Modes / Count and Set-Up-Response KeyID / Token / Client-IV for A / E / M | m7-auth proposal 1 |
| §5.4 | Bits 1–3 changed to "supported (M7, pending wiring)". Server refusal conditions (unknown KeyID, Challenge mismatch, Client-IV reuse over a history of 4096), Client mode selection order E > A > M > O and refusal of Count < 1024, Mixed, key store checks | m7-auth proposal 1 |
| §5.5 / §5.6 / §5.7 | Header length in the Accept 3 length condition (48 for A / E). Added authentication to the GREETING_WAIT / GREETING_SENT states of the state machine | m7-auth implementation |
| §5.9 / Appendix A / Appendix B | The padding that makes A / E symmetric is 64 (asymmetric with the default of 27). Whether to make 64 the default is undecided. Packet size quick reference for A / E | m7-auth proposal 5 |
| §6.2 / §6.3 | A / E formats changed to "implemented". Derivation of the test keys, encryption coverage, **the encryption coverage of the Encrypted Sender packet is 32 octets (following the reference implementation rather than the wording of RFC 5357 §4.2)**, sealing after T3 is written, S-DSCP-ECN at offset 81 | m7-auth proposal 8 |
| §6.4 | For A / E, packets shorter than 48 octets and HMAC mismatches are dropped as `malformed` and are not used for REFWAIT or for pinning under `verify_sender: none`. The A / E reply length is `max(n, 112)` (amplification factor 2.3; unusable without the key) | m7-auth proposals 3, 4 |
| §7.2 | `reordered` comparison uses RFC 1982 serial number arithmetic (correct across wraparound) | maint-A #7 |
| §8.1 / §8.4 | `hardware` mode (implemented in tstamp; pending wiring into config / API). Assumes the PHC is synchronized to CLOCK_REALTIME, ±1ms guard, NIC settings are only ever widened, wildcard sockets require an interface to be specified. `auto` does not try hardware. `hardware_error` is pending wiring | m7-hwts |
| §9.2 | Added `daemon.api.tcp.*`, `sender.keys_file`, `sender.defaults.security` / `key_id`, `reflector.control.keys_file`. `export.jsonl.rotate.daily` noted as "supported by the writer, config key not yet added". Validation rules (DSCP in decimal or 0x, required TLS items, secret files 0600 or stricter, security requirements, warning for a reflector without listeners) | m7-grpc-tcp, m7-auth, maint-A P1, maint-B #5, #6 |
| §9.3 | Reload aborts all the sessions it stops at once (instead of one by one). Reload failures are logged even when triggered via RPC. When `--log-level` is pinned, the configured level is not applied and a warning is emitted. Even when started without the file, the path is kept and a file placed later is read on reload | maint-A #5, maint-B #7, #8, #9 |
| §9.5 | Connections over UDS and TCP + mTLS (ADR 0010). Handling of `TestSpec.security` (Unimplemented in v0.3 gotwampd), `key_id = 19` | m7-grpc-tcp, m7-auth |
| §9.6 | Added `gotwamp_sender_tx_timestamp_invalid_total`. Difference in scope between `packets_stray_total` and JSONL `stray`. List of stages for run_errors_total. Breakdown of jsonl_dropped_total. HMAC mismatch is malformed (`DROP_REASON_AUTH` undecided) | maint-A #8, #9, P2, m7-auth proposal 7 |
| §9.7 | Daily rotation (writer only), reopening after a write failure (1s) and logging, location of `clock.tx_timestamps` (the implementation was already moved to match the SPEC) | maint-A #1, #2, #3, P1 |
| §9.8 | Log context (session / run_id / target / SID, timestamping mode at startup), durations as strings, logging of clock read failures, no secrets in logs | maint-A #4, maint-B #10, #11 |
| §9.10 | Exposing TCP + mTLS (handshake 10s, 64 concurrent, Accept retry), `RestartPreventExitStatus=1`, container HEALTHCHECK and socket_group, CAP_NET_ADMIN for hardware | m7-grpc-tcp, maint-B #1, #2, #15, #16, m7-hwts |
| §10.1 / §10.2 / §10.3 | `--server` / `--tls-*`, `--rpc-timeout`, error messages, session file keys, ping `--security` / `--key-id` | m7-grpc-tcp, maint-B #3, #12 |
| §12.3 / §13 | Cryptography limited to the standard library (implemented), Light is unauthenticated only. Updated Auth / hardware / remote management in §13 to implemented | m7-auth proposal 6, m7-hwts, m7-grpc-tcp |
| Appendix A | Added security, keys_file, Client-IV history, api.tcp, handshake, JSONL, hardware tolerance, etc. | — |

Changes in 0.4 (2026-10-05. Reflects M7-2 / M7-3 (RFC 5938, RFC 6038, STAMP), M7-7 (SQLite), the completed wiring into the daemon / CLI, and the Start Time issue found in interoperability testing with twping. What is implemented is taken as authoritative, and the "pending wiring" notes of 0.3 are removed. The only remaining wiring is `reflector.control.enforce_start_time`, which is explicitly marked "pending wiring"):

| Section | Summary of changes | Source |
|----|----------|------|
| §1.2 / §2.1 | Note on the scope implemented in M7. FR-06 changed to A / E / M implemented | consistency with the implementation |
| §4.2 | store (sqlite), keystore, TCP + mTLS listener | m7-persist, m7-auth |
| §5.3 | Greeting Modes (defaults of `modes` / `extensions`), Request octets_to_reflect / padding_to_reflect, Accept-Session Reflected octets (returned regardless of Accept) and Server octets, Start-N / Stop-N message formats, absence of Accept in Stop-N | m7-ext proposals 2, 4, m7-auth-wiring |
| §5.4 | Removed "pending wiring" from bits 1–3 and made bits 4–6 supported. The Server offers `extensions` (all by default); the Client uses only those offered. Bit 8 is Light only | m7-ext proposal 1, m7-auth-wiring |
| §5.5 | Added to Accept 3: the RFC 6038 padding lower bound (L < Padding Length; 27 / 64 + L when asymmetric), the Symmetrical Size header length 41 / 112, a mismatch between IPVN and the control connection's family (wire W7; missed in 0.2) | m7-ext proposal 2, spec-update unresolved |
| §5.6 / §5.7 | ISC state machine: Request during ACTIVE, commands 2 / 3 disconnect, Ack split per Accept, Stop-N on a not-yet-started session releases it, refusing a Request does not disconnect (an exception to §5.6). Reflection from Start-Sessions onward (Start Time is not checked by default) | m7-ext proposals 3, 4, interop-auth-flake |
| §5.9 | Rows for `extensions` and `octets_to_reflect` / `padding_to_reflect`. Added gotwampd's default to the Start Time row | m7-auth-wiring, interop-auth-flake |
| §6.2 / §6.3 / §6.4 | Symmetrical Size MBZ is not included in Padding Length, the reflector does not move the padding, Reflect Octets and Server octets. **The Full reflector does not enforce Start Time by default** (loss of leading packets due to twping's NTP offset), `enforce_start_time` (CMP-26, config key pending wiring) | m7-ext proposal 5, interop-auth-flake |
| §6.6 / §6.7 | STAMP changed from "not implemented in v0.x" to the implemented scope: reflector STAMP mode (SSID copy, 41–43 MBZ, max(n, 44), TLVs only for `100xxxxx`, U / M flags), sender STAMP transmission (SSID, Extra Padding TLV, other SSIDs dropped), out-of-scope features. Amplification factor 44/14 | m7-ext proposal 6, m7-auth-wiring addendum 1 |
| §7.2 | `reflected_mismatch` | m7-ext proposal 7 |
| §8.1 / §8.4 | Removed "pending wiring" from hardware. `hardware_interface` (the Light sender derives it from the route), restart required, logging of NIC results, `HardwareRejected` not yet exposed. The Sender's method error is `hardware_error` (default 1µs, 0 means kernel_error); the Reflector remains max(userspace, kernel) | m7-auth-wiring addendum (hardware), ADR 0014 |
| §9.2 | yaml example and validation rules: `hardware_interface`, `clock.hardware_error`, `extensions` / `octets_to_reflect` / `padding_to_reflect` / `stamp` / `ssid`, `reflector.control.modes` / `extensions` / `enforce_start_time` (pending wiring), `reflector.light.stamp`, `export.jsonl.rotate.daily`, `store.*`. Handling of items specific to one mode, checks of keys files and key_id | m7-auth-wiring, m7-persist, m7-docs |
| §9.3 / §9.4 | Definitions of API-originated sessions are not persisted. Behaviour of `store.backend: sqlite` (what is stored, asynchronous writer and queue, reads served from memory, retention, corrupted DB, startup errors, status checks) | m7-persist, m7-auth-wiring addendum 2 |
| §9.5 | TestSpec 20–24, `Extension` enum, RunSummary 37, `TIMESTAMPING_MODE_HARDWARE`, `GetStatusResponse.store` / `StoreStatus`, `FullReflectorSession.security`. Removed Unimplemented for security. Keys never pass through the API | m7-auth-wiring |
| §9.6 / §9.7 | `reflected_mismatch_total`, `gotwamp_store_results_*_total`, hardware for `timestamping_mode`, meaning of `not_started`, short Symmetrical Size packets are malformed. JSONL `reflected_mismatch` and `rotate.daily` | m7-ext proposal 7, m7-auth-wiring |
| §9.10 | mTLS details (TLS 1.3, CN / SAN, revocation not checked, changes require a restart), SQLite in StateDirectory, CAP_NET_ADMIN not included in the shipped unit, ownership of keys files | m7-docs (config.md), m7-grpc-tcp |
| §10.2 / §10.3 | Session file keys, store line in status, SECURITY column in reflector sessions. ping `--isc` / `--symmetrical` / `--reflect-octets` / `--padding-to-reflect` / `--stamp` / `--ssid`, removed "refused" for `--security`, handling of mode-specific flags | m7-auth-wiring (including addendum 3), m7-docs |
| §11.2 / §11.3 | Added gotwampd's default to CMP-02, corrected CMP-13 to match the feature bits, `light.stamp` in CMP-15, added **CMP-26 `enforce_start_time`**, CMP-24 changed to "not implemented". Updated the unverified items (perfSONAR authentication confirmed) | interop-auth-flake, m7-ext |
| §12.3 / §13 | Exceptions to the reply length (STAMP 44, A / E 112). Updated the reservations in §13 to implemented and corrected an error in the RFC 6038 reservation (counting MBZ as padding) | m7-ext proposal 5 |
| Appendix A / Appendix B | Defaults of the new keys (extensions, stamp, modes, enforce_start_time, hardware_error, hardware_interface, rotate.daily, store.*, SQLite writer). Packet sizes for Symmetrical Size and STAMP | — |

Changes in 0.6 (2026-12-26. Reflects the next phase of the plan, docs/PLAN.md §6 N1 / N4 / N5 / N6 / N7. What is implemented is taken as authoritative. Version 0.5 changed §5.6 only and has no table):

| Section | Summary of changes | Source |
|----|----------|------|
| §5.3 / §5.9 / §9.2 / §10.3 / Appendix A / Appendix B | The default padding is 64 octets for Authenticated / Encrypted when `padding` is not specified (both directions carry 112 octets), and 27 otherwise (Unauthenticated, Mixed, Light). A written value is always honoured | ADR 0015, PLAN §11 #2 |
| §6.4 / §9.2 / §11.2 (CMP-26) / Appendix A | `reflector.control.enforce_start_time` is wired to the configuration (default false; a change takes a restart). The "pending wiring" notes are removed | PLAN N1, §11 #10 |
| §6.4 / §6.5 / §8.1 / §9 (label rule) / §9.5 / §9.6 | HMAC mismatches are their own reason `auth` on both ends (`DROP_REASON_AUTH`). `gotwamp_sender_packets_stray_total` becomes `gotwamp_sender_replies_discarded_total{reason="malformed\|auth\|late\|stray\|foreign_source"}`. Rejected hardware timestamps are exported (`gotwamp_timestamping_hardware_rejected_total`, `GetStatusResponse.hardware_timestamps_rejected`). `reason` is a reserved label name | ADR 0016, ADR 0014, PLAN §11 #11, N6 |
| §9.10 | The systemd unit's `SystemCallFilter` (`@system-service` plus `adjtimex` / `clock_adjtime`) and why `ProtectClock=` stays off | ADR 0017, PLAN N1 |
| §1 / §4.2 / §4.4 / §9.2 / §9.6 / §9.8 / new §9.11 / §13 / Appendix A | OTLP export: `export.otlp` (keys, validation, secret files), run and window summaries and failed and skipped runs as OTLP metrics over gRPC or HTTP, four self-metrics. OTLP is no longer out of scope or deferred | ADR 0018, PLAN N4 |
| §1.1 / §4.1–§4.4 / §10.2–§10.4 / new §10.5 / Appendix A | `gotwamp ping --direct` (flags `--direct`, `--keys-file`, `--timestamping`; defaults, limits, exit statuses) and the `internal/testrun` layer shared by gotwampd and the CLI | ADR 0019, PLAN N5 |
| §12.1 | The measurement methods name the actual harnesses (`make soak`, `make load`); the targets are unchanged | PLAN N7 |

Changes in 0.7 (2026-12-26, the second update of the day. Reflects the follow-ups to the next phase: docs/PLAN.md §6 M7 item 2 and N7, §11 #13 / #14 / #15. What is implemented is taken as authoritative):

| Section | Summary of changes | Source |
|----|----------|------|
| §5.3–§5.5 / §5.9 / §6.2–§6.4 / §9.2 / §9.5 / §10.3 / §11.3 / §13 / Appendix A / Appendix B | RFC 7750 DSCP and ECN monitoring in TWAMP Full: Modes bit 8, offered by default (`dscp_ecn_monitoring` in `reflector.control.extensions`); S-DSCP-ECN at offset 41 (Unauthenticated, Mixed) or 81 (Authenticated, Encrypted) of the reply; 28 MBZ octets on the unauthenticated sender with Symmetrical Size, as in the RFC figure; padding lower bounds 30 + L, or 2 + L with Symmetrical Size, with Reflect Octets. A test asks with `dscp_ecn_monitoring` / `--dscp-ecn` and runs without it where the server does not offer it. Untested against other implementations | PLAN M7 item 2, RFC 7750 |
| §6.1 / §8.6 / §9.2 / §9.3 / §9.9 / Appendix A | `reflector.read_buffer` and `sender.read_buffer` (0 = the built-in 1MiB, otherwise 4KiB–512MiB): SO_RCVBUF of the test sockets, the log line when `net.core.rmem_max` caps it (a warning for a written setting, information for the default), and the reload behaviour (the reflector key takes a restart; the sender key applies to sockets opened afterwards) | PLAN §11 #14 |
| §9.5 / §9.7 / §9.11 / §10.2 | `GetStatusResponse.otlp` (`OTLPStatus`) and `GetStatusResponse.jsonl` (`JSONLStatus`), the exporter lines of `gotwamp status`, and the cutting of OTLP receiver error texts to 512 octets with the header values they repeat blanked | ADR 0018, PLAN §11 #15 |
| §12.1 | Memory: the target is RSS < 80MiB + sessions × `result_history` × 3KiB once the histories are full, instead of a fixed 200MiB for 100 sessions (measured with the default 1440 and 100 sessions: live heap 211–216MiB, RSS 437–464MiB, against a bound of 502MiB). Startup time: measured by `TestStartupThousandSessions` on the real binary. Reflector throughput: `make load LOAD_RUN=TestLoadFull` measures TWAMP Full as well. The other targets are unchanged | PLAN N7, §11 #13 |

Changes in 0.8 (2026-12-26, the third update of the day. Reflects the fixes that followed an independent review and a security review of the code merged on that day; docs/PLAN.md §11 #19–#23. What is implemented is taken as authoritative):

| Section | Summary of changes | Source |
|----|----------|------|
| §5.5 / §5.9 / §6.2 / §6.4 / Appendix B | With DSCP and ECN Monitoring and Reflect Octets (Unauthenticated / Mixed, no Symmetrical Size) the padding lower bound is 27 + L instead of 30 + L, and the reply is max(received, 44 + L) octets, up to 3 more than the request below a padding of 30 + L; a session whose replies would exceed `max_packet_size` is refused with Accept 3. The bound with Symmetrical Size (2 + L) is unchanged | Review, PLAN §11 #19 |
| §5.4 / §5.5 / §5.7 / §5.10 / §6.4.1 / §6.6 / §9.2 / §9.9 / §12.3 / Appendix A | `reflector.control.setup_timeout` (30s: the Set-Up-Response has to be complete in that time), `max_connections_per_source` (0, no limit) and `sender_address` (`any`, or `peer`: a Sender Address other than the control peer's is refused with Accept 3). The reflection loop between two TWAMP Full reflectors is described, with what prevents it. An unknown KeyID costs the same key derivation as a wrong passphrase. Key store errors quote neither column | Security review, PLAN §11 #20, #21 |
| §9.11 | OTLP: with cumulative temporality every result carries the failure counts of all stages, and failures carry the packet counters; with delta temporality a result sends only the series it advanced; header values are blanked in escaped form too; `Retry-After` is also read as an HTTP date, and the wait is capped at 5 minutes | Review, ADR 0018 |
| §9.9 / §10 | The fragmentation warnings of `gotwamp ping` and of the configuration check use the header size of the mode (48 octets for Authenticated / Encrypted, 44 for STAMP, the larger headers with Symmetrical Size) instead of 14 | Review |

Changes in 0.9 (2026-12-26, the fourth update of the day. Reflects the two review findings that 0.8 left open and a review of the fixes of 0.8; docs/PLAN.md §11 #20, #22–#24. What is implemented is taken as authoritative):

| Section | Summary of changes | Source |
|----|----------|------|
| §9.5 / §10.2 | `ListReflectorSessions` is paged: `limit` (at most 10,000 entries a page, Full sessions and Light flows together), `page_token` / `next_page_token`, and the totals `full_sessions_total` and `light_flows_total`; oldest first. `gotwamp reflector sessions --limit N` (default 1000, 0: all) follows the pages and says when entries are left out, in the JSON output too | Security review, PLAN §11 #22 |
| §9.2 / §9.3 / §9.5 / §12.3 / Appendix A | `daemon.limits.max_sessions` (default 5,000, 1–100,000) caps the monitoring sessions, configured and API-created together: `CreateSession` beyond it fails with ResourceExhausted, and a configuration or reload beyond it is refused. The default is below the about 6,500 sessions at which the unpaged `ListSessions` response passes gRPC's 4MiB | Security review, PLAN §11 #23, #24 |
| §5.7 | The Set-Up-Response has to be complete within `setup_timeout` or SERVWAIT, whichever is shorter, also for a client that sends single octets (0.8 applied the shorter SERVWAIT to a silent client only) | Review of the fixes |
| §5.5 / §6.4.1 | A Sender Address that is the control peer's link-local address takes the peer's zone, with `sender_address: any` and `peer`; such a session's test packets were dropped as `unknown_session` | Review of the fixes |
| §9.9 / §10 | The fragmentation warnings also count a reply that DSCP and ECN Monitoring makes longer than the test packet (44 + `padding_to_reflect`) | Review of the fixes |
| §9.11 | OTLP, cumulative temporality: a skipped run sends only `gotwamp.sender.runs{result="skipped"}` (0.8: all sums but the packet counters), so that no series goes back in time when the summary of the run in progress follows with an earlier time | Review of the fixes |
| §6.4 / Appendix B | Wording: with DSCP and ECN Monitoring and Reflect Octets the reply is up to 3 octets longer than the request for a valid Padding Length; a test packet shorter than the negotiated length can be answered with up to 30 octets more (the 44-octet header against the 14 of the request), as without Reflect Octets | Review of the fixes |

Changes in 0.10 (2026-12-26, the fifth update of the day. Reflects docs/PLAN.md §11 #7, #23 and #24, and a review of the result-store changes merged as #13. What is implemented is taken as authoritative):

| Section | Summary of changes | Source |
|----|----------|------|
| §9.5 / §10.2 / §12.3 | `ListSessions` is paged, by name: `limit` (at most 400 sessions a page), `page_token` / `next_page_token` and `sessions_total`. A page also ends before it exceeds 3MiB, so it can hold fewer sessions than `limit`; only an empty `next_page_token` marks the end. `gotwamp session list` follows the pages and shows every session. A gRPC client that does not follow the pages sees the first 400 sessions | PLAN §11 #24 |
| §9.2 / §12.1 / Appendix A | `daemon.limits.max_sessions` defaults to 10,000 (0.9: 5,000, which stayed below the size at which the unpaged list failed) | PLAN §11 #23 |
| §9.2 / §9.3 / §9.5 / §12.3 / Appendix A | `daemon.api.tcp.read_only_names`: client certificates that may call only the RPCs that change nothing and send no test packet (GetStatus, ListSessions, GetSession, GetSessionStats, WatchResults, GetReflectorStatus, ListReflectorSessions); every other RPC, and one that is not classified, gets PermissionDenied. A name in both lists is a configuration error. The Unix socket keeps full access | PLAN §11 #7, ADR 0010 |
| §9.3 / §9.10 / §12.3 | A reload (SIGHUP, `gotwamp config reload`) re-reads the `ca`, `cert` and `key` files of `daemon.api.tcp` and uses them for new handshakes; files that cannot be used fail the whole reload and the certificates in use stay. The keys of `daemon.api` themselves still take a restart. The API over TCP no longer resumes TLS sessions | PLAN §11 #7, ADR 0008, ADR 0010 |
| §9.11 | OTLP: a receiver's error text is searched for header values in its first 8KiB only, cut at a space; a longer text without a space is not shown | Review |
| §9.4 | Corrections: `GetSessionStats` returns summaries only (a run_error newer than the last summary is the `last_error` of the session); the per-packet records are those of the most recent run or of the newest window of a continuous run; with `since`, both backends order results by end time; `last` counts summaries only | Review of #13 |
Changes in 0.11 (2026-12-26, the sixth update of the day. Reflects the first items of docs/PLAN.md §6 P2, P3 and P4, and §8.5. What is implemented is taken as authoritative):

| Section | Summary of changes | Source |
|----|----------|------|
| §5.4–§5.6 / §5.9 / §9.2 / §9.4 / §9.5 / §9.7 / §10.2–§10.4 / Appendix A | Runs report what was negotiated (`Negotiation`: the modes the server offered, the security mode selected, the extensions in use and skipped; for TWAMP Light the configured assumptions). Extensions can be required (`require_extensions`, `--require-extension`): a Full test whose server lacks one fails in the greeting, before any session is requested or test packet sent. Run errors have a reason code (`RunErrorReason`). Results stored by earlier versions have no negotiation: not known | PLAN P3, case `plan/I-17` |
| §9.2 / §10.2 | `gotwamp config schema` prints a JSON Schema (draft-07) of the configuration file, generated from the configuration types, the defaults and the validation; `docs/ops/gotwampd.schema.json` is its checked-in copy | PLAN P3 |
| §9.5 | gRPC server reflection (v1 and v1alpha) on the UDS and over TCP + mTLS, classified as read-only; always on | PLAN P3, §11 #7, ADR 0010 |
| §11.1 / §11.2 | getCUJO/twamp-light 1.4.4 as a verified TWAMP Light peer, with its behaviour; notes on CMP-08, CMP-10, CMP-12, CMP-14 and CMP-15 | PLAN P2, case `plan/I-16`, ops/interop.md |
| §5.1–§5.5 / §5.7 / §5.9 / §5.10 / §6.2 / §6.4 / CMP-13 | Mode bits other than the security modes are ignored by the Server; Accept 3 for every unexpected command; Stop-Sessions after REFWAIT; Reflect Octets bound with L = 0; Server octets; passphrase rules; deliberate deviations written down with their reasons | RFC inventory (PLAN §8.5, docs/conformance) |
| §6.5 / §9.5–§9.7 / §10.2–§10.4 / §10.6 / §10.7 | Summaries report the discarded replies by reason (`RunSummary.replies_discarded`, `replies_discarded` in JSON Lines, a line in the text summary). New commands `gotwamp selftest` and `gotwamp doctor` | PLAN P3 |
| §4.3 / §4.4 / §5 / §6.5 / §9.2 / §9.5 / §9.7 / §10.3 / Appendix A | Exponential send schedule of RFC 4656 §5 (`interval_distribution`, `TestSpec.interval_distribution`, `ping -i` with the suffix `e` or `f`); `ping -M` / `-R` print twping's formats, with the definition of each key | PLAN P3 item 5 |
| §9.5 / §10.2–§10.5 | `GetCapabilities` and `ResolveTest`, both read-only; `gotwamp capabilities`, `gotwamp config resolve`, `ping --dry-run`; docs/ops/output.md describes the JSON output | PLAN P3 item 2 |
| §5.1 / §6.1.1 (new) / §6.6 / §8.1 / §9.2 / §9.3 / §9.5 / §9.6 / §9.10 / §10 / Appendix A | Sockets can be bound to an interface or a VRF: the `interface` keys, `--interface`, `TestSpec.interface`; Light flows and rate limits are kept per interface | PLAN P3 item 4 |
| §5.4 / §6.4 / §6.6 / §7.6 / §8.3 / §8.4 / §8.7 (new) / §9 / §10 / §11.2 / §13 / Appendix A | PTPv2 timestamps (RFC 8186): Modes bit 9, `timestamp_format`, reply in kind (CMP-24), the TAI offset (`daemon.clock.tai_offset`), the format reported for each end | PLAN P4 |
| §11.2 / §11.3 | Each compatibility knob names the peers it was verified against, or "from documentation". The perfSONAR items of §11.3 are closed, and the RFC 5938 / 6038 / 7750 / STAMP, IPv4-mapped and SR Linux items are narrowed | PLAN P2, docs/conformance |


Changes in 0.23 (2026-12-28, the third update of the day. What the audit before v0.9.0 found):

| Section | Summary of changes | Source |
|----|----------|------|
| §6.4 / §6.5 / §6.6 / §9.6 | A reflector drops a packet whose source is an address of its host with the port of a listener (`loop`), and counts and logs the replies it could not send (`send_failed`). ACLs match link-local sources without their zone, and an entry has none. The SSID of a reply is compared after its HMAC | PLAN §11 #55 |
| §6.5 / §7.2 / §7.7 / §9.5 / §9.6 / §9.8 / §10.3 / §10.4 | `send_errors`: packets that the host could not send. The loss is not usable then, a threshold on it does not pass, and a run or window that could send nothing is a failure | PLAN §11 #55 |
| §7.2 | A window has no loss split when packets of another window, or copies of them, were reflected among its own |
| §7.1 / §9.5 / §10.3 | Hop counts that are not known are absent, not 0. `control_port` of the remote end is filled. The delay lines tell why a one-way delay is not valid | PLAN §11 #55 |
| §8.1 / §8.2 | `tx_timestamp_wait` counts from the arrival of the reply. The kernel transmit timestamps of a socket end after EPERM, because the kernel may or may not have numbered the packet. A hardware T1' is not used while the receive times of the card are rejected | PLAN §11 #55 |
| §6.1.1 / §9.2 / §9.5 / §10 | A link-local target needs a zone or an interface, and the zone has to name one; a zone in digits is the name of an interface, or else its index; the zone of other addresses is dropped. `source` has no zone. A continuous run whose interface was removed or replaced ends, and the next one binds anew. `--server` and `export.otlp.endpoint` take an address with a zone | PLAN §11 #55 |
| §5.6.1 / §5.6.2 / §5.7 / Appendix A | Shared control connections: a run without a reply for 10 minutes ends and the next one requests the session again; the wait for a turn is bounded by `control_timeout`. The first Stop-N-Sessions for a session that REFWAIT ended is acknowledged with Accept 0 | PLAN §11 #55 |
| §5.8 | The Server refuses a multicast, broadcast or wildcard Receiver Address with Accept 3 | PLAN §11 #55 |
| §9.1 / §9.10 | SIGHUP during the start is kept until gotwampd has started. The unit is `Type=notify`; the directory of the API socket gets `socket_group` | PLAN §11 #55 |
| §9.2 / §9.3 | `sender.defaults` are checked with their profile, and their key on a reload as at the start. `stamp: false` drops the inherited `ssid`. A key written out with its default is no change. The name of a deleted session is free once its results and metrics are gone | PLAN §11 #55 |
| §9.5 / §9.8 / §12.3 | Bounds on one API request: the length of lists, the number of problems reported, the length of a status text, RPCs on a connection, reflection streams | PLAN §11 #55 |
| §9.4 | A path of the SQLite store is taken as written. A deletion that the database refuses is made up for. A start loads the results that were stored last, whatever their time. A window that fails leaves the records of the others |
| §9.1 / §9.3 / §9.4 / §9.7 / §9.10 / Appendix A | Shutdown: every session ends at once and stays visible, the store has time of its own, and an API connection without an HTTP/2 preface does not hold it up. A damaged certificate in a `ca` or `cert` file is an error |
| §9.5 / §9.7 | The message of a run error does not repeat its stage | PLAN §11 #55 |
| §9.6 / §9.11 | The metrics of a session start anew when its target, mode or labels change. A cumulative sum does not go back in time, and starts anew after a step of the clock to before its start | PLAN §11 #55 |
| §9.7 | JSON Lines to a FIFO, a device or a socket: no wait for a reader, no rotation. When a failure counts as recovered | PLAN §11 #55 |
| §10.1 / §10.2 / §10.3 / §10.4 / §10.8 | The CLI: the second signal always ends it, a closed pipe gives exit code 1, `watch` without gotwampd exits with 3; `--isc=false` and `--symmetrical=false`; one YAML document per session file; time limits include `control_timeout` | PLAN §11 #55 |

Changes in 0.22 (2026-12-28, the second update of the day. What 0.21 found and left):

| Section | Summary of changes | Source |
|----|----------|------|
| §9.2 / §12.3 | Free text has no bidirectional controls (U+061C, U+200E, U+200F, U+202A–U+202E, U+2066–U+2069) and no U+2028 or U+2029, in the file and in API requests: what the outputs of the CLI escape is what free text may not have | PLAN §11 #53 |
| §10.1 | The table output and stderr escape U+2028 and U+2029 too: every output escapes the same characters | PLAN §11 #53 |
| §10.2 | `gotwamp session list` and `gotwamp reflector sessions` give each page the time of `--rpc-timeout`, as `gotwamp stats` does | PLAN §11 #53 |
| §10.8 | The 5 minutes of `run_test`, and the time that `gotwamp ping` waits for a run, count `end_delay` in Full only, as gotwampd does | PLAN §11 #53 |
| §9.4 | Run errors stay in the database for `retention`, like the summaries; the API returns those of the history in memory | PLAN §11 #53 |
| §9.6 | The answer to a scrape is written in pieces of 64 KiB. Without compression it takes about a third less time; the octets are the same | PLAN §11 #53 |

Changes in 0.21 (2026-12-28. What 0.20 found and left for a decision):

| Section | Summary of changes | Source |
|----|----------|------|
| §9.2 / §9.5 / §10.2 / §10.3 / §10.8 | Settings without effect give warnings, by one set of rules for the configuration file, the API and `gotwamp ping --direct`, judged on the resolved test and only for what a session or request sets itself: `key_id` in a Full test with `security: unauthenticated`, the settings of TWAMP-Control in a Light test, `count`, `schedule.frequency` and `schedule.jitter` of a continuous session, `schedule.window` of a periodic one, `min_samples` without `thresholds`, label names that begin with `__`. `ResolveTestResponse`, `CreateSessionResponse` and `UpdateSessionResponse` have `warnings`; `gotwamp ping` and `session add\|update` print them on stderr, and the `resolve_test` and `run_test` tools return them. Nothing that was accepted is refused | PLAN §11 #50 |
| §10.1 / §10.3 | Refused with exit code 2: `--control-timeout`, `--zero-addresses` and `--start-time` next to `--light` on the command line; `--rpc-timeout 0` (and `--timeout 0`); a file of `--tls-key` that group or others may access, which is checked like the secret files of gotwampd | PLAN §11 #50 |
| §10.1 / §10.8 | The table output and stderr escape bidirectional controls too. The JSON output writes DEL, the C1 characters, the bidirectional controls, U+2028 and U+2029 as `\uXXXX`; the YAML of `config resolve` and the results of `gotwamp mcp` do the same | PLAN §11 #50 |
| §10.2 | `gotwamp stats` gives each page of `GetSessionStats` the time of `--rpc-timeout` | PLAN §11 #51 |
| §9.5 | `SESSION_STATE_CREATED` is deprecated: gotwampd never reported it. Its number stays | PLAN §11 #51 |
| §9.4 / §12.4 | `Store.Range` is removed; `GetSessionStats` reads through `Store.Page`. With sqlite, a `since` before 1970 no longer starts at 1970 | PLAN §11 #51 |
| §9.6 | The size and the time of a large scrape, measured again: 10,000 sessions with 8 labels have about 14 MB with gzip, not 6 MB, and take about 5 s on an idle host. The numbers per 1,000 sessions are in docs/ops/metrics.md | PLAN §11 #51 |

Changes in 0.20 (2026-12-27, the seventh update of the day. The open decisions of the audit, and this document against the implementation):

| Section | Summary of changes | Source |
|----|----------|------|
| §5.5 / §5.10 / §6.6 / §9.2 / §9.9 / §12.3 / Appendix A | `reflector.control.max_sessions_per_source` and `reflector.light.max_flows_per_source` (both 0 = no limit by default), and `reflector.ipv6_source_prefix` (64): every limit per source, `max_connections_per_source` and the Light `rate_limit_pps` too, counts an IPv6 source by its prefix. All of them need a restart | PLAN §11 #42 |
| §6.5 / §8.6 | The sender gives up packets by the monotonic clock; whether a reply is late stays a matter of its timestamps. `started_at` and `ended_at` are told by the wall clock as it reads when the run or window is summarized, where it differs by 100ms or more from the monotonic clock | PLAN §11 #49 |
| §6.6 | The idle time of a Light flow is measured on the monotonic clock, which is read only when the arrival times are `flow_timeout` apart or go back | PLAN §11 #49 |
| §7.7.1 | The limits of a comparison, each with its reason; a refusal names the values of the request | PLAN §11 #47 |
| §9.2 / §9.7 / §12.3 / Appendix A | An integer key takes a YAML integer (no fraction, no exponent). Free text has no control characters, in the file and in API requests. A label name that begins with `__` and an empty `export.jsonl.records` give warnings. `export.jsonl.rotate.max_files: 0` keeps no rotated file; the zeros that mean a default are named. Secret files are regular files of at most 1MiB, checked on the descriptor that is read, with a warning for another owner; `--keys-file` of the CLI may be a pipe | PLAN §11 #44, #46 |
| §9.4 / §9.5 / §10.2 / §10.8 / §12.3 / Appendix A | `GetSessionStats` answers in pages (`page_size`, `page_token`, `next_page_token`), and in one message only up to 4 MiB. `gotwamp stats` follows the pages; the `get_session_stats` tool returns at most 100 summaries | PLAN §11 #45 |
| §9.6 / §12.3 / Appendix A | Time limits of the HTTP server of `/metrics` and `/healthz`: 5s, 10s, 5 minutes, 2 minutes | PLAN §11 #45 |
| §10.1 / §10.2 / §10.3 | Where gotwampd is: a flag on the command line goes before the environment, and only commands that connect check the connection settings. Refused with exit code 2: `-f` with flags that describe a session, `--continuous` with `--frequency`, `--jitter` or `--count`, `--window` without `--continuous`, `--port` with `--receiver-port`, `--key-id` with `--full --security unauthenticated`, `--json` with another `--output`, `--socket` with `--server`, a negative `--rpc-timeout`. The table output escapes control characters in text the CLI did not write | PLAN §11 #43, #44 |
| §1.2 / §3 / §4.3 / §4.4 / §5.5 / §5.7 / §5.8 / §6.1 / §6.5 / §6.6 / §7.4 / §7.5 / §11.2 | Corrected against the implementation, with no change of behaviour: the flow key, the goroutines and buffers of §4.4, what a closed control connection releases, two causes of Accept 3, Receiver Ports below 1024, the IPv6 fragmentation limit, the order of the send steps, `pending` on abort, the amplification with `dscp_ecn_monitoring`, the conditions of a valid one-way delay, the percentile method, the evidence of CMP-03 and CMP-17 | Document audit, protocol side |
| §9.1 / §9.2 / §9.5 / §9.7 / §9.8 / §10.2 / §10.3 / §10.4 / Appendix A | Corrected against the implementation, with no change of behaviour: `--log-format`, the padding warning, the proto listing (optional fields, `TestEvent`), a `count` of 0 (refused, not the default), fields of the JSON Lines records, the levels of the log records, `session start` / `stop` (they were the wrong way round), the flags of `session add`, exit code 130 for SIGTERM, the upper limit of `interval`, defaults missing from Appendix A | Document audit, daemon and CLI side |

Changes in 0.19 (2026-12-27, the sixth update of the day. An audit of the implementation; no new key, flag or API field):

| Section | Summary of changes | Source |
|----|----------|------|
| §6.1 | Test sockets do not send to broadcast addresses: a reflector does not answer a forged broadcast source, and a measurement towards one fails | Audit, `internal/tstamp` |
| §6.2 / §6.3 / §6.4 step 9 / §6.5 step 3 / §8.2 | A send that finds the send buffer full waits for room and then fails with EAGAIN, so T1 and T3 are taken again; before, the packet left with the time from before the wait. Kernel transmit timestamps stay with their packets after a refused send, and end for a socket where that cannot be told. A read is tried again when a transmit timestamp arrives while the socket cannot be written | Audit, `internal/tstamp` |
| §6.4 | The start of a Full session is checked until a packet has arrived after it, and REFWAIT is measured on the monotonic clock: a clock that is set does not stop a running session nor end an active one. The source of a packet is checked before it is decrypted (the order of steps 2 and 3, which the implementation had reversed), so a packet of another source is `unknown_session` | Audit, `internal/reflector` |
| §6.7 | A Private Use TLV or sub-TLV shorter than its Enterprise Number is malformed, for sub-TLVs too | Audit, RFC 8972 §4 |
| §7.5 | Percentiles are those of the samples in ascending order; how they are found is not specified (a selection, not a full sort) | Audit, `internal/stats` |
| §9.2 | A configuration file with a second YAML document is read with a warning: only the first one counts | Audit, `internal/config` |
| §9.4 | A subscription to named sessions buffers 256 events for each name, of 16 names at most. A database counts as corrupt for what SQLite reports of its content only; one that is locked or cannot be opened stops the start. A path is the name of the file, `#`, `?` and `%` included | Audit, `internal/store` |
| §10.4 | Output that cannot be written is a general error (1), and a subcommand that does not exist an invalid argument (2) | Audit, `internal/cli` |

Changes in 0.18 (2026-12-27, the fifth update of the day. What is implemented is taken as authoritative):

| Section | Summary of changes | Source |
|----|----------|------|
| §9.2 / §9.3 / §9.5 / §9.6 / §9.8 / §10.2 / §10.8 / §12.3 / Appendix A | Delegated measurements: limits per client beside the totals (`max_concurrent_per_client`, `budget_packets_per_client`), lists of control, Light and sender ports (`control_ports` and `light_ports` are 862 by default, `sender_ports` 1024-65535), and a bound on the whole test packet where `max_padding` bounded the padding alone | ADR 0030 |
| §4.4 / §5.6 / §5.6.1 / §5.6.2 (new) / §7.7.1 / §9.5 / §10.3 / §13 | The rows of a comparison in Full share one control connection with the commands of RFC 5357, and get one each where the server refuses (`control_connections`, `control_separate`) | ADR 0031 |
| §11.2 CMP-24 / §11.3 | Which peers have confirmed the timestamp formats, and that RFC 6038 and RFC 7750 have no peer with a security mode. No change of behaviour | docs/conformance, docs/research/oss-implementations.md §9.5 |

Changes in 0.17 (2026-12-27, the fourth update of the day. No change of behaviour):

| Section | Summary of changes | Source |
|----|----------|------|
| §5.4 / §5.8 / §7.6 | From the requirement files of RFC 8186 and RFC 8545: no setting uses PTPv2 without the negotiation; 862/udp serves one Full session at a time per address, and none beside a Light listener on it, so the others get an alternate port (kept so by the maintainer, 2026-12-27); the rule to interpret both timestamp formats is in RFC 8186 §2, not §2.2 | docs/conformance |
| §6.1.2 | `dont_fragment` checked on Linux 5.4, 5.15, 6.5, 6.8 and 7.0 over IPv4 and IPv6; Linux 7.0 tells 65535 as the IPv4 MTU of loopback | ADR 0029, test/kernels |
| §11.1 / §11.3 | emirica/twamp-protocol added as a peer; RFC 6038 and RFC 7750 (unauthenticated, IPv4) are verified with it, and RFC 5938 has no usable open-source peer | docs/research/oss-implementations.md §9 |

Changes in 0.16 (2026-12-27, the third update of the day. What is implemented is taken as authoritative):

| Section | Summary of changes | Source |
|----|----------|------|
| §6.1 / §6.1.2 (new) / §6.4 / §6.5 / §7.2 / §7.7.1 / §9.2 / §9.5–§9.9 / §10.2 / §10.3 / Appendix A | `dont_fragment` for the sender (`sender.defaults`, sessions, `TestSpec`, `ping --dont-fragment`) and `reflector.dont_fragment` for the replies: the DF bit and no fragmentation by the sending host (`PMTUDISC_PROBE`, so that the result does not depend on ICMP errors). A packet that the host refuses for its size counts as lost and is reported (`not_sent_too_large`, `not_sent_mtu`); a reply refused for its size is the drop reason `reply_too_large`. Off by default | ADR 0029 |

Changes in 0.15 (2026-12-27, the second update of the day. Reflects the decision on docs/PLAN.md §11 #32 and the rest of §6 P3 item 1. What is implemented is taken as authoritative):

| Section | Summary of changes | Source |
|----|----------|------|
| §3 / §4.4 / §5.6 / §5.6.1 (new) / §9.2 / §9.3 / §9.5 / §10.2 / §13 / Appendix A | Monitoring sessions can share a TWAMP-Control connection: sessions with the same `control_group` run on one connection when what belongs to the connection is the same and the Server offers Individual Session Control (RFC 5938), and on connections of their own otherwise, with the reason in the status. Off by default. A session leaves with Stop-N-Sessions; a lost connection invalidates every run on it | ADR 0027, PLAN §11 #32 |
| §4.4 / §7.7 / §7.7.1 (new) / §9.5 / §9.8 / §10.3 / §10.4 / §10.8 / Appendix A | Comparisons of DSCP values or packet sizes in one ad hoc test (`compare`, `ping --compare`), whose rows share the schedule and the traffic of one test; conditions against the baseline (`METRIC>baseline+LIMIT`), and the reason `baseline_unusable`. The bounds of `daemon.limits` and `daemon.delegation` hold for the comparison as a whole | ADR 0028, PLAN §6 P3 item 1 |

Changes in 0.14 (2026-12-27. Reflects the decision on docs/PLAN.md §11 #31 and the rest of #28. What is implemented is taken as authoritative):

| Section | Summary of changes | Source |
|----|----------|------|
| §9.2 / §9.3 / §9.5 / §9.6 / §9.8 / §9.10 / §10.2 / §10.8 / §12.3 / Appendix A | Delegated measurements: the delegated access level (`daemon.api.tcp.delegated_names`), the bounds of `daemon.delegation` enforced by gotwampd for all clients together, audit records, the `gotwamp-access` metadata, `gotwamp_delegated_*` metrics, and `gotwamp mcp --allow-tests` with the tool `run_test` | ADR 0026, PLAN §6 P3 item 2, §11 #31 |
| §6.2 / §6.7 / §9.2 / §9.5–§9.7 / §10.2 / §10.3 / §11.2 / §11.3 / §13 / Appendices A and B | STAMP: the authenticated mode and the HMAC TLV with keys by SSID (`stamp_authenticated`, `stamp_hmac_tlv`, `reflector.light.stamp_keys_file`, `reflector.light.stamp_authenticated`), `stamp_zero_ssid`, validation of every TLV that answers one of the sender's, a stricter M flag, pseudorandom Extra Padding, `ecn_received` and `reply_ce`, numbering on transmission in the Light reflector, a warning for a repeated `ssid`, and the SSID / MBZ rule named as a deviation | ADR 0025, PLAN §6 P4, §11 #28, docs/conformance |
| §9.2 / §10.2 | A Light test that names a `key_id` of its own and has no `stamp_authenticated` or `stamp_hmac_tlv` to use it is refused when it is resolved, in a session of the configuration file and in a request alike; a key it only inherits is dropped, also where the session names its security mode. `gotwamp ping --light --key-id` no longer needs the STAMP flag on the command line when the defaults protect the test | Review of #25 |
| §7.3 / §7.5 / §9.8 | The threshold outcome of a monitoring session is logged when it changes and then at most once per hour, with the number of results. `jitter_rfc3550` is undefined below two samples in every output, also in the API | ADR 0022, ADR 0023 |

Changes in 0.13 (2026-12-26, the eighth update of the day. Reflects the decisions on docs/PLAN.md §11 #25, #28 and #30. What is implemented is taken as authoritative):

| Section | Summary of changes | Source |
|----|----------|------|
| §7.7 (new) / §9.2 / §9.5–§9.8 / §10.2–§10.4 / Appendix A | Quality per metric in every summary, and thresholds (`--fail-on`, `thresholds`, `min_samples`, `accuracy_budget`) with the exit statuses 5 (breached) and 6 (not evaluated). Without thresholds nothing changes | ADR 0023, PLAN §11 #30 |
| §9.4 | The per-packet records of a session are those of the run or window of its latest summary, in both stores. Lost packets have records too; a run or window under way is collected apart until its summary; a run that fails without a summary leaves summary and records of the run before together. The memory estimate counts the runs or windows under way | PLAN §11 #25 |
| §6.6 / §6.7 / §9.2 / §9.5 / §9.7 / §10.2 / §10.3 / §11.1–§11.3 / §13 / Appendices A and B | STAMP: the TLVs of RFC 8972 (except Access Report and HMAC) in the reflector and the sender (`stamp_tlvs`, `stamp_reply_dscp`, `reflector.light.stamp_location`), sessions by SSID, CMP-27 and CMP-28. The authenticated mode stays out. The maintainer confirmed the deviation for TLVs without the U flag | ADR 0024, PLAN P4, §11 #28 |

Changes in 0.12 (2026-12-26, the seventh update of the day. Reflects the decisions on docs/PLAN.md §11 #34–#38 and further items of §6 P2 and P3. What is implemented is taken as authoritative):

| Section | Summary of changes | Source |
|----|----------|------|
| §5.4 / §5.6 / §5.10 / §6.4 / §6.4.1 / §9.2 / §9.5 / §9.6 / §9.7 / §9.9 / §10.2 / §10.3 / §12.3 / Appendix A | A packet-rate limit for each Full session (`reflector.control.rate_limit_pps`, off by default; drops count as `rate_limit` with `kind="full"`). A configurable maximum Count (`max_pbkdf2_count`, `TestSpec` field 34, `ping --max-pbkdf2-count`). Stability of the JSON output from v0.9.0 on | PLAN §11 #34, #37, #38, ADR 0022 |
| §4.3 / §9.5 / §10.2 / §10.8 (new) / §12.3 / Appendix A | `gotwamp mcp`: an MCP server over stdio with read-only tools, on its own protocol layer (`internal/mcp`) | PLAN P3 item 2, ADR 0020 |
| §4.3 / §9.2 / §9.5 / §10.2 / §10.3 / §11.4 (new) / Appendix A | Peer profiles: `internal/profile`, the key `profile`, `TestSpec.profile = 32`, `PARAMETER_ORIGIN_PROFILE`, `ping --profile`, `gotwamp profile list` / `show` | PLAN P2, ADR 0021 |
| §9.2 | The resolved parameters of a Light test hold `security: unauthenticated` and no `key_id` where it inherits another mode from `sender.defaults`; they showed the inherited mode, which the test never ran with | RFC 5357 Appendix I |
| §9.5 / §10.3 / §10.5 / §11.4 / Appendix A | `ping` and `session add` without `--light` and `--full` take the mode of the peer profile, else of `sender.defaults`, else Full; new flag `--full`; a request that leaves the mode open and sets a parameter of the other mode is refused | ADR 0005, ADR 0021 |
| §11.1 / §11.2 / §11.3 | nokia/twampy 1.3.2 added as a peer; CMP-09, CMP-10, CMP-12 and CMP-17 verified against it. stamp-suite and teaparty added as peers; CMP-06, -07, -10, -15 and -24 verified against them; the open item on STAMP is narrowed to network operating systems and devices. No change of behavior | PLAN P2, cases I-12 to I-14 |
| §6.7 | Corrections: the TLV flags are RFC 8972 §4 and the Extra Padding TLV §4.1; in TWAMP mode, offsets 41–43 of a reply to a STAMP sender hold its SSID when it has one | The STAMP interoperability runs |

---

## Table of Contents

- 1. Overview
- 2. Requirements
- 3. Terminology and Measurement Model
- 4. Overall Architecture
- 5. TWAMP-Control Specification
- 6. TWAMP-Test Specification
- 7. Measurement Model and Statistics
- 8. Timestamping and Clocks
- 9. gotwampd Specification
- 10. gotwamp CLI Specification
- 11. Interoperability Requirements and Compatibility Knobs
- 12. Non-Functional Requirements in Detail
- 13. Design Reservations for Future Extensions
- 14. Appendices

---

## 1. Overview

### 1.1 What is gotwamp

gotwamp is a Go implementation of RFC 5357 TWAMP (Two-Way Active Measurement Protocol). It fills all of the following roles.

| Role (RFC 5357 §1.2) | Implementation in gotwamp | Overview |
|----------------------|------------------|------|
| Control-Client | `gotwampd` sender role (`internal/control/client`) | Requests, starts and stops sessions with the Server over TWAMP-Control (TCP) |
| Session-Sender | `gotwampd` sender role (`internal/sender`) | Sends TWAMP-Test (UDP) packets and computes delay etc. from the reflected packets |
| Server | `gotwampd` reflector role (`internal/control/server`) | Accepts TWAMP-Control and starts Session-Reflectors |
| Session-Reflector | `gotwampd` reflector role (`internal/reflector`) | Timestamps received TWAMP-Test packets and returns them to the sender |
| TWAMP Light Sender / Reflector | Light mode of the above sender / reflector roles | Runs only TWAMP-Test between preconfigured ports, without the control protocol |

The Sender side is split into the resident daemon `gotwampd` and the CLI `gotwamp`. `gotwampd` continuously measures the configured sessions
and outputs to Prometheus / JSON Lines. `gotwamp` connects to `gotwampd` over gRPC (Unix domain socket)
to run ad hoc measurements, manage monitoring sessions, and display statistics and status. A single ad hoc measurement can also run without `gotwampd` (`gotwamp ping --direct`, §10.5).

### 1.2 Scope

The scope of the initial releases (v0.1–v0.3) is defined below. For the planned phases, see PLAN.md §6.

| Category | Included | Not included (later) |
|------|------|----------------|
| Protocol | TWAMP-Control (RFC 5357), TWAMP-Test, TWAMP Light, port 862 (RFC 8545) | RFC 5618 Mixed, RFC 5938 Individual Session Control, RFC 6038 Reflect Octets / Symmetrical Size, RFC 7717, RFC 7750 DSCP/ECN, RFC 8186 PTP timestamp |
| Security modes | Unauthenticated | Authenticated, Encrypted (extension points are reserved in the design: §13) |
| Addresses | IPv4, IPv6 (dual stack) | — |
| Platforms | Linux (amd64, arm64) | macOS, Windows |
| Timestamping | SO_TIMESTAMPING software, user-space fallback | hardware timestamping |
| Output | gRPC streaming, Prometheus, JSON Lines, structured logs | OTLP, persistent DB |

In M7 (SPEC 0.3–0.4), the following items from the "Not included" column were implemented: Authenticated / Encrypted / Mixed (RFC 4656 / 5618), RFC 5938, RFC 6038, RFC 7750 (Light; Full followed later), STAMP (the base packet of RFC 8762 / 8972, §6.7), hardware timestamping (§8.1), result persistence with SQLite (§9.4), and gRPC over TCP + mTLS (§9.5). OTLP export followed later (§9.11, ADR 0018), and so did RFC 8186 (§8.7) and the TLVs and the authenticated mode of STAMP (§6.7). RFC 7717 remains out of scope.

### 1.3 Design Principles

1. **RFC compliance by default, with deviations absorbed by compatibility knobs**: vendor differences are handled through explicit settings (`CMP-xx`), and the default behaviour follows the RFC
2. **Keep the protocol layer pure**: `internal/twamp` does not depend on I/O, time or random numbers, and only converts between byte sequences and structs and validates them. It is hardened with fuzz and golden tests
3. **Guarantee measurement accuracy by design**: transmit and receive times are obtained from the kernel, removing jitter caused by the Go runtime from the calculations. When they cannot be obtained, this is honestly reflected in the Error Estimate
4. **The daemon runs stably for long periods**: lifetimes are managed with per-session goroutines and contexts, and a reload does not stop unrelated sessions
5. **Build a structure that can be extended later**: security modes, extension RFCs, hardware timestamping and STAMP are anticipated at the level of types and extension points

---

## 2. Requirements

The results of the interview (2026-10-03) are organised here as requirements. For the background of the decisions, see PLAN.md §2.

### 2.1 Functional Requirements

| ID | Requirement | Rationale |
|----|------|------|
| FR-01 | Can establish, start and stop sessions as a TWAMP-Control Control-Client, following the procedure of RFC 5357 §3 | Full support |
| FR-02 | As a TWAMP-Control Server, accepts connections from multiple Control-Clients concurrently and handles multiple sessions per connection | Full support |
| FR-03 | As a Session-Sender, sends packets per RFC 5357 §4.1, matches the reflected packets, and computes RTT, one-way delay, jitter, loss, duplicates and reordering | measurement |
| FR-04 | As a Session-Reflector, generates packets per RFC 5357 §4.2 and reflects the received TTL and DSCP | Full / Light support |
| FR-05 | As TWAMP Light, reflects and sends on configured UDP ports without the control protocol. Can listen on multiple ports and multiple addresses | interoperability with vendor equipment |
| FR-06 | Implements Unauthenticated mode. Authenticated / Encrypted / Mixed are implemented in M7 (§5.4; whether they are offered depends on the configuration and keys file) | phased introduction of security modes |
| FR-07 | `gotwampd` can enable the sender / reflector roles individually in the configuration file | two-binary architecture |
| FR-08 | `gotwampd` can run monitoring sessions periodically (periodic) or continuously (continuous), and aggregates and retains the results | continuous monitoring |
| FR-09 | The `gotwamp` CLI connects to `gotwampd` via gRPC over a Unix domain socket, runs ad hoc measurements, and displays the results in real time. With `ping --direct` it measures by itself, without `gotwampd` (§10.5) | ad hoc measurement |
| FR-10 | The `gotwamp` CLI can add, delete, start, stop and list monitoring sessions and show their statistics, show daemon and reflector status, and validate and reload the configuration | operations |
| FR-11 | `gotwampd` exposes metrics in Prometheus format and can write results as JSON Lines | output destinations |
| FR-12 | Operates as sender / reflector over both IPv4 / IPv6, and automatically selects the address family of the destination | — |
| FR-13 | Source address, source port, DSCP, TTL, padding length, send interval, packet count and timeout can be specified per measurement | twping-equivalent usability |
| FR-14 | The reflector has ACLs by source CIDR, limits on the number of connections, sessions and flows, and inactivity timeouts (SERVWAIT / REFWAIT) | protection of the exposed surface |
| FR-15 | A configuration reload (SIGHUP / gRPC) applies only the differences and does not interrupt unchanged sessions | continuous monitoring |

### 2.2 Non-Functional Requirements

| ID | Requirement | Target / Notes |
|----|------|--------------|
| NFR-01 | Measurement accuracy: with kernel timestamps, the added RTT error (error attributable to gotwamp itself) is below 50µs at the median and below 200µs at p99 (veth + netem environment, guideline) | evaluated in PLAN.md M4 |
| NFR-02 | Send interval accuracy: the p99 deviation of send times from the configured interval is below 1ms (when interval ≥ 10ms) | scheduling based on absolute time |
| NFR-03 | Scale: handles 100 sender sessions × 10pps, and 10,000 pps on the reflector, on a single core | guideline |
| NFR-04 | Stability: memory and goroutines do not keep growing over 24 hours of continuous operation | soak test |
| NFR-05 | Startup/shutdown: on SIGTERM, correctly ends in-progress runs with Stop-Sessions and exits within 5 seconds | graceful shutdown |
| NFR-06 | Observability: every run failure reason appears in metrics (reason label) and in logs | — |
| NFR-07 | Security: runs as a non-root user and can bind port 862 with only CAP_NET_BIND_SERVICE. The UDS is 0660 | — |
| NFR-08 | Distribution: statically linked single binary (CGO_ENABLED=0), linux/amd64 and linux/arm64, container image | — |
| NFR-09 | Compatibility: interoperates bidirectionally with perfSONAR twampd / twping. Pitfalls of the researched vendor implementations can be absorbed with compatibility knobs | §11 |
| NFR-10 | Testability: the protocol layer can be tested without I/O, and time-dependent logic can be tested deterministically with `testing/synctest` | — |

---

## 3. Terminology and Measurement Model

| Term | Meaning |
|------|------|
| Control-Client | The side that initiates the TWAMP-Control connection and requests sessions (gotwamp sender) |
| Server | The side that accepts TWAMP-Control connections (gotwamp reflector role) |
| Session-Sender | The side that sends TWAMP-Test packets |
| Session-Reflector | The side that reflects TWAMP-Test packets |
| TWAMP Full | Ordinary TWAMP, in which sessions are negotiated through TWAMP-Control |
| TWAMP Light | A form in which the Session-Sender and Session-Reflector run from preconfiguration without TWAMP-Control (RFC 5357 Appendix I) |
| Session | A single test stream. In Full, it corresponds to one Request-TW-Session. A "monitoring session" in gotwampd is a unit defined in the configuration that repeatedly generates runs |
| run | One execution of a monitoring session (in Full, one control connection or a session on a shared one, §5.6.1; in Light, sending count packets). An ad hoc measurement is one run |
| window | The time span that divides statistics in a continuous session |
| flow | A logical session that the Light reflector identifies by (source address, source port, destination address, destination port), and by the interface of its listener (§6.1.1) and the SSID (§6.7) |
| T1 | Sender's transmit time (Timestamp of the Sender packet) |
| T2 | Reflector's receive time (Receive Timestamp of the Reflector packet) |
| T3 | Reflector's transmit time (Timestamp of the Reflector packet) |
| T4 | Sender's receive time (obtained locally) |
| RTT | (T4 − T1) − (T3 − T2). Round-trip delay excluding the processing time inside the reflector |
| One-way delay (OWD) | Forward path T2 − T1, reverse path T4 − T3. Valid only when the clocks of both ends are synchronized |
| IPDV | Delay difference between two consecutive packets (RFC 3393). No synchronization is needed because the clock offset cancels out |
| PDV | Difference between each packet's delay and the minimum delay (RFC 5481) |

```
  Session-Sender                              Session-Reflector
       |                                             |
  T1 --|---- Sender packet (seq, T1, errest) ------->|-- T2 (receive)
       |                                             |   reflector processing
       |<--- Reflector packet (seq', T3, T2,        |-- T3 (send)
  T4 --|      sender seq, T1, sender errest, TTL) ---|
       |                                             |
  RTT = (T4 - T1) - (T3 - T2)
```

---

## 4. Overall Architecture

### 4.1 Process Structure

```
 +------------------------------------------------------------------+
 |  gotwampd (resident daemon)                                      |
 |                                                                  |
 |  sender role                        reflector role               |
 |  +----------------------------+     +--------------------------+ |
 |  | scheduler (mon. sessions)  |     | control server (TCP 862) | |
 |  |   |  run                   |     |   | Request/Start/Stop   | |
 |  |   v                        |     |   v                      | |
 |  | runner                     |     | session reflector (UDP)  | |
 |  |  - control client (TCP)    |     +--------------------------+ |
 |  |  - session sender (UDP)    |     | light reflector(s) (UDP) | |
 |  |   |                        |     +--------------------------+ |
 |  |   v                        |                                  |
 |  | result store (ring buffer) |                                  |
 |  +----------------------------+                                  |
 |        |              |                                          |
 |  Prometheus /metrics  JSON Lines writer                          |
 |                                                                  |
 |  gRPC API server (Unix domain socket)  <--------+                |
 +------------------------------------------------|-----------------+
                                                  |
                                     +------------+-------------+
                                     | gotwamp (CLI, gRPC client)|
                                     +---------------------------+
```

- A single `gotwampd` process can enable both the sender and reflector roles at the same time (FR-07). Each role is switched on/off independently in the configuration file
- `gotwamp` acts as a gRPC client: ad hoc measurements are performed by the daemon on its behalf through the `RunTest` RPC (FR-09). The one exception is `gotwamp ping --direct`, which sends and receives the packets in its own process and does not connect to a daemon (§10.5, ADR 0019)
- The protocol implementation (`internal/twamp`, `control`, `sender`, `reflector`) is structured as libraries independent of the daemon, so that it can be published as `pkg/` in the future

### 4.2 Internal Components of gotwampd

| Component | Package | Responsibility |
|----------------|-----------|------|
| config | `internal/config` | YAML loading, inheritance of defaults, validation, diff computation |
| peer profiles | `internal/profile` | The profiles of §11.4, embedded in both binaries. `config` applies them |
| scheduler | `internal/schedule` | Launches runs for each monitoring session. periodic (frequency) / continuous (back-to-back windows) |
| test run | `internal/testrun` | From a `TestSpec` to the events of its run: applying the defaults, checking, planning, running in Full or Light, conversion to `TestEvent`. Used by the monitoring sessions, `RunTest` and `gotwamp ping --direct` |
| runner | `internal/sender` | Executes one run: for Full, negotiate as Control-Client → send/receive as Session-Sender → Stop-Sessions. For Light, send/receive only |
| control client | `internal/control/client` | TWAMP-Control Control-Client state machine (§5.6) |
| session sender | `internal/sender` | Transmit scheduler, receive matching, timeouts, per-run statistics (§6.5, §7) |
| control server | `internal/control/server` | TCP listener, per-connection Server state machine (§5.7), Receiver Port allocation |
| session reflector | `internal/reflector` | Per-session reflection in Full mode (§6.4) |
| light reflector | `internal/reflector` | Stateless/stateful reflection on configured UDP listeners (§6.6) |
| tstamp | `internal/tstamp` | UDP socket abstraction. SO_TIMESTAMPING / cmsg (TTL, TOS) / fallback (§8) |
| clock | `internal/clock` | Monitoring of synchronization status, maximum error and TAI offset via adjtimex (§8.3) |
| stats | `internal/stats` | Metric computation (§7) |
| store | `internal/store`, `internal/store/sqlite` | Ring buffer of run summaries / window summaries, subscriptions (watch). With `store.backend: sqlite`, persistence to SQLite (§9.4) |
| keystore | `internal/control/keystore` | Loading of the keys file (pfs format) for A / E / M (§5.4) |
| export/prom | `internal/export/prom` | Prometheus collector (§9.6) |
| export/jsonl | `internal/export/jsonl` | JSON Lines writer (§9.7) |
| export/otlp | `internal/export/otlp` | OTLP metrics exporter (§9.11) |
| api | `internal/daemon` | gRPC service implementation (§9.5), UDS creation and permission setup, TCP + mTLS listener |
| daemon | `internal/daemon` | Wiring, signal handling (SIGTERM/SIGHUP), graceful shutdown |

### 4.3 Dependency Direction

```
cmd/gotwampd, cmd/gotwamp
   └─ internal/daemon, internal/cli
        └─ internal/testrun
             └─ internal/{schedule, store, export/*, config, api(gen)}   (config → internal/profile, which imports nothing of gotwamp)
                  └─ internal/{control, sender, reflector}
                       └─ internal/{tstamp, clock, stats}
                            └─ internal/twamp/{wire, ntptime, ptptime, errest, deviate}   ← standard library only, no I/O
```

- `internal/daemon` and `internal/cli` do not import each other. What both need for a measurement is in `internal/testrun` (ADR 0019)
- `internal/mcp` is the protocol of `gotwamp mcp` (§10.8, ADR 0020). It uses the standard library only, knows nothing of gRPC or of the tools, and only `internal/cli` imports it
- `internal/twamp` does not depend on `net`, `time.Now`, or randomness. Random data (padding / SID / Challenge / seed of the send schedule) is injected by the caller as an `io.Reader`
- `internal/tstamp` and `internal/clock` are Linux-specific (`//go:build linux`). Stubs are provided for non-Linux targets, but their operation is not guaranteed (NFR: Linux only)

### 4.4 Concurrency Model

| Target | goroutine structure | Lifetime management |
|------|---------------|----------|
| Monitoring session | One scheduler goroutine per session. When a run executes, a send goroutine and a receive goroutine are started | The session's `context.Context`. Cancelled on deletion or reload |
| Shared control connection (§5.6.1) | One goroutine carries out the control commands of every session on it, one watches the connection while no command is under way, and one ends it | The connection pool of the monitoring sessions, not the context of a run. Closed after the runs at shutdown |
| Ad hoc measurement (RunTest) | A runner is started per RPC. Events are sent to the stream | The RPC's context. On client disconnect, the run is aborted and Stop-Sessions is sent |
| Comparison (§7.7.1), in RunTest and `ping --direct` | One runner per row, which start together | Those of the test: whatever ends it ends every row. A row that fails during the run leaves the others running. The control connection of the rows in Full (§5.6.2) opens before them and closes after the last |
| `gotwamp ping --direct` | One goroutine runs the test and queues its events; another hands them to the printer, so that a slow terminal does not hold up the run | The process. The first interrupt cancels the run, and Stop-Sessions is sent |
| control server | listener goroutine + 1 goroutine per connection (state machine) + 1 reflection goroutine per session | Connection context. On disconnect, the started sessions under it are released after Timeout, the others at once |
| light reflector | 1 receive goroutine per listener. Replies are sent from the same goroutine. 1 goroutine forgets idle flows (§6.6) | daemon context |
| clock monitor | 1 goroutine, 1-second period | daemon context |
| exporter | Prometheus: HTTP server goroutine; JSONL: 1 writer goroutine + buffered channel; OTLP: 1 sending goroutine + buffered channel | daemon context |

Principles:

- Avoid allocations on the hot path (send, receive, reflect). Each run, listener and Full session allocates its packet buffers once and reuses them
- Hand-offs between goroutines use channels. The send goroutine and the receive goroutine of a run share its open windows and their statistics under one mutex, which neither holds while it uses the socket
- Receive goroutines wait in the socket and watch no channel. When a run is cancelled, the read deadline of its socket is set, and a reflector that ends closes its sockets, so that they stop without waiting for a packet
- Sending does not use `time.Ticker`; it aligns to absolute deadlines (`start + i × interval`, or the exponential schedule of §6.5) with `time.Sleep` + a short spin (§6.5)

---

## 5. TWAMP-Control Specification

This chapter is based on RFC 5357 §3 and RFC 4656 §3. For detailed rationale and Errata, see [research/rfc-twamp-protocol.md](research/rfc-twamp-protocol.md) §2, §8, §9.

### 5.1 Transport and Ports

| Item | Specification |
|------|------|
| Transport | TCP. The Server listens on 862/tcp by default (RFC 8545). The port is configurable |
| Interface | Optional. The Control-Client's connection (`interface`) and the Server's listeners (`reflector.control.interface`) can be bound to a network interface or a VRF, together with the test sockets (§6.1) |
| Message boundaries | The first 16 octets determine the type and length. The Server reads 16 octets, branches on octet 0 (Command Number), and reads the rest |
| Partial messages | If a complete message does not arrive within `partial_message_timeout` (default 60s), the connection is closed (RFC 4656 §3 says "several minutes, with 30 minutes as the upper limit") |
| DSCP of the control connection | The Control-Client can set an arbitrary DSCP (`control_dscp`, default 0). The Server SHOULD use the DSCP of the SYN for subsequent packets, but in v0.x gotwampd does not set a DSCP and sends with 0: by the time the server gets the connection, the kernel has sent the SYN-ACK. On Linux `net.ipv4.tcp_reflect_tos=1` makes the kernel do what the RFC asks, SYN-ACK included. The config key `reflector.control.dscp` is reserved (not implemented, §9.2) |
| TCP keepalive | Enabled on both sides (default: idle 120s / interval 5s / count 6, matching the Junos defaults) |

### 5.2 Common Rules

- Multi-byte integers are in network byte order
- MBZ fields are 0 on send and ignored on receive
- HMAC fields (16 octets) are sent as 0 in Unauthenticated mode and are not checked on receive
- In Authenticated / Encrypted / Mixed, control messages from Server-Start onward are encrypted with AES-128-CBC (one chain per direction continues across messages), and HMAC-SHA1 (truncated to 16 octets) is verified. If the HMAC does not match, the connection is closed immediately and a Warn log is emitted (RFC 4656 §6.10). The first HMAC covers the Start-Time block of Server-Start and Accept-Session 0–31 / Request-TW-Session 0–95; each subsequent HMAC covers from just after the previous HMAC up to just before that message's HMAC field (research §3.3; confirmed with golden data and interop with perfSONAR)
- Unknown Modes bits are ignored in both directions (MUST, RFC 4656 §3.1): the Client ignores those of the Greeting, the Server those of the Set-Up-Response, where it also ignores the bits of extensions it did not offer (§5.4). Unknown Accept values are treated as 1 (Failure)

### 5.3 Message Formats

#### Server Greeting (64 octets, Server → Client)

| Offset | Length | Field | gotwampd value |
|--------|------|-----------|---------------|
| 0 | 12 | Unused | 0 |
| 12 | 4 | Modes | OR of the offered security modes (`reflector.control.modes`; by default Unauthenticated only if there is no keys file, all four if there is) and extensions (`reflector.control.extensions`; bits 4–6, 8 and 9 by default) (§5.4). `0` means the connection is refused |
| 16 | 16 | Challenge | `crypto/rand`. Generated even for Unauth |
| 32 | 16 | Salt | `crypto/rand` |
| 48 | 4 | Count | Default 2048 (power of 2, ≥1024). Used as the PBKDF2 iteration count for A / E / M |
| 52 | 12 | MBZ | 0 |

#### Set-Up-Response (164 octets, Client → Server)

| Offset | Length | Field | gotwamp sender value |
|--------|------|-----------|---------------------|
| 0 | 4 | Mode | The selected mode (Client rules in §5.4). If there is no common mode, send Mode `0` and close the connection |
| 4 | 80 | KeyID | 0 for Unauth. For A / E / M, the key identity (UTF-8, up to 80 octets, zero-padded) |
| 84 | 64 | Token | 0 for Unauth. For A / E / M, Challenge(16), AES key(16), and HMAC key(32) encrypted with AES-CBC (IV 0) under the key derived by PBKDF2 |
| 148 | 16 | Client-IV | 0 for Unauth. `crypto/rand` for A / E / M |

#### Server-Start (48 octets, Server → Client)

| Offset | Length | Field | Notes |
|--------|------|-----------|------|
| 0 | 15 | MBZ | |
| 15 | 1 | Accept | 0 = accepted. gotwampd returns 1 for a security mode not offered in the Greeting, for more than one, and for a failed authentication (§5.4). ACL refusal and exceeding the connection limit are signalled not by Server-Start but by a Greeting with Modes=0 (§5.7) |
| 16 | 16 | Server-IV | `crypto/rand` (unused in Unauth, but generated) |
| 32 | 8 | Start-Time | Start time of the gotwampd process (NTP format). 0 when Accept ≠ 0 |
| 40 | 8 | MBZ | |

#### Request-TW-Session (112 octets, Client → Server)

| Offset | Length | Field | gotwamp sender decision rule (§5.9) |
|--------|------|-----------|-----------------------------------|
| 0 | 1 | Command Number | 5 |
| 1 | 1 | MBZ (upper 4 bits) / IPVN (lower 4 bits) | Address family of the control connection. IPv4-mapped IPv6 is normalized to IPv4 (4) |
| 2 | 1 | Conf-Sender | 0 (MUST) |
| 3 | 1 | Conf-Receiver | 0 (MUST) |
| 4 | 4 | Number of Schedule Slots | 0 (MUST), also with an exponential schedule (§6.5): the Server does not learn the schedule |
| 8 | 4 | Number of Packets | 0 (MUST). The packet count is managed locally |
| 12 | 2 | Sender Port | The UDP send port bound beforehand (default: chosen at random from `sender_port_range` 49152–57343 and bound) |
| 14 | 2 | Receiver Port | The requested reflector-side port (default: same value as Sender Port) |
| 16 | 16 | Sender Address | Local address of the control connection. For IPv4, the first 4 octets, with the remaining 12 set to 0 (MUST). All zeros with `zero_addresses` |
| 32 | 16 | Receiver Address | The Server's address. Same as above |
| 48 | 16 | SID | 0 (MUST) |
| 64 | 4 | Padding Length | Configured number of padding octets (default 27, or 64 for A / E. §5.9) |
| 68 | 8 | Start Time | Default: 0 (start immediately). With `start_time: now`, the current time at the moment of sending. With 0, packets are not dropped as "arrived before Start Time" even if the Server's clock lags |
| 76 | 8 | Timeout | Seconds in NTP format. Same value as the loss timeout (default 2s) |
| 84 | 4 | Type-P Descriptor | `DSCP << 24` (upper 2 bits 00, next 6 bits are the DSCP). All zeros for DSCP 0 |
| 88 | 2 | Octets to be reflected (RFC 6038) | `octets_to_reflect` (default 0). Can be non-zero only when Reflect Octets has been negotiated |
| 90 | 2 | Length of padding to reflect (RFC 6038) | `padding_to_reflect` (default 0). Same as above. For the lower bound, see §5.5 Accept 3 |
| 92 | 4 | MBZ | 0 |
| 96 | 16 | HMAC | 0 (Unauth) |

#### Accept-Session (48 octets, Server → Client)

| Offset | Length | Field | gotwampd value |
|--------|------|-----------|---------------|
| 0 | 1 | Accept | 0 = accepted. Refusal reasons are in §5.7 |
| 1 | 1 | MBZ | |
| 2 | 2 | Port | On accept: the Receiver Port actually bound (an alternate port different from the requested one may be returned). On refusal: 0 (MUST) |
| 4 | 16 | SID | `IPv4 address(4) ‖ NTP timestamp(8) ‖ random(4)`. For a session over IPv6, the lower 4 octets of the IPv6 address, also on a host that has an IPv4 address. RFC 4656 §3.5 recommends (SHOULD) an IPv4 address of the host wherever there is one. gotwampd deviates: the SID only has to be unique, which the time and the random part ensure, and an address of another interface is often no more unique (a container bridge) and tells the client about an address it did not connect to |
| 20 | 2 | Reflected octets (RFC 6038) | If Reflect Octets has been negotiated, the requested Octets to be reflected is returned as is, regardless of the Accept value (SHALL). 0 if not negotiated. The Client fails if they do not match (`server did not reflect the octets to be reflected`) |
| 22 | 2 | Server octets (RFC 6038) | 0 (gotwampd does not request any). If Reflect Octets has been negotiated and the Client receives a non-zero value, it places them at the start of the padding of every test packet (MUST, RFC 6038 §4.3), whatever the Length of padding to reflect. If the padding is shorter than 2 octets, the session request fails. Without Reflect Octets the field is MBZ and ignored |
| 24 | 8 | MBZ | |
| 32 | 16 | HMAC | 0 (Unauth) |

#### Start-Sessions / Start-Ack / Stop-Sessions (32 octets each)

| Message | Offset 0 | Offset 1 | 2–3 | 4–7 | 8–15 | 16–31 |
|-----------|----------|----------|-----|-----|------|-------|
| Start-Sessions (C→S) | 2 | MBZ (15) | | | | HMAC |
| Start-Ack (S→C) | Accept | MBZ (15) | | | | HMAC |
| Stop-Sessions (C→S) | 3 | Accept | MBZ | Number of Sessions | MBZ | HMAC |

- Number of Sessions in Stop-Sessions MUST match "the number of sessions that have been started and not yet stopped". On a mismatch, the Server closes the connection. Sessions that REFWAIT ended may be counted or not (§5.7)
- TWAMP has no reply to Stop-Sessions (only RFC 5938's Stop-N-Ack is a reply)
- Fetch-Session (Command 4) does not exist in TWAMP

#### Start-N-Sessions / Start-N-Ack / Stop-N-Sessions / Stop-N-Ack (RFC 5938, 32 + 16N octets each)

Used only on connections that have negotiated Individual Session Control (Modes bit 4).

| Offset | Length | Field | Notes |
|--------|------|-----------|------|
| 0 | 1 | Command Number | Start-N-Sessions 7, Start-N-Ack 8, Stop-N-Sessions 9, Stop-N-Ack 10 |
| 1 | 1 | Accept (Ack only) / MBZ | |
| 2 | 10 | MBZ | |
| 12 | 4 | Number of Sessions (N) | 1 or more |
| 16 | 16 × N | List of SIDs | |
| 16 + 16N | 16 | HMAC | 0 (Unauth) |

- Stop-N-Sessions has no Accept field. Therefore, under ISC, the stop that "invalidates the results", done via the Accept of Stop-Sessions (RFC 5357 §3.8), cannot be sent
- Acks may be sent split by Accept value (RFC 5938 §3.3). The Client matches them per SID and also accepts split Acks. An Ack for an SID that was not requested, or an Ack of a different kind, is a protocol violation and the connection is closed

### 5.4 Modes

| Bit | Value | Meaning | gotwamp v0.x |
|--------|----|------|--------------|
| 0 | 1 | Unauthenticated | **Supported** |
| 1 | 2 | Authenticated | **Supported (M7)**. gotwampd uses `reflector.control.modes` and `keys_file`; the sender uses `security` / `key_id` |
| 2 | 4 | Encrypted | **Supported (M7)**. Same as above |
| 3 | 8 | Mixed (Unauth test / Encrypted control, RFC 5618) | **Supported (M7)**. Same as above |
| 4 | 16 | Individual Session Control (RFC 5938) | **Supported (M7)**. `extensions: [individual_session_control]` |
| 5 | 32 | Reflect Octets (RFC 6038) | **Supported (M7)**. `reflect_octets`. Requested automatically if either `octets_to_reflect` or `padding_to_reflect` is non-zero |
| 6 | 64 | Symmetrical Size (RFC 6038) | **Supported (M7)**. `symmetrical_size` |
| 7 | 128 | IKEv2 Derived (RFC 7717) | Not supported |
| 8 | 256 | DSCP and ECN Monitoring (RFC 7750) | **Supported**. The Server offers it with `dscp_ecn_monitoring` in `reflector.control.extensions`; the sender requests it with the test parameter `dscp_ecn_monitoring`, not with `extensions`. TWAMP Light has no negotiation and takes it from the configuration on each side (§9.2) |
| 9 | 512 | PTPv2 Timestamp (RFC 8186) | **Supported**. The Server offers it with `ptpv2_timestamp` in `reflector.control.extensions`; the sender requests it with the test parameter `timestamp_format: ptpv2`, not with `extensions`. TWAMP Light and STAMP have no negotiation and take the format from the configuration on each side (§8.7) |

- Server: offers the configured security modes (`reflector.control.modes`; if empty, Unauthenticated only when there is no `reflector.control.keys_file`, all four when there is). Offering A / E / M requires a key store (perfSONAR pfs format, identity → passphrase). A configuration that contains no security mode at all is a configuration error. For feature bits, it offers `reflector.control.extensions` (by default all of bits 4, 5, 6, 8 and 9) (the Client is the one that chooses, so offering them does no harm to Clients that do not support them). The offered modes and extensions are written to the startup log. In the Mode of the Set-Up-Response only the security bits (0–3) can make the Server refuse. RFC 4656 §3.1 requires a client to choose one offered mode and to leave the other bits 0, and requires the Server to ignore them; so bits that are unassigned, or that belong to an extension the Server did not offer, are ignored (an Info log names them) and the extension is not in use. Without any security bit the client does not want to go on (RFC 4656 §3.1): the Server closes the connection without Server-Start. If the Set-Up-Response hits any of the following, the Server returns Server-Start Accept = 1, closes the connection, and logs the reason: a security bit that was not offered, more than one security bit, an unknown KeyID, a mismatched Challenge after decrypting the Token (wrong passphrase), or reuse of a Client-IV (the most recent 4096 are remembered). On successful authentication, Info `client authenticated` (mode, key_id)
- Client: among the modes it accepts, selects one offered by the Server in the order **Encrypted > Authenticated > Mixed > Unauthenticated** (same as twping). If there is no common mode, it sends Mode 0, closes the connection, and fails with the error `no common mode`. In an authenticated mode, if Count is less than 1024, it sends Mode 0 and closes the connection (`greeting count too small`). In every mode it closes the connection if Count exceeds `max_pbkdf2_count` (default 32768, RFC 5357 §6)
- `max_pbkdf2_count` is the "configuration control to limit the maximum Count value" of RFC 5357 §6 (SHOULD), a test parameter of the sender: 1024–4,194,304, by default the 32768 that the RFC recommends. A greater Count fails the run in stage `greeting` with the reason `greeting_count` (§9.5), without a Set-Up-Response. The limit protects the Client: in the authenticated modes a Server makes it compute Count iterations, which cannot be interrupted (13 ms for 32768 and about 0.9 s for 4,194,304 on a current CPU, hence the upper bound). No Server is known to need more than the default (perfSONAR's is 2048). The limit need not be a power of 2, though Count is one. The Count that gotwampd offers as a Server is `reflector.control.pbkdf2_count`, at most 32768, since clients by default refuse more
- In Mixed, the control connection is protected as Encrypted, and test packets are sent in the Unauthenticated format (RFC 5618)
- Feature bits: of the requested extensions (`extensions`, `dscp_ecn_monitoring`, and `timestamp_format: ptpv2`), the Client sets in the Set-Up-Response Mode, and uses, only those the Server offered. Extensions that were not offered are not used, and the measurement continues (it does not fail); without bit 8 the results have no `dscp_reflected` / `ecn_reflected`, and without bit 9 both directions use the NTP format. The run reports them as skipped (§9.5 `Negotiation`), and `gotwamp ping` warns (§10.3). However, if `octets_to_reflect` / `padding_to_reflect` is specified and Reflect Octets is not offered, it is an error before the Request (`extension_not_offered`, §9.5)
- Required extensions (`require_extensions`): the Client asks for them as for the others. If the Server Greeting lacks one of them, the Client sends Mode 0, closes the connection, and fails in stage `greeting` with the error `extension not offered`, which names the missing ones and what the Server offers. No session is requested and no test packet is sent
- PTPv2 Timestamp (RFC 8186 §2.2): the bit is about the timestamps of the Session-Reflector; the format of the Session-Sender's own is its local decision. gotwamp ties the two together. With `timestamp_format: ntp` (default) the Client leaves the bit clear, also where the Server offers it ("a configuration knob to bypass the timestamp format negotiation", §2; Erratum 8662 makes setting the bit depend on the wish of the Session-Sender), and both ends use NTP. With `ptpv2` the Client sets the bit where it is offered and both ends use PTPv2; where it is not offered, the Server "can use and interpret only the NTP timestamp format" (§2), so both directions fall back to NTP and the run reports `ptpv2_timestamp` as skipped. The knob works in one direction only: neither end has a setting that uses PTPv2 where the bit was not negotiated, which the MAY of §2 would also allow. `require_extensions: [ptpv2_timestamp]` fails instead. On the Server the bit decides the format of every reply of the session, whatever the Z bit of the received packets. The bit concerns test packets only: the timestamps of the control messages stay in the NTP format
- When loading the key store, duplicate identities, non-hexadecimal or empty passphrases, text passphrases with a newline, and identities exceeding 80 octets are reported as errors with line numbers. Errors quote neither column, since the operator may have swapped them
- Passphrases: RFC 5357 §3.1 wants NVT ASCII (RFC 5198 Appendix B) with no newline (CR or LF, MUST NOT) and no control characters (SHOULD). A passphrase that is printable ASCII text except for a CR or LF is refused when the key store is loaded: it is the typical slip of `echo secret | xxd -p`. **Other octets are accepted, which deviates from the RFC**: the pfs format holds hexadecimal, perfSONAR's daemon and tools use any octets it holds, and a random binary key, which is stronger than text, contains a CR or LF by chance (about one key of 32 octets in five). A file that works between perfSONAR hosts must not stop gotwampd for that. The restriction of the RFC serves peers that take the passphrase as text; for those, use printable ASCII. perfSONAR's `pfstore` cannot write a newline

### 5.5 Accept Values

| Value | Meaning | When gotwampd returns it |
|----|------|---------------------|
| 0 | OK | |
| 1 | Failure, reason unspecified | Security mode not offered, or failed authentication (Server-Start, §5.4), Stop/Start consistency error |
| 2 | Internal error | Socket creation failure, etc. |
| 3 | Some aspect of request is not supported | Unexpected Command Number (§5.7), Conf-* ≠ 0, Slots/Packets ≠ 0, IPVN ∉ {4,6}, IPVN differs from the address family of the control connection, a Receiver Address that is not one of the host (§5.8), one of the two addresses IPv4-mapped and the other IPv6, with `sender_address: peer` a non-zero Sender Address that is not the control connection's peer (§6.4.1), bits other than DSCP in Type-P, Padding Length exceeding the limit (`max_padding`), in Full `header length + Padding Length > max_packet_size` (a length that cannot be reflected; header length is 14 for Unauth and Mixed, 48 for A / E; with Symmetrical Size, 41 (42 with DSCP and ECN Monitoring) / 112 respectively; §6.4), violation of the RFC 6038 padding lower bound, which applies when Reflect Octets has been negotiated (with L as Length of padding to reflect, 0 included, Padding Length ≤ L; if not Symmetrical Size, additionally Padding Length < 27 + L, or 64 + L for A / E; errata EID 6409. DSCP and ECN Monitoring does not change these bounds, as RFC 7750 §2.2.2 has only a SHOULD of 28 octets: in Unauth and Mixed the reply grows instead (§6.4 step 5). The exception is both together with Symmetrical Size in Unauth and Mixed: < 2 + L. **This deviates from RFC 6038 §4.3**, by whose letter a Padding Length of 27 + L to 29 + L has to be refused there, as it cannot give packets of equal length. It would then also refuse the 28 octets that RFC 7750 §2.2.2 recommends; that RFC did not update the bound). In Full also, with Reflect Octets, a reply that would exceed `max_packet_size` (44 + L with DSCP and ECN Monitoring in Unauth and Mixed) |
| 4 | Permanent resource limitation | Configured limit (max_sessions_per_connection) reached |
| 5 | Temporary resource limitation | No free port, daemon-wide session limit reached, session limit of the client address reached (max_sessions_per_source) |

The Client treats every non-zero value as a failure and records the value in the result (`run_error.accept`, with the reason `rejected`, §9.5).

### 5.6 Control-Client State Machine

```
 CLOSED --connect--> GREETING_WAIT --Greeting(64)--> SETUP_SENT --Server-Start(48)--> IDLE
   IDLE --Request-TW-Session--> ACCEPT_WAIT --Accept-Session(48)--> IDLE
   IDLE --Start-Sessions--> START_ACK_WAIT --Start-Ack(32)--> ACTIVE
   ACTIVE --(all packets sent + timeout elapsed)--> STOP_SENT --Stop-Sessions--> CLOSED
   any --error/timeout--> CLOSED
```

| State | Input | Action | Next state |
|------|------|------|--------|
| CLOSED | Run start | TCP connect (within `control_timeout`). Set DSCP if needed | GREETING_WAIT |
| GREETING_WAIT | Greeting received | Modes==0 → fail `server refused`. No common mode → send Mode 0, fail `no common mode`. Authenticated mode with Count<1024 → send Mode 0, fail `greeting count too small`. A required extension not offered → send Mode 0, fail `extension not offered`. Count > `max_pbkdf2_count` (default 32768) → fail `greeting count too large`. OK → send Set-Up-Response (the chosen mode; for A / E / M with KeyID, Token, Client-IV) | SETUP_SENT |
| SETUP_SENT | Server-Start received | Accept≠0 → fail `server-start accept=N`. Record Start-Time | IDLE |
| IDLE | Session request | Bind the Sender Port, then send Request-TW-Session | ACCEPT_WAIT |
| ACCEPT_WAIT | Accept-Session received | Accept≠0 → fail `accept-session accept=N` (the connection is closed). Port differs from the request → adopt it if `accept_alternate_port` (default true), fail if false. Record SID. Point the UDP socket at (server addr, Port) | IDLE |
| IDLE | All sessions accepted | Send Start-Sessions | START_ACK_WAIT |
| START_ACK_WAIT | Start-Ack received | Accept≠0 → fail. Start the Session-Sender (start time = max(now, Start Time)) | ACTIVE |
| ACTIVE | Sending complete + loss timeout elapsed, or abort (SIGTERM / RPC cancel) | Send Stop-Sessions (Accept 0, Number of Sessions = number started), TCP close | CLOSED |
| ACTIVE | TCP disconnect detected | End the run as `control lost`. Results collected so far are saved with the `invalid=true` flag | CLOSED |
| any | Read timeout (`control_timeout`, default 15s) | Fail `control timeout in <stage> (after <timeout>)` (e.g. `control timeout in greeting (after 15s)`; stage uses the same names as `RunError.stage`), TCP close | CLOSED |

- While ACTIVE, nothing is sent on the control connection (RFC 4656 §3.4). However, reception continues in order to detect disconnection by the Server
- The default is one control connection and one session per run. Monitoring sessions that ask for it share one connection (§5.6.1), and so do the rows of a comparison (§5.6.2)
- There is a setting to wait `end_delay` (default 0s; twping uses 1s) before sending Stop-Sessions. Loss of the control connection also ends the wait. The summary of a bounded run is reported after Stop-Sessions, and is invalid when the control connection was lost or Stop-Sessions failed

Client behavior when Individual Session Control (RFC 5938) has been negotiated:

- Use Start-N-Sessions / Stop-N-Sessions instead of Start-Sessions / Stop-Sessions (commands 2 / 3) (MUST NOT in RFC 5938 §3.1). Calling Start / Stop during ISC is a state error (`ErrState`)
- Request-TW-Session and Start-N / Stop-N can be sent even while ACTIVE. During each exchange, disconnect monitoring is paused, and it resumes when the exchange finishes
- If a Request-TW-Session is refused, the connection is not closed (because other sessions are running). This is an exception to "the connection is closed" in ACCEPT_WAIT in the table above
- If some sessions are refused in a Start-N-Ack, return the sessions that could be started together with an error carrying the Accept value
- Because Stop-N-Sessions has no Accept field, a stop that "invalidates the results" cannot be sent even for an aborted run (§5.3)
- A run on a connection of its own starts and stops its one session with Start-N / Stop-N

When the test socket fails while sessions run, the Stop-Sessions has Accept 1, for which RFC 5357 §3.8 says that the results SHOULD be considered invalid. gotwamp deviates: the run fails with a run error (stage `test`), and its results are marked aborted (`aborted_run`, §7.7), not invalid. They hold for the packets sent until then, and `invalid` tells a failure of the control connection, which has another exit code (§10.4). Only the failed run of a periodic monitoring session is marked invalid as well.

#### 5.6.1 Sharing a Control Connection

Monitoring sessions of gotwampd to the same peer can run on one control connection instead of one each. It is opt-in: only sessions with the same `control_group` (§9.2) share, and without the key nothing changes. An ad hoc measurement never joins one of these connections. ADR 0027 has the reasons.

**What has to be the same.** A connection serves sessions that agree on everything that belongs to it: the address and port of the Server after name resolution, the source address and `interface`, `security` with `key_id` and the key itself, `control_timeout`, `max_pbkdf2_count`, `control_dscp`, and the extensions requested and required (`extensions`, `require_extensions`, `dscp_ecn_monitoring`, `timestamp_format`, and Reflect Octets where `octets_to_reflect` or `padding_to_reflect` asks for it), since the Set-Up-Response chooses them once. What belongs to a test session may differ: the DSCP, the padding, the ports, the packets and their timing, `timeout`, `end_delay`, `zero_addresses`, `start_time` and `accept_alternate_port`.

**Individual Session Control is needed.** Without it a connection has one Start-Sessions and one Stop-Sessions for all its sessions (RFC 5357 §3.7, §3.8). A session with a `control_group` requests it by itself. When the Server does not offer it, each run has a connection of its own, as without the key. The next run asks again. `require_extensions: [individual_session_control]` fails instead (§5.4).

**The sessions are independent** (RFC 5938 §4.1). Each run requests, starts and stops its own SID. A connection answers one command at a time, so the commands of the sessions wait for each other: stops go first, then starts, then requests. Stops that wait together go into one Stop-N-Sessions, starts into one Start-N-Sessions. The next command is sent only after the acknowledgement of the last (RFC 5938 §3.2 would allow more). A request or a start whose turn does not come within `control_timeout`, because the Server is slow over the commands of the others, fails its run (`control timeout in STAGE: the shared control connection is busy`, reason `CONTROL_TIMEOUT`); the connection stays. A run that ends, is aborted, or whose session is stopped, deleted or redefined leaves the connection with a Stop-N-Sessions for its SID. A session that the client declines (`accept_alternate_port: false`) is stopped the same way, where a connection of its own is closed. If a run ends while the Server still owes an answer, the exchange goes on for the others, and a session accepted for the run that is gone is stopped. A stop waits at most 2 seconds, as on a connection of its own (§5.6): a run that ends while the Server takes longer than that over the command of another session has its results marked invalid, as after a Stop-Sessions that failed, and its session is stopped once the Server has answered.

**When a session gets a connection of its own** (state `SEPARATE`, §9.5), the log says why, once until the reason changes:

| Reason | When |
|------|------|
| `NO_INDIVIDUAL_SESSION_CONTROL` | The Server does not offer Individual Session Control |
| `MISMATCH` | The group has a connection that other sessions use, and this session differs from it in the settings above. The detail names them. In the configuration file such a difference is an error where the file shows it (§9.2); it remains possible with host names and with sessions of the API |
| `CONNECTION_FULL` | The Server refused the session with Accept 4 (its limit of sessions per connection, §5.5; gotwampd counts sessions during their Timeout after the stop as well). The run then connects anew |

**Loss.** If the Server closes the connection, or an exchange on it fails (no answer within `control_timeout`, an invalid message), it is gone for every session on it. Each run under way stops sending at once, closes its test socket, and ends with the results so far marked invalid and a run error that names the cause (`CONTROL_LOST`, or `CONTROL_TIMEOUT` when the Server did not answer). Each session then goes on by its own schedule (§9.3); the first run opens the next connection, and the others join it. A connection that could not be opened fails every run that waited for it.

**A session without replies.** A Server ends a session that no test packet reaches for its REFWAIT (900 seconds by default, any other value at its choice), and does not tell the client (§5.7). With a connection of its own, the session recovers from an outage by the loss of that connection: without a session it stays idle until SERVWAIT, the Server closes it, and the next run connects anew. A shared connection stays open for the other sessions, and the session would report 100% loss for good, also once the path works again. So a **continuous** run on a shared connection ends once its latest windows had no reply at all, and are as many as fit in 10 minutes, or one if a window is longer (10 windows of 1 minute, 2 of 4 minutes, 1 of 6 minutes or more):

- It leaves the connection as any run does, with a Stop-N-Sessions for its SID, which gotwampd acknowledges although REFWAIT has ended the session (§5.7). The other sessions go on. The run error has the stage `test`, no reason, and the message `no reply for 10m0s, the server may have ended the session`, with the time of these windows; the next run starts after 5 seconds (§9.3), and requests a new session on the same connection
- **The outage stays visible**: the completed windows report their loss and are valid. Only the window under way is aborted
- Each run counts anew, so a session of a path that stays down asks for a new session no more often than that: once in 10 minutes with a window of 1 minute, once in 6 with one of 6 minutes
- The bound is fixed. The last reply can have come at the start of the window before those, so the run ends 10 minutes and a window after it at the latest, and with a window of more than 10 minutes two windows after it. With a `window` of up to 7 minutes that is no more than about 900 seconds, so that at a Server with the default REFWAIT the session has not ended yet, or has just been replaced, when the path comes back, and the measurement goes on at once. With a longer window, or a shorter REFWAIT at the Server, the path can be back before the session is replaced, and the loss is reported until then
- A run with a number of packets does not end this way: the next run of a periodic session has a session of its own anyway

**Lifetime.** The connection opens with the first run that needs it, and stays open between runs, so that periodic sessions find it again. It closes

- at once when none of its sessions is left: stopped, deleted, or redefined to use another
- 10 minutes after the end of the last run on it. This is below the default SERVWAIT of 900 seconds (RFC 5357 §3.1), so that normally the client ends the connection, not the Server. The bound is fixed. A session with a longer `frequency` connects anew for each run

A Server with a shorter SERVWAIT closes an idle connection earlier. The client watches for that also between runs; no result is affected, and the next run connects anew. If an open connection turns out to be lost at the very moment a run that joined it asks for its session, the run connects once more before it fails, except when the Server did not answer in time.

#### 5.6.2 The Control Connection of a Comparison

The rows of a comparison (§7.7.1) in Full start together and end together, which is what RFC 5357 has for several sessions on a connection. They use one control connection, with nothing beyond RFC 5357 asked of the Server. ADR 0031 has the reasons.

- One Request-TW-Session per row, one after the other; one Start-Sessions once all are accepted (§3.7); and one Stop-Sessions, whose Number of Sessions is that of the rows (§3.8). If the user asks for `individual_session_control`, one Start-N-Sessions and one Stop-N-Sessions with all SIDs take the place of commands 2 and 3 (§5.4)
- What belongs to the connection is the same for all rows: the security mode and key, the source, `control_timeout`, the extensions, and `control_dscp`, which marks the control packets and never follows the DSCP of a row. What differs is in each request: the DSCP in the Type-P Descriptor, the padding, the Sender Port, and with Symmetrical Size or Reflect Octets what follows from the padding
- **A row that ends early**, because its socket fails, stops sending and closes its socket. Its session stays at the Reflector until the common Stop-Sessions, since a single one cannot be stopped; the other rows go on. When the test is stopped, or the last row has ended, the one Stop-Sessions is sent. Its Accept is 0 unless every row failed: another value declares the results of all sessions invalid (RFC 5357 §3.8)
- **Loss of the connection** ends every row at once, with results marked invalid, as in §5.6, also of a row that has ended and waits for the Stop-Sessions. A Stop-Sessions that fails invalidates the results of all rows too
- **Separate connections.** If the Server accepts at least one session and then refuses another one, or closes the connection in answer to its request, its limit may be one of sessions per connection. The connection is closed, and the rows are set up once more with a connection each, at the same time. Before that, the client ends its side of the refused connection and waits up to 1 second until the Server has closed it, or until the test is stopped: a Server that limits the connections or sessions of a client address to the number of rows would otherwise still count it. Nothing has been sent by then. The result has the number of connections and the answer of the Server (`control_connections`, `control_separate`, §9.5). If that fails too, the test fails with its error, whose message has the first answer as well
- There is no second attempt when the first request is refused, after Accept 3, which is about what was asked for ("some aspect of request is not supported", RFC 4656 §3.3) and would be the same on another connection, after a `control_timeout`, and when Start-Sessions is refused

### 5.7 Server State Machine

```
 LISTEN --accept--> GREETING_SENT --Set-Up-Response--> STARTED --(send Server-Start)--> REQUEST_WAIT
   REQUEST_WAIT --cmd 5--> (send Accept-Session) --> REQUEST_WAIT
   REQUEST_WAIT --cmd 2--> (send Start-Ack, start reflecting) --> ACTIVE
   ACTIVE --cmd 3--> (release after Timeout) --> REQUEST_WAIT
   ACTIVE --REFWAIT expired for all sessions--> REQUEST_WAIT
   REQUEST_WAIT --SERVWAIT expired--> CLOSED
   any --invalid message / disconnect--> CLOSED
```

| State | Input | Action | Next state |
|------|------|------|--------|
| LISTEN | TCP accept | ACL check (if refused, send a Greeting with Modes=0 and close). Same if a connection limit is reached (`max_connections`, or `max_connections_per_source` for the client address). Send Greeting. Start `setup_timeout` and SERVWAIT | GREETING_SENT |
| GREETING_SENT | Set-Up-Response (164) | No security bit in Mode (Mode 0) → close. Security mode not offered or more than one, or A / E / M authentication failure (§5.4) → Server-Start Accept=1 → close. OK → Server-Start Accept=0 (for A / E / M, subsequent control messages are encrypted and HMAC-verified) | REQUEST_WAIT |
| GREETING_SENT | The complete Set-Up-Response has not arrived `setup_timeout` (default 30s) after the accept, or SERVWAIT if that is shorter | close | CLOSED |
| REQUEST_WAIT | cmd 5 (Request-TW-Session) | Validate (Accept 3 conditions in §5.5). If Sender Address is 0, use the peer address of the control connection. With `sender_address: peer`, any other address than that peer gets Accept 3 (§6.4.1). Allocate the Receiver Port (§5.8), bind the UDP socket, generate the SID, send Accept-Session | REQUEST_WAIT |
| REQUEST_WAIT | cmd 2 (Start-Sessions) | If there are no accepted sessions, Start-Ack Accept=1. Otherwise, make all sessions ACTIVE and send Start-Ack Accept=0. Stop SERVWAIT, start REFWAIT for each session | ACTIVE |
| REQUEST_WAIT | cmd 3 (Stop-Sessions) | If Number of Sessions is 0, ignore it and continue. If ≠0, invalid → close | REQUEST_WAIT / CLOSED |
| REQUEST_WAIT | Other Commands (0,1,4,6,7–10,11,unknown) | Send Accept-Session Accept=3, then close because the length is unknown | CLOSED |
| REQUEST_WAIT | SERVWAIT (default 900s) expired | close | CLOSED |
| ACTIVE | cmd 3 | Number of Sessions ≠ number started → close (sessions that REFWAIT ended: see below). Match → move each session to DRAINING (keep reflecting for Timeout, ignore afterwards) and resume SERVWAIT | REQUEST_WAIT |
| ACTIVE | Anything other than cmd 3 | Send Accept-Session Accept=3 (an unexpected Command Number, RFC 5357 §3.5), then close | CLOSED |
| ACTIVE | REFWAIT (default 900s) expired for all sessions | Release sessions, resume SERVWAIT | REQUEST_WAIT |
| any | TCP disconnect / read error | Release the accepted sessions at once, and the started ones after Timeout elapses | CLOSED |

- After Stop-Sessions, a new Request-TW-Session is accepted on the same connection (the RFC does not state this explicitly, but this matches OWAMP semantics and the behavior of the Junos client (which keeps using the same connection with test-count 0))
- Test session states: `ACCEPTED` (SID issued, socket bound) → `ACTIVE` (reflecting) → `DRAINING` (reflecting after Stop until Timeout) → `RELEASED`. `ACTIVE → RELEASED` happens when REFWAIT expires
- After Stop-Sessions or a disconnect a session reflects for its Timeout, **but for REFWAIT (`refwait`, default 900s) at most**. RFC 5357 §3.5 sets no limit; gotwampd deviates because Timeout comes from the client, unauthenticated in the default mode, and can be 2^32 s, which would hold the session and its socket for good (RFC 4656 §6.5). perfSONAR's twampd caps it at its REFWAIT too
- Stop-Sessions after REFWAIT: the client is not told when REFWAIT ends a session, and RFC 5357 §3.8 has it count every session it has not stopped itself. So the Number of Sessions is accepted with the sessions that REFWAIT ended since the last Stop-Sessions, all of them, or without them; also in REQUEST_WAIT, when none is left. Any other number closes the connection
- A client that keeps the connection open for other sessions therefore has to find out by itself that REFWAIT ended one: §5.6.1 has what gotwamp does
- Test packets that arrive before Start-Sessions are not reflected (unspecified in the RFC; interpreted conservatively). From Start-Sessions onward, packets that arrive before the Start Time of the Request-TW-Session are also reflected by default (§6.4, CMP-26)

Server behavior on connections that have negotiated Individual Session Control (RFC 5938):

| State | Input | Action |
|------|------|------|
| REQUEST_WAIT / ACTIVE | cmd 5 | Accepted even while ACTIVE (reflection of other sessions continues) |
| REQUEST_WAIT / ACTIVE | cmd 7 (Start-N-Sessions) | Start the accepted-but-not-started sessions and send Start-N-Ack Accept=0. Unknown SIDs and already-started sessions get Accept=1 in a separate Start-N-Ack (split by Accept value). If even one session is started, stop SERVWAIT |
| REQUEST_WAIT / ACTIVE | cmd 9 (Stop-N-Sessions) | Move started sessions to DRAINING (reflecting for Timeout), release accepted-but-not-started sessions, and send Stop-N-Ack Accept=0. Unknown or already-stopped ones get Accept=1, but for the first stop of a session that REFWAIT ended, which gets Accept=0: as with Stop-Sessions above, the client is not told, and its results are as valid as without the extension. Of these the Server remembers the last `max_sessions_per_connection` of the connection. Once all sessions have stopped, resume SERVWAIT |
| any | cmd 7 / 9 with N = 0, or N > `max_sessions_per_connection` | Protocol violation → close |
| any | cmd 2 / 3 | Unexpected here (RFC 5938 §3.1): send Accept-Session Accept=3, then close |

- On connections that have not negotiated ISC, commands 7–10 are handled as before: send Accept-Session Accept=3 and close
- The per-connection receive buffer is `max(164, 32 + 16 × max_sessions_per_connection)` octets (default 288)

### 5.8 Receiver Port Allocation (Server)

1. If the requested Receiver Port is non-zero and can be bound, use that value (`honor_requested_port: true`, default). A port below 1024 is used only if it is 862 or lies in `test_port_range`: gotwampd may have the privilege to bind such ports (§9.10), which other services of the host use
2. If it cannot be used, or the request is 0, pick at random from `test_port_range` (default `20000-29999`) and scan until a bind succeeds. Return the alternate port with Accept=0 (permitted by RFC 5357 §3.5)
3. If there is no free port in the range, Accept=5, Port=0

**Port 862/udp** (RFC 8545 §5): a client that requests it gets it when it is free, subject to step 1. Its use is OPTIONAL in Full, and gotwampd never picks it by itself unless `test_port_range` contains it. gotwampd opens one socket per Full session, so one session at a time has the port at an address, until the Timeout after its Stop-Sessions, and none has it while a Light listener holds it, as in the default configuration. The other sessions get an alternate port, which RFC 8545 §5.1 permits, so a firewall in front of a Full reflector must let `test_port_range` through as well.

The bind address is the same address, in the same address family, as the local address of the control connection (if a Receiver Address is specified it takes precedence, but if it is not an address of the local host, Accept=3). Multicast addresses, 255.255.255.255, the unspecified address (IPv4-mapped; all zero is "not specified") and the broadcast addresses of the host's own networks are not addresses of a host either and get Accept=3, although the kernel would bind a socket to them: a reply has to come from the address that the packet was sent to, and a multicast one would open the session on every address of the host. The broadcast addresses are those that follow from the addresses and prefix lengths of the interfaces. One set by hand to another value (`ip address add ... broadcast ADDRESS`), and that of the network of a point-to-point peer, are not recognized: a session on one is accepted, although no reply can come from that address.

### 5.9 Request-TW-Session Field Decision Rules (Client)

| Field | Default | Config key | Notes |
|-----------|------|---------|------|
| Sender Port | Chosen at random from `sender_port_range` (default 49152–57343) and bound | `sender_port`, `sender_port_range` | The range is the intersection of 862 or 49152–65535, accepted by SR Linux / Junos Evolved, and the IOS-XR upper limit of 57343. If the peer defines test-sessions by 4-tuple, pin it with `sender_port` |
| Receiver Port | Same value as Sender Port | `receiver_port` | Same behavior as twping / Junos. Requesting `862` is also possible (RFC 8545) |
| Sender/Receiver Address | Addresses of both ends of the control connection | `zero_addresses` | Set to 0 for NAT traversal (equivalent to twping `-Z`) |
| Padding Length | 27 (Unauth / Mixed), 64 (A / E) | `padding` | 0–9000. To make the length equal to the reflected packet, 27 or more for Unauth / Mixed and 64 or more for A / E. When neither the test nor `sender.defaults` specifies it, the default is the smallest such value for the security mode of the test: 41 octets both ways, or 112 for A / E (ADR 0015). A specified value is always used as it is, including 0 and 27 (27 with A / E is asymmetric: sender 75 octets, reflector 112 octets; the measurement itself is still correct). `sender.Config.Padding` of the sender package is always taken as given |
| Start Time | 0 | `start_time` (`zero` / `now`) | twping sends the real time (now + delay), but on a Server that enforces Start Time, packets are dropped as arriving before Start Time if the clock lags (SR Linux's `enforce-test-session-start-time` defaults to true). 0 means immediate. The gotwampd reflector does not enforce it by default (§6.4, CMP-26) |
| Timeout | 2s | `timeout` | Shared with the loss timeout |
| Type-P | DSCP 0 | `dscp` | 0–63. Names such as `ef`, `af41`, `cs5` are also accepted |
| Modes feature bits | None | `extensions` (`individual_session_control` / `reflect_octets` / `symmetrical_size`) | Full only. `dscp_ecn_monitoring` requests bit 8. Only those offered by the Server are used, and those of `require_extensions` must be (§5.4) |
| Octets to be reflected / Length of padding to reflect | 0 / 0 | `octets_to_reflect` / `padding_to_reflect` (0–65535) | Full only. If either is non-zero, Reflect Octets is requested. `padding_to_reflect` must be smaller than `padding`, and if not Symmetrical Size, `padding` ≥ 27 + L (64 + L for A / E). With `dscp_ecn_monitoring` in Unauth and Mixed the same bound applies, and 30 + L is recommended: it makes both directions the same length (§6.4 step 5). With Symmetrical Size it needs 2 + L. The bounds apply whenever Reflect Octets is in use, also with L = 0 (`extensions: [reflect_octets]` alone): with a shorter `padding` the run fails in stage `request`, without a request being sent |

### 5.10 Error Handling and Robustness

- The Server applies `partial_message_timeout` to reads on each connection, and closes the connection immediately on an HMAC check failure (after Auth is introduced) or an invalid length
- The Set-Up-Response as a whole must arrive within `setup_timeout` (default 30s) of the accept, however slowly its octets come; `partial_message_timeout` does not extend this. Otherwise a peer that sends nothing after the Greeting would hold a connection slot for SERVWAIT without having authenticated
- The Server limits the number of connections (`max_connections`, default 64), concurrent connections per client address (`max_connections_per_source`, default 0 = no limit), sessions per connection (`max_sessions_per_connection`, default 16), daemon-wide sessions (`max_sessions`, default 1024), and sessions per client address (`max_sessions_per_source`, default 0 = no limit) (the resource-limiting requirement of RFC 4656 §6.5)
- `max_sessions_per_source` counts the sessions of a client address over all its control connections, for as long as each holds a slot of `max_sessions`: from Accept-Session until its release, so also the sessions that reflect for their Timeout, at most REFWAIT, after Stop-Sessions or the end of their connection. Without it, one client can take every slot with sessions that it leaves behind. The client address is that of the control connection, not the Sender Address of the request. A Request-TW-Session beyond the limit is refused as for `max_sessions`: Accept=5, the connection stays open, and the log record `control server: request refused` names the limit and the source
- The limits per client address count an IPv6 client by its prefix of `reflector.ipv6_source_prefix` bits (default 64, §9.9)
- RFC 4656 §6.5 also asks for a limit on the use of **network capacity**, on by default with a conservatively low value (MUST). What bounds it in Full are the limits above, the size limits below, and the reflector itself: at most one reply per packet received from the Sender Address, no longer than that packet (above the length of the reply header, §6.4), and none after Stop-Sessions + Timeout or REFWAIT. So a client cannot make gotwampd send more packets than it is sent. `reflector.control.rate_limit_pps` also limits the packet rate of each Full test session, but **it is off by default (0)**, so the requirement is met in part only: a low default would drop the packets of measurements that work today. Restrict who may connect with `reflector.control.acl`, or set the limit
- `reflector.control.rate_limit_pps: N` (1–100,000,000 packets per second; 0 = no limit) works as follows:
  - **On received packets.** The Request-TW-Session of TWAMP has neither a send schedule nor a number of packets (RFC 5357 §3.5), so the Server cannot compute the capacity a session needs and refuse it, as RFC 4656 §6.5 suggests. The Session-Reflector limits the packets as they arrive (§6.4 step 3)
  - **A token bucket per test session**, as `reflector.light.rate_limit_pps` has per source (§6.6). It holds N tokens, one second of the rate, and is full when the session starts; it gains N tokens per second, by the receive times (T2). Each packet that is about to be reflected takes one token. So a session gets at most N + N × t replies in any t seconds. When the clock is set back by more than a second the bucket gains nothing for that step and goes on from the new time. A receive time up to a second before the last one changes nothing: it may be the order in which packets were read, and no span of time gives tokens twice
  - **A packet without a token is dropped**, counted under the drop reason `rate_limit` (§9.6, `kind="full"`), like any other dropped packet: it is not reflected, takes no Reflector Sequence Number and does not extend REFWAIT. The Session-Sender sees it as lost, and because the Sequence Numbers have no gap, as lost on the forward path. Choose N above the rate of the fastest measurement, at least twice for low rates and exponential schedules (§6.5)
  - **Only packets of the Session-Sender take tokens.** Those that fail the HMAC, come from another source, or arrive before Start-Sessions or after Timeout are dropped for their own reason first. In the unauthenticated modes a forged packet with the Sender Address does take one
  - **The limit is per session**, the same for every session and client. The capacity of all of Full is bounded by `max_sessions` × N packets per second of up to `max_packet_size` octets each way
- RFC 4656 §6.5 recommends (SHOULD) separate limits for authenticated and unauthenticated users. gotwampd applies the same limits to all: an operator who wants to treat them differently offers only the authenticated modes (`reflector.control.modes`) or narrows the ACL
- The upper limit of Padding Length is `max_padding` (default 9000, at least 1). Exceeding it gives Accept=3. In Full, a request with `14 + Padding Length > max_packet_size` is also given Accept=3 (with both at their defaults, 8987–9000 fall into this; if accepted, every packet would be dropped for exceeding the length)
- Fuzz tests ensure that invalid control messages do not cause a panic. No tests send malformed packets to other vendors' equipment (because of DoS vulnerabilities such as Cisco CVE-2025-20154)

---

## 6. TWAMP-Test Specification

This chapter is based on RFC 5357 §4 and RFC 4656 §4. Rationale: research/rfc-twamp-protocol.md §4–§7.

### 6.1 Transport and IP Layer

| Item | Specification |
|------|------|
| Transport | UDP. The Session-Sender sends and receives on the Sender Port; the Session-Reflector sends and receives on the Receiver Port |
| TTL / Hop Limit | The Sender sends with 255 (SHOULD). `ttl` can change it to 1–255 (for comparison with, e.g., the Junos client default of 64). The Reflector replies with 255 |
| DSCP | The Sender sets Type-P (the configured `dscp`) via IP_TOS / IPV6_TCLASS. The Reflector follows the policy in §6.4. ECN is always Not-ECT (00) |
| Source verification | The Sender accepts reflected packets only from (reflector address, Receiver Port). For the Reflector, see §6.4 / §6.6 |
| Socket | One socket per session. No `connect()`; `sendmsg`/`recvmsg` are used so that ICMP errors do not make reads fail (the same decision as perfSONAR) |
| Interface | None by default: the routing table decides. A socket can be bound to a network interface or a VRF (§6.1.1) |
| Broadcast | Test sockets may not send to broadcast addresses (SO_BROADCAST is cleared, which package net sets on every UDP socket). A reflector therefore does not answer a packet whose source was forged to be the broadcast address of a link, where every host of it would get the reply; `sendmsg` fails with EACCES, which counts as a send error. A measurement towards a broadcast address sends nothing for the same reason, and every packet of it is a `send_error` (§6.5); its replies would have come from other addresses than the target and been dropped (Source verification) |
| Receive buffer | SO_RCVBUF is set to `reflector.read_buffer` (Light listeners and Full session sockets) or `sender.read_buffer` (default 1MiB each). The kernel silently caps it at `net.core.rmem_max`; SO_RCVBUFFORCE is not used. gotwampd compares the size granted with the size requested on a probe socket and logs once per setting (a Warn when the setting was written, Info when it is the default 1MiB), naming `net.core.rmem_max` and the value needed, at startup and when a reload changes `sender.read_buffer` (which also returns it as a warning). Roles that are off are not checked |
| Fragmentation, DF bit | By default DF is not set, and the sending host fragments a packet above its MTU (some devices do not reflect fragmented packets, so keeping padding within the MTU is the user's responsibility. The CLI warns above 1472 octets, 1452 over IPv6). `dont_fragment` forbids it (§6.1.2) |

#### 6.1.1 Binding to an Interface

A test, the TWAMP-Control server and each Light listener can name a network interface. Their sockets are bound to it with `SO_BINDTODEVICE` before `bind()` and `connect()`: they receive only what arrives on that interface, and send through it whatever the main routing table says. The option of twping is `-B`.

| Role | Setting | Sockets |
|------|------|------|
| Sender | `interface` (`sender.defaults` and `sender.sessions[]`), `TestSpec.interface`, `gotwamp ping -B, --interface` | The TWAMP-Control connection and the test socket |
| Reflector, Full | `reflector.control.interface` | Every listener of `reflector.control.listen`, the connections it accepts, and the test sockets of their sessions |
| Reflector, Light | `reflector.light.listeners[].interface` | That listener |

- **VRF**: name the VRF device (its master, e.g. `vrf-blue`), not one of its member interfaces. Its sockets then use the routing table of the VRF and receive what arrives on any of its members. A member can be named too, which narrows the sockets to that member. A socket without an interface belongs to the default VRF. The sysctls `net.ipv4.tcp_l3mdev_accept` and `udp_l3mdev_accept` need not be set and should stay 0: with 1 the kernel may hand the traffic of a VRF to a listener without an interface, whose test sockets are not in that VRF
- **Privileges**: none since Linux 5.7, as each socket is bound once. Older kernels ask for `CAP_NET_RAW` (`net/core/sock.c` of Linux 5.6 and 5.7; socket(7) does not say so)
- **When it is resolved**: the name is looked up each time a socket is opened: for the sender at each run, so that an interface may appear later; for the listeners at startup, where a missing interface is a socket error (exit code 2, §9.1). A socket stays with the interface it was bound to: when that one is deleted and created again under the same name, the listeners receive nothing until gotwampd is restarted. A continuous run ends with the first whole window of which it could send nothing because its interface was deleted (`the interface NAME that the socket is bound to was removed or replaced`), and the session starts a new run, on the interface that has the name then, after the wait of §9.3. An interface that is only down ends no run
- **Failure of a run**: an interface that does not exist (`no such device`) or a missing privilege ends the run before any packet. In Full it is a failure to open the control connection (stage `connect`, reason `connect_failed`), like a source address that the host does not have; in Light it is a failure of the test socket (stage `test`, reason `local_failure`). A Full reflector whose interface disappeared answers Accept 2
- **Source address**: `source` still chooses the address. In a VRF it must be an address of the VRF. Without it the kernel takes one from the route through the interface. An IPv6 link-local source is written without a zone and needs `interface`, also when the target has a zone: the kernel binds no socket to it otherwise (§9.2)
- **Name resolution** of the target is not bound: the lookup goes through the resolver of the host, in the default VRF
- **IPv6 link-local addresses**: a target without a zone (`fe80::1`) takes the interface as its zone. With neither a zone nor an `interface` it is an error, and so is a zone that names no interface of the host: the kernel would choose a link, and the loss measured there would say nothing. A zone in digits (`fe80::1%2`) is the interface of that name if there is one, else the one with that index, also without `interface`. An alternative name of an interface (`altname` of ip-link(8)), in the zone or in `interface`, stands for the interface if it has at most 15 octets, the most that the name of an interface has. The interface of the zone is looked up at each run; when it disappears during one, the packets are send errors (§6.5) and do not leave through another link. Without `interface` the run goes on then, and sends again at most about a second after there is an interface of that name. A zone written in the target must be the interface: the kernel would send through the zone, whatever the socket is bound to. In a VRF link-local targets are refused, both with the VRF and with one of its members as the interface: the kernel gives the VRF as the zone of the packets it receives, to which nothing can be sent back (seen on Linux 6.8), so neither role could answer or match them. Use another address of the host. All these cases fail in the stage `connect`
- **The zone of any other IPv6 unicast address** (`2001:db8::1%eth0`) has no effect and is dropped: neither the kernel nor the replies have one. To send through an interface, use `interface`
- **`zero_addresses`** (CMP-01) changes the Request-TW-Session only and is independent of the binding: the Server then uses the addresses of the control connection, which is bound to the same interface as the test socket
- **Two listeners on the same address and port** are possible when each names another interface; one with an interface and one without are not (the kernel refuses the second, and the configuration check reports it). The same source address can then be two hosts in two VRFs, so the flows (§6.6) and the token buckets of `rate_limit_pps` are kept per interface as well
- `reflector.control` has one interface. Full in a second VRF takes a second gotwampd
- It is not `daemon.hardware_interface`, which binds nothing and only says whose card timestamps the sockets on a wildcard address (§8.1)

#### 6.1.2 Forbidding Fragmentation

With `dont_fragment` no test packet of the socket is fragmented by the sending host, and in IPv4 every one has the DF bit, which forbids it to the routers too; in IPv6 routers never fragment (RFC 8200 §4.5). A packet that is too large for the path is then lost, or not sent at all. A comparison of paddings (§7.7.1) with it finds the path MTU (ADR 0029).

| Role | Setting | Packets |
|------|------|------|
| Sender | `dont_fragment` (`sender.defaults` and `sender.sessions[]`), `TestSpec.dont_fragment`, `gotwamp ping --dont-fragment` | The test packets, in Full and Light. Not the TWAMP-Control connection |
| Reflector | `reflector.dont_fragment` | The replies, in Full and Light. One key for both: it is a property of the host's packets, like `reflector.ttl` |

- **Default**: off in both, and nothing changes for a test or a reflector without it. No peer profile sets it. A gotwampd needs no privilege for it
- **Socket option**: `IP_MTU_DISCOVER` = `IP_PMTUDISC_PROBE` for IPv4 and `IPV6_MTU_DISCOVER` = `IPV6_PMTUDISC_PROBE` for IPv6, in place of `…_DONT`. With `PROBE` the kernel compares a packet with the MTU of the outgoing interface only. It ignores what it learned from ICMP ("fragmentation needed", "packet too big") and the `mtu` of a route, so that the first and the hundredth packet of a size are treated alike and the result does not depend on whether routers send ICMP errors, or filters let them through. With `…_DO` the same size would be sent until an ICMP error arrives and refused by the host after it
- **A packet above the MTU of the outgoing interface** is refused by the kernel (`EMSGSIZE`) and never leaves the host. This is a result, not a failure: the run goes on, and the sender leaves the packet unanswered. It counts in `sent`, and after `timeout` in `lost`, like one that a router dropped, and is counted in `not_sent_too_large` as well (§7.2). `not_sent_mtu` is the MTU it was compared with, in octets of the IP packet, taken from the kernel once per run or window; 0 when the kernel does not tell it. For the MTU of the loopback interface, 65536, Linux 7.0 tells 65535 over IPv4, the largest IPv4 packet, and Linux up to 6.18 tells 65536
- **A packet above the MTU of a later link** leaves the host with DF, and the router there drops it. It is `lost` only
- **The reflector** counts a reply that the kernel refuses as a dropped packet with the reason `reply_too_large` (§9.6), logs it (Warn, with the size and the client, the first at once and later ones at most once a minute with the number left out), and goes on. In Full the reply has taken its Reflector Sequence Number, as every reply that could not be sent; in Light it has not (RFC 8762 §4.3.1 counts the transmitted packets)
- **Kernels**: the behavior above was checked on Linux 5.4, 5.15, 6.5, 6.8 and 7.0, over IPv4 and IPv6 (`test/kernels`): with `PROBE` a packet as large as the MTU of the interface leaves whole, in IPv4 with DF, and one octet more is refused; with `…_DONT` that one leaves as two fragments. The numbering of the transmit timestamps after a refused packet differs before and after Linux 6.8, which gotwamp evens out (§8.2)
- **What is tested**: `dont_fragment` of the sender tests the way to the reflector. The replies come back fragmented where they must, unless the reflector forbids it as well: with gotwampd by `reflector.dont_fragment`, with another vendor's reflector only if that has such a setting. A reply is as long as its test packet, unless that is shorter than the header of the reply: gotwampd always answers so (§6.4), and Symmetrical Size (RFC 6038 §5.2.2) and STAMP (RFC 8762 §4.3) ask any reflector to. So what looks like a test packet lost for its size may be a lost reply. When no reply of a size arrives the loss split does not tell (§7.2, rule 4); the counters of the reflector do

### 6.2 Session-Sender Packet (Unauthenticated, minimum 14 octets)

| Offset | Length | Field | Content |
|--------|------|-----------|------|
| 0 | 4 | Sequence Number | Starts at 0 and increments by 1 within the session |
| 4 | 8 | Timestamp | T1. The current time taken immediately before sending (NTP 64-bit) |
| 12 | 2 | Error Estimate | Computed as in §8.4 |
| 14 | Padding Length | Packet Padding | `padding_fill: auto` (default) uses pseudo-random data in Full (ChaCha8 from `math/rand/v2`; the RFC SHOULD) and all zeros in TWAMP Light (random data is risky because Nokia reflectors detect STAMP TLVs by the bit pattern `100xxxxx` at offset 44). With `stamp` the padding is inside an Extra Padding TLV, whose header has that pattern, and `auto` is pseudo-random there: the field "SHOULD be filled by a sequence of pseudorandom numbers" (RFC 8972 §4.1). `random` / `zero` can be set explicitly (all zeros is an option the RFC makes MUST) |

The Authenticated / Encrypted format (minimum 48 octets: Seq(4) MBZ(12) Timestamp(8) ErrEst(2) MBZ(6) HMAC(16) Padding) is implemented in M7 (`wire.AuthSenderPacket`).

- Test packet keys are derived from the SID (the AES key via AES-ECB, the HMAC key via AES-CBC with IV 0; RFC 5357 §4.2.1). The key schedule is built only once per session
- Authenticated encrypts the first 16 octets with AES-ECB and appends the HMAC. Encrypted encrypts octets 0–31 of the Sender packet with AES-CBC and appends the HMAC
- **Deviation from the text of RFC 5357 §4.2**: it has the Session-Reflector decrypt "96 octets for encrypted" of a received packet. The Sender packet cannot satisfy that: it is the one of RFC 4656 §4.1.2 (RFC 5357 §4.1.2), whose encrypted part is the 32 octets before the HMAC; 96 is the length for the Reflector's packet (§4.2.1). So we use 32 octets, as the reference implementation (perfSONAR) does (research §4.7). No erratum of RFC 5357 reports this (as of 2026-12-26). This interpretation has been confirmed by bidirectional Encrypted interop with perfSONAR
- T1 is written before sealing (encryption and HMAC). When resending after ENOBUFS / EAGAIN, the packet is sealed again
- Mixed-mode test packets use the Unauthenticated format

When RFC 6038 extensions are negotiated (§5.4):

- **Symmetrical Size**: 27 octets of MBZ (64 for A / E) are inserted right after the header, followed by Padding Length octets of padding. The sender's packet is 41 + padding (112 + padding for A / E), the same length as the reflector's reply. **Padding Length does not include this MBZ** (RFC 6038 §4.2, errata EID 5549 / 6408 / 6409 / 6410)
- **Symmetrical Size with DSCP and ECN Monitoring** (RFC 7750 §2.2.2, Figure 4): the Unauthenticated packet has **28** octets of MBZ, and the padding starts at offset 42. The reply header is 44 octets, so the lengths are equal for a Padding Length of 2 or more; with 0 or 1 the reply is 44 octets. The A / E packet does not change. Apart from this, DSCP and ECN Monitoring does not change the sender's packet
- **Reflect Octets**: the first `padding_to_reflect` octets of the padding are to be reflected. If the Server octets (Accept-Session) are non-zero, those 2 octets are placed at the start of the padding, also when L is less than 2 (§5.3). A reply whose padding does not start with the octets to be reflected is counted in `reflected_mismatch` (it is still used for measurement; §7.2). Such a reply also comes from a reflector that, with DSCP and ECN Monitoring and a `padding` of 27 + L to 29 + L, truncates the reply to the request's length

Padding below the length that makes both directions equal (27, or 64 for A / E; Symmetrical Size needs none):

- `padding` is used as given (§5.9), 0 included. RFC 6038 §5.1.3 has the sender append at least 27 or 64 octets when the reflector truncates (MUST), "to allow the same IP packet payload lengths to be used in each direction", which it calls "usually desirable". gotwamp leaves that to the user: RFC 5357 §4.1.2 has the 27 or 64 octets (errata EID 5046) as what a sender does that wants equal lengths, the default gives equal lengths, and short packets are a legitimate measurement. With Reflect Octets the bound is enforced (§5.9)
- With DSCP and ECN Monitoring the default stays 27, although RFC 7750 §2.2.2 recommends (SHOULD) at least 28 octets in Unauth when Symmetrical Size or Reflect Octets is negotiated too. With Symmetrical Size 27 is already enough for equal lengths (2 is). Without it neither 27 nor 28 is, as the reply header is 44 octets: that takes 30. The mode is used only where the Server offers it, which is known after the padding has been chosen, and a default that depends on it would make the size of the test packets depend on the peer. Set `padding: 30` for equal lengths

### 6.3 Session-Reflector Packet (Unauthenticated, minimum 41 octets)

| Offset | Length | Field | Content |
|--------|------|-----------|------|
| 0 | 4 | Sequence Number | The Reflector's own per-session counter (from 0). In Light without state, a copy of the Sender's value (§6.6) |
| 4 | 8 | Timestamp | T3. Taken immediately before sending |
| 12 | 2 | Error Estimate | The Reflector's error. Applies to both T2 and T3 |
| 14 | 2 | MBZ | |
| 16 | 8 | Receive Timestamp | T2. Receive time (kernel timestamp preferred) |
| 24 | 4 | Sender Sequence Number | Copy of the received packet's Sequence Number |
| 28 | 8 | Sender Timestamp | Copy of the received packet's Timestamp |
| 36 | 2 | Sender Error Estimate | Copy of the received packet's Error Estimate |
| 38 | 2 | MBZ | |
| 40 | 1 | Sender TTL | TTL / Hop Limit of the received IP header (IP_RECVTTL / IPV6_RECVHOPLIMIT). 255 if unavailable (MUST) |
| 41 | variable | Packet Padding | Truncation rule in §6.4 |

With DSCP and ECN Monitoring (RFC 7750 §2.2.1; negotiated in Full (§5.4), configured in Light), the header is 44 octets:

| Offset | Length | Field | Content |
|--------|------|-----------|------|
| 41 | 1 | S-DSCP-ECN | The TOS / Traffic Class octet of the received packet (IP_RECVTOS / IPV6_RECVTCLASS): DSCP in the upper 6 bits, ECN in the lower 2. 0 if unavailable |
| 42 | 2 | MBZ | |
| 44 | variable | Packet Padding | |

With Symmetrical Size the reply format is the same, and the padding is not moved, except by 2 octets with DSCP and ECN Monitoring (§6.4 step 5).

The Authenticated / Encrypted format is minimum **112** octets (the 104 in RFC 5357 is corrected by Errata 5045; perfSONAR also uses 112). Implemented in M7 (`wire.AuthReflectorPacket`). Encrypted encrypts octets 0–95 with AES-CBC and appends the HMAC. T3 is within the protected range, so the packet is sealed after T3 is written (when resending after ENOBUFS, T3 is retaken and the packet is sealed again). The RFC 7750 S-DSCP-ECN is at offset 81, in what is otherwise MBZ, so the length does not change. The HMAC covers it in Encrypted only: in Authenticated it can be altered on the path unnoticed, like the timestamps.

### 6.4 Session-Reflector Behavior Rules

The following is done for each received packet. The order is fixed for accuracy.

1. Take T2 at the moment of reception (kernel RX timestamp, or `time.Now()` right after `recvmsg` if unavailable)
2. Verify the source (Full: §6.4.1, Light: §6.6). On mismatch, drop and increment `dropped_total{reason}`
3. Verify the length. Unauth drops anything shorter than 14 octets. Authenticated / Encrypted test packets shorter than 48 octets are dropped as `malformed`, and those of a valid length with an HMAC mismatch as `auth` (ADR 0016). Such packets do not count as session reception (they do not extend REFWAIT) and are not used to pin the source under `verify_sender: none` (so forged packets cannot hijack a session). The upper bound is `max_packet_size` (default 9000). Full sessions are refused with Accept=3 at Request-TW-Session time when `header length + Padding Length > max_packet_size` (header length is 14 for Unauth and Mixed, 48 for A / E; with Symmetrical Size, 41 / 112 including the MBZ, 42 instead of 41 with DSCP and ECN Monitoring), or when the octets to be reflected would make a reply exceed it (step 5) (§5.5), so valid packets of an accepted session fit within this bound. All other lengths are accepted, and everything after the first 14 octets is treated as padding (this also lets the 44-octet packets of a STAMP sender be reflected). A valid packet beyond the rate limit is dropped as `rate_limit` (Full: `reflector.control.rate_limit_pps`, per session, §5.10. Light: per source, before the length is checked, §6.6)
4. Build the reply in the receive buffer: copy the Sender Sequence Number / Timestamp / Error Estimate, set Sender TTL from the cmsg, and zero the MBZ fields
5. Padding: copy the sent packet's padding to offset 41 onward and **truncate from the end (the higher-numbered side)** so that the reply length equals the received length (RFC 5357 §4.2.1 SHOULD). If the received length is less than 41, the reply is 41 octets (no padding); i.e. `reply_len = max(recv_len, 41)`. For Authenticated / Encrypted, the padding is moved to offset 112 onward and the last 64 octets are truncated, so `reply_len = max(recv_len, 112)`. Since the received length is at least 48, the amplification factor is at most 112/48 ≈ 2.3×, but only a Sender holding the key can pass the HMAC, so this cannot be used for reflection attacks. In Symmetrical Size (RFC 6038) sessions, the padding after the sender's MBZ (27 / 64) is placed as is at offset 41 (112 for A / E) onward, with no moving or truncation (reply length = received length). With DSCP and ECN Monitoring the Unauthenticated reply header is 44 octets: `reply_len = max(recv_len, 44)`, the padding moves to offset 44, the last 30 octets are truncated, and with Symmetrical Size (28 MBZ octets) the last 2. Reflect Octets is satisfied by this rule of keeping the start and truncating the end, together with the lower-bound length check at Request time (§5.5). That check leaves only 27 octets for the 30 truncated with DSCP and ECN Monitoring (Unauth and Mixed, without Symmetrical Size), so there the truncation stops at the L octets to be reflected: `reply_len = max(recv_len, 44 + L)`, up to 3 octets longer than the request for a Padding Length of 27 + L to 29 + L, and equal from 30 + L (a deliberate deviation from the equal lengths of RFC 6038 §5.2.1, for the reason in §5.5). A packet that carries fewer than L octets of padding gets back only those it carries
6. Set the Sequence Number (per-session counter)
7. Determine the DSCP: in Full, the Type-P from Request-TW-Session (MUST). In Light, `dscp_policy` (default `copy`: read the received packet's DSCP from IP_RECVTOS / IPV6_RECVTCLASS and set it with a per-packet cmsg; `fixed: N` is also possible)
8. Take T3, write it into Timestamp, and `sendmsg` immediately. No other processing is done between taking T3 and sending
9. If sending fails with ENOBUFS / EAGAIN, retake T3 and resend exactly once. When the send buffer is full, the send waits for room first and then fails with EAGAIN, so no reply carries a T3 from before the wait. With `reflector.dont_fragment`, a reply refused for its size is dropped as `reply_too_large` (§6.1.2). Any other reply that cannot be sent is counted as `send_failed` and logged (Warn, the first at once and later ones at most once a minute with the number left out)

Other rules:

- Every received packet is reflected, even duplicates (the Reflector keeps no records)
- Packets arriving more than Timeout after Stop-Sessions is received, and packets after REFWAIT expires, are not reflected. A Timeout longer than REFWAIT counts as REFWAIT (§5.7)
- Full sessions reflect from the moment Start-Sessions (Start-N-Sessions in ISC) is received. Packets arriving before Start-Sessions are dropped as `not_started`. The start is checked until the first packet has arrived after it and not for the packets after that one: arrival times are on the wall clock, and a clock set back to before the start must not stop a session that runs. REFWAIT is measured on the monotonic clock for the same reason. **By default the Start Time of Request-TW-Session is not checked**: Start Time is on the sender's clock while the arrival time is on our clock, so if the sender's clock is ahead, the first packet sent right after Start Time becomes an "arrival before Start Time". As a real example, perfSONAR twping (owamp) adds the kernel's in-progress NTP offset (the adjtimex offset, a few ms) to its own time, so it ran a few ms ahead of our clock and lost the first 1–2 packets (interop testing in 2026-10). The sender cannot send before Start-Ack, so reflecting from Start-Sessions onward is sufficient
- The compatibility knob `reflector.control.enforce_start_time: true` (CMP-26, default false) restores the old behavior of dropping packets as `not_started` until Start Time (equivalent to SR Linux's `enforce-test-session-start-time`). It is `FullConfig.EnforceStartTime` of the reflector package. A change requires a restart, like every `reflector` key
- Packets whose Error Estimate Multiplier is 0 are "corrupt" per the RFC, but because of a known NX-OS bug (CSCwa79808) the Reflector reflects them, and the Sender handles them by the rules in §7.6
- Timestamp format of T2 and T3: Full follows Modes bit 9 (§5.4), Light and STAMP follow `reflector.light.timestamp_format` (§6.6). The Z bit of the Reflector's Error Estimate covers both and always tells the format written (§8.7). The Sender Timestamp and Sender Error Estimate are copied unread, so a packet whose own indicator is inconsistent is reflected like any other

#### 6.4.1 Source Verification in Full Mode

`verify_sender` (default `address`):

| Value | Acceptance condition |
|----|----------|
| `address` | Source IP matches the Sender Address (the control connection peer if 0) |
| `address_port` | In addition to the above, the source port matches the Sender Port |
| `none` | No verification (for PAT environments; thereafter pinned to the first source received) |

`sender_address` decides which Sender Address a Request-TW-Session may name:

| Value | Accepted Sender Address |
|----|----------|
| `any` (default) | Any. The client decides which address the reflector takes test packets from and replies to |
| `peer` | 0, or the address of the control connection's peer. Anything else gets Accept 3 and the connection stays open |

- With `any`, a client the ACL allows can set up two unauthenticated sessions on two reflectors, each naming the other's address and port. One spoofed packet then bounces between them until the sessions end; REFWAIT does not end them, because the looping packets count as received. It can also name a third party, whose spoofed packets are then reflected to it. The reply is no longer than the packet above 41 octets (§6.4), so this does not amplify, but the loop does not stop by itself (§12.3). `reflector.control.rate_limit_pps` caps the rate of a loop, and ends it when the packet comes back faster than that, because a dropped packet no longer loops
- With `peer`, a client can only name itself. It needs `verify_sender: address` or `address_port`: with `none` the session is pinned to whatever source comes first, and the configuration check warns of that combination. `peer` breaks clients whose test packets come from another address than their control connection: control and Session-Sender on different hosts, a multihomed sender, and a client behind NAT that puts its private address in the request (it has to send 0, `zero_addresses`, CMP-01)
- Sessions in Authenticated and Encrypted mode cannot loop: each has its own test keys, so the reply of one fails the HMAC check of the other. Mixed mode can, because its test packets are unauthenticated

### 6.5 Session-Sender Behavior Rules

Send goroutine:

1. Fix the run start time `t0`, and set the scheduled send time of the i-th packet to `t0 + i × interval` (an absolute schedule with no accumulated error), or to that of the exponential schedule below
2. `time.Sleep` until `spin_before` (default 200µs) before the scheduled time, then wait the rest with a spin interleaved with `runtime.Gosched`
3. Take T1, encode the packet, record it as sent (seq, T1), and `sendmsg`. If sending fails (ENOBUFS, or EAGAIN after waiting for room in a full send buffer, §6.4), retake T1, correct the record, and resend once. If it still fails, record it as `send_error` (distinct from lost), and keep the cause of the first one of the run or window. With `dont_fragment`, a packet refused for its size (EMSGSIZE) is not a `send_error`: it is counted in `not_sent_too_large` and becomes lost after `timeout` (§6.1.2)
4. If kernel TX timestamps are enabled, read the errqueue and record T1' for the matching seq (§8.2)
5. After sending `count` packets, wait `timeout` and end the run. In continuous mode, aggregation is split per window

Receive goroutine:

1. Receive with `recvmsg` and take T4 immediately (kernel RX timestamp preferred)
2. Drop if the source is not the expected (address, port), or a STAMP reply carries another session's SSID (`foreign_source`; with `stamp_authenticated` only after the reply has passed its HMAC, because the SSID of a packet that has not says nothing)
3. Replies that cannot be decoded (e.g. shorter than 41, or 112 for Authenticated / Encrypted), and those with an Error Estimate Multiplier of 0 when `tolerate_zero_multiplier` is off (§7.6), are dropped as `malformed`, replies of a valid length with an HMAC mismatch as `auth`, replies arriving after `T1 + timeout` as `late` (that seq stays lost), and replies whose Sender Sequence Number matches no packet in flight (not yet sent, or a seq whose state has already been discarded) as `stray`. Duplicates arriving after the timeout also become `late` if the seq state still exists, or `stray` if it has been discarded (they are not counted as duplicates). Each of these reasons, and `foreign_source` for step 2, is a label of `gotwamp_sender_replies_discarded_total{reason}` (§9.6, ADR 0016), and the summary reports all of them (`replies_discarded`, §9.5): a run whose replies all arrive and are discarded has 100% loss, as one without replies, and these counts tell the two apart
4. If the seq has already been accepted, record it as a duplicate (reverse-path duplicate if the Reflector Sequence Number is identical, forward-path duplicate if it differs)
5. On first acceptance, finalize the packet record and update the metrics

Send schedule (`interval_distribution`, §9.2):

- `fixed` (default): the packets leave `interval` apart, the first at `t0`
- `exponential`: the times between the packets are exponentially distributed with the mean `interval`, so that the packets are a Poisson stream (RFC 2330 §11.1.1), which does not fall into step with periodic events on the path. The scheduled send time of the i-th packet is `t0` plus the first i + 1 deviates: the first packet waits one deviate too, as in RFC 4656 §3.6 and twping. The deviates come from the generator that RFC 4656 §5 defines bit by bit (`internal/twamp/deviate`, checked against the test vectors of its Appendix B) and are added up in units of 2^-32 s, so that no rounding accumulates. The seed is the SID in Full, as in RFC 4656 §5, so that the schedule can be computed again from a result; in Light it is 16 random octets
- **Nothing on the wire**: TWAMP does not use the send schedules of OWAMP. RFC 5357 §3.6 leaves the schedule to the Control-Client and Session-Sender, and §3.5 has the Session-Reflector know neither the number of packets nor their timing, so that Number of Schedule Slots and Number of Packets stay 0. A reflector cannot tell the schedule from the request. A gap between packets is at most 22.2 × `interval` (32 ln 2), which must stay below the reflector's REFWAIT or `flow_timeout`
- **What the results mean**: `interval` in a session, a `TestSpec` and a summary is the configured mean, not a measured one, and stands beside `interval_distribution`. The run or window starts (`started_at`) with the scheduled time of its first packet. That time, like `ended_at`, is told by the wall clock as it reads when the run or window is summarized, and not as it read at `t0`, so that a clock step does not displace the windows that follow it, nor change how long the window with the step lasts. The two readings differ by a step when they are 100ms or more apart from what the monotonic clock says
- `count` and `timeout` do not depend on the schedule: a run sends `count` packets, and each is lost if not answered by its own T1 + `timeout`. The sending takes `count × interval` on average, with a standard deviation of `√count × interval`. The `frequency` of a periodic session has to leave room for that (§9.2); a run that takes still longer makes the next one be skipped and counted, as with any overrun (§9.3)
- A `window` of a continuous session holds `window / interval` packets with either schedule, so that the loss ratios of windows compare. With `exponential` it therefore lasts `window` on average, not exactly

Timeout decision: each sent packet is considered lost if it has not been accepted by `T1 + timeout`. The receive goroutine makes this decision periodically (the shorter of `interval` or 100ms) and finalizes packets in order. It measures the time since T1 on the monotonic clock, so a step of the wall clock neither gives up the packets in flight nor keeps them longer. Whether a reply came in time is decided by its timestamps, T4 − T1 (step 3): of the packets in flight when the clock is set forward, those whose replies seem to have taken longer than `timeout` are `late`, and lost. A reply that was stamped by another clock than the one the receiver reads, before or after a step, does not tell when it arrived, and gives up no packet: the replies that wait behind it may be in time.

Run end condition: all sends complete and (all packets finalized, or final send + timeout elapsed). On abort, unfinalized packets are not counted as lost: they are the `pending` of the summary (§7.2), which has `aborted` set.

### 6.6 TWAMP Light Specifics

Light has no control protocol, so the following are given by configuration.

| Role | Configuration |
|------|------|
| Sender | Destination address, destination UDP port (default 862), source address/port (optional), interface (optional), padding, DSCP, TTL, interval, count/continuous, timeout |
| Reflector | List of listeners (address:port, optionally an interface) (default `[::]:862` and `0.0.0.0:862`), ACL, DSCP policy, flow management parameters |

Reflector flow management:

- Flow key = (source address, source port, destination address, destination port), and the interface of a listener that is bound to one (§6.1.1). In STAMP mode also the SSID (§6.7)
- `sequence: per_flow` (default): the Reflector Sequence Number counts from 0 per flow. A flow is discarded after `flow_timeout` (default 900s = REFWAIT) of inactivity. When `max_flows` (default 65536) is exceeded, new flows are treated as stateless (copying the Sender's value) and `flows_overflow_total` is incremented
- `max_flows_per_source` (default 0 = no limit but `max_flows`) caps the flows of one source, so that one host cannot fill the table with source ports or SSIDs. A new flow beyond it is stateless and counted in `flows_overflow_total`, as beyond `max_flows`; the flows that the source has go on. A source is an IPv4 address, or an IPv6 prefix of `reflector.ipv6_source_prefix` bits (§9.9), on the interface of the listener
- The inactivity is measured on the monotonic clock, as REFWAIT is (§6.4): a clock that is set, forward or back, neither restarts the Reflector Sequence Number of a flow in use nor keeps an idle one. Arrival times are on the wall clock and only hint at an idle flow: the monotonic clock is read when they are more than `flow_timeout` apart or go back, and not for each packet. After a step back an idle flow may last until the next sweep of the table, at most a minute more. The times of a flow in `ListReflectorSessions` stay wall-clock times
- `sequence: copy_sender`: always copy the Sender Sequence Number (the stateless behavior of RFC 5357 Appendix I; the same as STAMP stateless)
- Per-flow statistics (received count, reflected count, last receive time) are available via `ReflectorService.ListReflectorSessions`

Reflector protection:

- ACL (`acl: [cidr...]`; empty allows all) and a per-source token bucket (`rate_limit_pps`, default 0 = unlimited). A source is what `max_flows_per_source` counts: an IPv4 address or an IPv6 prefix, on the interface of the listener
- Timestamp format of the replies (`timestamp_format`, CMP-24): `match_sender` (default) answers each packet in the format its Z bit names, as SR OS does, so that one listener serves NTP and PTPv2 senders at the same time. `ntp` and `ptpv2` fix the format, whatever arrives. RFC 8186 §2.3.1 leaves the format of TWAMP Light to configuration. In STAMP mode (§6.7) RFC 8762 §4.2.1 makes NTP the default of the Session-Reflector: with `match_sender` a sender on the default format gets NTP replies; `ntp` gives NTP to every sender
- The reply length does not exceed the received length (41 only when received length < 41). The amplification factor is at most 41/14 ≈ 2.9×, and the documentation recommends configuring an ACL or rate limit. In STAMP mode (§6.7) and with `dscp_ecn_monitoring` the reply length is max(received length, 44), so at most 44/14 ≈ 3.1×
- Two reflectors that accept each other's address can be made to loop with one spoofed packet (source: one reflector, destination: the other). For Light, the ACL prevents it and `rate_limit_pps` caps it. Full has the same problem when a client may name any Sender Address (§6.4.1), and one Full session can loop with a Light listener as well
- A packet whose source is the reflector itself would make it loop with itself. It is dropped as `loop`, before the rate limit. In Full its source is the address and port of the session. In Light its source port is that of a listener, and its source address is one that this listener answers from:
  - of a listener on a specific address, exactly that address
  - of a listener on the wildcard, the address that the packet arrived at, a loopback address, or an address that an interface of the host has now, as the kernel lists them. The list is read when a packet needs it, and again after a second at the earliest: an address given to the host is known a second later at the latest, and one that moved to another host (VRRP) is a sender like any other
  - The addresses of a VRF count for the listeners in it, those outside the VRFs for the listeners outside them. A listener is in the VRF that its interface (§6.1.1) is or belongs to when the packet arrives. The interface itself makes no difference: the kernel gives a listener that is bound to one all that arrives there for the host, also for an address of another interface, such as a service address on `lo`. A link-local address counts on its own link only, as another link can have a host of the same one
  - A sender on another host has such a source only if it has an address of this host as well. One on this host cannot open the port of a listener on the same address
  - Not covered: two different addresses of a prefix that is local as a whole (`ip route add local PREFIX dev lo`) and that no interface has. One forged packet can loop between them. Use the ACL or `rate_limit_pps` there
- An ACL entry matches a link-local source on every interface. An entry with a zone (`fe80::1%eth0`) is a configuration error. The same holds for `reflector.control.acl`
- Binding destination port 862 requires CAP_NET_BIND_SERVICE (§9.10)

Notes for the Light Sender:

- When the peer defines a test-session by 4-tuple, as with Cisco IOS-XE TWAMP Light test-sessions, Huawei, and SONiC, fix `sender_port`. With one socket per session, the source port does not change during a run
- The Nokia SR OS Light reflector listens only on UDP 862 or 64364–64373 and requires an allow list of source prefixes. SR OS / SR Linux senders send from source ports 64374–64383 with default destination 862. gotwampd's default Light listener (862) can receive these
- The peer reflector's flow state may expire quickly (SR OS inactivity-timeout is 10–100s, default 100s). If the Reflector Sequence Number rolls back during a run, the Sender sets `loss_split_valid=false` to disable reverse-path loss estimation, without affecting duplicate classification
- Nokia reflectors reply according to the Z bit (timestamp format) of the received packet. The Sender sends the format of `timestamp_format`: `ntp` (default) or `ptpv2`, with or without `stamp` (§8.7)

### 6.7 STAMP (RFC 8762 / RFC 8972)

STAMP is a switch on TWAMP Light (ADR 0012), with the TLVs of RFC 8972 and its sessions by SSID (ADR 0024), in the unauthenticated and the authenticated mode (ADR 0025).

**STAMP mode of the Light reflector** (`reflector.light.stamp: true`, default false):

- Replies use the format of RFC 8762 §4.3.1: field positions are the same as TWAMP, with offsets 41–43 being MBZ (0). The SSID of RFC 8972 §3 (offset 14–15) is copied from the received packet (MUST)
- The reply length is `max(received length, 44)`. For requests shorter than 44 octets, a zero-filled base (44) is returned; anything after the base is copied as is, except for TLVs
- The Sequence Number follows `light.sequence` (per_flow = stateful, copy_sender = stateless). The stateful reflector "counts the transmitted STAMP-Test packets" (RFC 8762 §4.3.1): a reply that the socket refused to send uses up no number, in every Light flow
- Cannot be combined with `light.dscp_ecn_monitoring` (STAMP makes offset 41 MBZ; configuration error)

**Sessions by SSID.** A session of the reflector is the flow key of §6.6 together with the SSID (RFC 8972 §3): two senders behind one address and port with different SSIDs have a Sequence Number, counters and an entry in `gotwamp reflector sessions` each.

- In the unauthenticated mode the SSID counts only when the packet has at least 44 octets and the octets 16–43 are zero, as every STAMP Session-Sender must send them. Otherwise the session has the SSID 0; the reply still carries the octets 14–15 back. **This is a deviation**: RFC 8762 §4.2.1 has the field, which it calls MBZ, "ignored on receipt", and here it decides something. The reason is that the same listener serves TWAMP Light, whose senders have padding at the offset of the SSID: without the rule random padding would start a flow with each packet, and each reply would have the Sequence Number 0. A STAMP sender that breaks its own MUST loses only the session of its own, and its packets are answered. Zero padding gives SSID 0, the same session as before. The authenticated mode has no such rule: its packets come from someone with the key
- RFC 8972 §3 has the sessions provisioned on the reflector, and packets of others discarded. gotwampd has no list of sessions: what the ACL admits is a session, as for TWAMP Light (§6.6). `max_flows` bounds the flows that a sender can open with different SSIDs, and beyond it the replies are stateless

**TLVs in the reflector.** The octets after the base packet are taken for TLVs only when the first one is `100xxxxx` (U=1, M=0, I=0), the flags every Session-Sender must set (the same rule as SR Linux). Anything else is TWAMP padding and comes back unchanged. So a TLV that a sender sends without the U flag comes back unchanged too, although RFC 8972 §4 has the reflector set the U flag on what it has not understood. The maintainer confirmed this deviation on 2026-12-26: it affects only a sender that breaks its own MUST, and TWAMP Light senders with padding keep working on the same port.

The TLVs are processed in their order. One that is processed comes back with its answer and the U flag cleared, one that is not with the U flag set and its value unchanged. A malformed one gets the M flag as well, on a malformed sub-TLV too, and what follows it comes back as received. A TLV is malformed when

- its Length runs past the packet, or one to three octets are left where a TLV should start. Only an extension that has no more than these octets in all is no TLV, and comes back unchanged
- its Length is wrong for the type, those that are not processed included: Access Report (4 octets), HMAC (16) and Private Use, types 252–254 of TLVs and of sub-TLVs, whose "length MUST be at least 4" (RFC 8972 §4)
- it arrived with the M flag, wherever it stands: a system that finds the flag set "MUST stop processing the remainder of the extended STAMP packet"

The I flag of a request is ignored: it is the reflector that sets it.

| Type | TLV | Answer of the reflector |
|------|-----|------|
| 1 | Extra Padding (§4.1) | Its octets, unchanged |
| 2 | Location (§4.2) | Destination Port, Source Port and, in the sub-TLVs asked for, the destination and source IP address the packet arrived with. A destination address the socket cannot tell is zero. The source MAC address is always a zero EUI-64: a UDP socket does not see it. `light.stamp_location: false` answers with zeros (the local policy of §4.2.2) |
| 3 | Timestamp Information (§4.3) | Timestamp In: `HW Assist` when T2 comes from the network card, else `SW Local`, kernel timestamps included. Timestamp Out: always `SW Local`, since T3 is taken in user space (§8.1). Synchronization Source: `Local free-running` when the clock is not synchronized (§8.3), else 0: the kernel tells that it is synchronized, not with what |
| 4 | Class of Service (§4.4) | DSCP2 and ECN as received, and the reply is sent with DSCP1 when `light.dscp_policy` is `copy`: a sender whose DSCP is copied chooses that of the reply anyway. With `fixed` only `dscp_fixed` is permitted: another DSCP1 is refused with RP=1. Not processed when the socket did not deliver the TOS octet |
| 5 | Direct Measurement (§4.5) | R_RxC and R_TxC count the test packets of this session received and the replies sent, both with the present one, modulo 2^32. The RFC leaves the definition of "in-profile" open. S_TxC stays. Not processed in a packet without a flow entry (`max_flows` exceeded) |
| 7 | Follow-Up Telemetry (§4.7) | Sequence Number and T3 of the previous reply of the session, with the mode `SW Local`: gotwampd keeps the T3 it wrote and does not ask the kernel for the transmit time. Zeros in the first reply, and with `light.sequence: copy_sender` or without a flow entry (stateless, §4.7) |
| 8 | HMAC (§4.8) | See "Integrity protection" below. U without a key for the session |
| 6, others | Access Report (§4.6), unknown | Not processed: U |

- Of several Class of Service TLVs the first decides the DSCP, and one that wants another gets RP=1
- An HMAC TLV anywhere in the packet leaves all its TLVs unprocessed when the reflector has no key for the session: RFC 8972 §4.8 has the HMAC verified "before using any data in the included STAMP TLVs"
- With `dscp_policy: fixed`, a refused Class of Service TLV gets the fixed DSCP on its reply, where RFC 8972 §4.4 asks for the DSCP received: the configured policy comes first
- The reply is never longer than the request, so TLVs add nothing to the amplification of §6.6

**Integrity protection** (RFC 8762 §4.4, RFC 8972 §4.8, ADR 0025). STAMP has two of them, both HMAC-SHA-256 truncated to 128 bits, with the same key:

- The **authenticated mode** protects the base packet, which then has 112 octets in both directions. The HMAC is at 96–111 over the octets 0–95; there is no encryption
- The **HMAC TLV** (20 octets) protects the TLVs, in either mode: over the Sequence Number of its base packet and all TLVs in front of it. It stands behind all others except Extra Padding, which may be on either side

**It is not the authentication of TWAMP** (§6.3, §6.4) and does not interoperate with it: another algorithm (HMAC-SHA-1 there), another key (derived there from a shared secret and the session, used here as it is) and nothing negotiated. RFC 8762 §4.6: "interoperability is only considered for unauthenticated mode". So `security` stays `unauthenticated` in Light, and STAMP has settings of its own.

Authenticated base packets (RFC 8762 Figures 4 and 6; the SSID from RFC 8972 Figures 3 and 4):

| Offset | Session-Sender | Session-Reflector |
|------|------|------|
| 0 | Sequence Number (4) | Sequence Number (4) |
| 4 | MBZ (12) | MBZ (12) |
| 16 | Timestamp (8) | Timestamp T3 (8) |
| 24 | Error Estimate (2) | Error Estimate (2) |
| 26 | SSID (2) | SSID (2) |
| 28 | MBZ (68) | MBZ (4) |
| 32 | | Receive Timestamp T2 (8) |
| 40 | | MBZ (8) |
| 48 | | Session-Sender Sequence Number (4) |
| 52 | | MBZ (12) |
| 64 | | Session-Sender Timestamp T1 (8) |
| 72 | | Session-Sender Error Estimate (2) |
| 74 | | MBZ (6) |
| 80 | | Session-Sender TTL (1) |
| 81 | | MBZ (15) |
| 96 | HMAC (16) | HMAC (16) |

**Keys.** A key is a line of a keys file (the format of §5.4, mode 0600 or less), its octets used as they are, without derivation. It is never logged, and in no result, `config resolve` or MCP output; only the KeyID and the path of the file are.

- *Sender*: the key of the test's `key_id` in `sender.keys_file`, or in `--keys-file` with `ping --direct`
- *Reflector*: `reflector.light.stamp_keys_file`. The identity of a line is the SSID whose sessions use the key, in decimal (1–65535), or `default` for all others, those without an SSID included. RFC 8762 §4.4 has a key that "may be unique for each STAMP-Test session", and the SSID is what tells sessions apart. It is in the clear, so the reflector can choose the key before it verifies the packet; a changed SSID leads to a wrong key and a failed HMAC. A key by source address would fail behind NAT, and one per listener would give every sender the key of the others. A keys file without a key, or with another identity, is a startup error
- There is no key stretching, so that a guessable key can be found from one captured packet: use 32 random octets (`openssl rand -hex 32`)
- STAMP has no protection against replays: the HMAC TLV "does not protect against a replay attack" (RFC 8972 §6), and the base packet does not either. A replayed packet is answered like a duplicate

**The reflector** (`reflector.light.stamp_authenticated: true`; requires `stamp` and a keys file): every listener of `light.listeners` takes only authenticated STAMP packets, and TWAMP Light senders get no answers there. The mode is configured, since nothing in a packet tells it: an authenticated packet is a valid unauthenticated one with octets behind the base

- The HMAC is verified first, before the packet can start a flow. A packet that fails, or whose session has no key, is dropped and counted under the reason `auth`; one below 112 octets under `malformed`. Neither is answered
- TLVs without an HMAC TLV count as failed: "All authenticated STAMP base packets [...] MUST additionally authenticate the optional TLVs" except when "there is only one TLV present and it is the Extended Padding TLV" (RFC 8972 §4.8)
- With `stamp_keys_file` alone, authenticated packets are not understood, and the HMAC TLV of unauthenticated ones is verified and answered. TLVs without one are processed as ever
- When the HMAC TLV verifies, the TLVs are processed as above, and the HMAC of the reply is computed over them and the Sequence Number of the reply, last. When it does not, or stands in front of another TLV than Extra Padding, no TLV is processed, and all come back with U and I set and their values unchanged. The reply is sent all the same: the base packet is intact

**The sender** (`stamp_authenticated`, `stamp_hmac_tlv`; both require `stamp` and `key_id`):

- `stamp_authenticated: true` sends authenticated base packets and takes only replies with the right HMAC. Others are discarded and counted in `replies_discarded` under `auth`. With `stamp_tlvs`, an HMAC TLV is added without being asked for
- `stamp_hmac_tlv: true` adds the HMAC TLV, behind those of `stamp_tlvs` and in front of the Extra Padding TLV. This is the control that RFC 8972 §4.8 requires for the unauthenticated mode
- When the HMAC TLV of the reply is not the right one, or none came, no TLV of the reply is used, and each counts as `not_verified` (`missing` when it is not there). A reflector may put the Extra Padding TLV on the other side of the HMAC TLV, as stamp-suite does. RTT and loss come from the base packet and do not depend on it
- The summary tells in `StampSummary.authenticated` which mode ran

**STAMP sending by the Light sender** (test parameters `stamp: true` / `ssid` / `stamp_zero_ssid` / `stamp_tlvs` / `stamp_reply_dscp` / `stamp_authenticated` / `stamp_hmac_tlv`, CLI `gotwamp ping --light --stamp [--ssid N] [--stamp-tlv NAME]`):

- Sends a 44-octet base (112 in the authenticated mode) carrying the SSID (`ssid`, 0–65535; 0 means none), then the TLVs of `stamp_tlvs` in their order, then the padding. `padding` must be 0 or at least 4 and is sent as a single Extra Padding TLV (including the 4-octet TLV header; RFC 8972 §4.1). Every TLV has the U flag. The packet length is the base + TLVs + padding (Appendix B)
- An `ssid` belongs to one session: "An implementation MUST NOT assign the same identifier to different STAMP test sessions" (RFC 8972 §3). Two STAMP sessions of the configuration with the same one, other than 0, give a warning of `config validate` and at startup, whatever their targets, and a session created or updated through the API with that of another one gives a warning in the log. Neither is refused: a reflector tells the two apart by their ports, and configurations with it exist
- `stamp_tlvs` asks with these. `location` (60 octets) has the sub-TLVs Source MAC Address, Destination IP Address and Source IP Address, `timestamp_information` (8), `class_of_service` (8) wants the DSCP `stamp_reply_dscp` on the reply, by default the `dscp` of the test packets, `direct_measurement` (16) carries the number of test packets the run has sent, the present one included, and `follow_up_telemetry` (20)
- Replies are read as TWAMP replies (the same format on the wire). A reply whose SSID is neither 0 nor our own SSID is dropped as a reply for another session (handled the same as a reply from a different source)
- Every reply is validated, also when only padding was asked for (RFC 8972 §4): with the I flag on any of them, all are discarded; on the M flag, that TLV and the rest are not read; a TLV with the U flag is skipped. A TLV that is not where the request had it, with the same type and length, counts as missing. None of this changes whether the reply counts: RTT and loss come from the base packet. Octets behind the base of a reply to a test packet that had none are not looked at: they answer nothing
- The results tell per TLV how many accepted replies were `answered`, `not_understood`, `malformed`, `not_verified` or `missing`, and the content of the last answer (§9.5, `StampSummary`). The counters and follow-ups are reported as received; the loss estimate of §7.2 and the delays do not use them. DSCP2 and ECN of the Class of Service TLV go where those of RFC 7750 go (`dscp_reflected`). For the way back, `reply_ce` counts the replies that arrived marked Congestion Experienced beside `reply_dscp_remarked`, and each packet result has the `dscp_received` and `ecn_received` of its reply, with or without the TLV: "the Session-Sender will save the DSCP and ECN values for analysis of the CoS in the reverse direction" (RFC 8972 §4.4)
- `ssid_not_returned` counts the replies with SSID 0 to packets with another, from a reflector without RFC 8972. RFC 8972 §3 lets a Session-Sender stop the session then, and an implementation "MUST support control of its behavior": `stamp_zero_ssid: continue` (default) goes on, with the SSID in the packets, and counts; `stop` ends the run at the first such reply, with a summary of what there is by then and the error `ssid_not_returned` (§9.5). A monitoring session starts its next run as after any failure. `stop` requires `stamp`, and does nothing without an `ssid`
- `ssid`, `stamp_tlvs`, `stamp_authenticated` and `stamp_hmac_tlv` require `stamp`, `stamp_reply_dscp` requires `class_of_service`. `stamp` cannot be used in Full and cannot be combined with `dscp_ecn_monitoring`

**The Light reflector in TWAMP mode** (default) also does not refuse by received length, so it can reflect a STAMP sender's base packets (the "on the wire compatibility" of RFC 8972 §3, CMP-15). In that case a 44-octet request is treated as "14 octets + 30 octets of padding", and the reply is 44 octets with offsets 41–43 holding the first 3 octets of the request's padding, which are the SSID and one MBZ octet of a STAMP sender: 0 without an SSID, as the MBZ field of STAMP wants. With an SSID, a sender that checks those octets refuses the reply (teaparty does, stamp-suite warns): use `light.stamp: true` for it. The SSID is not copied, and TLVs are padding.

Still out of scope: the Access Report TLV, and combination with Full (TWAMP-Control). Interop with real SR Linux hardware is unverified.

---

## 7. Measurement Model and Statistics

### 7.1 Per-Packet Metrics

The following are computed each time a reflected packet is accepted. T1..T4 are defined in §3.

| Metric | Formula | Requirement | Notes |
|------|----|------|------|
| `rtt` | (T4 − T1) − (T3 − T2) | Sender clock only | Primary metric. Excludes processing time inside the Reflector |
| `rtt_raw` | T4 − T1 | Same as above | Same definition as pscheduler's `rtt`. Output in JSON only |
| `fwd_delay` (forward-path one-way delay) | T2 − T1 | Clock synchronization at both ends | Invalidity conditions in §7.4 |
| `rev_delay` (reverse-path one-way delay) | T4 − T3 | Same as above | |
| `reflector_delay` | T3 − T2 | Reflector clock only | Abnormally large values indicate Reflector load |
| `clock_offset_hint` | ((T2 − T1) − (T4 − T3)) / 2 | — | Clock offset + path asymmetry/2. Reference value |
| `fwd_hops` | 255 − Sender TTL (offset 40 of the reflected packet) | Sender sends with TTL 255 | `ttl − Sender TTL` if `ttl` is changed. Not known when Sender TTL is larger than the TTL sent, such as the 255 of a reflector that cannot read it |
| `rev_hops` | 255 − TTL of the received IP header | Reflector sends with 255 | Meaningless with devices that reply with 64, such as Cisco RSP3. Reference value. Not known when the kernel does not tell the TTL |
| `max_clock_error` | Sender ErrEst + Reflector ErrEst (in seconds) | — | Upper bound on one-way delay error. If either end's Multiplier is 0 (error unknown, §7.6), it becomes the sum of only the known ends and is no longer an upper bound, so `max_clock_error_unknown=true` is attached. In the summary, true if even one accepted packet is affected |

For T1, the kernel TX timestamp (T1') is used when available; otherwise the user-space time written into the packet is used (§8.2).

### 7.2 Loss, Duplicates, and Reordering

| Item | Definition |
|------|------|
| `sent` | Number of packets for which sending was attempted (excluding send errors). Includes `not_sent_too_large` |
| `send_errors` | Number of packets that were due and that the sending host could not send (§6.5). They are in no other count. With any of them, `loss` and `loss_split` are not usable, and a threshold on them can be breached but not passed (§7.7). A run of a monitoring session or a window with send errors and `sent` 0 is no success: its summary is `invalid`, and an error of the stage `test` with the reason `local_failure` and the cause of the first one follows. The run of a continuous session goes on. An ad hoc test ends with the same error (exit code 1), and its summary is not `invalid`. One that is stopped before has that error as well, after its `aborted` summary, and keeps exit code 130 |
| `received` | Number of unique Sender Sequence Numbers accepted |
| `lost` | Number of sent packets not accepted by `T1 + timeout` (round-trip loss per RFC 6673) |
| `pending` | Number of sent packets that have not yet reached `T1 + timeout` at aggregation time (window summaries, aborted runs). Counted as neither lost nor received |
| `loss_ratio` | lost / (sent − pending). If the run ends normally, pending = 0, so lost / sent |
| `not_sent_too_large` | With `dont_fragment`, the number of packets that the sending host refused because they exceed the MTU of the outgoing interface (§6.1.2). They are among `sent`, and among `lost` (or `pending`), as no reply can come. In the loss split they are lost on the forward path |
| `not_sent_mtu` | The MTU that refused them, in octets of the IP packet. 0 when there are none, or when the kernel did not tell it |
| `late` / `stray` | Number of replies dropped in step 3 of the receive procedure in §6.5. Not counted as loss or duplicates |
| `reflected_mismatch` | With RFC 6038 Reflect Octets, the number of replies in which the padding requested for reflection (`padding_to_reflect` octets) did not come back at the start of the reply's padding (§6.2). The reply is used for measurement (counted in received) |
| `dup_forward` | Number of additional packets with the same Sender Sequence Number but a different Reflector Sequence Number (duplicated on the forward path) |
| `dup_reverse` | Number of additional packets with both the Sender and Reflector Sequence Numbers identical (duplicated on the reverse path) |
| `reordered` | RFC 4737 §3.3: look at Sender Sequence Numbers in arrival order and count those smaller than `NextExp` as reordered. Comparison uses RFC 1982 serial number arithmetic, so it is correct even when numbers wrap past 2^32 |
| `reordered_reverse` | The same procedure applied to the Reflector Sequence Number (valid only with a stateful reflector). Reverse-path reordering |
| `lost_forward` / `lost_reverse` (estimated) | Estimated for stateful reflectors following the approach of RFC 8762 §4. With the first reflected number of the window (or run) as base B: `reflected = (R_max − B + 1) − number of forward-path duplicate copies`, `lost_forward = sent − reflected`, `lost_reverse = reflected − received` (R_max is the largest accepted Reflector Sequence Number). How the base is determined and when it cannot be computed are described below. `loss_split_valid=true` only when it could be computed |
| `loss_split_valid` | Whether `lost_forward` / `lost_reverse` are valid. Always false with a `copy_sender` reflector |

Delay metrics use only the first-arriving packet for each Sender Sequence Number (RFC 7679 §3.5).

Forward-path loss does not consume a reflected number, while reverse-path loss leaves a gap in reflected numbers. When there is loss, whether packets at the start or end were reflected with only their replies lost cannot be determined from the received replies, so the forward/reverse breakdown is computed conservatively by the following rules.

1. Base B is determined only when (a) it is the first window of a new Full session (B = 0), (b) the end of the previous window is determined (B = previous window's R_max + 1), or (c) the window has neither loss nor pending (B = smallest accepted R; the breakdown is trivially 0 / 0). Otherwise `loss_split_valid=false`. In Light, the sender has no way to know where a flow's reflected numbers start, so no breakdown is reported for windows with loss
2. The window end (R_max + 1) is carried over to the next window only when the base is known, there is neither loss nor pending, and the observed R values run contiguously from B to R_max (including forward-path duplicate copies). A window with loss does not pass a base to the next window
3. No breakdown is computed when there is an R smaller than B (overtaking across a window boundary), R rolls back, there is loss while R = S throughout (indistinguishable from copy_sender), or there are pending packets. Nor is one computed for a window with loss if, while it was open, a reply to a packet of an already summarized window arrived with an R of B or larger: a copy made on the forward path, which took a number that would look like a lost reply. The same goes for the smallest R of a later window when it lies from B up to R_max: a packet of that window was reflected before one of this window, or before a copy. If the R of the summarized window is larger than R_max, the window does not pass a base on
4. Packets reflected at the end whose replies were lost are counted as forward-path loss (same as RFC 8762 §4). A copy duplicated on the forward path whose reply was also lost, or came after the timeout of its packet or after the windows that its number belongs to were summarized, cannot be observed in time, so it is counted as reverse-path loss. So is a packet of a later window that was reflected within this one and whose reply had not arrived when this one was summarized

### 7.3 Jitter (Delay Variation)

Metrics that do not require synchronization are primary, and each name makes its definition explicit.

| Name | Definition | Source |
|------|------|------|
| `ipdv_rtt` | Difference in rtt between 2 packets accepted consecutively in send order: D(i) = rtt(i) − rtt(i−1). Aggregated as mean(|D|), max(|D|), p95(|D|) | RFC 3393 / RFC 5481 §4.1 |
| `ipdv_fwd` / `ipdv_rev` | The same procedure applied to fwd_delay / rev_delay. Clock offset cancels out in the difference, so no synchronization is needed (frequency error remains) | RFC 3393 §1.3 |
| `pdv_rtt` | rtt − min(rtt). Aggregated as p95, p99, p99.9 | RFC 5481 §4.2 |
| `jitter_rfc3550` | In arrival order, J = J + (|D| − J)/16 (D is the difference between the arrival interval and the send interval = the difference in rtt). J at the end of the run. Undefined with fewer than 2 samples (§7.5) | RFC 3550 §6.4.1 (same as twampy) |
| `rtt_stddev` | Sample standard deviation of rtt | Same as common exporters |

perfSONAR twping's "jitter = P95 − P50" is nearly synonymous with the p95 of `pdv_rtt`, so it is included in the summary under the alias `jitter_p95_p50`.

### 7.4 One-Way Delay Validity

`fwd_delay` / `rev_delay` are `valid=true` only when all of the following hold.

1. The S bit of the Sender's Error Estimate is 1 (the local host's clock is synchronized)
2. The S bit of the Reflector's Error Estimate is 1
3. The error is known at both ends: neither Multiplier is 0 (§7.6)
4. The time scale of the timestamps is known: with PTPv2 on either side, the Sender has to know its TAI offset (§8.7)
5. Neither value is negative (a negative value indicates clock offset; counted in `negative_owd_total`)

Values are output even when `valid=false`, but the CLI displays them with `(unsync)` and they are not observed in Prometheus histograms. The IPDV metrics do not depend on this check.

### 7.5 Aggregation Units and Statistics

- The aggregation unit is the run (periodic / ad hoc) or the window (continuous)
- For each delay metric, min / mean / median / max / p95 / p99 / stddev are computed. Percentiles are those of the samples in ascending order (sample count limit `max_samples_per_run`, default 100,000; above that, samples are thinned at even intervals), with linear interpolation between the two closest ranks (Hyndman and Fan type 7, the default of NumPy and R)
- When there are no samples, percentiles and median are undefined (`null` in JSON, no observation in Prometheus). `jitter_rfc3550` is also undefined with a single sample, and the `ipdv_*` without a pair of consecutive replies. Every output agrees on what is undefined: the JSON Lines records have `null`, the messages of the API leave the field unset, and Prometheus and OTLP have no value
- The run summary includes start time, end time, configuration (TestSpec), actual source/destination addresses and ports, SID (Full), synchronization state of both ends, and the timestamping mode

### 7.6 Interpreting the Error Estimate

- Value = Multiplier × 2^(Scale − 32) seconds. S bit = synchronized, Z bit = timestamp format (0: NTP, 1: truncated PTPv2, RFC 8186 §2.3)
- Multiplier = 0 is corrupt per the RFC, but to cope with known Reflector-side bugs, with `tolerate_zero_multiplier: true` (default) it is accepted as "error unknown" and the one-way delays are set to `valid=false`. The summary's `max_clock_error_unknown` is set to true (§7.1). If false, the packet is dropped
- Each Error Estimate governs its own timestamps: the Z bit of the Error Estimate selects the format of T2 and T3, that of the Sender Error Estimate the format of the echoed T1. The Sender always reads each timestamp by its Z bit, whatever was configured or negotiated (RFC 8186 §2: an implementation of the extension must be able to interpret both). A reply in another format than expected is measured as usual, and the summary reports the format seen (`timestamps.reflector`, §9.5)
- **Inconsistent format indicators**: a reply whose timestamps cannot be converted is accepted (it counts for loss, duplication and reordering), counted in `unsupported_timestamp_format`, and left out of the delays. This is so when Z = 1 and the nanoseconds of T1, T2 or T3 are 10^9 or more, which no truncated PTPv2 timestamp has, and when the Z bit of the Sender Error Estimate differs from the one sent, as nothing then tells in which format T1 came back. An indicator that is wrong but leads to a possible value (PTPv2 timestamps with Z = 0) cannot be told from a clock that is far off: the RTT stays plausible, one of the one-way delays is negative by decades, and `owd_valid` is false (`negative_owd`)
- When the Sender does not know its TAI offset (§8.7) and T2 / T3 are PTPv2, the one-way delays of that packet are not valid, whatever the S bits say. The RTT is

### 7.7 Result Quality and Thresholds

Every run and window summary says per metric whether it can be used (**quality**), and a test can name conditions that its results must not meet (**thresholds**). Both are computed from the summary alone, in the same way by gotwampd and by `ping --direct` (ADR 0023).

**Quality**. Each entry is `usable`, or not with the `reasons`, and has the number of `samples` behind the metric.

| Entry | Metrics | Samples |
|------|------|------|
| `loss` | `lost`, `loss_ratio` | sent − pending |
| `loss_split` | `lost_forward_est`, `lost_reverse_est` | sent − pending |
| `dup` / `reordered` | `dup_forward` + `dup_reverse` / `reordered` | received |
| `rtt`, `fwd_delay`, `rev_delay`, `reflector_delay` | The delays (§7.1) | Replies with usable timestamps |
| `ipdv_rtt`, `ipdv_fwd`, `ipdv_rev` | The delay differences (§7.3) | Pairs of consecutive replies |
| `rtt_variation` | The other metrics of §7.3, `rtt.stddev` | As `rtt` |

A metric needs `min_samples` samples (default 1). The delay differences need one less, as n replies in a row give n − 1 of them, and at least 1. `rtt_variation` needs at least 2: a single sample has no variation.

| Reason | Meaning |
|------|------|
| `no_packets` | No packet was received or lost yet |
| `no_replies` | No reply arrived |
| `unusable_timestamps` | Replies arrived, but none whose timestamps give a delay (§7.6) |
| `too_few_samples` | Fewer samples than needed |
| `sender_not_synchronized` / `reflector_not_synchronized` | A packet or reply without the S bit (§7.4) |
| `error_bound_unknown` | An end did not tell the error of its clock (§7.6) |
| `negative_delay` | A one-way delay was negative (§7.4) |
| `time_scale_unknown` | PTPv2 timestamps without a known TAI offset (§8.7). It is there only when no other reason on the clocks is: without the offset a delay is often negative, or the sender not synchronized, and `timestamps` tells the cause |
| `accuracy_budget_exceeded` | The error of the clocks is larger than `accuracy_budget` |
| `reflector_sequence_unusable` | `loss_split_valid` is false (§7.2) |
| `aborted_run` | The run was stopped before its end. For thresholds only: the metrics hold for the packets sent until then |
| `invalid_run` | The results of the run are invalid (§5.6). No metric is usable |
| `baseline_unusable` | In a comparison (§7.7.1), the first row has no usable value of the metric. For thresholds only |
| `send_errors` | The sending host could not send some of the packets (§7.2), so that the loss is only that of the others. For `loss` and `loss_split` |

- The reasons about the clocks apply to `fwd_delay` and `rev_delay` only. RTT stays usable when they are not, and so do the delay differences
- `one_way` tells what is known of the accuracy of the one-way delays: `sender_synced`, `reflector_synced`, `error_bound` (the largest sum of the errors both ends told, unset when an end did not tell it) and, with an `accuracy_budget`, `budget` and `within_budget`. The one-way delays are not usable when the bound exceeds the budget. A bound that is not known is within no budget
- `owd_valid` and `loss_split_valid` keep their meaning. `owd_valid` does not look at the number of samples or at the budget

**Thresholds** are conditions `METRIC>LIMIT` or `METRIC>=LIMIT`, separated by commas, such as `loss>1%,rtt.p95>=20ms`. White space around a condition and its operator is ignored. At most 16 conditions and 256 octets. The metrics have the names of the summary:

| Metric | Limit | Quality |
|------|------|------|
| `loss` (`loss_ratio`) | A percentage (`1%`) or a ratio (`0.01`), at most 100% | `loss` |
| `lost` | A number of packets | `loss` |
| `lost_forward_est`, `lost_reverse_est` | A number of packets | `loss_split` |
| `dup` (`dup_forward` + `dup_reverse`), `reordered` | A number of packets | `dup`, `reordered` |
| `rtt.*`, `fwd_delay.*`, `rev_delay.*`, `reflector_delay.*`, with `min`, `mean`, `median`, `max`, `p95`, `p99`, `stddev` | A time with its unit (`20ms`) | That of the delay. `stddev` needs at least 2 samples |
| `jitter.ipdv_rtt_*`, `jitter.ipdv_fwd_*`, `jitter.ipdv_rev_*`, with `mean`, `max`, `p95` | A time | `ipdv_rtt`, `ipdv_fwd`, `ipdv_rev` |
| `jitter.pdv_rtt_p95`, `jitter.pdv_rtt_p99`, `jitter.pdv_rtt_p999`, `jitter.jitter_rfc3550`, `jitter.jitter_p95_p50` | A time | `rtt_variation` |

- A condition is **breached** when it is met, **not evaluated** when the quality of its metric says that it is not usable or the run was aborted, and **passed** otherwise. What was not evaluated has no value, only the reasons. The comparison is exact: a value on the limit is breached by `>=` and not by `>`
- With packets that could not be sent (`send_errors`), a condition on the loss is breached when it would be even if each of them had got a reply: for `loss` that is `lost` / (sent − pending + `send_errors`), and `lost`, `lost_forward_est` and `lost_reverse_est` stay as they are. Its value is that of the summary. Otherwise it is not evaluated. This holds only where `send_errors` is the only reason, and also for the row of a comparison (§7.7.1), but not for its baseline
- The outcome of the test is breached if any condition is, else not evaluated if any was not, else passed
- `reordered_reverse` and the two directions of `dup` are not metrics: a reflector that does not number its replies on its own (`copy_sender`) makes them 0 or misleading, and the summary cannot tell
- Without thresholds a summary has no outcome, and nothing else changes

#### 7.7.1 Comparisons

An ad hoc test can compare 2 to 8 values of one parameter, DSCP or padding: whether the path treats traffic classes differently, or loses large packets (ADR 0028). Each value is a **row**, and the first is the **baseline**. Every other parameter is the same for all rows. Monitoring sessions do not have comparisons: a session per value has the same purpose, and Prometheus compares their metrics (docs/ops/metrics.md).

**One test's traffic, shared.** `count` and `interval` are those of the whole comparison, which sends what one test with them sends. With N rows:

- Fixed schedule: packet k of the comparison leaves at `t0 + k × interval` and belongs to row `k mod N`. A row therefore sends every `N × interval`, starting `r × interval` after the first row (r = 0 for the baseline). The rows see the same path at the same time, and no two of their packets leave together
- Exponential schedule (§6.5): each row is a Poisson stream of its own with the mean `N × interval`, from a common `t0`. Together they are a Poisson stream with the mean `interval`
- A row sends `count div N` packets, and the first `count mod N` rows one more, so that the rows add up to `count`. There must be at least one packet per row

**One start.** Each row has its own socket and Sender Port, and in Full its own test session, all on one control connection where the Server allows it (§5.6.2). No row sends a test packet before every row is ready; if one cannot be set up, nothing is sent and the test fails with the error of that row. A failure of the control connection itself, or of the common Start-Sessions, belongs to no row. Once they have started, a row that fails leaves the others running, and the test fails with that error after their results. A comparison is refused with a fixed Sender Port, which the rows cannot share. With an `ssid` the rows have the same one, and the Sender Port tells them apart.

**What is refused**: fewer than 2 or more than 8 values; a value twice; a DSCP outside 0–63; a padding that the test does not accept (§9.2), as in a test of its own; `dscp` in a comparison of DSCP values, or `padding` in one of padding; fewer packets than rows; and `min_samples` greater than the packets of a row, when there are thresholds.

**Limits.** They hold for the comparison as it is asked for or for its rows, and a refusal names the values of the request that lead to it (InvalidArgument, exit code 2):

| Limit | Applies to | Reason |
|------|------|------|
| 2–8 values | The comparison | One value has nothing to be compared with. Each row takes a socket, and in Full a test session and a port of the server |
| `interval` ≥ 1ms | The comparison | The rate of one test (§9.2) |
| N × `interval` ≤ 1h | A row | N rows make a cycle of N × `interval`, which is the interval of a row, and no test has one above 1h, so that a request cannot hold its sockets for days. With 2 rows `interval` is at most 30m, with 8 at most 7m30s |
| `count` ≤ 100,000 | The comparison | It sends what one ad hoc test sends (§9.5) |
| `count` ≥ N | The comparison | Every row sends at least one packet |
| `count div N` ≥ `min_samples` | The row with the fewest packets, when there are thresholds | No threshold of that row could be evaluated otherwise |

A delegated test also has the bounds of `daemon.delegation` (§9.5), which count the comparison as one test.

**Results.** Each row has a summary like that of a test of its own, with the `quality` above, and the DSCP that its replies arrived with. A row with too few samples has the reason in its `quality`; its metrics are not compared.

**Path MTU.** A comparison of paddings with `dont_fragment` (§6.1.2) tells the sizes that pass from those that do not. Without it large packets are fragmented, and a row shows a problem only where fragments are dropped. A row whose packets the sending host refuses is a row with loss and `not_sent_too_large`; the others are not affected, and the thresholds decide as for any loss.

**Thresholds** apply to every row. A comparison takes one more form of condition, `METRIC>baseline+LIMIT` or `METRIC>=baseline+LIMIT`, such as `rtt.p95>baseline+5ms` or `loss>baseline+1%`:

- The value is that of the row less that of the baseline, and is negative where the row is better. The limit has the form it has without `baseline`; for `loss` it is in percentage points
- The baseline does not have these conditions: its verdict lists the others only
- It is **not evaluated** when the row has no usable value, with the reasons of the row, or when the baseline has none, with `baseline_unusable`. It is never passed then
- Without a comparison such a condition is refused. The other conditions mean what they mean in any test
- The outcome of the comparison is breached if a condition of any row is, else not evaluated if any was not or a row has no results, else passed

---

## 8. Timestamping and Clocks

### 8.1 Modes and Selection

| Mode | T4 (Sender receive) / T2 (Reflector receive) | T1 / T3 (send) | Conditions |
|------|----------------------------------------|----------------|------|
| `kernel` | SCM_TIMESTAMPING cmsg from SO_TIMESTAMPING (SOF_TIMESTAMPING_RX_SOFTWARE \| SOFTWARE). If unavailable, SCM_TIMESTAMPNS from SO_TIMESTAMPNS | `time.Now()` immediately before sending. The Sender additionally obtains the TX time from MSG_ERRQUEUE with SOF_TIMESTAMPING_TX_SOFTWARE \| OPT_ID \| OPT_TSONLY and uses it as T1' | Linux. No privileges required |
| `hardware` | NIC hardware timestamp (SOF_TIMESTAMPING_RX_HARDWARE \| RAW_HARDWARE, ts[2] of SCM_TIMESTAMPING). If absent for that packet, the kernel software timestamp | `time.Now()` immediately before sending. The Sender's T1' is the NIC's transmit time (TX_HARDWARE; OPT_TX_SWHW is not set, so one entry per packet; software if the NIC does not take one) | The NIC supports the receive filter `HWTSTAMP_FILTER_ALL` and the PHC is synchronized to CLOCK_REALTIME (phc2sys). If NIC timestamping is disabled, it is enabled (SIOCSHWTSTAMP, requires CAP_NET_ADMIN). Falls back to `kernel` if unusable. Configured with `daemon.timestamping: hardware` and `daemon.hardware_interface` (ADR 0014) |
| `userspace` | `time.Now()` right after `recvmsg` | `time.Now()` immediately before sending | All environments |
| `auto` (default) | At startup, try setting the socket options; `kernel` on success, `userspace` on failure. `hardware` is not tried (it changes NIC-wide settings, so only when explicitly configured) | | |

- The timestamping mode used is recorded in the run summary and the metric `gotwamp_timestamping_mode`
- All times use CLOCK_REALTIME (wall clock). T1 is carried in the packet to the peer, so a monotonic clock cannot be used. Kernel software timestamps are also based on CLOCK_REALTIME
- With `hardware`, the NIC time is the PHC time as is, and the difference between the PHC and CLOCK_REALTIME is not corrected (v0.x assumes "the PHC is synchronized to CLOCK_REALTIME"; correction via PTP_SYS_OFFSET is a future extension). As a safeguard, if the NIC time and software time of the same datagram differ by more than ±1ms, the software time is used (if there is no software time, a NIC time 1ms or more in the future of the user-space receive time is discarded). A PHC aligned to TAI by ptp4l (off by 37 seconds) is not used because of this safeguard. The Sender then does not use the NIC's transmit time either (§8.2)
- When enabling the NIC for `hardware`, settings are only ever widened (receive filter to ALL; transmit turned ON only when it is OFF; transmit modes such as one-step PTP are preserved). They are not restored on exit
- With `hardware`, sockets bound to a wildcard address need the interface on which timestamps are taken to be specified. The interface is `daemon.hardware_interface`; for a Light sender, if it is empty, the interface of the route to the destination is used. If it cannot be determined, it falls back to `kernel`. Sockets bound to a specific address use that address's interface. Changing `hardware_interface` requires a restart (it is not applied on reload). Specifying `hardware_interface` when `timestamping` is not `hardware` produces a warning
- `daemon.hardware_interface` does not bind any socket; `interface` does (§6.1.1), and needs no hardware timestamping. A socket that is bound to an interface and to a wildcard address takes the timestamps of that interface's card, whatever `hardware_interface` says. A VRF has no card: there a Light sender uses the interface of the route to the destination within the VRF, and a listener uses `hardware_interface`, which has to be a member of the VRF
- The NIC result for `hardware` is logged only once per combination of interface and result: a Warn with the reason if unusable, or an Info with the PHC device (`/dev/ptpN`, the target for phc2sys) if usable. The mode shown in the daemon status (`GetStatus`) is determined from the socket opened on the `hardware_interface` wildcard
- The number of NIC times discarded on receive (`RxMeta.HardwareRejected`), over all test sockets of the daemon, is the metric `gotwamp_timestamping_hardware_rejected_total` (§9.6), `GetStatusResponse.hardware_timestamps_rejected` and, when not 0, part of the `timestamping` line of `gotwamp status`. The first is logged at Warn, later ones at most once a minute with the number left out (`suppressed`). Inconsistencies on the send side are visible via `tx_timestamp_invalid` (§8.2)
- A clock step during a run can produce a negative RTT. Negative `rtt` values are counted in `invalid_rtt_total` and excluded from statistics

### 8.2 Handling TX Timestamps

- The Timestamp in the packet (T1) must be fixed before sending, so the user-space time is written
- The kernel TX timestamp T1' arrives asynchronously in the errqueue after sending. On each iteration of the send loop, the Sender reads the errqueue non-blocking (`MSG_ERRQUEUE | MSG_DONTWAIT`), maps `sock_extended_err.ee_data` (the send counter from OPT_ID) to the seq, and records T1'. The Sender counts along, also after a failed send. Kernels differ in whether they count a packet that they refuse while they build it, for its size (§6.1.2) or for want of memory (EAGAIN, ENOBUFS): those before Linux 6.8 do, later ones do not. After the first such packet gotwamp asks the kernel once, with a refused packet of a socket of its own on loopback. A packet that the kernel does not permit (EPERM) can have been refused before the count, by an IPsec policy, or after it, by a packet filter. After such a packet, and without an answer to the question above, the transmit timestamps of the socket end, and T1 is used: a T1' of another packet would be worse. A continuous session keeps its socket, so there one refused packet ends them until the run ends
- If T1' has not been obtained when the reflected packet is handled, wait for it until `tx_timestamp_wait` (default 1ms) after the packet arrived (T4), and not at all once the transmit timestamps of the socket have ended; if still absent, use the user-space T1 and increment `tx_timestamp_missing_total`. Because the wait counts from the arrival, the packets behind wait at the same time, and a driver that gives no transmit timestamps cannot hold up the receiver
- RTT computation prefers T1'. If there is an inconsistency, such as T1' being 100µs or more older than the user-space T1, fall back to the user-space value (the same sanity check as the DoubleZero implementation). With `hardware`, a reply whose NIC receive time was discarded (§8.1) does not use its T1' either: a PHC that is ahead by less than the RTT gives a T1' between T1 and T4. Both are counted in `tx_timestamp_invalid_total`
- The Reflector must write T3 into the packet, so it cannot use TX timestamps. The Reflector's Error Estimate includes the user-space error of T3

### 8.3 Obtaining Clock Synchronization State

- `internal/clock` calls `unix.Adjtimex` every second and considers the clock synchronized if `state != TIME_ERROR` and `status & STA_UNSYNC == 0`. It keeps `maxerror` (µs) as the maximum error
- chrony / ntpd / systemd-timesyncd all update the kernel synchronization state, but in some environments it is not reflected, so it can be overridden in configuration: `clock.sync: auto | synced | unsynced`, `clock.max_error: <duration>`
- The synchronization state and maximum error are exposed in metrics (`gotwamp_clock_synchronized`, `gotwamp_clock_max_error_seconds`) and in `gotwamp status`
- The same read gives the TAI offset of the kernel (`timex.tai`, TAI − UTC in seconds), which PTPv2 timestamps need. 0 is what the kernel starts with and what it keeps when no time daemon sets it, and means unknown. `daemon.clock.tai_offset` overrides it (§8.7). A change is logged. Only when `sync`, `max_error` and `tai_offset` are all overridden is the kernel not read

### 8.4 Computing the Error Estimate

1. `err = clock.max_error + method_error`. `method_error` is `kernel_error` (default 5µs) for `kernel` and `userspace_error` (default 50µs) for `userspace`. The config keys are `daemon.clock.kernel_error` / `daemon.clock.userspace_error`, and 0 means the default (there is no way to specify 0 µs). The Reflector takes T3 in user space, so even with `kernel` it uses `max(userspace_error, kernel_error)`. A `hardware` Sender uses `daemon.clock.hardware_error` (default 1µs; `kernel_error` if 0). The Reflector takes T3 in user space even with `hardware`, so it stays at `max(userspace_error, kernel_error)`
2. `e = ceil(err / 2^-32)` (an integer in units of 2^-32 seconds). `scale = 0`. While `e > 255`, repeat `e = ceil(e / 2)`, `scale++`
3. `Multiplier = e` (1–255), `Scale` (0–63), `S` = 1 if synchronized, `Z` = 1 if the timestamps it covers are PTPv2, else 0 (§8.7)
4. Multiplier/Scale are computed as above even when not synchronized. If `clock.max_error` cannot be read via adjtimex, or maxerror is out of range, it is encoded as 16s (the kernel's NTP_PHASE_LIMIT; the same as maxerror when the time source stops updating). Scale 63 / Multiplier 255, meaning "unknown", is not used. Multiplier 0 is never sent
5. With PTPv2 timestamps and an unknown TAI offset, 64 s is added to `err` and `S` is 0 (§8.7)

### 8.5 NTP Timestamp Conversion

- Encoding: `sec = uint32((unix_sec + 2208988800) mod 2^32)`, `frac = uint32(round(nsec × 2^32 / 10^9))`
- Decoding: choose the era that falls within a ±2^31-second window centered on the receive time (reference time). This keeps times continuous across the era rollover on February 7, 2036
- Conversion is confined to `internal/twamp/ntptime`, and unit tests pin the boundaries (1900 epoch, 2036 rollover, frac rounding)
- Leap seconds: follow CLOCK_REALTIME. The 1-second offset at a leap second insertion is not detected (it is excluded as a negative RTT)

### 8.6 Send Timing Accuracy

- Absolute schedule + `time.Sleep` + a short spin (§6.5). `time.Ticker` is not used because it drops ticks under load and drifts
- The send schedule and the timeouts run on the monotonic clock (§6.5). T1 to T4 are wall-clock times (§8.1), so the delays of packets that were in flight during a clock step are wrong by the step
- `realtime.lock_os_thread: true` (default false) pins the send and receive goroutines to OS threads
- Operational recommendations (documented): `GOMAXPROCS ≥ 2`, a higher `GOGC` (e.g. 400) or setting `GOMEMLIMIT`, optionally systemd `CPUSchedulingPolicy=fifo` / `CPUSchedulingPriority`, raising `net.core.rmem_max`, and the receive socket buffers (`reflector.read_buffer`, `sender.read_buffer`, default 1MiB. §6.1)

### 8.7 PTPv2 Timestamps and the TAI Offset

RFC 8186 lets the test packets carry truncated PTPv2 timestamps: 32 bits of seconds since 1970-01-01 00:00:00 TAI and 32 bits of nanoseconds, 0 to 10^9 − 1 (RFC 8877 §4.3). The Z bit of the Error Estimate beside them is then 1. They have the 8 octets of an NTP timestamp, so that no layout changes.

| Where | Setting | Format |
|------|------|------|
| Sender, Full | `timestamp_format: ntp \| ptpv2` | `ntp`: NTP both ways. `ptpv2`: PTPv2 both ways if the Server offers Modes bit 9, else NTP both ways (§5.4) |
| Sender, Light and STAMP | the same | The format of T1. The reflector's is up to the reflector |
| Reflector, Full | `reflector.control.extensions` (`ptpv2_timestamp`) | By the bit the Client set |
| Reflector, Light and STAMP | `reflector.light.timestamp_format: match_sender \| ntp \| ptpv2` | By the Z bit of each packet, or fixed (§6.6) |

**Conversion** (`internal/twamp/ptptime`; the caller supplies the TAI offset):

- Encoding: `t = CLOCK_REALTIME + TAI offset`, `sec = uint32(unix_sec(t) mod 2^32)`, `nsec` as is. Decoding subtracts the offset. Nanoseconds survive unchanged, whereas the NTP fraction is rounded to 2^-32 s
- The seconds wrap on 7 February 2106. As with NTP (§8.5), decoding takes the era within ±2^31 seconds of the receive time
- Leap seconds: at an inserted leap second the kernel sets CLOCK_REALTIME back by one second and raises the TAI offset by one, so that their sum, and with it a PTPv2 timestamp, goes on evenly. The offset is read once a second (§8.3) and may lag by that much. The Sender takes the offset of a run, or of a window of a continuous session, at its start and uses it for every packet of it, both to write T1 and to read T1, T2 and T3: a change in between can never disturb the RTT, but the one-way delays of the rest of that run or window are off by one second against a peer that applied the change. The Reflector takes T2 and T3 of one reply with one offset

**Where the TAI offset comes from** (`daemon.clock.tai_offset`; `gotwamp ping --direct --tai-offset`):

- `auto` (default): the kernel's (§8.3). 0 means unknown
- A whole number of seconds, `0s`–`100s`: that offset, for hosts whose time daemon does not tell the kernel (37s since 2017). `0s` is taken literally: it suits peers that put UTC, not TAI, into their PTPv2 timestamps
- It follows no reload; like the rest of `daemon.clock` a change takes a restart

**Unknown TAI offset**: PTPv2 timestamps are then written with the offset 0, that is, in UTC. This is announced: the Error Estimate has S = 0 and an error that is 64 s larger, which covers the offset (37 s today). The RTT needs no offset, as T3 − T2 and T4 − T1 are each taken on one scale, and stays exact. The one-way delays are off by the TAI offset, and `owd_valid` is false. This applies to a reflector on the peer's side, and to the Sender for T1 as well as for reading the T2 and T3 of a reflector that answers in PTPv2 (§7.6). The Server offers Modes bit 9 all the same.

**Format, synchronization and timestamp source are three things**, reported apart: the format on the wire per end (`timestamps`, §9.5), whether the clocks are synchronized (`clock.sender_synced` / `reflector_synced`), and how the timestamps were taken (`clock.timestamping_mode`, §8.1). PTPv2 timestamps do not make a clock PTP-synchronized, and `timestamping: hardware` does not change the format: the PHC follows CLOCK_REALTIME in either (§8.1), and the TAI offset is added afterwards.

---

## 9. gotwampd Specification

### 9.1 Startup, Roles, and Signals

| Item | Specification |
|------|------|
| Startup | `gotwampd --config /etc/gotwamp/gotwampd.yaml [--log-level debug] [--log-format text]`. The two options go before `daemon.log` of the file. If the configuration file does not exist, only the reflector role is enabled, with default values (the same applies when `--config` is given explicitly: a Warn log is emitted, and a SIGHUP after the file is put in place loads it) |
| Roles | Enabled independently with `sender.enabled` / `reflector.enabled`. If both are false, startup fails |
| SIGTERM / SIGINT | Graceful shutdown: stop starting new runs, send Stop-Sessions for in-progress runs, close the reflector's control connections, flush the exporters, and exit within 5 seconds (NFR-05). A client that connects to the API and sends nothing can take all of that time, but no more; without a shutdown it is disconnected after 10 seconds |
| SIGHUP | Configuration reload (§9.3). One that comes during the start is a reload once the start is over. Only in the first milliseconds of the process, before the program itself runs, does the signal end it as it does by default. With the systemd unit it cannot come then: gotwampd tells systemd when it has started (`Type=notify`, `NOTIFY_SOCKET`), and `systemctl reload` waits for that |
| Exit code | 0 normal, 1 configuration error, 2 socket/permission error at startup, 3 a component (reflector, API, metrics, etc.) failed after startup |
| RPCs during shutdown | RunTest and similar calls made after graceful shutdown has begun are rejected with gRPC `Aborted` (CLI exit code 1, §10.4), and so are changes of monitoring sessions and a reload. The sessions are still shown |
| User | Assumes running as the dedicated user `gotwamp` (§9.10) |

### 9.2 Configuration File (YAML)

A complete example. Defaults are in Appendix A.

```yaml
version: 1

daemon:
  api:
    socket: /run/gotwamp/gotwampd.sock   # gRPC over UDS
    socket_mode: "0660"
    socket_group: gotwamp
    tcp:                                 # Also expose the same API over TCP (ADR 0010). Disabled if listen is empty
      listen: ""                         # e.g. "192.0.2.10:9443". mTLS is mandatory when set
      ca: /etc/gotwamp/tls/clients-ca.pem   # CA for client certificates
      cert: /etc/gotwamp/tls/server.pem
      key: /etc/gotwamp/tls/server-key.pem  # Startup fails unless 0600 or stricter
      allowed_names: [admin]             # CN / SAN (DNS, IP, URI, email). Empty = any certificate signed by the CA (warning)
      delegated_names: []                # Matched the same way; these clients may read, and run tests within daemon.delegation (§9.5)
      read_only_names: []                # Matched the same way; these clients may only read (§9.5)
  metrics:
    listen: "127.0.0.1:9862"             # Prometheus /metrics, /healthz. Disabled if empty
    rtt_buckets: [50us, 100us, 200us, 500us, 1ms, 2ms, 5ms, 10ms, 20ms, 50ms, 100ms, 200ms, 500ms, 1s]
  log:
    level: info                          # debug | info | warn | error
    format: json                         # json | text
  timestamping: auto                     # auto | hardware | kernel | userspace (§8.1)
  hardware_interface: ""                 # With hardware, the NIC for sockets bound to a wildcard address. Changes require a restart
  clock:
    sync: auto                           # auto | synced | unsynced
    max_error: 0s                        # 0 = use adjtimex's maxerror
    userspace_error: 50us                # 0 = default (50us)
    kernel_error: 5us                    # 0 = default (5us). §8.4
    hardware_error: 1us                  # Sender method error with hardware. 0 = kernel_error
    tai_offset: auto                     # auto (the kernel's, 0 = unknown) | TAI - UTC in whole seconds, 0s-100s. For PTPv2 timestamps (§8.7)
  realtime:
    lock_os_thread: false
  limits:
    max_samples_per_run: 100000
    result_history: 1440                 # Number of run/window summaries and run_errors kept per session
    max_concurrent_tests: 16             # Ad hoc measurements (RunTest) that can run concurrently
    max_watchers: 32                     # WatchResults streams that can be open concurrently
    max_sessions: 10000                  # Monitoring sessions, from this file and from the API together
  delegation:                            # Bounds of the ad hoc measurements of delegated clients: of each test, of one client and of all together (§9.5, ADR 0026, ADR 0030)
    destinations: []                     # CIDR prefixes or addresses that may be measured. Empty = nothing is delegated
    control_ports: [862]                 # TCP ports of them that a Full test may connect to: ports, or ranges such as 8620-8629. Empty = no Full test
    light_ports: [862]                   # UDP ports of them that a Light or STAMP test may send to. Empty = no such test
    sender_ports: [1024-65535]           # UDP ports of this host that a test may send from
    max_rate_pps: 50                     # Packets per second of a test
    max_packets: 1000                    # Packets of a test
    max_duration: 60s                    # How long a test may take
    max_padding: 1400                    # Octets of padding per packet
    max_concurrent: 2                    # Tests at once, of all clients together
    max_concurrent_per_client: 0         # Tests at once of one client. 0 = max_concurrent alone limits them
    budget_packets: 10000                # Packets of the tests of all clients together within any budget_period
    budget_packets_per_client: 0         # Packets of the tests of one client within any budget_period. 0 = budget_packets alone limits them
    budget_period: 1h

sender:
  enabled: true
  keys_file: ""                          # Keys for A / E / M (pfs format, 0600 or stricter). Read at startup (changes require a restart)
  read_buffer: 0                         # SO_RCVBUF of the sender's test sockets, e.g. 4MiB. 0 = 1MiB. Capped by net.core.rmem_max (§6.1)
  defaults:                              # Inherited by every session
    profile: ""                          # Peer profile whose settings a test takes (§11.4, gotwamp profile list). Empty = none
    mode: full                           # full | light
    control_port: 862
    receiver_port: 0                     # full: 0 = request the same value as Sender Port. light: 0 = 862
    sender_port: 0                       # 0 = chosen randomly from sender_port_range
    sender_port_range: "49152-57343"
    interface: ""                        # Bind the control connection and the test socket to it (SO_BINDTODEVICE); a VRF by its device. Empty = none (§6.1.1)
    count: 100
    interval: 100ms
    interval_distribution: fixed         # fixed | exponential (mean = interval, §6.5)
    timeout: 2s
    # padding: 27                        # Unset: 27, or 64 with security authenticated / encrypted (§5.9). A value set here applies to every security mode
    padding_fill: auto                   # auto (full: random, light: zero) | random | zero
    dscp: 0                              # 0-63 or ef/af11../cs0..
    ttl: 255
    dont_fragment: false                 # Send the test packets with DF and never fragment them (§6.1.2)
    control_timeout: 15s
    max_pbkdf2_count: 32768              # Full only. Largest Count of a Server Greeting to accept, 1024-4194304 (§5.4)
    control_dscp: 0
    end_delay: 0s
    zero_addresses: false
    start_time: zero                     # zero | now
    accept_alternate_port: true
    tolerate_zero_multiplier: true
    tx_timestamp_wait: 1ms
    reflector_sequence: stateful         # stateful | copy_sender (how the peer reflector assigns Sequence Numbers. §7.2)
    dscp_ecn_monitoring: false           # Read RFC 7750 S-DSCP-ECN. Full: requested from the server (§5.4)
    security: unauthenticated            # unauthenticated | authenticated | encrypted | mixed (Full only)
    key_id: ""                           # KeyID for A / E / M (an identity in sender.keys_file)
    extensions: []                       # Full only. individual_session_control | reflect_octets | symmetrical_size (§5.4)
    require_extensions: []               # Full only. Fail without them: those of extensions, dscp_ecn_monitoring and ptpv2_timestamp (§5.4)
    octets_to_reflect: 0                 # Full only. RFC 6038 Octets to be reflected (0-65535)
    padding_to_reflect: 0                # Full only. RFC 6038 Length of padding to reflect (0-65535)
    stamp: false                         # Light only. Send as STAMP (§6.7)
    ssid: 0                              # Light only. STAMP SSID (0-65535, 0 = not set). Requires stamp
    stamp_zero_ssid: continue            # Light only. continue | stop when the reflector does not return the SSID (§6.7)
    stamp_tlvs: []                       # Light only. location | timestamp_information | class_of_service | direct_measurement | follow_up_telemetry (§6.7). Requires stamp
    stamp_reply_dscp: ""                 # Light only. DSCP that class_of_service asks for on the replies. Empty = dscp
    stamp_authenticated: false           # Light only. Authenticated mode of STAMP with the key of key_id (§6.7). Requires stamp
    stamp_hmac_tlv: false                # Light only. Protect the TLVs with an HMAC TLV, same key (§6.7). Requires stamp
    timestamp_format: ntp                # ntp | ptpv2 (RFC 8186, §8.7). Full: requested from the server (§5.4)
    thresholds: ""                       # Conditions the results must not meet, such as "loss>1%,rtt.p95>20ms" (§7.7). Not for ad hoc tests
    min_samples: 1                       # Fewest samples a metric is usable with (§7.7)
    accuracy_budget: 0s                  # Largest clock error the one-way delays are usable with (§7.7). 0 = no limit
  sessions:
    # control_group: NAME                # Full only. Sessions with the same name share one control connection (§5.6.1). Not in defaults
    - name: tokyo-osaka
      target: 192.0.2.10                 # Host names allowed. ipv: auto | 4 | 6
      ipv: auto
      source: ""                         # Source address (empty = chosen from the route)
      interface: vrf-blue                # Here a VRF. Not daemon.hardware_interface
      mode: full
      schedule:
        type: periodic
        frequency: 60s                   # Run start interval (must be longer than count × interval + timeout)
        jitter: 5s                       # Random delay before the first start (spreads simultaneous starts)
      count: 100
      interval: 100ms
      dscp: ef
      labels: {site: tokyo, link: primary}   # Prometheus labels (up to 8)
    - name: tokyo-osaka-light
      target: 2001:db8::10
      mode: light
      receiver_port: 862
      sender_port: 50000
      schedule:
        type: continuous
        window: 60s                      # Width of each statistics window. count is derived as window / interval
      interval: 1s
      padding: 27

reflector:
  enabled: true
  control:
    listen: ["0.0.0.0:862", "[::]:862"]
    interface: ""                        # Bind every address of listen and the Full test sockets to it (§6.1.1). Empty = none
    acl: []                              # CIDR allow list. Empty = allow all
    max_connections: 64
    max_connections_per_source: 0        # Per client address (IPv6: ipv6_source_prefix). 0 = no limit but max_connections (§5.10)
    max_sessions_per_connection: 16
    max_sessions: 1024
    max_sessions_per_source: 0           # Per client address (IPv6: ipv6_source_prefix), over all its connections. 0 = no limit but max_sessions (§5.10)
    rate_limit_pps: 0                    # Test packets per second, per Full test session. 0 = unlimited (§5.10)
    setup_timeout: 30s                   # 1s-1h. For the complete Set-Up-Response, from the accept (§5.7)
    servwait: 900s
    refwait: 900s
    partial_message_timeout: 60s
    test_port_range: "20000-29999"
    honor_requested_port: true
    verify_sender: address               # address | address_port | none
    sender_address: any                  # any | peer. peer: Accept 3 for a Sender Address other than 0 or the control peer (§6.4.1)
    max_padding: 9000                    # At least 1. Full also returns Accept 3 when 14 + padding > max_packet_size (§5.10)
    pbkdf2_count: 2048                   # Count in the Server Greeting. A power of 2 in 1024-32768
    keys_file: ""                        # Keys for A / E / M (pfs format, 0600 or stricter). Read at startup (changes require a restart)
    modes: []                            # Security modes to offer. Empty = [unauthenticated] without keys_file, all 4 with it
    extensions: [individual_session_control, reflect_octets, symmetrical_size, dscp_ecn_monitoring, ptpv2_timestamp]   # Extensions to offer (all by default)
    enforce_start_time: false            # Drop arrivals before the Start Time of the request as not_started (CMP-26, §6.4)
  light:
    listeners:
      - listen: "0.0.0.0:862"
        interface: ""                    # Bind this listener to it (§6.1.1). Empty = none
      - listen: "[::]:862"
    acl: []
    sequence: per_flow                   # per_flow | copy_sender
    flow_timeout: 900s
    max_flows: 65536
    max_flows_per_source: 0              # Per source address (IPv6: ipv6_source_prefix). 0 = no limit but max_flows (§6.6)
    rate_limit_pps: 0                    # Per source address (IPv6: ipv6_source_prefix). 0 = unlimited
    dscp_policy: copy                    # copy | fixed
    dscp_fixed: 0
    dscp_ecn_monitoring: false           # Write the received DSCP/ECN into the reply's S-DSCP-ECN (RFC 7750)
    stamp: false                         # Reply in STAMP format (§6.7). Cannot be combined with dscp_ecn_monitoring
    stamp_location: true                 # Answer the STAMP Location TLV with addresses and ports. false: with zeros (§6.7)
    stamp_keys_file: ""                  # Keys of STAMP, by SSID or "default" (§6.7). Verifies the HMAC TLV
    stamp_authenticated: false           # Take only authenticated STAMP packets (§6.7). Requires stamp and stamp_keys_file
    timestamp_format: match_sender       # match_sender (by the Z bit of each packet) | ntp | ptpv2 (§6.6, CMP-24)
  ttl: 255
  max_packet_size: 9000
  dont_fragment: false                   # Never fragment the replies, Full and Light (§6.1.2). Changes require a restart
  read_buffer: 0                         # SO_RCVBUF of the Light listeners and the Full test sockets, e.g. 8MiB. 0 = 1MiB. Changes require a restart
  ipv6_source_prefix: 64                 # 32-128. The limits per source count an IPv6 address by this prefix. 128 = each address (§9.9)

export:
  jsonl:
    enabled: false
    path: /var/lib/gotwamp/results.jsonl
    records: [run_summary, window_summary, run_error]   # Add packet for per-packet output. [] = these three, with a warning
    rotate:
      max_size: 100MiB                   # 0 = the default (100MiB)
      max_files: 10                      # Rotated files to keep, 0-1000000. 0 = none: a full file is removed (§9.7)
      daily: false                       # Switch to a new file on the first record of each day (§9.7)
  otlp:                                  # Metrics to an OpenTelemetry Collector (§9.11)
    enabled: false
    protocol: grpc                       # grpc | http (protobuf bodies)
    endpoint: ""                         # host:port, e.g. collector.example.net:4317 (HTTP: 4318). Required when enabled
    url_path: /v1/metrics                # http only
    compression: gzip                    # gzip | none
    tls:
      insecure: false                    # true = plaintext
      ca: ""                             # PEM. Empty = the system's CAs
      cert: ""                           # Client certificate and key (mTLS)
      key: ""                            # 0600
      server_name: ""                    # Name to verify when it is not the host of endpoint
    headers: {}                          # Not for secrets
    headers_file: ""                     # "name: value" per line, 0600. Wins over headers
    resource_attributes: {}              # Added to, or replacing, service.name etc.
    temporality: cumulative              # cumulative | delta
    timeout: 10s                         # Per attempt
    queue_size: 2048                     # Results waiting. When full, the newest is dropped
    batch_size: 64                       # Results per request
    flush_interval: 5s                   # How long a result waits for a batch to fill

store:
  backend: memory                        # memory | sqlite (§9.4). Changes require a restart
  sqlite:
    path: /var/lib/gotwamp/results.db    # Absolute path. The parent directory must exist (systemd StateDirectory)
    retention: 720h                      # 30 days. 0 = unlimited
    max_size: 0                          # Warn when DB plus WAL exceeds this. 0 = no warning
    on_corrupt: reset                    # reset (move aside and start empty) | fail (do not start)
```

Validation rules (excerpt):

- `name` is unique across sessions and matches `[a-z0-9][a-z0-9_-]{0,62}`
- `control_group` is empty or matches the pattern of `name`. It is a key of `sender.sessions[]` only, not of `sender.defaults`. On a Light session it is an error. A session with one has `individual_session_control` in its resolved `extensions`. Two sessions of a group that differ in a setting of the connection (§5.6.1) are an error, which names the first difference; targets are compared when both are IP addresses. A session of the API that differs from its group is accepted and gets connections of its own
- periodic: `frequency ≥ count × interval + timeout + 1s`. An error if not satisfied. With `interval_distribution: exponential`, `count + 6√count + 18` takes the place of `count`: the sending of a run takes longer than that less than once in 60 million runs (§6.5)
- continuous: `window / interval ≥ 10`
- `interval_distribution` is `fixed` or `exponential`
- `padding ≤ max_padding on the reflector side` cannot be verified, so a padding that makes a test packet, or its reply, longer than 1472 octets (the non-fragmenting limit for IPv4 with MTU 1500) produces a warning. It says that the packets are fragmented on such a path, or with `dont_fragment` that they are lost there or not sent
- `dscp` is 0–63 or a name. `ttl` 1–255. `interval` 1ms–1h. `count` 1–1,000,000 (periodic)
- An integer key takes a YAML integer. A number with a fraction or an exponent is an error that names the key and the value, also when it is whole (`99.9`, `10.0`, `1e3`): YAML makes all of them floating-point numbers
- `labels` keys match `[a-zA-Z_][a-zA-Z0-9_]*`. The metric label names `session` / `target` / `mode` / `direction` / `stat` / `kind` / `result` / `stage` / `reason` / `le` are reserved. A key that begins with `__`, which Prometheus reserves, gives a warning: the label is missing from the Prometheus metrics (§9.6), but not from the other outputs
- Free text has no control characters (U+0000–U+001F, U+007F–U+009F), which a terminal or a log viewer can act on, no bidirectional controls (U+061C, U+200E, U+200F, U+202A–U+202E, U+2066–U+2069), which show the text around them in another order, and no U+2028 or U+2029, which end a line for some readers: one is an error, which names its code point and does not repeat it. They are the characters that the outputs of the CLI escape (§10.1). This holds for the values of `labels`, for `key_id`, the zone of an IPv6 address, interface names, the names and values of `export.otlp.resource_attributes`, the names in the lists of `daemon.api.tcp`, `socket_group`, `server_name`, `url_path`, `metrics.listen` and every path, except in a section that is disabled; the other texts have a pattern or a list of values. Sessions and tests of the API (§9.5) are checked alike
- `dscp_ecn_monitoring` applies to both modes: in Full it is requested from the server and used if offered (§5.4), in Light the reflector must be configured for it
- Items that apply to only one mode (Full only: `security`, `extensions`, `require_extensions`, `octets_to_reflect`, `padding_to_reflect`. Light only: `stamp`, `ssid`, `stamp_zero_ssid`, `stamp_tlvs`, `stamp_reply_dscp`, `stamp_authenticated`, `stamp_hmac_tlv`) produce a `does not apply to … mode` error when written on the session itself, and are ignored when inherited from `sender.defaults` (TWAMP Light is unauthenticated only). An ignored value is not reported either: the resolved parameters of the test (`config resolve`, `ResolveTest`, the `spec` of a run or a session) hold the value the test runs with, so a Light test under `sender.defaults.security: encrypted` shows `security: unauthenticated` and no `key_id`. `key_id` applies to Light only with `stamp_authenticated` or `stamp_hmac_tlv`: a test with one of them may set it, and inherits it. A Light test without them drops the `key_id` it inherits, whatever it says of `security`, and one that sets a `key_id` of its own is refused (`key_id: a TWAMP Light test uses a key only with stamp_authenticated or stamp_hmac_tlv`), in a session and in a request (§9.5) alike: it would run unprotected and name a key
- `source` is an IP address without a zone. An IPv6 link-local `source` without `interface`, and a link-local `target` with neither a zone nor `interface`, can never be measured (§6.1.1): in a session, of the file or of the API (§9.5), they give a warning. An ad hoc test with such a source is refused, and one with such a target fails in the stage `connect`
- **Settings without effect** give a warning, never an error, when a session sets them itself. What it inherits from `sender.defaults` or a profile gives none, nor does a value that is the built-in default, which asks for nothing. The rules are judged on the resolved session, and are the same for the configuration file, the API (§9.5) and `gotwamp ping --direct`:
  - `key_id`, in Full with `security: unauthenticated`
  - in Light, what only TWAMP-Control uses: `control_port`, `control_timeout`, `max_pbkdf2_count`, `control_dscp`, `end_delay`, `zero_addresses`, `start_time`, `accept_alternate_port`
  - an item that applies to only the other mode, or a `key_id` in Light without STAMP protection, whose value is the one it would inherit. Another value is an error, as above
  - `count`, `schedule.frequency` and `schedule.jitter` of a continuous session, `schedule.window` of a periodic one
  - `min_samples` in a test without `thresholds`. It decides no outcome there, but still sets which metrics the results call usable (§7.7), which the warning says
- `profile` is empty or the name of a peer profile (§11.4), in `sender.defaults` and in a session. The values a session sets itself come before those of its profile, and these before `sender.defaults`. `profile: ""` in a session drops the profile it would inherit. A value that the profile excludes is an error, inherited or not. A key of `sender.defaults` that the profile next to it sets as well has no effect, which is a warning
- `extensions` accepts only `individual_session_control` / `reflect_octets` / `symmetrical_size`, and `reflector.control.extensions` and `require_extensions` also `dscp_ecn_monitoring` and `ptpv2_timestamp`. Requiring an extension requests it: a resolved Full test has it in `extensions` as well, or `dscp_ecn_monitoring: true` or `timestamp_format: ptpv2`, also where the session says otherwise. `octets_to_reflect` / `padding_to_reflect` / `ssid` are 0–65535
- `stamp` cannot be combined with `dscp_ecn_monitoring` (for both the sender and `reflector.light`). With `stamp`, `padding` is 0 or at least 4. `ssid`, `stamp_tlvs`, `stamp_authenticated`, `stamp_hmac_tlv` and `stamp_zero_ssid: stop` require `stamp`, and `stamp_reply_dscp` requires `class_of_service` in `stamp_tlvs`; one inherited from `sender.defaults` is dropped when the session's own `stamp_tlvs` lack it. A test that turns `stamp` off drops the other STAMP keys that it inherits from `sender.defaults`, the `ssid` included: a request through the API cannot name an empty list. For `sender.defaults`, the values that their `profile` sets count in all these rules. `stamp_tlvs` has no duplicates, and its octets count towards the packet size, as do those of the HMAC TLV
- `stamp_authenticated` and `stamp_hmac_tlv` of a test require `key_id` and `sender.keys_file`, checked like those of `security`. `reflector.light.stamp_authenticated` requires `stamp` and `stamp_keys_file`; `stamp_keys_file` without `stamp` gives a warning. The file is read at startup: unreadable, readable by others, empty, or with an identity that is neither `default` nor an SSID in 1–65535, it is an error, whose text does not quote the line. It is not re-read on reload
- Two sessions with `stamp` and the same `ssid` other than 0 give a warning (§6.7)
- `timestamp_format` applies to both modes, like `dscp_ecn_monitoring`, and combines with everything, `stamp` included. `daemon.clock.tai_offset` is `auto` or a duration of whole seconds in 0s–100s
- `thresholds` has the syntax of §7.7. `min_samples` is 1–1,000,000 and `accuracy_budget` 0–1h. A test with thresholds whose `min_samples` exceeds its packets (`count`, or `window / interval`) is an error, as none could be evaluated. `sender.defaults` are not checked for that, since a session can have a `count` of its own. `thresholds: ""` in a session drops those of `sender.defaults`
- `reflector.control.max_padding` is at least 1, and `pbkdf2_count` is a power of 2 in 1024–32768. `rate_limit_pps`, of `reflector.control` and of `reflector.light`, is 0–100,000,000. `max_connections_per_source` and `max_sessions_per_source` are 0–1,000,000, `max_flows_per_source` is 0–100,000,000, and `reflector.ipv6_source_prefix` 32–128
- `max_pbkdf2_count` is 1024–4,194,304. TWAMP Light, which has no Server Greeting, ignores it
- `reflector.control.dscp` (the DSCP of control connections) is a reserved key and is not accepted in v0.x (§5.1)
- DSCP values such as `dscp` are decimal (a leading 0 does not make them octal: `010` is 10), hexadecimal with a `0x` prefix, or a name
- If `daemon.api.tcp.listen` is specified, `ca` / `cert` / `key` are required and must be absolute paths. A warning if `allowed_names`, `delegated_names` and `read_only_names` are all empty. An empty name, or a name in two of the lists (compared without case), is an error. A warning if `listen` is empty but TLS items are present
- `daemon.delegation`: `destinations` are CIDR prefixes or addresses; an IPv4 prefix in IPv6 form (`::ffff:192.0.2.0/120`) is an error. `max_rate_pps` is 1–1000, `max_packets` 1–100,000, `max_duration` at most 1h, `max_padding` 0–9000, `max_concurrent` 1–1024, `max_concurrent_per_client` 0–1024, `budget_packets` 1–1,000,000,000, `budget_packets_per_client` 0–1,000,000,000 and `budget_period` at most 24h; the durations are greater than 0. `control_ports`, `light_ports` and `sender_ports` are lists of ports 1–65535 and of ranges `first-last`; an empty `sender_ports` is an error, as every test has a sender port. Warnings: a prefix of length 0, `delegated_names` without `destinations`, a value per client above that of all clients, and with `destinations`: `control_ports` or `light_ports` that hold every port, the port or the sender ports of `sender.defaults` outside of the lists (a delegated test that names none is then refused), two or more `delegated_names` without a value per client, and `daemon.log.level` above info with `destinations`, which leaves audit records out
- With `export.otlp.enabled`: `endpoint` is host:port, where an IPv6 address can have a zone (`[fe80::1%eth0]:4317`; the certificate is verified against the address without it); `tls.insecure` excludes the other `tls` items; `cert` and `key` go together; the paths are absolute; `timeout` and `flush_interval` are at most 5m, `queue_size` 1–1,000,000 and `batch_size` 1–1000. Header names the transport sets itself (`content-type`, `user-agent`, `grpc-*`, ...) are an error. Warnings: a name in `headers` that looks like a secret, and `headers_file` over plaintext
- `export.jsonl.rotate.max_size: 0` means the default, 100MiB, and `max_files` is 0–1,000,000, where 0 keeps no rotated file. An empty `export.jsonl.records` means the default list, which a warning says; to write nothing, set `export.jsonl.enabled` to false
- Secret files (`daemon.api.tcp.key`, `sender.keys_file`, `reflector.control.keys_file`, `reflector.light.stamp_keys_file` and, when enabled, `export.otlp.tls.key` and `export.otlp.headers_file`) must exist, be regular files, be inaccessible to anyone other than the owner (0600 or stricter), and have at most 1MiB. A violation is a configuration error. Symbolic links are followed: the rules are about the file they lead to. When such a file is read, the rules are checked on the open descriptor that is then read, so that a file exchanged after the validation is not read unchecked. `gotwamp ping --direct --keys-file` has the same rules, and takes a pipe as well, so that `--keys-file <(command)` keeps the keys off the disk; a configuration cannot name a pipe, which has its content once
- A secret file that belongs to neither root, the user of the process that validates, nor the user `gotwamp` of the packages gives a warning with its path and the user ID of the owner, who can change it
- If `security` is anything other than unauthenticated, `key_id` and `sender.keys_file` are required. If the keys file cannot be read, or the `key_id` in defaults is not in the file, it is a configuration error (exit code 1). If a session in the configuration file has an unknown `key_id`, startup fails, and a reload fails as a whole (InvalidArgument for RunTest / the session API). The keys file read at startup is retained and is not re-read on reload
- `reflector.control.modes` takes the same 4 values as `security`. If it includes anything other than unauthenticated, `reflector.control.keys_file` is required
- `daemon.hardware_interface` is an interface name (15 octets or fewer, without `/`, whitespace or NUL). So are the `interface` keys of the sender (`sender.defaults`, `sender.sessions[]`), of `reflector.control` and of `reflector.light.listeners[]`, or empty for none. Whether the interface exists is not checked: it may appear later (§6.1.1). A session with `interface: ""` drops the one of `sender.defaults`
- `reflector.light.listeners` may repeat an address when the interfaces differ. An address listed twice with the same interface, or both with and without one, is an error
- `sender.read_buffer` and `reflector.read_buffer` are sizes: 0 (the default, 1MiB) or 4KiB–512MiB
- `daemon.limits.max_sessions` is 1–100,000, and `sender.sessions` has at most that many elements
- Every problem of a file is reported at once, up to 1,000; one more entry then says that there are others
- The file is one YAML document. What follows a `---` after it is not read, and a warning says so
- `store.backend` is memory or sqlite. With sqlite, `store.sqlite.path` is an absolute path, `retention` and `max_size` are 0 or greater, and `on_corrupt` is reset or fail
- A warning if the reflector is enabled but both `control.listen` and `light.listeners` are empty (nothing is reflected)

`gotwamp config schema` (§10.2) prints a JSON Schema (draft-07) of the file, for editors (yaml-language-server) and other tools that check a file without gotwampd. A copy is in `docs/ops/gotwampd.schema.json`.

- The schema is generated, never edited: keys and types come from the configuration types, defaults from the default configuration, and enumerations, ranges, patterns and required keys from what the validation answers to values it refuses. A test fails when the copy is stale, and another when the schema and the tables of `docs/ops/config.md` do not list the same keys
- Unknown keys are refused, as by gotwampd. The test parameters of a session have no default in the schema, as they inherit `sender.defaults`; `sender.defaults.padding` has none because it depends on the security mode
- A document that fits the schema can still fail validation. The schema leaves out the rules between keys and the state of files. It gives the bounds of durations and the formats of addresses, port ranges and the like in descriptions only
- The schema is stricter than gotwampd in two ways: it checks keys that gotwampd does not look at (those of a role or an exporter that is off, `count` of a continuous session), and it refuses forms that the reference does not describe (`yes` for `true`, a single-value key without a value). A section, list or map without a value is accepted, as by gotwampd

### 9.3 Monitoring Sessions and the Scheduler

| Type | Behavior |
|------|------|
| periodic | Starts a run every `frequency`. If the previous run has not finished, that iteration is skipped and `runs_skipped_total` is incremented. The first run starts after a random delay in `[0, jitter)` |
| continuous | A single run sends continuously, and statistics are cut every `window` to emit a window summary (waiting for replies may cross window boundaries). Full uses one control connection and one test session for the entire run and does not re-establish them per window. Reflector sequence numbers continue across windows, so the forward/reverse breakdown carries over the base point from the previous window under the rules of §7.2. If a run fails, a new run starts after waiting 5s (ADR 0007) |

- Session lifecycle: on creation it is immediately `running` → `stopped` (`gotwamp session stop`) → `running` (start) → `deleted`. There is no `created` (created but not started) state. A session whose spec changes on reload is re-created, carrying over its previous state (`running` / `stopped`)
- Sessions from the configuration (`source: config`) are distinguished from sessions from the API (`source: api`). Reload targets only config sessions; API sessions are kept until the daemon restarts (session definitions are not persisted. Even with `store.backend: sqlite`, only results survive. §9.4)
- A session that is deleted, through the API or by a reload, loses its results and its metrics. The metrics of every session that a reload removes go first. Its name can be used again once they are gone: with a large result database that takes a moment, in which the creation of a session of that name waits. Other sessions and the shutdown do not wait for it; with `store.backend: sqlite`, results not deleted by the shutdown go with the `retention`
- Sessions that share a control connection (§5.6.1) follow the same rules, each for itself: a reload that changes, adds or removes one stops and starts that one alone, and the others keep their runs
- Applying reload differences: sessions are matched by name, and only those whose spec changed are stopped and re-created. A key written with the value it has without being written is no change, an empty list or map included; nor is the output of `gotwamp config resolve` for the same file. Sessions being stopped are aborted together before waiting for them to finish (Full Stop-Sessions are not waited for serially). Reflector listener changes involve re-binding, so a warning is logged
- A changed `interface` of a session, or of `sender.defaults` for the sessions that inherit it, is a changed spec: the session is re-created. The `interface` keys of `reflector` take a restart, like every `reflector` key
- A changed `sender.read_buffer` applies to the sockets opened from then on (ad hoc measurements and the next run of every session, API sessions included) and re-creates no session. A continuous session keeps its socket until its run ends (e.g. `gotwamp session stop` and `start`)
- `daemon.delegation` takes a restart, like `daemon.limits` and the name lists of `daemon.api.tcp`. The use of the budget, of all clients and of each, is not stored: a restart starts with a whole one
- `daemon.limits.max_sessions` counts the sessions of both sources. Like the other `daemon.limits` it is read at startup, and a changed value takes a restart. A reload fails as a whole, changing nothing, if the file has more sessions than its own `max_sessions`, or if its sessions and those of the API together exceed the value in effect
- `sender.keys_file` is read at startup. A reload fails as a whole, as the start does, if `sender.defaults` (with their profile, and also with `sender.enabled: false`) or a session need a key that gotwampd does not have; the error says that a new key takes a restart
- Reload failures are logged by the daemon whether triggered by SIGHUP or `ReloadConfig` (`gotwamp config reload`). If the level is fixed with `gotwampd --log-level`, a reload does not apply `daemon.log.level` and returns a warning
- A reload re-reads the files of `daemon.api.tcp.ca` / `cert` / `key` and, if their contents changed, uses them for the TLS handshakes from then on; open connections go on. If they cannot be used (unreadable, not PEM, a PEM block that is damaged or cut off in `ca` or `cert`, key and certificate do not match, a new server certificate outside its validity), the reload fails as a whole and the certificates in use stay. The keys of `daemon.api` themselves take a restart; if the file names other paths, the certificates are not re-read (ADR 0010)
- If the daemon starts without a configuration file (whether at the default location or at the location given with `--config`), it keeps that path and loads a file placed there later on reload

### 9.4 Result Store

- Per session, run / window summaries and run_errors are kept in a single ring buffer (`result_history` entries). GetSessionStats returns the summaries only; a run_error newer than the last summary is shown as `last_error` of the session. In addition, per-packet records are kept in memory, at most the latest `max_samples_per_run` of a run or window
- **The per-packet records of a session are always those of the run or window of its latest summary in the ring buffer** (the one published last). There is one for each reply (duplicates, late and stray replies included) and one for each lost packet, so a run that loses every packet has a record of each. A packet that could not be sent, or that was still undecided when the run was aborted, has none. The records of a run or window under way are collected apart and take the place of the kept ones when its summary is published, aborted and invalid summaries included; the summary of a run that sent nothing leaves no records. A window that fails has its run_error after its summary, and the records of the other windows are not touched. A run that ends without a summary changes nothing: one that fails before it sends anything (connect, greeting, setup, request, start) has a run_error only, so the summary and the records of the run before stay together. Likewise, a window of a continuous run that was just opened does not touch the records of the window before; aborting the run gives each open window a summary (`aborted`), and the last of them brings its records. If run_errors push the last summary out of the ring buffer, its records go with it. A summary read back from the database after a restart has no records, since they are not stored; the next summary brings its own
- Per-packet records use a 64-octet compact format holding seq, Reflector Sequence Number, window, T4, TTL, received DSCP/ECN, the 4 delays, and kind and flags. The record of a lost packet holds seq, window, T1 (in place of T4) and a kind of its own. T1–T3, Error Estimate, clock_offset_hint, and hop counts are not kept (WatchResults per-packet events carry all fields)
- Subscriptions (`WatchResults`) deliver summaries and, if requested, per-packet events. Slow subscribers drop events and are notified with `dropped`. A subscription is one buffer of events, whatever the number of sessions it names: 256 events for each named session, of 16 sessions at most (4,096 events), and 256 for a subscription to every session. The events of sessions it does not name take no room in it and are not counted as dropped
- Memory estimate: summaries about 1KiB × 1440 × number of sessions + per-packet 64B × 100,000 for the run or window of the latest summary and as much again for each one under way (one run, or the windows still open: the one being sent and those waiting for replies), per session. These are upper bounds: a run or window has as many records as it has replies and lost packets

`store.backend` selects where results are kept (default `memory`. Changes require a restart).

| backend | Contents |
|---------|------|
| `memory` | Only the in-memory rings above. Lost on restart |
| `sqlite` | Keeps the memory above in front and writes run / window summaries and run_errors to SQLite (ADR 0013). The driver is the pure-Go modernc.org/sqlite (keeping `CGO_ENABLED=0`) |

`sqlite` behavior:

- **What is stored**: run / window summaries and run_errors of named sessions (from the configuration and from the API). Per-packet records and ad hoc measurement results are not stored. Summaries and run_errors are represented as JSON (Go field names; fields added later have zero values in older rows, which for the negotiation and the reason of a run_error mean "not known", §9.5), and in schema version 2 fields equal to their type's zero value are omitted and the result is compressed with DEFLATE using a fixed dictionary (the first octet is the format; about 0.6KB per entry. Version 1 JSON rows are still read as is. The formats are described in the `payload_formats` table. Compressed rows cannot be read directly with `sqlite3`). Session descriptions (target, mode, labels, definition, etc.) are stored as one row when identical, and remain JSON readable with `sqlite3`
- **Writing**: Publish hands results to memory and subscribers immediately; a dedicated writer writes to the DB in batches of up to 256 entries per transaction. If the queue (4096 entries) overflows, that result is not stored but counted (`results_dropped`), and a Warn is emitted. Measurement does not stop. When the DB refuses to delete the results of a deleted session (another process holds its lock for more than 5 s, or the disk is full), the deletion succeeds, a Warn names the session, and the results are deleted with the next results written, the next hourly maintenance or on shutdown. The results that a session of that name has had since the deletion stay, whatever their times are. Until then `--since` shows the old ones too if a session of that name is created again, and does not wait for the lock; they come back with a restart only if shutdown could not delete them either. Only the first deletion waits for a lock; as long as the lock is held, further ones are queued without waiting. After any other refusal each deletion is tried on its own, so that one session whose deletion does not fit on the disk does not keep the results of others
- **Reading**: If `GetSessionStats` has `since` (`gotwamp stats --since`), it is answered with the summaries the store has from that time on. With sqlite, the DB is queried after waiting for the writer to catch up, and can go back as far as `retention` (with memory, the range of the `result_history` history entries). With only `--since`, everything in the range is returned; with `--last N`, the N summaries that ended last (run_errors do not count). For an answer in pages (§9.5), each request reads one page from the DB, not the range. With `since`, both backends order results by end time, and results with the same time in the order they were published; without `since`, the order is that of publication. Without `since`, the most recent `last` entries (CLI default 10) from the most recent `result_history` entries in memory. WatchResults and the session list are answered from memory. At startup, the `result_history` entries of each session that were published last are loaded from the DB, in that order, so that a step of the clock does not change which ones they are. Run errors are stored like summaries and deleted with them after `retention`; the API returns those of the history in memory, and older ones can be read from the DB file only
- **Maintenance**: WAL, `synchronous=NORMAL`. Rows older than `retention` (default 720h = 30 days, 0 = unlimited) are deleted at startup and every hour. A Warn when DB plus WAL exceeds `max_size` (0 = no warning)
- **Schema**: Has a version table and migrates one version at a time at startup. A DB with a newer version is not opened (startup fails)
- **Corrupt DB**: `on_corrupt: reset` (default) moves it aside to `<path>.corrupt-<time>` and starts empty. `fail` does not start. Corrupt is what SQLite reports of the content of the file: a file that is not a database, a damaged page or index, a read that fails or comes short. A database that is locked by another process, that may not be opened or written, or whose disk is full is not corrupt: gotwampd does not start, whatever `on_corrupt` says, and the file stays where it is, since moving it aside would hide good results
- **Path**: `store.sqlite.path` is the name of the file as it is written, the characters `#`, `?` and `%` and a doubled `/` included (they are not read as parts of a URI)
- **Startup and shutdown**: If the DB cannot be opened (corrupt with fail, newer schema, parent directory missing), it is a startup error (exit code 2). On shutdown, after the scheduler and JSONL, the queue is flushed within the remaining shutdown budget before closing (a Warn if it does not finish in time). The last 0.5 s of the budget are kept for that, however long the JSONL output takes
- **Status**: Check with `store` in `GetStatus` (backend, path, results_written / dropped / failed), the `store` line in `gotwamp status`, and the metrics `gotwamp_store_results_{written,dropped,failed}_total` (§9.6)
- After a restart, the API sessions themselves are gone, but their results remain and can be read under the same names
- memory and sqlite pass the same contract test (`internal/store/storetest`)

### 9.5 gRPC API

Package `gotwamp.v1`. Connections are over UDS (default) and, when `daemon.api.tcp` is configured, TCP + mTLS (TLS 1.3, client certificates required, ADR 0010). The same gRPC server answers on both listeners. Authorization is by file permissions for UDS, and by the CA signature and the name lists of `daemon.api.tcp` for TCP.

Clients over the UDS, and those over TCP that `allowed_names` lets in, may call every RPC. Those in `read_only_names` may call only the RPCs that change nothing and send no test packet; those in `delegated_names` may also run ad hoc measurements within the bounds of `daemon.delegation`, and stop their own (ADR 0026). The other RPCs return `PermissionDenied`. This holds for unary and streaming RPCs alike. An RPC that is not classified needs full access.

| Access | RPCs |
|------|------|
| Read-only, delegated and full | GetStatus, GetCapabilities, ResolveTest (sends nothing), ListSessions, GetSession, GetSessionStats, WatchResults, GetReflectorStatus, ListReflectorSessions, and `ServerReflectionInfo` of the reflection service |
| Delegated and full | RunTest (sends test packets), StopTest |
| Full only | ReloadConfig, CreateSession, UpdateSession, DeleteSession, StartSession, StopSession |

**Asking for less access.** A client can have a call treated as one of a lower level with the request metadata `gotwamp-access: read-only` or `gotwamp-access: delegated`. The level in effect is the lower of the two, so it never gives more access. Another value is InvalidArgument. An older gotwampd ignores the metadata; `GetStatusResponse.access` tells the level in effect, and is unset there. `gotwamp mcp` (§10.8) sends it with every call: it uses RPCs of the first row only, or with `--allow-tests` those of the first two, whatever access its connection has.

**Delegated measurements.** `RunTest` of a caller at the delegated level is held to `daemon.delegation` (§9.2), whatever the request asks for. Some bounds hold for each test, two for each client, and two for all delegated callers together (ADR 0030). A test that exceeds one is refused before anything is sent, and the message names the bound and its value:

| Bound | What counts | Status |
|------|------|------|
| `destinations` | The address the test connects and sends to. A name is looked up once (within 10 s), the address is checked, and the test uses that address: it is not looked up again. An IPv4 address in IPv6 form counts as the IPv4 address, and an IPv6 zone does not count. An unspecified or multicast address and 255.255.255.255 are always refused. Without `destinations` every test is refused | PermissionDenied |
| `control_ports` | The `control_port` of a Full test. The UDP port of its test packets is not bounded: they go to the address of the control connection, and to the port that the server names in Accept-Session, so nothing is sent to a port that the server did not offer for the test. `receiver_port` only asks it for one | PermissionDenied |
| `light_ports` | The `receiver_port` of a Light or STAMP test, 862 if it names none | PermissionDenied |
| `sender_ports` | The `sender_port`; without one every port of `compat.sender_port_range`. gotwampd may have the privilege to bind ports below 1024 (§9.10), which other services of the host use | PermissionDenied |
| `max_packets` | `count` | PermissionDenied |
| `max_rate_pps` | 1 / `interval`, which is the mean rate of an exponential schedule | PermissionDenied |
| `max_duration` | `count × interval + timeout + 1s` (with an exponential schedule the bound of §9.2), and `compat.end_delay` in Full. A test that takes longer all the same, such as one whose control connection is slow, is stopped at `max_duration`: the stream has the aborted summary, if there is one, and ends with ResourceExhausted | PermissionDenied |
| `max_padding` | `padding`. Large packets are sent as several fragments, which the bounds on packets would not see. For the same reason, a test packet with all that is before its padding (the header, STAMP TLVs, the octets that Symmetrical Size adds) has at most 1452 octets, which is one Ethernet frame over IPv4 and IPv6, or `max_padding` + 52 if that is more. `dont_fragment` is not bounded: it sends no more and no larger packets | PermissionDenied |
| (no key) | `source_address`, and an `interface` other than that of `sender.defaults`: another path can lead to another host of the same address | PermissionDenied |
| `max_concurrent_per_client` | Tests of this client at once | ResourceExhausted |
| `max_concurrent` | Tests of all clients at once. They count towards `daemon.limits.max_concurrent_tests` too, whose excess is also ResourceExhausted | ResourceExhausted |
| `budget_packets_per_client` | As `budget_packets`, of the tests of this client | ResourceExhausted, as for `budget_packets` |
| `budget_packets` | The `count` of every test that ran within the last `budget_period`. A test takes its whole count when it starts, sent or not, and it counts until `budget_period` after its end | ResourceExhausted, with the time until there is room if that is known |

**Clients.** What is counted per client goes by the entry of `delegated_names` that its certificate matches, the first one if several do. So a renewed certificate goes on with the use of the old one, and two certificates with one name share. A client with full access that asks for less goes by the entry of `allowed_names`, by the name of its certificate where the lists are empty, and over the UDS by its user: all agents of one user are one client. The values per client are limits, not reservations: no client can be shut out by the others if the limits of all clients together fit into `max_concurrent` and `budget_packets`. gotwampd takes a test into the use of its client and of all in one step, and refuses it if one of them has no room. A refusal says whose limit it is; if both are exceeded, it names that of the client. The time it tells is that until both have room. gotwampd keeps the entries of `delegated_names` apart, and up to 1024 other clients (fixed), of which it forgets those with no use left; others beyond that share one more limit per client. Those sharing keep that limit until the last running test and packet charge of the group are gone, even if an individual slot becomes free. The group remembers at most 1024 names. Once full, it also covers new unlisted clients until it becomes idle.

A comparison (§7.7.1) counts as one test, whose traffic it has: the `count` and `interval` of the whole, the largest padding of its rows, the longest time that a row can take, one place of `max_concurrent` and of `max_concurrent_tests`, and one lookup of the target, whose address all rows use. It is refused as a whole. What it has more of is sockets, and in Full test sessions: one per row, on one control connection, or on one each if the server does not take them on one (§5.6.2).

- `ResolveTest` of a delegated caller checks the bounds of one test, and gives the same errors. It does not look up names, and does not check the tests at once and the budgets
- `StopTest` of a delegated caller reaches the tests that the same client started as a delegated one, and is NotFound for others. The client is told by its certificate, or by its user over the UDS
- Each `RunTest` of a delegated caller leaves audit records in the log (§9.8), a refused one too
- `GetStatusResponse.access = 25` and `Capabilities.access = 23` are a `ClientAccess{level, delegation}`: the level of the caller, and the bounds with what is in use of them (`DelegationStatus{destinations, control_ports = 11, light_ports = 12, sender_ports = 13, max_rate_pps, max_packets, max_duration, max_padding, max_concurrent, running, budget_packets, budget_period, budget_remaining, client = 14}`). The numbers are those of all clients together; `client` is a `DelegationShare{name, max_concurrent, running, budget_packets, budget_remaining}` with those of the caller itself, whose limits are those of all clients where the configuration has none per client. The caller can have the smaller of the two `budget_remaining`. It does not learn the names of others. `client` is unset by an older gotwampd, whose empty lists of ports mean that it does not bound them. `delegation` is unset for a read-only caller and where nothing is delegated. `AccessLevel` has `ACCESS_LEVEL_READ_ONLY`, `ACCESS_LEVEL_DELEGATED` and `ACCESS_LEVEL_FULL`

The server also offers gRPC server reflection (`grpc.reflection.v1.ServerReflection`, and `grpc.reflection.v1alpha.ServerReflection` with the same content for older clients), over the UDS and over TCP + mTLS. Tools such as `grpcurl` and AI agents list the services and resolve the request and response types with it, without the proto files. It answers with the definition of the API only, which is public in this repository, so it is always on and has no configuration key, and a read-only client may use it. A client that nothing lets in cannot reach it: authentication comes first, as for every RPC. A reflection stream that a client leaves open ends with Unavailable when gotwampd stops, so that it does not delay the shutdown (§4.4, NFR-05). All clients together have at most 32 of them open (fixed); another one ends with ResourceExhausted.

```proto
syntax = "proto3";
package gotwamp.v1;

service DaemonService {
  rpc GetStatus(GetStatusRequest) returns (GetStatusResponse);          // version, uptime, roles, clock, timestamping, store, exporters
  rpc GetCapabilities(GetCapabilitiesRequest) returns (GetCapabilitiesResponse); // What this gotwampd supports, and what its configuration enables
  rpc ReloadConfig(ReloadConfigRequest) returns (ReloadConfigResponse); // Returns a summary of the differences
}

service SenderService {
  rpc RunTest(RunTestRequest) returns (stream TestEvent);               // Ad hoc measurement (streaming)
  rpc StopTest(StopTestRequest) returns (StopTestResponse);             // Stops an ad hoc measurement by run_id. RunTest streams an aborted summary and closes (ADR 0006)
  rpc ResolveTest(ResolveTestRequest) returns (ResolveTestResponse);    // The test that RunTest would run, without running it
  rpc ListSessions(ListSessionsRequest) returns (ListSessionsResponse); // By name, in pages
  rpc GetSession(GetSessionRequest) returns (GetSessionResponse);
  rpc CreateSession(CreateSessionRequest) returns (CreateSessionResponse);
  rpc UpdateSession(UpdateSessionRequest) returns (UpdateSessionResponse);
  rpc DeleteSession(DeleteSessionRequest) returns (DeleteSessionResponse);
  rpc StartSession(StartSessionRequest) returns (StartSessionResponse);
  rpc StopSession(StopSessionRequest) returns (StopSessionResponse);
  rpc GetSessionStats(GetSessionStatsRequest) returns (GetSessionStatsResponse); // The most recent N summaries, or those since a time. In pages if page_size is set
  rpc WatchResults(WatchResultsRequest) returns (stream TestEvent);     // Subscription
}

service ReflectorService {
  rpc GetReflectorStatus(GetReflectorStatusRequest) returns (GetReflectorStatusResponse);
  rpc ListReflectorSessions(ListReflectorSessionsRequest) returns (ListReflectorSessionsResponse); // Full sessions + Light flows, in pages
}

message TestSpec {
  string target = 1;                 // Host name or IP
  Mode mode = 2;                     // MODE_FULL | MODE_LIGHT. Unset: that of the profile that applies, else of sender.defaults
  optional string profile = 32;      // Peer profile (§11.4). Unset: sender.defaults. Empty: none
  AddressFamily ipv = 3;             // AUTO | IPV4 | IPV6
  string source_address = 4;
  optional string interface = 30;    // Interface or VRF device the control connection and the test socket are bound to (§6.1.1). Unset: sender.defaults. Empty: none
  uint32 control_port = 5;
  optional uint32 receiver_port = 6;
  optional uint32 sender_port = 7;
  optional uint32 count = 8;         // At most 100,000 in RunTest. Not used by a continuous session
  google.protobuf.Duration interval = 9;               // The mean where the distribution is exponential
  IntervalDistribution interval_distribution = 28;     // FIXED | EXPONENTIAL (§6.5). UNSPECIFIED: sender.defaults
  google.protobuf.Duration timeout = 10;
  optional uint32 padding = 11;
  PaddingFill padding_fill = 12;
  optional uint32 dscp = 13;
  uint32 ttl = 14;
  optional bool dont_fragment = 43;  // Never fragment the test packets (§6.1.2). Unset: sender.defaults
  SecurityMode security = 15;        // Full only. A / E / M require key_id to be in sender.keys_file (InvalidArgument otherwise)
  google.protobuf.Duration control_timeout = 16;
  uint32 max_pbkdf2_count = 34;      // Full only. Largest Count of a Server Greeting to accept, 1024-4194304 (§5.4). 0: sender.defaults
  CompatOptions compat = 17;         // zero_addresses, start_time, accept_alternate_port, tolerate_zero_multiplier, control_dscp, end_delay, sender_port_range, reflector_sequence (ReflectorSequence: UNSPECIFIED | STATEFUL | COPY_SENDER)
  optional bool dscp_ecn_monitoring = 18;  // RFC 7750 (Full: where the server offers it)
  string key_id = 19;                // KeyID for A / E / M, stamp_authenticated and stamp_hmac_tlv
  repeated Extension extensions = 20;      // Full only. RFC 5938 / RFC 6038 (§5.4). DSCP_ECN_MONITORING is InvalidArgument: dscp_ecn_monitoring asks for it
  optional uint32 octets_to_reflect = 21;  // Full only. RFC 6038 Octets to be reflected
  optional uint32 padding_to_reflect = 22; // Full only. RFC 6038 Length of padding to reflect
  optional bool stamp = 23;                // Light only. Send as STAMP (§6.7)
  optional uint32 ssid = 24;               // Light only. STAMP SSID
  StampZeroSsid stamp_zero_ssid = 42;      // Light only. CONTINUE (1) | STOP (2) when the reflector returns SSID 0 (§6.7). Unset: sender.defaults
  repeated StampTlv stamp_tlvs = 38;       // Light only. TLVs to ask with (§6.7). EXTRA_PADDING and HMAC are InvalidArgument: padding and stamp_hmac_tlv ask for them. Empty: sender.defaults
  optional uint32 stamp_reply_dscp = 39;   // Light only. DSCP that CLASS_OF_SERVICE asks for. Unset: sender.defaults, else dscp
  optional bool stamp_authenticated = 40;  // Light only. Authenticated mode of STAMP (§6.7). Requires key_id
  optional bool stamp_hmac_tlv = 41;       // Light only. HMAC TLV behind the others (§6.7). Requires key_id
  repeated Extension require_extensions = 25;  // Full only. Requested too; the run fails if the server lacks one (§5.4). Empty: sender.defaults
  TimestampFormat timestamp_format = 26;       // NTP | PTPV2 (Full: where the server offers it, §8.7). Unset: sender.defaults. MIXED is InvalidArgument
  optional string thresholds = 35;             // §7.7. Unset: none in RunTest and ResolveTest, sender.defaults in a monitoring session
  optional uint32 min_samples = 36;            // §7.7
  google.protobuf.Duration accuracy_budget = 37;  // §7.7. Zero: no limit
  TestComparison compare = 46;             // §7.7.1. RunTest and ResolveTest only; InvalidArgument in a session
}

message TestComparison {             // §7.7.1
  ComparisonDimension dimension = 1; // DSCP | PADDING
  repeated uint32 values = 2;        // One row each, 2-8. The first is the baseline
}

enum Extension {                     // Unknown values are InvalidArgument
  EXTENSION_UNSPECIFIED = 0;
  EXTENSION_INDIVIDUAL_SESSION_CONTROL = 1;  // Modes bit 4
  EXTENSION_REFLECT_OCTETS = 2;              // Modes bit 5
  EXTENSION_SYMMETRICAL_SIZE = 3;            // Modes bit 6
  EXTENSION_DSCP_ECN_MONITORING = 4;         // Modes bit 8 (require_extensions and Negotiation only)
  EXTENSION_PTPV2_TIMESTAMP = 5;             // Modes bit 9 (likewise; timestamp_format asks for it)
}

enum TimestampFormat {               // On-wire format of test packet timestamps (§8.7)
  TIMESTAMP_FORMAT_UNSPECIFIED = 0;
  TIMESTAMP_FORMAT_NTP = 1;
  TIMESTAMP_FORMAT_PTPV2 = 2;
  TIMESTAMP_FORMAT_MIXED = 3;        // Results only: replies of one run or window in both formats
}

message Negotiation {                // Which features a run uses. Unset: not known
  NegotiationState state = 1;        // NEGOTIATED (Full) | CONFIGURED (Light: nothing is negotiated)
  optional uint32 offered_modes = 2; // Full: Modes of the Server Greeting as received, unknown bits included
  repeated SecurityMode offered_security_modes = 3;  // Full: the security modes in it
  repeated Extension offered_extensions = 4;         // Full: the extensions in it that gotwamp implements
  SecurityMode security = 5;         // Full: the security mode selected
  repeated Extension extensions = 6; // Full: in use (requested and offered)
  repeated Extension skipped = 7;    // Full: requested and not in use, as the server does not offer them
  repeated Assumption assumed = 8;   // Light: DSCP_ECN_MONITORING (replies in the RFC 7750 layout) | STAMP
}

message PacketResult {
  uint32 seq = 1;                    // Sender Sequence Number
  uint32 reflector_seq = 2;
  google.protobuf.Timestamp t1 = 3;  // The T1 actually used (kernel TX if available)
  google.protobuf.Timestamp t2 = 4;
  google.protobuf.Timestamp t3 = 5;
  google.protobuf.Timestamp t4 = 6;
  google.protobuf.Duration rtt = 7;
  google.protobuf.Duration rtt_raw = 8;
  google.protobuf.Duration fwd_delay = 9;
  google.protobuf.Duration rev_delay = 10;
  google.protobuf.Duration reflector_delay = 11;
  bool owd_valid = 12;
  uint32 sender_ttl_at_reflector = 13;
  uint32 reflector_ttl_received = 14;
  uint32 dscp_received = 15;           // Of the reply, as it arrived
  optional uint32 ecn_received = 35;   // Likewise. Unset: from a gotwampd that does not record it
  bool duplicate = 16;
  DuplicateKind duplicate_kind = 17;
  bool reordered = 18;
  ErrorEstimate sender_errest = 19;
  ErrorEstimate reflector_errest = 20;
  bool t1_from_kernel = 21;
  google.protobuf.Duration clock_offset_hint = 22;
  optional uint32 dscp_reflected = 23;  // RFC 7750, or the STAMP Class of Service TLV: DSCP received by the reflector
  optional uint32 ecn_reflected = 24;   // Likewise for ECN
  StampReply stamp = 34;             // Status and content of each TLV of stamp_tlvs (§6.7). Unset without them
}

message RunSummary {
  string session = 1;                // Empty for ad hoc
  string run_id = 2;                 // ULID
  TestSpec spec = 3;
  Endpoint local = 4;                // Actual address and port
  Endpoint remote = 5;               // Full: with the TCP port of the Server (control_port)
  bytes sid = 6;                     // Full only
  google.protobuf.Timestamp started_at = 7;
  google.protobuf.Timestamp ended_at = 8;
  uint32 sent = 9;  uint32 received = 10;  uint32 lost = 11;  double loss_ratio = 12;
  uint32 send_errors = 56;           // Due and not sent, because the sending host could not. In no other count (§7.2)
  uint32 not_sent_too_large = 54;    // Of sent: refused by the sending host for their size, with dont_fragment (§6.1.2)
  uint32 not_sent_mtu = 55;          // The MTU that refused them. 0: none refused, or not known
  RepliesDiscarded replies_discarded = 39;  // What arrived and was not measured (§6.5). Unset: not known
  uint32 dup_forward = 13;  uint32 dup_reverse = 14;  uint32 reordered = 15;  uint32 reordered_reverse = 16;
  int64 lost_forward_est = 17;  int64 lost_reverse_est = 18;  bool loss_split_valid = 19;
  DelayStats rtt = 20;  DelayStats fwd_delay = 21;  DelayStats rev_delay = 22;  DelayStats reflector_delay = 23;
  bool owd_valid = 24;
  JitterStats jitter = 25;           // ipdv_rtt_{mean,max,p95}, ipdv_fwd_mean, ipdv_rev_mean, pdv_rtt_{p95,p99,p999}, jitter_rfc3550, rtt_stddev, jitter_p95_p50
  HopStats hops = 26;                // fwd_min/max, rev_min/max, fwd, rev. Unset for a direction whose hops are not known (§7.1)
  ClockInfo clock = 27;              // sender_synced, reflector_synced, max_clock_error, timestamping_mode, max_clock_error_unknown, tx_timestamps
  bool aborted = 28;  bool invalid = 29;
  SummaryKind kind = 30;             // RUN | WINDOW
  uint64 negative_owd = 31;  uint64 invalid_rtt = 32;
  uint64 tx_timestamp_missing = 33;  uint64 tx_timestamp_invalid = 34;
  DscpReflected dscp_reflected = 35; // RFC 7750 and Class of Service TLV aggregate (only when there is data)
  StampSummary stamp = 53;           // What the replies said about STAMP (§6.7). Unset: no stamp, or not known
  uint64 unsupported_timestamp_format = 36;
  uint64 reflected_mismatch = 37;    // RFC 6038: replies that did not return the padding requested for reflection (§7.2)
  Negotiation negotiation = 38;
  TimestampInfo timestamps = 43;     // Unset: not known (stored before gotwamp recorded it)
  ResultQuality quality = 44;        // §7.7. Unset: not known (an older gotwampd)
  ThresholdVerdict thresholds = 45;  // §7.7. Unset: the test has none
}

message TimestampInfo {              // Apart from clock: neither the synchronization nor the timestamp source (§8.7)
  TimestampFormat sender = 1;        // Format of T1 as sent
  TimestampFormat reflector = 2;     // Format of T2 and T3 in the replies. Unspecified: no reply
  google.protobuf.Duration tai_offset = 3;  // The Sender's TAI offset. Unset: unknown, or no PTPv2 timestamp was seen
}

message ResultQuality {              // §7.7
  MetricQuality loss = 1;  MetricQuality loss_split = 2;  MetricQuality dup = 3;  MetricQuality reordered = 4;
  MetricQuality rtt = 5;  MetricQuality fwd_delay = 6;  MetricQuality rev_delay = 7;  MetricQuality reflector_delay = 8;
  MetricQuality ipdv_rtt = 9;  MetricQuality ipdv_fwd = 10;  MetricQuality ipdv_rev = 11;  MetricQuality rtt_variation = 12;
  OneWayAccuracy one_way = 13;
}

message MetricQuality {
  bool usable = 1;
  repeated QualityReason reasons = 2;  // QUALITY_REASON_*, the reasons of §7.7 in upper case. Empty when usable
  uint32 samples = 3;
}

message OneWayAccuracy {
  bool sender_synced = 1;  bool reflector_synced = 2;
  google.protobuf.Duration error_bound = 3;  // Unset: not known
  google.protobuf.Duration budget = 4;  optional bool within_budget = 5;  // Unset without a budget
}

message ThresholdVerdict {
  ThresholdOutcome outcome = 1;      // PASSED | BREACHED | NOT_EVALUATED
  repeated ThresholdResult conditions = 2;
}

message ThresholdResult {
  string condition = 1;  string metric = 2;  ThresholdOutcome outcome = 3;
  optional double value = 4;         // Unset when not evaluated
  double limit = 5;  ThresholdUnit unit = 6;  // RATIO | PACKETS | SECONDS, for value and limit
  repeated QualityReason reasons = 7;  // Why it was not evaluated
  optional double baseline = 17;       // The baseline's value, for METRIC>baseline+LIMIT (§7.7.1): value and limit are then differences to it. Unset for others, and when it has none
}

message RepliesDiscarded {           // By the reasons of §6.5; the packets they would have answered are lost
  uint64 malformed = 1;  uint64 auth = 2;  uint64 late = 3;  uint64 stray = 4;  uint64 foreign_source = 5;
}

message DscpReflected {
  uint64 count = 1;                  // Number of replies whose S-DSCP-ECN could be read
  uint32 mode = 2;                   // Most frequent DSCP
  uint64 remarked = 3;               // Number that reached the reflector with a DSCP different from the sent DSCP
  uint64 ce = 4;                     // Number with ECN = CE (11)
}

message StampSummary {               // Of the accepted replies (§6.7)
  message Tlv {                      // One for each TLV of the test packets (stamp_tlvs, HMAC, EXTRA_PADDING), by StampTlvStatus
    StampTlv tlv = 1;
    uint64 answered = 2;  uint64 not_understood = 3;  uint64 malformed = 4;  uint64 not_verified = 5;  uint64 missing = 6;
  }
  repeated Tlv tlvs = 1;
  uint64 ssid_not_returned = 2;      // Replies with SSID 0 to packets with another
  StampLocation location = 3;        // Those without a number are of the last reply that had them. destination, source, source_mac
  uint64 location_changes = 4;       // How often the location differed from the one before
  StampTimestampInformation timestamp_information = 5;  // sync_source_in, timestamp_in, sync_source_out, timestamp_out
  uint64 reply_dscp_refused = 6;     // RP other than 0
  uint64 reply_dscp_remarked = 7;    // Granted, but the reply arrived with another DSCP
  uint64 reply_ce = 11;              // Granted, and the reply arrived with Congestion Experienced
  StampDirectMeasurement direct_measurement = 8;        // sender_tx, reflector_rx, reflector_tx
  StampFollowUp follow_up_telemetry = 9;                // reflector_seq, sent_at, method
  bool authenticated = 10;           // The authenticated mode ran
}

message TestEvent {
  oneof event {
    RunStarted started = 1;          // spec, local, remote, sid, started_at, negotiation (6)
    PacketResult packet = 2;
    PacketLost lost = 3;             // seq, t1
    RunSummary summary = 4;
    RunError error = 5;              // stage (connect|greeting|setup|request|start|test|stop|internal), message, accept code, reason (4)
    EventsDropped dropped = 6;       // For a slow reader: count (events dropped since the previous one delivered; in RunTest, packets)
    ComparisonSummary comparison = 21;  // In place of summary, at the end of a comparison
  }
  string session = 10;               // Empty for an ad hoc test
  string run_id = 11;
  optional uint32 row = 22;          // In a comparison, the row the event belongs to, from 0. Unset for the event comparison, and in other tests
}

message ResolveTestResponse {
  TestSpec spec = 1;                 // The test with every parameter
  repeated ParameterSource sources = 2;  // parameter, origin
  repeated string warnings = 3;      // Settings of the request without effect
}

message CreateSessionResponse {      // UpdateSessionResponse is the same
  Session session = 1;
  repeated string warnings = 2;      // As in ResolveTestResponse, and for the schedule, the labels and the addresses
}

enum SessionState {
  SESSION_STATE_UNSPECIFIED = 0;
  SESSION_STATE_CREATED = 1 [deprecated = true];  // Never reported: a session is scheduled when it is created
  SESSION_STATE_RUNNING = 2;         // Scheduled and running
  SESSION_STATE_STOPPED = 3;         // Paused by StopSession
}

message ComparisonSummary {          // §7.7.1
  TestSpec spec = 1;                 // As in ResolveTestResponse
  repeated ComparisonRow rows = 2;   // In the order of compare.values
  uint32 sent = 3;  uint32 received = 4;  uint32 lost = 5;  // Of all rows
  bool aborted = 6;                  // A row was stopped before its end
  optional ThresholdOutcome outcome = 7;  // Unset: the test has no thresholds
  uint32 control_connections = 8;    // §5.6.2. 1, or one per row. 0 in Light, and from a gotwampd that does not tell
  string control_separate = 9;       // Why the rows had a control connection each. Empty otherwise
}

message ComparisonRow {
  uint32 value = 1;                  // DSCP or padding
  RunSummary summary = 2;            // Unset: the row failed before it had results
  RunError error = 3;                // Unset: it did not fail
  DscpReceived dscp_received = 4;    // DSCP of the replies as they arrived. Unset: none is known
}

message DscpReceived {
  uint64 count = 1;                  // Replies whose DSCP is known
  uint32 mode = 2;                   // Most frequent DSCP
  uint64 other = 3;                  // Replies with another one
}
```

- **Size of a request and its answer**: `extensions`, `require_extensions` and `stamp_tlvs` with more entries than their enum has values are InvalidArgument. The text of a status takes at most 4,096 octets in the header of the answer, where gRPC writes an octet that is not printable ASCII as three; a longer one is cut and ends with its full length. So a long value that it quotes, or the problems of a file that `ReloadConfig` refuses, cannot exceed the headers a client takes, which would end its connection. The log has all problems of a reload. One connection has at most `max_watchers` + 2 × `max_concurrent_tests` + 132 RPCs in progress; the next ones wait in the client
- If `count` in `RunTest` is unset, `sender.defaults.count` is used. If the resolved value, a 0 in the request included, is not 1–100,000, InvalidArgument (continuous is not allowed. ADR 0005). Cancelling the RPC aborts the run and sends Stop-Sessions. Concurrency is limited to `max_concurrent_tests`, and WatchResults to `max_watchers`
- Other status codes of `SenderService`: FailedPrecondition with the sender role disabled (every RPC but `StopTest`), and for `UpdateSession` and `DeleteSession` of a session of the configuration file; AlreadyExists for a name that `CreateSession` finds taken; NotFound for a session, or a run of `StopTest`, that does not exist. `WatchResults` takes at most 1,024 names. A `RunTest` client that does not read the last results within 5 seconds of the end of the test gets DeadlineExceeded, and ResourceExhausted at once if `max_concurrent_tests` finished tests already wait so (constants)
- A `TestSpec` without a `mode`, in `RunTest`, `ResolveTest`, `CreateSession` and `UpdateSession`, takes that of the peer profile that applies (its own, else the one of `sender.defaults`), else `sender.defaults.mode`, which is Full unless configured. If the request then asks for something that this mode does not have, the answer is InvalidArgument with the names of the fields and where the mode comes from: the client may not have known the mode, and the value would have no effect. In Light these are `control_port`, `security` other than unauthenticated, `key_id` without `stamp_authenticated` or `stamp_hmac_tlv`, `max_pbkdf2_count`, `extensions`, `require_extensions`, `octets_to_reflect` and `padding_to_reflect`, in Full `stamp`, `ssid` and every `stamp_…` field. Values that ask for nothing (0, false, empty) are accepted. This is not checked in a request that sets `mode`, which can be a resolved `TestSpec` with the parameters of both modes: the rules of §9.2 for a session that sets its mode apply to it
- **Thresholds**: `RunTest` and `ResolveTest` do not take `thresholds` from `sender.defaults`, an exception to ADR 0005: they would change the exit code of a `gotwamp ping` that asks for none (ADR 0023). Monitoring sessions do, and `min_samples` and `accuracy_budget` are inherited by both. The resolved `spec` always has the three fields: a gotwampd that leaves them out does not know them, and would ignore them
- **Comparisons** (`compare`, §7.7.1): the resolved `spec` of the whole has `compare`, and leaves the compared field (`dscp` or `padding`) unset. All events have the run ID of the test, with which `StopTest` stops every row. The stream has a `started` event for each row, whose `spec` is that of the row: its value, its share of `count`, `N × interval` and no `compare`. In Full they come together, once every row has its session (§5.6.2). `packet` and `lost` events have the `row`. After the last row the event `comparison` comes in place of `summary`. An `error` event has the `row` that failed: without a `comparison` before it when a row could not be set up, and after it when a row failed later. A gotwampd that does not know `compare` would ignore it and run one test. It leaves it out of the `spec` of `ResolveTest` too, by which `gotwamp` recognizes it before it asks for a test
- `ResolveTest` takes the `TestSpec` of a `RunTest` and refuses what `RunTest` refuses before it starts, with the same codes. `spec` in the response is the one that `RunStarted` would carry: `sender.defaults` and the built-in defaults filled in. `sources` lists every parameter that has not simply its built-in default, as `ParameterSource{parameter, origin}`. `parameter` is the field name (`compat.end_delay` for one in `compat`); `origin` is `REQUEST`, `DERIVED` (it follows from another parameter, as the padding from the security mode), `PROFILE` (the peer profile that `spec.profile` names, §11.4) or `SENDER_DEFAULTS`. The resolved `spec` always has `profile`, empty when none applies: a gotwampd that leaves it out does not know profiles, and would ignore one. It opens no socket, sends nothing and does not look the target up, so it does not count towards `max_concurrent_tests` and a read-only client may call it. It is an RPC of its own and not a field of `RunTestRequest`, because an older gotwampd would ignore the field and send the packets; it answers Unimplemented instead
- **Warnings**: `ResolveTest`, `CreateSession` and `UpdateSession` return `warnings`, one English sentence for each setting of the request that has no effect by the rules of §9.2, and in a session for each label name that begins with `__` and each link-local address without its interface. A sentence begins with the setting, named as in the configuration file (`control_timeout has no effect: …`). Only fields that the request sets count. Warnings change nothing: the request is carried out all the same. They are for people, and their wording may change. An older gotwampd returns none
- `GetCapabilities` returns `Capabilities`: version, commit, Go version, platform (`os/arch`), API version (`gotwamp.v1`), and the lists below. They come from the tables that the code itself works with, and asking sends nothing
  - `roles`: `TwampRole` (`CONTROL_CLIENT`, `SERVER`, `SESSION_SENDER`, `SESSION_REFLECTOR`), its modes (Full, Light), and `enabled` by the configuration
  - `security_modes` and `extensions`: the name of the configuration, the Modes bit and its RFC (§5.4), and `offered`: whether the Server of this gotwampd offers it
  - `stamp`: base packets, SSID, authenticated mode, TLVs (§6.7), with the lists `sender_tlvs = 14` (those the sender can ask with, Extra Padding by `padding`, HMAC by `stamp_hmac_tlv`) and `reflector_tlvs = 15` (those the reflector answers, HMAC only when it has a `stamp_keys_file`)
  - `timestamping`: for each `TimestampingMode`, `AVAILABLE`, `UNAVAILABLE` or `UNKNOWN`, with the reason in `detail`. Userspace and kernel timestamps are tried on a loopback socket. Hardware timestamps are `AVAILABLE` when in use and otherwise `UNKNOWN`: trying could change the settings of the network card (§8.1)
  - `stores` and `exporters`: those compiled in, and whether they are enabled
  - `run_error_reasons`: the values of `RunErrorReason`
  - What a peer supports is not part of it. That is not known until a run negotiates it (`Negotiation`)
- `CreateSession` fails with ResourceExhausted once `max_sessions` monitoring sessions exist, configured and API-created together (§9.3). `UpdateSession` does not change the number and is not limited
- `ListReflectorSessions` answers in pages, so that the response stays below the 4 MiB that gRPC clients accept by default even with a full Light flow table. `limit = 2` in the request is the number of entries, Full sessions and Light flows together; 0 and values above 10,000 mean 10,000 (at most about 3 MB). `next_page_token = 5` in the response is empty on the last page; otherwise the client sends it back as `page_token = 3`, with the same `kind`. An unknown token is InvalidArgument. `full_sessions_total = 3` and `light_flows_total = 4` count everything of the requested `kind`, on the page or not. The order is Full sessions by `accepted_at` and `sid`, then Light flows by `first_received_at`, source and destination: flows that existed before a flood of spoofed sources come before it. The pages are not one snapshot: an entry that exists all along is listed once, one that starts or ends in between may be missing. A client that knows neither field gets the first 10,000 entries
- `ListSessions` answers in pages in the same way, ordered by name. `limit = 1` in the request is the number of sessions; 0 and values above 400 mean 400. `page_token = 2` takes the `next_page_token = 3` of the previous response, and an unknown token is InvalidArgument. `sessions_total = 2` counts every session, on the page or not. A session with a result usually takes about 720 octets, and one with the longest name, target, label values, thresholds and result about 8.5 KB, so that 400 usually stay far below 3 MiB. Label names, address zones and error messages have no limit of their own, and 400 of the longest sessions exceed 3 MiB: a page also ends before it exceeds 3 MiB, holding fewer sessions than `limit` but at least one. Only an empty `next_page_token` marks the last page. A session that exists all along is listed once; one created or deleted in between may be missing. A client that knows neither field gets the first 400 sessions
- `GetSessionStats` answers in one message or in pages. `page_size = 4` in the request is the number of summaries of a page; values above 1,000 mean 1,000
  - Without `page_size` (0) the answer has everything that the request selects, as for a client that does not know pages, up to the 4 MiB (4,194,304 octets) that gRPC clients accept by default. A larger one is refused with ResourceExhausted, and the message says to ask in pages. A usual summary takes about 600 octets, so that about 7,000 fit; one with many thresholds takes up to 5 KB. The limit is that of gotwampd: a client that accepts larger messages does not get more in one either
  - With `page_size`, `next_page_token = 2` in the response is set when there are more summaries; the client sends it back as `page_token = 5`, with the other fields as they were. An unknown token, or one of a request with `since` in a request without it and the other way round, is InvalidArgument. As in `ListSessions`, a page also ends before it exceeds 3 MiB, holding fewer summaries than `page_size` but at least one. Only an unset `next_page_token` marks the last page
  - The order is that of the answer in one message, oldest first (§9.4). With `last`, the pages together have the N summaries that were the last ones when the first page was asked for
  - The pages are not one snapshot. A token names the last summary of its page by its time and its number in the store, so new summaries, and old ones that leave the history or the `retention`, do not shift it: a summary that is kept all along is listed once. If the next page is no longer kept, the answer goes on with the oldest summary after it that is, without an error: the summaries between are missing. New summaries come at the end, except that with `last` there are never more than N. A token stays valid when gotwampd restarts
- **Requested, in use, observed**: three things a client must not take for one another. `spec` is the resolved request and never changes with the peer's answer. `negotiation`, in `RunStarted` and in every run and window summary, tells what the run uses. What the replies showed is in fields of its own, such as `dscp_reflected.count`, the number of replies that carried S-DSCP-ECN, and `timestamps.reflector`, the timestamp format they had. In TWAMP Light nothing is negotiated: `state` is `CONFIGURED`, and `assumed` lists what the configuration says of the reflector, which nobody confirmed. A result without `negotiation` (stored before gotwamp recorded it, or from an older gotwampd) is not known, which is not the same as "nothing negotiated"
- **Discarded replies**: `replies_discarded`, in every run and window summary, counts what reached the test socket and was not measured, with the reasons of §6.5. A summary without it comes from an older gotwampd and is not known; a stored result has it whatever its age, but one from before `auth` was told apart (0.6) counts HMAC mismatches in `malformed`
- **Reasons of a run error**: `RunError.reason` classifies the failure for programs, beside the stage, the Accept value and the message for people. The names and numbers are stable; new ones may be added. The text output and JSON Lines use the lower-case names below

| `RUN_ERROR_REASON_` | Meaning |
|------|------|
| `UNSPECIFIED` (0) | Not classified, or a result stored before gotwamp recorded it: see stage and message |
| `CONNECT_FAILED` (1) | The target could not be resolved, or the control connection not opened, also for want of the `interface` or the source address on this host, or a link-local target is on no known link (§6.1.1; in Light too) (stage `connect`) |
| `SERVER_REFUSED` (2) | The Server Greeting has Modes 0 |
| `NO_COMMON_SECURITY_MODE` (3) | The server offers none of the security modes the test accepts |
| `EXTENSION_NOT_OFFERED` (4) | The server lacks one of `require_extensions` (stage `greeting`), or Reflect Octets with `octets_to_reflect` / `padding_to_reflect` set (stage `request`). No test packet was sent |
| `REJECTED` (5) | A non-zero Accept, which `accept` holds |
| `CONTROL_TIMEOUT` (6) | No answer within `control_timeout` |
| `CONTROL_LOST` (7) | The control connection failed or the server closed it |
| `ALTERNATE_PORT` (8) | The server offered another Receiver Port and `accept_alternate_port` is false |
| `GREETING_COUNT` (9) | The Count of the greeting is outside the limits (§5.4) |
| `PROTOCOL_ERROR` (10) | The server sent something the protocol does not allow: another message, port 0, a wrong HMAC, other octets than those to be reflected |
| `LOCAL_FAILURE` (11) | The test failed on the sending host: a test socket could not be opened or used (stage `test`) |
| `INTERNAL` (12) | A failure inside gotwamp (stage `internal`) |
| `SSID_NOT_RETURNED` (13) | The reflector returned SSID 0 to a test with `stamp_zero_ssid: stop` (stage `test`, §6.7) |

- Failures inside the daemon (recovered panics, etc.) are returned as a RunError with stage `internal`, and the daemon does not stop
- Specifying an item that applies to only one mode (§9.2) in a request for the other mode is InvalidArgument (Light `security` and extensions, Full `stamp`, `ssid`, `stamp_tlvs` and `stamp_authenticated`, etc.)
- Other additions (0.4): `TIMESTAMPING_MODE_HARDWARE = 3` in `TimestampingMode`. `GetStatusResponse.store = 12` (`StoreStatus{backend, path, results_written, results_dropped, results_failed}`, §9.4). `FullReflectorSession.security = 13` (the SECURITY column of `gotwamp reflector sessions`)
- Other additions (0.6): `DROP_REASON_AUTH = 7` in `DropReason` (§9.6, ADR 0016). `GetStatusResponse.hardware_timestamps_rejected = 13` (§8.1)
- Other additions (0.7), the exporters in the status: `GetStatusResponse.otlp = 14` (`OTLPStatus{endpoint, protocol, results_sent, results_dropped, results_failed, points_rejected, queue_length, last_error, last_error_at}`, §9.11) and `GetStatusResponse.jsonl = 15` (`JSONLStatus{path, records_written, records_dropped, last_error}`, §9.7). An exporter that is off leaves its message unset. Header values are not part of either
- Packets without a reply (§6.4, §6.6): `DROP_REASON_SEND_FAILED = 9` and `DROP_REASON_LOOP = 10` in `DropReason`
- Forbidding fragmentation (§6.1.2): `DROP_REASON_REPLY_TOO_LARGE = 8` in `DropReason`. An older gotwampd does not know `TestSpec.dont_fragment` and would fragment: with `--dont-fragment`, `ping`, `session add` and `session update` first ask it with `ResolveTest`, and fail with exit code 4, before anything takes effect, when the resolved test lacks the field
- Binding to an interface (§6.1.1): `ReflectorListener.interface = 5` and `LightFlow.interface = 8`, empty without one. The order of the Light flows ends with the interface, after the destination, and then the SSID
- STAMP (§6.7): `LightFlow.ssid = 18`, 0 for none. A session created or updated with the SSID of another STAMP session is accepted, with a warning in the log. The enums `StampTlv`, `StampSyncSource` and `StampTimestampMethod` have the values of the wire (RFC 8972 Tables 2, 7 and 9)
- The same RPCs are available over the TCP + mTLS API. Keys for authenticated modes exist only in gotwampd's keys files; requests carry only `key_id` (keys never travel over the API)
- Session CRUD takes the same schema as an element of `sessions[]` in the configuration (`SessionSpec = TestSpec + schedule + labels + name + control_group`)
- Shared control connections (§5.6.1): `SessionSpec.control_group = 5`. `Session.control = 11` is set for a session with a `control_group`: `ControlConnection{group, sharing, sessions, sessions_total, reason, detail, local}`. `sharing` is `NOT_CONNECTED` (no run yet, or the connection is closed), `SHARED` (`sessions` are the others on the connection, whether or not they have a run at the moment, at most 16 of `sessions_total`, and `local` is its local endpoint) or `SEPARATE` (the latest run had a connection of its own; `reason` and `detail` tell why). `TestSpec` has no such field, so that an ad hoc measurement cannot ask for it
- API backward compatibility: fields in `gotwamp.v1` are reserved rather than deleted. `buf breaking` runs in CI

### 9.6 Prometheus Metrics

Labels: `session`, `target`, `mode` (+ user-defined labels). The results of ad hoc measurements are not included in metrics; those of delegated clients are counted (`gotwamp_delegated_*`), some with the label `client`. Its values are the entries of `delegated_names`, so the configuration bounds their number, and `(other)` for all other clients together: those of the UDS, and those with full access that ask for less.

When the target, mode or labels of a session change, its metrics begin anew with the next result: the counters and histograms at zero, and the `last_run_*` values without those of the old definition. A session deleted and created again begins anew as well.

| Name | Type | Description |
|------|----|------|
| `gotwamp_sender_packets_sent_total` | counter | Packets sent |
| `gotwamp_sender_packets_received_total` | counter | Packets accepted (unique) |
| `gotwamp_sender_packets_lost_total` | counter | Packets lost |
| `gotwamp_sender_packets_not_sent_too_large_total` | counter | With `dont_fragment`: packets the sending host refused for their size (§6.1.2). They are among the sent and the lost ones |
| `gotwamp_sender_packets_send_errors_total` | counter | Packets that were due and that the sending host could not send (§7.2). They are neither among the sent nor among the lost ones |
| `gotwamp_sender_packets_duplicate_total{direction="forward\|reverse"}` | counter | Duplicates |
| `gotwamp_sender_packets_reordered_total` | counter | Reordering |
| `gotwamp_sender_rtt_seconds` | histogram | rtt (buckets are configurable) |
| `gotwamp_sender_forward_delay_seconds` / `gotwamp_sender_reverse_delay_seconds` | histogram | One-way delay (observed only when valid) |
| `gotwamp_sender_reflector_delay_seconds` | histogram | T3 − T2 |
| `gotwamp_sender_last_run_rtt_seconds{stat="min\|mean\|median\|max\|p95\|p99\|stddev"}` | gauge | Most recent run/window |
| `gotwamp_sender_last_run_forward_delay_seconds{stat}` / `..._reverse_delay_seconds{stat}` | gauge | Most recent (when valid) |
| `gotwamp_sender_last_run_jitter_seconds{kind="ipdv_mean\|ipdv_max\|pdv_p95\|pdv_p99\|rfc3550\|p95_p50"}` | gauge | Most recent |
| `gotwamp_sender_last_run_loss_ratio` | gauge | Most recent |
| `gotwamp_sender_last_run_timestamp_seconds` | gauge | End time of the most recent run |
| `gotwamp_sender_last_run_success` | gauge | 1 = control and send/receive completed, 0 = failed |
| `gotwamp_sender_last_run_owd_valid` | gauge | Validity of one-way delay |
| `gotwamp_sender_last_run_thresholds{result="passed\|breached\|not_evaluated"}` | gauge | Number of thresholds of the most recent run/window by outcome (§7.7). Only for sessions with thresholds |
| `gotwamp_sender_path_hops{direction="forward\|reverse"}` | gauge | Mode of the most recent run |
| `gotwamp_sender_runs_total{result="success\|error\|skipped"}` | counter | Number of runs |
| `gotwamp_sender_run_errors_total{stage}` | counter | By failure stage (stage is connect / greeting / setup / request / start / test / stop / internal) |
| `gotwamp_sender_threshold_results_total{result="passed\|breached\|not_evaluated"}` | counter | Runs and windows by the outcome of their thresholds (§7.7), without aborted and invalid ones. Only for sessions with thresholds |
| `gotwamp_sender_control_setup_seconds` | histogram | From connect to Start-Ack (Full). A run that joins a shared control connection (§5.6.1) does not connect, so its value is lower |
| `gotwamp_sender_replies_discarded_total{reason="malformed\|auth\|late\|stray\|foreign_source"}` | counter | Datagrams received but not used for measurement (§6.5, ADR 0016). Every reason is always exported. The summaries have the same counts in `replies_discarded` (§9.5, §9.7) |
| `gotwamp_sender_negative_owd_total` / `gotwamp_sender_invalid_rtt_total` | counter | Negative one-way delay (§7.4) / negative rtt |
| `gotwamp_sender_tx_timestamp_missing_total` | counter | Transmissions for which no kernel TX timestamp was obtained (§8.2) |
| `gotwamp_sender_tx_timestamp_invalid_total` | counter | TX timestamps discarded by the sanity check (§8.2) |
| `gotwamp_sender_unsupported_timestamp_format_total` | counter | Replies whose timestamps could not be converted: an inconsistent format indicator (§7.6). Valid PTPv2 timestamps are not among them |
| `gotwamp_sender_dscp_remarked_total` / `gotwamp_sender_ecn_ce_total` | counter | RFC 7750: number that arrived with a DSCP different from the one sent / number of ECN CE |
| `gotwamp_sender_last_run_dscp_reflected` | gauge | RFC 7750: most frequent DSCP of the most recent run (only when there is data) |
| `gotwamp_sender_reflected_mismatch_total` | counter | RFC 6038: replies that did not return the padding requested for reflection (§7.2) |
| `gotwamp_reflector_packets_received_total{kind="full\|light",listener}` | counter | `listener` is the listener address for Light, and a comma-separated list of control listener addresses for Full (e.g. `0.0.0.0:862,[::]:862`; the counters of the per-session sockets are summed). A listener that is bound to an interface has it after the address, as in `ss`: `0.0.0.0%vrf-blue:862` |
| `gotwamp_reflector_packets_reflected_total{kind,listener}` | counter | |
| `gotwamp_reflector_packets_dropped_total{kind,reason="acl\|malformed\|unknown_session\|rate_limit\|not_started\|drained\|auth\|reply_too_large\|send_failed\|loop"}` | counter | `send_failed` is a reply that could not be sent for another reason than its size (§6.4). `loop` is a packet whose source is the reflector itself (§6.6). `reply_too_large` is a reply above the MTU of the outgoing interface with `reflector.dont_fragment` (§6.1.2). `auth` is an HMAC mismatch (Full A / E, and Light with `stamp_authenticated`, a session without a key included, §6.7). `rate_limit` is an excess over `reflector.control.rate_limit_pps` (`kind="full"`, per session, §5.10) or `reflector.light.rate_limit_pps` (`kind="light"`, per source). `not_started` is arrival before Start-Sessions (with `enforce_start_time`, also before Start Time. §6.4) |
| `gotwamp_reflector_control_connections_active` / `_total{result}` | gauge / counter | |
| `gotwamp_reflector_sessions_active{kind}` | gauge | Number of Full sessions / Light flows |
| `gotwamp_reflector_light_flows_overflow_total` | counter | |
| `gotwamp_clock_synchronized` | gauge | 0/1 |
| `gotwamp_clock_max_error_seconds` | gauge | |
| `gotwamp_timestamping_mode{mode="hardware\|kernel\|userspace"}` | gauge | 1 |
| `gotwamp_timestamping_hardware_rejected_total` | counter | Only with `daemon.timestamping: hardware`. NIC receive times not used because they disagreed with the kernel's (§8.1) |
| `gotwamp_build_info{version,commit,go_version}` | gauge | 1 |
| `gotwamp_store_results_written_total` / `_dropped_total` / `_failed_total` | counter | Only with `store.backend: sqlite`. Results written to the DB / results not stored because the writer fell behind / results the DB rejected (§9.4) |
| `gotwamp_delegated_tests_total{result="completed\|stopped\|time_limit\|failed"}` | counter | Only with `daemon.delegation.destinations`, like those below. Delegated tests that ended (§9.5) |
| `gotwamp_delegated_tests_refused_total{reason="invalid\|disabled\|destination\|port\|path\|rate\|packets\|duration\|padding\|client_concurrency\|concurrency\|client_budget\|budget"}` | counter | Delegated tests refused before anything was sent. `invalid` would be refused to any client, `port` is one outside of `control_ports`, `light_ports` or `sender_ports`, `path` a source address or an interface, `disabled` a sender role that is off. `client_concurrency` and `client_budget` are the limits of one client, `concurrency` and `budget` those of all |
| `gotwamp_delegated_tests_running` | gauge | |
| `gotwamp_delegated_packets_sent_total` | counter | Test packets of delegated tests that ended |
| `gotwamp_delegated_budget_remaining_packets` | gauge | What is left of `budget_packets` now |
| `gotwamp_delegated_client_tests_refused_total{client}` | counter | Delegated tests refused to one client, whatever the reason |
| `gotwamp_delegated_client_tests_running{client}` | gauge | |
| `gotwamp_delegated_client_packets_sent_total{client}` | counter | Test packets of the delegated tests of one client that ended |
| `gotwamp_delegated_client_budget_used_packets{client}` | gauge | What the tests of one client take of `budget_packets` now. The sum over the clients is what is not left of it |
| `gotwamp_jsonl_dropped_total` | counter | Records dropped while writing JSON Lines (buffer overflow, write failure, shutdown deadline exceeded. §9.7) |
| `gotwamp_otlp_results_sent_total` / `_dropped_total` / `_failed_total` | counter | Only with `export.otlp.enabled`. Results the receiver took / dropped because the queue was full or gotwampd stopped / refused by the receiver or retried in vain (§9.11) |
| `gotwamp_otlp_points_rejected_total` | counter | Only with `export.otlp.enabled`. Data points refused out of requests that were otherwise taken (OTLP partial success) |

HMAC mismatches in authenticated modes are counted with `reason="auth"` on both the reflector (`DROP_REASON_AUTH` in the API) and the sender, apart from `malformed`: a wrong key or tampering is an operational and security signal distinct from corruption (ADR 0016). Mismatches on control messages are not test packets: they close the connection and are logged (§5.10). In Symmetrical Size sessions, packets shorter than the header including MBZ (41 / 112) are also `malformed`. Security modes and extensions are not metric labels (check them with the SECURITY column of `gotwamp reflector sessions` and the startup log).

Cardinality controls: per-packet values go only into histograms, and labelled gauges are per run. Up to 8 user labels.

The HTTP server of `/metrics` and `/healthz` closes the connection of a client that is too slow, so that none holds one for ever. The limits are fixed: 5 s for the header of a request, 10 s for the request with its body, 5 minutes for the answer, from the end of the request header to its last octet, and 2 minutes between two requests on one connection. A scrape of 10,000 sessions with 8 labels each has up to 534 MB (14 MB with gzip) and takes about 5 s, or 7 to 13 s on a busy host; `/healthz` answers within about a second. The answer is written in pieces of 64 KiB.

### 9.7 JSON Lines

One record per line. Common fields: `type`, `time` (RFC 3339 with nanoseconds), `session`, `run_id`. From v0.9.0 on the format is additive within v0.x: readers ignore the fields, enum values and record types they do not know, and what goes is announced first (§10.2, ADR 0022).

```json
{"type":"run_summary","time":"2026-10-03T12:00:10.123456789+09:00","session":"tokyo-osaka","run_id":"01J...","spec":{"target":"192.0.2.10","mode":"full","count":100,"interval":"100ms","interval_distribution":"fixed","padding":27,"dscp":46},"local":{"address":"203.0.113.5","port":51234},"remote":{"address":"192.0.2.10","control_port":862,"port":51234},"sid":"c0000205...","started_at":"...","ended_at":"...","sent":100,"received":100,"lost":0,"loss_ratio":0,"replies_discarded":{"malformed":0,"auth":0,"late":0,"stray":0,"foreign_source":0},"dup_forward":0,"dup_reverse":0,"reordered":0,"rtt":{"min":0.00812,"mean":0.00831,"median":0.00829,"max":0.00912,"p95":0.00861,"p99":0.00901,"stddev":0.000102},"fwd_delay":{...},"rev_delay":{...},"reflector_delay":{...},"owd_valid":true,"jitter":{"ipdv_rtt_mean":0.00004,"ipdv_rtt_max":0.00031,"pdv_rtt_p95":0.00049,"jitter_rfc3550":0.00005,"jitter_p95_p50":0.00032},"hops":{"fwd":4,"rev":4},"clock":{"sender_synced":true,"reflector_synced":true,"max_clock_error":0.00021,"timestamping":"kernel"},"negotiation":{"state":"negotiated","offered_modes":1,"offered_security_modes":["unauthenticated"],"offered_extensions":[],"security":"unauthenticated","extensions":[],"skipped":["symmetrical_size"]}}
{"type":"packet","time":"...","session":"tokyo-osaka","run_id":"01J...","seq":0,"reflector_seq":0,"t1":"...","t2":"...","t3":"...","t4":"...","rtt":0.00812,"fwd_delay":0.00401,"rev_delay":0.00410,"reflector_delay":0.00001,"owd_valid":true,"sender_ttl":251,"reflector_ttl":251,"dup":false,"reordered":false}
{"type":"run_error","time":"...","session":"tokyo-osaka","run_id":"01J...","stage":"request","message":"accept-session accept=5 (temporary resource limitation)","accept":5,"reason":"rejected"}
```

- Time values are in seconds (floating point). `window_summary` has the same shape as `run_summary` with a different `type`
- `replies_discarded` in a summary has the fields of the API message (§9.5), all of them always. The older fields `late` and `stray` of the summary repeat two of them
- In addition to the example above, summaries include `pending`, `not_sent_too_large` / `not_sent_mtu` (§7.2; the MTU is null when there are none or it is not known), `late`, `stray`, `lost_forward_est` / `lost_reverse_est` / `loss_split_valid`, `reordered_reverse`, `send_errors`, `negative_owd`, `invalid_rtt`, `tx_timestamp_missing` / `tx_timestamp_invalid`, `unsupported_timestamp_format`, `reflected_mismatch`, `aborted` / `invalid`, `clock.max_clock_error_unknown` / `clock.tx_timestamps`, `samples` in each delay (how many values its percentiles are from), `ipdv_rtt_p95`, `pdv_rtt_p99`, `pdv_rtt_p999` and the IPDV of each direction (`ipdv_fwd_*`, `ipdv_rev_*`) in `jitter`, and `dscp_reflected: {count, mode, remarked, ce}` (null if absent). A `window_summary` has `window`, the number of the window in its run. Packet records include `window`, `rtt_raw` (T4 − T1), `clock_offset_hint`, `t1_from_kernel`, `kind`, `dscp_reflected` / `ecn_reflected` (null if absent), and `dscp_received` / `ecn_received` of the reply
- `negotiation` in a summary has the fields of the API message (§9.5) with configuration names: `state` is `negotiated` (Full, the fields of the example) or `configured` (Light, only `assumed`: `dscp_ecn_monitoring`, `stamp`), and the whole is null when it is not known. `reason` in a run_error is a lower-case reason of §9.5, left out when the failure is not classified
- `stamp` in a summary has the fields of `StampSummary` (§9.5), null without `stamp`, and in a packet record those of `StampReply`, null for test packets without a TLV. Names are those of the configuration (`class_of_service`, `sw_local`), and what no reply had is null
- `timestamps` in a summary is `{sender, reflector, tai_offset}` (§9.5): the formats are `ntp`, `ptpv2` or `mixed`, `reflector` is null without a reply, `tai_offset` is in seconds and null when unknown or not used, and the whole is null when it is not known. Packet records have `sender_timestamp_format` and `reflector_timestamp_format`, by the Z bits of the reply
- `quality` and `thresholds` in a summary have the fields of the API messages (§9.5), with the reasons, outcomes and units of §7.7 in lower case. `reasons` is always a list. `thresholds` is null without thresholds, `value` when a condition was not evaluated, `one_way.error_bound` when it is not known, and `one_way.budget` / `within_budget` without a budget
- On shutdown, remaining records are written out. Once the deadline passes, which leaves the last 0.5 s of the shutdown budget to the result store, the rest are dropped and counted in `jsonl_dropped_total`, the file is closed, and the call returns (a blocking destination does not prevent shutdown)
- Rotation is by size (`max_size`; 0 is the default, 100MiB) and number of generations (`max_files`). With `max_files: 0` a rotation removes the full file and its records and begins a new one. With `export.jsonl.rotate.daily: true` (default false), it additionally switches to a new file on the first record of each day (daily rotation)
- `path` may also name a FIFO, a device, `/dev/stdout` or `/dev/stderr`. These are never rotated, nor is a file that the standard output or error of gotwampd goes to. The standard output and error may be a file, which need not be open for appending, a pipe or a socket, such as that of the systemd journal: gotwampd writes to the descriptor it inherited, except to a pipe that it can open itself. Any other socket is a startup error
- A FIFO that no process reads does not prevent startup: it is a failing output, whose records are dropped and counted until a process opens it for reading. If there is still none on shutdown, the exit code is 3 when records were dropped, as for any output that fails at the end, and 0 when there were none
- Writing is asynchronous; on buffer overflow, records are dropped and `jsonl_dropped_total` is incremented
- **Status**: `jsonl` in `GetStatus` and the `jsonl` line of `gotwamp status` show the path, the records written and dropped, and the latest error, which goes away when records are written again or the file is rotated
- If a write or flush fails, the file is released and reopened on the next record after 1 second (recovering from transient ENOSPC or NFS disconnects). Records in the meantime are dropped and counted. The start of the failure is logged once at Warn, and the recovery once at Info, when records are written again: a full disk lets the file be opened, but not written
- `clock.tx_timestamps` is under `clock` in the summary (not at the top level)

### 9.8 Logging

- `log/slog`. JSON (default) or text. Levels debug/info/warn/error
- Run start and end, control connection accept/reject (with reason), configuration reload differences, and clock synchronization state changes are logged at info; a run of a monitoring session that failed or was skipped at warn, a run or window with packets that could not be sent at warn, once, with their number (`send_errors`) and the cause of the first (`error`), also when none could be sent and the run or window failed, and a configuration that a reload refused at error. Packets are not logged one by one, except a reply that the reflector could not send: at debug, or at warn at most once a minute if it is too large for the MTU (§6.1.2)
- The outcome of the thresholds of a monitoring session (§7.7) is logged when it changes, and with the first run or window that completes after the session starts, is created or is redefined: `thresholds breached` and `thresholds not evaluated` at warn, with the values in `breached` and the reasons in `not_evaluated`, by condition, and `thresholds passed` at info. While a session stays breached or not evaluated, the record is repeated at most once per hour (fixed), with the values of the latest result. `results` is the number of results with that outcome since the record before, this one included. Every result is in the metrics, the events and the JSON Lines records. Aborted and invalid runs do not count: they have records of their own
- Peer address, port, and SID are output as structured fields. Packet contents are not logged
- Monitoring session logs carry session, run_id, and target (plus SID for Full); ad hoc measurement logs carry run_id, target, and mode. The startup log includes the actual timestamping mode
- Delegated measurements (§9.5) leave audit records with `component` `audit`: `delegated test started` and `delegated test ended` at info, `delegated test refused` at warn. Each has `client` (the CN of the certificate, or `uid:N` over the UDS), `client_id` (`sha256:` and the fingerprint of the certificate, or `uid:N`), `share` (the name that its use counts for, §9.5), `remote` and `target`, with `source_address` if the request has one; unless the request is invalid, `run_id` and the parameters (`mode`, `control_port`, `receiver_port`, `packets`, `interval`, `interval_distribution`, `timeout`, `padding`, `dont_fragment`, `interface`, `dscp`, `security`, `key_id`, `profile`; for a comparison also `compare`, such as `dscp=0,34,46`, with the largest padding of the rows in `padding`, the first DSCP in `dscp`, and an empty `sid`); and `address`, once the target was looked up. The end has `took`, `outcome` (`completed`, `stopped`, `time_limit`, `failed`), `remote_endpoint` (the UDP address the packets went to), `sent`, `received`, `lost`, `sid`, `error`, `budget_remaining` and `client_budget_remaining`; a refusal has `reason`, as in the metric, and `error`, the text of the status that the client gets. One for `concurrency` or `budget` also has `used_by`: the clients that use the most, up to 5, with their tests or packets, such as `agent-a: 9000, uid:1000: 800`. The caller is not told these names
- Time values are output as strings of the form `43.5ms` in both JSON and text (not as nanosecond integers)
- Failures to read the clock state are logged once at Warn when they begin and once at Info on recovery (even if the state itself does not change)
- Secrets (keys, passphrases, pfs contents, OTLP header values) appear in neither logs nor errors

### 9.9 Reflector Operational Parameters

| Parameter | Default | Meaning |
|-----------|------|------|
| `control.acl` / `light.acl` | Allow all | CIDR allow list. Rejection is Greeting Modes=0 (control) / drop (light) |
| `control.max_connections` | 64 | Concurrent control connections (same default as Junos maximum-connections) |
| `control.max_connections_per_source` | 0 (no limit) | Concurrent control connections per client address (IPv6: per prefix, `ipv6_source_prefix`), refused like `max_connections`. A client with many addresses or prefixes has as many shares, so this does not replace the ACL |
| `control.max_sessions_per_connection` | 16 | |
| `control.max_sessions` | 1024 | Daemon-wide |
| `control.max_sessions_per_source` | 0 (no limit) | Sessions per client address (IPv6: per prefix) over all its connections, those that drain included, refused like `max_sessions` (§5.10) |
| `control.rate_limit_pps` | 0 (no limit) | Token bucket per Full test session, with a burst of one second (§5.10) |
| `control.setup_timeout` | 30s | Accept to complete Set-Up-Response. A shorter SERVWAIT still applies |
| `control.servwait` / `control.refwait` | 900s | RFC 5357 default |
| `control.sender_address` | any | Sender Address a request may name (§6.4.1) |
| `control.test_port_range` | 20000-29999 | Range for alternate ports |
| `light.flow_timeout` | 900s | Expiry of per-flow state |
| `light.max_flows` | 65536 | |
| `light.max_flows_per_source` | 0 (no limit) | Flows with state per source address (IPv6: per prefix). New flows beyond it are stateless, as beyond `light.max_flows` (§6.6) |
| `light.rate_limit_pps` | 0 | Token bucket per source address (IPv6: per prefix) |
| `ipv6_source_prefix` | 64 | Length of the prefix (32–128) that the limits per source, `control.max_connections_per_source`, `control.max_sessions_per_source`, `light.max_flows_per_source` and `light.rate_limit_pps`, count an IPv6 address by: a host commonly has a whole /64 to send from, and would pass a limit per address. All hosts of a /64 share a limit then; 128 counts each address. Link-local addresses count by the prefix and the link, so all hosts of a link are one source. IPv4 addresses, IPv4-mapped ones too, always count one by one. Those limits are off by default, and without one of them the key has no effect. It is a key of `reflector` itself, as it is for Full and Light |
| `max_packet_size` | 9000 | UDP payloads larger than this are dropped |
| `dont_fragment` | false | Never fragment the replies of Full and Light. One above the MTU is dropped, counted and logged (§6.1.2) |
| `read_buffer` | 0 (= 1MiB) | SO_RCVBUF of the Light listeners and the Full test sockets, up to `net.core.rmem_max` (§6.1) |

### 9.10 Privileges and Hardening

- Dedicated user/group `gotwamp`. `/run/gotwamp` (UDS) and `/var/lib/gotwamp` (JSONL, SQLite result store) are created with systemd `RuntimeDirectory=` / `StateDirectory=`. In the container image, `/var/lib/gotwamp` is owned by nonroot
- Binding port 862 (tcp/udp) requires `AmbientCapabilities=CAP_NET_BIND_SERVICE`. SO_TIMESTAMPING, IP_TTL, IP_TOS, IP_RECVTTL, IP_RECVTOS, and adjtimex (read-only) require no privileges
- Binding sockets to an interface (`interface`, §6.1.1) requires no privilege since Linux 5.7. On older kernels add `CAP_NET_RAW` to `AmbientCapabilities=` and `CapabilityBoundingSet=`; the distributed systemd unit does not grant it
- The systemd unit sets `NoNewPrivileges=yes`, `ProtectSystem=strict`, `ProtectHome=yes`, `PrivateTmp=yes`, `RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK`, `SystemCallFilter=@system-service` plus `adjtimex` / `clock_adjtime` (which `@system-service` does not include; `ProtectClock=` stays off, as it would forbid them)
- The UDS is `0660` + group `gotwamp`. Users of the CLI are added to the group. gotwampd creates a missing directory of the socket with mode 0750, whatever the umask, and the same group; an existing one keeps its own, and the group must be able to pass it
- gRPC is exposed over TCP only when explicitly configured with `daemon.api.tcp`, and mTLS is mandatory (ADR 0010). TLS 1.3 only, and client certificates must be signed by the CA in `ca`. If `allowed_names`, `delegated_names` or `read_only_names` is set, a connection is allowed only when the certificate's CN or any SAN (DNS, IP, URI, email) matches one of them; a match in `read_only_names` limits it to the read-only RPCs, and one in `delegated_names` to these and bounded tests (§9.5). A certificate with names in several lists gets the lowest of their levels. Certificate revocation (CRL / OCSP) is not checked, so to revoke a client, remove its name and restart, or replace the CA. A certificate in the `ca` or `cert` file that cannot be read is an error, at the start and on a reload; text between the PEM blocks and blocks of other types are ignored. The certificate, key and CA files are re-read on reload (§9.3), which does not close open connections; changes of the `daemon.api.tcp` keys require a restart. TLS session resumption is off. TLS handshakes must complete within 10 seconds, with up to 64 concurrent (excess connections are closed immediately, with at most one Warn line per second). Transient Accept failures (EMFILE, etc.) are retried with a 5ms–1s backoff. Rejected connections are logged at Warn with the reason
- The Prometheus listen address is loopback by default
- The systemd unit is of `Type=notify` (§9.1), with no limit on the time of the start: `systemctl start` returns once gotwampd serves, and fails if it does not start. It has no `ConfigurationDirectory=`: the package creates `/etc/gotwamp`, 0750 root:gotwamp
- The systemd unit uses `Restart=on-failure` but with `RestartPreventExitStatus=1`, so it does not restart repeatedly on configuration errors
- The container image uses `gotwamp status --rpc-timeout 3s` as its HEALTHCHECK (healthy if the API responds). The image's configuration uses `socket_group: ""` (because the image has no gotwamp group)
- `CAP_NET_ADMIN` is needed only when gotwampd is to change NIC settings for `hardware` timestamping. It is unnecessary if timestamping is enabled beforehand with `hwstamp_ctl`. The distributed systemd unit does not grant `CAP_NET_ADMIN` (operators who need it add it)
- Keys files (`sender.keys_file`, `reflector.control.keys_file`) and TLS private keys are 0600 or stricter and owned by the gotwamp user (§9.2). The CLI does not handle keys

### 9.11 OTLP Export

With `export.otlp.enabled`, the results of the monitoring sessions are sent as OTLP metrics over gRPC or HTTP (protobuf) to an OpenTelemetry Collector or another OTLP receiver (ADR 0018). Ad hoc measurements and per-packet results are not exported.

- Every run and window summary, failed run and skipped run yields data points. The point's time is the end of the run or window, and its start time the start (for a cumulative sum, the start of counting); a failed or skipped run is an instant
- The counts of §9.6 are monotonic sums, and the `last_run_*` values are gauges. The names are the Prometheus names with dots for the word boundaries and without the unit and `_total` (`gotwamp.sender.packets.sent`, `gotwamp.sender.last_run.rtt` in `s`); the attributes are the Prometheus labels. The OpenTelemetry-to-Prometheus translation gives the names of §9.6 back. The histograms and `control_setup` are not exported. The full list is in docs/ops/metrics.md
- As in §9.6, the statistics gauges are sent only for a summary that is neither aborted nor invalid, and the one-way delays only when valid
- Sums are cumulative from the start of the exporter by default, and restart when a session is deleted, when its target, mode or labels change, or when the clock is set back to before their start time. They count a result even if it is then dropped, and every result carries all the sums of its session (a skipped run: only `gotwamp.sender.runs{result="skipped"}`, since the summary of the run in progress may follow with an earlier time; that summary in turn goes without this sum, so that no series goes back in time), so the next one delivered makes up for it. `temporality: delta` sends the counts of each run or window instead: a result has points only for the sums it advanced, and the time ranges of a series do not overlap
- Resource attributes: `service.name` (`gotwampd`), `service.version`, `host.name`, `service.instance.id` (the host name). `resource_attributes` adds to or overrides them
- Sending never holds up a measurement: a result goes into a queue of `queue_size`, and when it is full, the new result is dropped and counted (§9.6)
- One goroutine sends batches of up to `batch_size` results, `flush_interval` after the first at the latest, one request at a time. A request above 3 MiB is split. Errors that OTLP defines as retryable (gRPC `UNAVAILABLE`, `DEADLINE_EXCEEDED` and the like; HTTP 429, 502, 503, 504; failed connections) are retried after 1 s, doubling up to 30 s, with jitter, and no sooner than the receiver asks for (gRPC `RetryInfo`; HTTP `Retry-After`, in seconds or as a date), except that a pause it asks for counts for at most 5 minutes; a batch whose attempt fails 5 minutes or more after its first one counts as failed. An attempt that got no answer is followed by one on a new connection. Other errors fail the batch at once
- **Status**: `otlp` in `GetStatus` and the `otlp` line of `gotwamp status` show the counters of §9.6, the queue length, and the error and time of the latest attempt while it is a failure. A receiver's error text is cut to 512 octets, and header values it repeats (words of 4 octets or more, also with quoting or JSON escapes) become `***`, there and in the log. Only the first 8KiB of a text are searched for them, up to the last space, which no such word holds; a longer text without a space is not shown
- The start of a failure is logged once at Warn, and the recovery once at Info. An unreachable receiver does not prevent startup; an unreadable certificate or header file does
- On shutdown the queue is flushed for up to 2 seconds, beside the other steps of §9.1; the rest is dropped and counted
- TLS 1.2 or later. HTTP redirects are not followed, so that the headers go to the configured host only
- `tls.*` and `headers_file` are read at startup. Every `export.otlp` item needs a restart to change (ADR 0008)

---

## 10. gotwamp CLI Specification

### 10.1 Common

- `gotwamp [global flags] <command> [args]`. Implemented with cobra
- Global flags: `--socket PATH` (default `/run/gotwamp/gotwampd.sock`, environment variable `GOTWAMP_SOCKET`), `--server HOST:PORT` with `--tls-ca` / `--tls-cert` / `--tls-key` / `--tls-server-name` (API over TCP + mTLS. Environment variables `GOTWAMP_SERVER` / `GOTWAMP_TLS_CA` / `GOTWAMP_TLS_CERT` / `GOTWAMP_TLS_KEY`. `--server` requires all three of the CA, certificate and key. The key is a file of secrets, see below), `--output table|json|jsonl` (default table), `--timeout DURATION` / `--rpc-timeout DURATION` (RPC timeout, default 30s. `ping` extends it automatically according to the measurement duration and, in Full, by `control_timeout` for each answer of the server. It must be positive and at most 8760h, a year: zero, which would leave no time for an answer, a negative value and a longer one are refused with exit code 2), `--no-color`
- Where gotwampd is, the first that applies:
  1. `--socket` or `--server` on the command line. Together they are refused with exit code 2. An empty `--server ""` counts as not given, and drops `GOTWAMP_SERVER`
  2. `GOTWAMP_SERVER`
  3. `GOTWAMP_SOCKET`
  4. The default socket
- The settings of the connection are checked by the commands that connect to gotwampd, and only by them. `version`, `help`, `completion`, `selftest`, `config validate` / `resolve` / `schema`, `profile`, `ping --direct` and, with a server set, `doctor` work also when `GOTWAMP_SERVER` is set without the TLS files, or with a key that cannot be used
- The file of `--tls-key` or `GOTWAMP_TLS_KEY` has to pass the checks of the secret files of gotwampd (§9.2): one that group or others may access is refused with exit code 2 before anything connects, and one of another owner is warned of, once per command. It may be a pipe, whose content is there once: that is not enough for `mcp`, which connects for each call
- `--json` is short for `--output json`. Next to an `--output` with another format it is refused with exit code 2
- The Unix socket path is a literal file name. This includes relative paths and the characters `#`, `?` and `%`.
- For errors that the daemon explains (NotFound, FailedPrecondition, Aborted, etc.), the CLI prints the message without the gRPC code name. On an RPC timeout it points the user to `--rpc-timeout`
- If the CLI cannot connect to the daemon, it prints `cannot connect to gotwampd at <socket>: ...` and exits with exit code 3
- `--server` takes an IPv6 address with a zone (`[fe80::1%eth0]:9443`), as `daemon.api.tcp.listen` does. The certificate is verified against the address without the zone, or against `--tls-server-name`
- Over TCP the CLI checks an idle connection every 6 minutes (gRPC keepalive), so that a `watch` ends with exit code 3 when the host of gotwampd or the path to it is gone
- Text that the CLI did not write itself (labels, names, targets, addresses, messages of gotwampd, contents of files) cannot act on the terminal:
  - In the table output and on stderr, control characters (U+0000–U+001F, U+007F, U+0080–U+009F), bidirectional controls (U+061C, U+200E, U+200F, U+202A–U+202E, U+2066–U+2069), U+2028, U+2029 and octets that are not UTF-8 appear as Go escapes such as `\x1b`, `\n`, `\u009b` and `\u202e`. All other text is unchanged, a backslash too. The messages of errors keep their line breaks
  - In the JSON output (`json` and `jsonl`) the same characters are written as `\uXXXX` in the strings, so a JSON reader gets the text as it is. All other text is unchanged
  - The YAML of `config resolve` writes a value that has one of them in double quotes, with the escapes of YAML, so it reads back as it is

### 10.2 Command List

| Command | Description |
|---------|------|
| `gotwamp ping TARGET [flags]` | Ad hoc measurement. Streams per-packet lines and prints a summary at the end. `--direct` needs no daemon (§10.5) |
| `gotwamp session list` | List monitoring sessions (name, target, mode, schedule, state, source (`config` or `api`), last result), all of them, by name. The CLI follows the pages of `ListSessions` (§9.5), each within `--rpc-timeout`; JSON output is one document |
| `gotwamp session show NAME` | Details (spec, the control connection of a session with a `control_group`, and the most recent summary) |
| `gotwamp session add -f FILE.yaml` / `gotwamp session add NAME --target ... [same flags as ping] [--frequency 60s] [--jitter DURATION] [--continuous [--window 60s]] [--label KEY=VALUE]... [--control-group GROUP]` | Add (API-originated). `--frequency` is the time between periodic runs (default 60s) and `--jitter` a random delay before the first one; `--continuous` makes the session continuous, with a summary every `--window` (default 60s); `--label` adds one label and can be repeated (§9.2): KEY ends at the first `=`, and VALUE is taken as it is, quotes and commas included. A gotwampd that does not know `control_group` leaves it out, of which the CLI warns. The `warnings` of the response (§9.5) are printed on stderr as `gotwamp: warning: …`, here and in `session update`; the output and the exit code are those without them. With `-f` the file describes the whole session: every flag of the command that describes one is refused (exit code 2), and only the global flags go with it. `--continuous` excludes `--frequency`, `--jitter` and `--count`, and `--window` needs `--continuous` (exit code 2) |
| `gotwamp session update NAME -f FILE.yaml` | Update (recreate). Takes the flags of `session add` instead of `-f` too, with the same rules. FILE.yaml accepts the same keys as `sender.sessions[]` (including `profile`, `dont_fragment`, `reflector_sequence`, `dscp_ecn_monitoring`, `security`, `key_id`, `extensions`, `require_extensions`, `octets_to_reflect`, `padding_to_reflect`, `stamp`, `ssid`, `stamp_zero_ssid`, `stamp_tlvs`, `stamp_reply_dscp`, `stamp_authenticated`, `stamp_hmac_tlv`, `timestamp_format`, `thresholds`, `min_samples`, `accuracy_budget`). `tx_timestamp_wait` cannot be specified for API sessions (taken from sender.defaults), nor can an empty list for `extensions`, `require_extensions` or `stamp_tlvs`, which the API takes for the one of sender.defaults: both are refused with exit code 2. An empty list that the test has no use for is accepted: of extensions with `mode: light`, and of `stamp_tlvs` with `mode: full` or `stamp: false`. So is a file with more than one YAML document |
| `gotwamp session remove NAME` | Delete |
| `gotwamp session start NAME` / `stop NAME` | Resume / pause |
| `gotwamp stats NAME [--last N] [--since DURATION]` | Recent run/window summaries. The CLI follows the pages of `GetSessionStats` (§9.5), and takes everything at once from a gotwampd that does not know them; JSON output is one document, without `next_page_token`. `--rpc-timeout` is the time for each page, not for all of them together |
| `gotwamp watch [NAME ...] [--packets]` | Stream results until interrupted. When gotwampd stops, it says so on stderr and exits with code 3 |
| `gotwamp mcp` | Serve the state and the results of gotwampd to an AI agent, over the Model Context Protocol on stdin and stdout. Read-only, unless `--allow-tests` lets the agent run bounded measurements (§10.8) |
| `gotwamp status` | Daemon status (version, uptime, roles, timestamping, clock sync, max error, number of sessions, store, access, exporters). The `access` line is what the caller may do (`read-only`, `delegated` or `full`), followed, unless it is read-only and if something is delegated, by the bounds of delegated tests, what is in use of them, and what this client may have and has of that (§9.5). The store line is `memory` or `sqlite <path> (N results written, N dropped, N failed)`. Each exporter that is on has a line: `otlp` is `<protocol> <endpoint> (N results sent, N dropped, N failed, N queued[, N points rejected])[, last error at <time>: "..."]`, and `jsonl` is `<path> (N records written, N dropped)[, last error: "..."]` |
| `gotwamp capabilities` | What this binary supports and, when gotwampd can be reached, what gotwampd supports and has enabled (`GetCapabilities`, §9.5): the access of the caller as in `gotwamp status`, roles, security modes, extensions, STAMP, timestamp sources, stores, exporters, and the reasons of run errors. Also the commands, the peer profiles (§11.4), the `--output` formats and the exit codes (§10.4) of this binary. Nothing is sent to a peer. Without a gotwampd, or with one that does not know the RPC, its part is reported as not known with the reason, and the exit code is 0. What peers support is always reported as not known |
| `gotwamp reflector status` | Listeners, number of connections, number of flows, counters. The INTERFACE column shows what a listener is bound to (§6.1.1), `-` for none; `reflector sessions` has it for the Light flows |
| `gotwamp reflector sessions [--limit N]` | List of Full sessions (the SECURITY column shows the mode) and Light flows, oldest first. Shows 1,000 entries by default, Full sessions first; `--limit 0` shows all. The SSID column of the Light flows is that of a STAMP session (§6.7), `-` for none. The CLI follows the pages of `ListReflectorSessions` (§9.5), each within `--rpc-timeout`. When entries are left out, a last line tells the numbers shown and in total; with JSON output it goes to the standard error, and `next_page_token` is not empty |
| `gotwamp config validate -f FILE` | Validate a configuration file (no daemon required) |
| `gotwamp config resolve [-f FILE]` | Print the configuration as gotwampd uses it: every default filled in, and every session with the parameters it inherits (no daemon required). A comment `profile NAME` marks the values that a peer profile sets (YAML only). YAML in the schema of the file, or JSON with `--output json` / `jsonl`; both can be loaded again. The values of `export.otlp.headers` read `(redacted)`, and keys files are named, not read out. Warnings go to stderr. An invalid file: the problems on stderr, nothing on stdout, exit code 2. Without `-f` and without a file at the default path: the built-in defaults, with a warning |
| `gotwamp config schema` | Print the JSON Schema of the configuration file (no daemon required, §9.2). The output is JSON whatever `--output` says; `jsonl` puts it on one line |
| `gotwamp config reload` | Equivalent to SIGHUP (shows the diff) |
| `gotwamp profile list` | The peer profiles of this binary (§11.4), with the releases of the peer that a recorded test backs (no daemon required) |
| `gotwamp profile show NAME` | One profile: its settings and constraints, each with its reason and source, advice for the reflector, the evidence records, and what is not verified (no daemon required). An unknown name exits with 2 |
| `gotwamp selftest` | Measure against a reflector in the same process, on loopback, to check that gotwamp works on this host (no daemon required, §10.6) |
| `gotwamp doctor [TARGET]` | Check what measurements need on this host and, with TARGET, how far one comes (no daemon required, §10.7) |
| `gotwamp version` | Version, commit, Go version |

When `session list`, `reflector sessions` or `stats` receives the same nonempty `next_page_token` twice in one answer, it stops with exit code 1 and prints no partial results. Each request can meet its timeout even when the pages form a cycle.

`docs/ops/output.md` describes the JSON output of every command. Its examples are checked in CI against runs on loopback, so a change of the output changes that document too.

**Stability of the JSON output** (ADR 0022). From v0.9.0 on, between releases of v0.x, the output of `--output json` and `jsonl` and the JSON Lines files of `export.jsonl` (§9.7) are additive:

- Any release can add fields, enum values and record types (kinds of events included). Consumers must ignore what they do not know
- A field, enum value or record type is renamed or removed only after an announcement under "Deprecated" in the CHANGELOG of a release at least one minor version earlier: what v0.N announces goes in v0.N+1 at the earliest, never in a patch release. Until then it keeps working. A change of the type, the unit or the meaning of a field counts as its removal
- `gotwamp config resolve` and `config schema` print the configuration file and its schema, whose keys follow the rules of the configuration. Not covered are the table output, the text on stderr, the wording of messages (`message`, `detail`, `suggestion`) and the order of fields. The formats of `ping -M` and `-R` are twping's (§10.3)

### 10.3 `gotwamp ping` Flags

Follows twping's short options and adds long names alongside them.

| Flag | Default | Meaning |
|--------|------|------|
| `--light` | off | TWAMP Light (no control). Without `--light` and `--full`: the mode of the peer profile that applies, else `sender.defaults.mode`, else Full |
| `--full` | off | TWAMP Full, also where `sender.defaults.mode` is `light`. Excludes `--light`. With a peer profile for Light, given or inherited, it is refused (`--profile ""` drops an inherited one) |
| `--profile NAME` | none | Take the settings of a peer profile where no flag sets them, and refuse what the peer does not take (§11.4). The profile chooses Full or Light; `--light` with a Full profile is refused, and so is `--full` with a Light one. `--profile ""` drops the profile of `sender.defaults`. Through a gotwampd that does not know profiles: exit code 4, and nothing is sent |
| `-p, --control-port N` | 862 | Full control port |
| `-r, --port N` / `--receiver-port N` | 0 (Full: same as Sender Port / Light: 862) | Reflector-side UDP port. Two names of one flag: together they are refused (exit code 2) |
| `--sender-port N` | 0 (chosen from 49152–57343) | Source UDP port |
| `-c, --count N` | 100 | Number of packets |
| `-i, --interval D` | 100ms | Send interval (`0.1`, `100ms`, `1s`), or twping's number of seconds with a suffix: `0.1e` is an exponential distribution with a mean of 0.1 s, `0.1f` a fixed interval (§6.5) |
| `-L, --timeout D` | 2s | Loss timeout / Timeout field |
| `-s, --padding N` | 27 (64 with `--security auth` / `encrypted`) | Padding octets. When omitted, the daemon applies `sender.defaults.padding` or this default (§5.9) |
| `--padding-fill auto\|random\|zero` | auto | Padding contents (auto: random for Full, 0 for Light) |
| `-D, --dscp VALUE` | 0 | DSCP value or name |
| `--ttl N` | 255 | |
| `--dont-fragment` | off | Send the test packets with the DF bit and never fragment them (§6.1.2): one that is too large for the path is lost, or not sent. With `--compare padding=...` it finds the path MTU. When omitted, the daemon applies `sender.defaults.dont_fragment`; `--dont-fragment=false` turns that off |
| `-S, --source ADDR` | automatic | Source address, without a zone. An IPv6 link-local one needs `-B` (§6.1.1) |
| `-B, --interface NAME` | (none) | Bind the control connection and the test socket to a network interface or a VRF (SO_BINDTODEVICE, §6.1.1), as twping's `-B`. When omitted, the daemon applies `sender.defaults.interface`; `--interface ""` asks for none |
| `-4` / `-6` | auto | Address family |
| `-Z, --zero-addresses` | off | Set the addresses in Request-TW-Session to 0 (NAT). Full only |
| `--start-time zero\|now` | zero | Value of the Start Time field of Request-TW-Session. Full only |
| `--control-timeout D` | 15s | Longest wait for each answer on the control connection. Full only |
| `--max-pbkdf2-count N` | 32768 | Largest Count of a Server Greeting to accept, 1024–4194304 (§5.4). Full only |
| `--reflector-sequence stateful\|copy_sender` | stateful | How the peer reflector assigns Sequence Numbers (§7.2) |
| `--dscp-ecn` | off | Read the RFC 7750 S-DSCP-ECN (Full: not used if the Server does not offer it. Light: the reflector must be configured for it) |
| `--rpc-timeout D` (common to all commands) | 30s | Timeout for RPCs to the daemon, positive (§10.1) |
| `--security unauthenticated\|auth\|encrypted\|mixed` | unauthenticated | TWAMP-Control mode (`auth` is short for `authenticated`). Full only (an error in Light) |
| `--key-id ID` | (empty) | KeyID for A / E / M. The key is looked up in gotwampd's `sender.keys_file` (the CLI does not handle keys, except with `--direct`: `--keys-file`). In Light the key is that of STAMP: the test needs `stamp_authenticated` or `stamp_hmac_tlv`, from the flags or from the defaults it inherits. A Light test without them that names a key is refused when it is resolved (`test.key_id`, exit code 2), because it would run unprotected. `--full --security unauthenticated` with a key is refused for the same reason (exit code 2) |
| `--isc` | off | Request RFC 5938 Individual Session Control (Full only. Not used if the Server does not offer it) |
| `--symmetrical` | off | Request RFC 6038 Symmetrical Size (Full only. Same as above) |
| `--reflect-octets N` | 0 | RFC 6038 Octets to be reflected: the 2-octet value the Server returns unchanged in Accept-Session (0–65535, hexadecimal with `0x` also allowed. Full only) |
| `--padding-to-reflect N` | 0 | RFC 6038 Length of padding to reflect: the length of padding the reflector returns unchanged (0–65535, must be smaller than `-s`. Full only). Specifying either this or `--reflect-octets` requests Reflect Octets |
| `--require-extension NAME` | (none) | Fail if the Server does not offer the extension, which is requested too: `individual_session_control`, `reflect_octets`, `symmetrical_size`, `dscp_ecn_monitoring` or `ptpv2_timestamp`. Repeatable, or separated by commas (Full only, §5.4) |
| `--stamp` | off | Send as STAMP (§6.7. Light only) |
| `--ssid N` | 0 | STAMP SSID (0–65535. Requires STAMP: `--stamp`, or `stamp` in the peer profile or in `sender.defaults`) |
| `--stamp-zero-ssid continue\|stop` | continue | When a reply carries no SSID though the test packet had one: go on and count, or end the test with exit code 4 (§6.7) |
| `--stamp-tlv NAME` | (none) | Ask the STAMP reflector with a TLV (§6.7): `location`, `timestamp_information`, `class_of_service`, `direct_measurement` or `follow_up_telemetry`. Repeatable, or separated by commas. Requires STAMP like `--ssid`. The summary has a `stamp …` line for each |
| `--stamp-reply-dscp DSCP` | that of `-D` | DSCP the replies should have. Requires `--stamp-tlv class_of_service` |
| `--stamp-authenticated` | off | Authenticated mode of STAMP (§6.7), with the key `--key-id`. The reflector must be configured for it too. Requires STAMP like `--ssid`. The summary has the line `stamp: authenticated mode` |
| `--stamp-hmac-tlv` | off | Protect the TLVs with an HMAC TLV of the key `--key-id` (§6.7). `--stamp-authenticated` with `--stamp-tlv` always does |
| `--dry-run` | off | Check the test and print its parameters with every default resolved, and where each comes from. Nothing is sent |
| `--timestamp-format ntp\|ptpv2` | ntp | Timestamp format of the test packets (RFC 8186, §8.7). Full: requested from the Server, NTP if it does not offer it. Light: the reflector answers as it is configured |
| `--fail-on CONDITIONS` | (none) | Thresholds (§7.7), such as `'loss>1%,rtt.p95>20ms'`, quoted because of the shell's `>`. Repeatable, which adds conditions. With `--compare` they apply to every row, and `'rtt.p95>baseline+5ms'` compares each with the first (§7.7.1). A breach is exit code 5, a threshold that could not be evaluated 6 (§10.4) |
| `--min-samples N` | 1 | Fewest samples a metric is usable with (§7.7) |
| `--accuracy-budget D` | (none) | Largest clock error the one-way delays are usable with (§7.7) |
| `--compare DIMENSION=VALUES` | (none) | Compare 2–8 values of one parameter in one test (§7.7.1): `dscp=be,af41,ef` (values or names) or `padding=0,500,1400`. The first is the baseline. `-c` and `-i` are those of the whole comparison, whose rows take turns. Excludes the flag of the same parameter, `-D` or `-s`, a `--sender-port` other than 0, and `-M` / `-R`. Not for monitoring sessions |
| `--direct` | off | Measure in the CLI's own process, without gotwampd (§10.5) |
| `--keys-file PATH` | (empty; environment variable `GOTWAMP_KEYS_FILE`) | With `--direct` only: keys file for A / E / M, `--stamp-authenticated` and `--stamp-hmac-tlv` (pfs format, §5.4), of mode 0600 or less |
| `--timestamping auto\|kernel\|userspace` | auto | With `--direct` only: timestamping mode (§8.1). `hardware` is refused |
| `--tai-offset auto\|D` | auto | With `--direct` only: TAI − UTC for PTPv2 timestamps, as `daemon.clock.tai_offset` (§8.7) |
| `-q, --quiet` | off | Summary only |
| `-M, --machine` | off | Print the summary in the format of twping's `-M` (see "twping's formats" below) |
| `-R, --raw` | off | Print one line per packet, and no summary, in the format of twping's `-R` (same) |
| `--json` | off | Short for `--output json` |

Sample output (table):

```
TWAMP full 192.0.2.10:862 -> reflector 192.0.2.10:51234, 100 packets, interval 100ms, padding 27, dscp ef
seq=0   rtt=8.12ms  fwd=4.01ms  rev=4.10ms  refl=11us  ttl=251/251
seq=1   rtt=8.31ms  fwd=4.09ms  rev=4.21ms  refl=10us  ttl=251/251
seq=2   *LOST*
...
--- 192.0.2.10 TWAMP statistics ---
100 sent, 1 lost (1.000%), 0 dup (fwd 0 / rev 0), 0 reordered
rtt      min/median/mean/max = 8.12/8.29/8.31/9.12 ms, p95 8.61 ms, stddev 0.10 ms
forward  min/median/max = 4.01/4.05/4.52 ms   (clocks synchronized, max error 0.21 ms)
reverse  min/median/max = 4.10/4.22/4.61 ms
reflector processing min/max = 9/15 us
jitter   ipdv mean 0.04 ms, max 0.31 ms; pdv p95 0.49 ms; rfc3550 0.05 ms
hops     forward 4, reverse 4
features unauthenticated; in use: symmetrical_size; not offered: dscp_ecn_monitoring
timestamps: kernel (sender), reflector synced: yes
```

With an exponential schedule the first line reads `mean interval 100ms (exponential)`.

When the one-way delays are not valid (§7.4), both the forward and the reverse line end in the first of these reasons that applies: `(not valid: TAI offset unknown)` for PTPv2 timestamps on either end (§8.7), `(unsync: clocks not synchronized)`, `(not valid: clocks synchronized, max error unknown)` for a Multiplier of 0 (`max_clock_error_unknown`), `(not valid: clocks synchronized, but a delay is negative)`. The TAI offset comes first because the others can follow from it: a sender that does not know it sends PTPv2 timestamps with S = 0, and reads those of the reflector 37 s ahead. A hop count that is not known (§7.1) reads `unknown`.

- The one-line summaries (`session list`, `watch`, the NOTE column of `stats`) name what a reader has to know in the notes below; `invalid` stands first for a run whose control connection failed (§5.6), and `aborted` for one that was stopped
- **Extensions not offered**: the measurement goes on without them and the exit code does not change (§5.4). ping warns on stderr, naming each one, in every output format; the `features` line of the summary lists what is in use and what is not offered; and the last-result column of `session list`, the lines of `watch` and the NOTE column of `stats` name them too. JSON output has them in `negotiation.skipped`
- The `features` line of a Light test lists what the configuration assumes of the reflector (`features assumed of the reflector, not negotiated: stamp`). A summary without a negotiation reads `features not known`
- **Discarded replies**: when a count of `replies_discarded` (§9.5) is not zero, a line after the loss line tells the total and each reason, followed by one line for each reason with its usual causes. For `malformed` that line gives the least length of a reply that can be read (41 octets, 44 with DSCP and ECN Monitoring in the unauthenticated format, 112 authenticated and encrypted, and in the authenticated mode of STAMP) and, when the test packets are shorter than that, the least `-s` that makes them as long, since some reflectors answer with no more octets than they received (CMP-12). The `rtt` line then reads `no reply could be used` instead of `no replies`. The one-line summaries (`session list`, `watch`, the NOTE column of `stats`) have `discarded: N REASON`. The lines are not there when gotwampd does not report the counts

  ```
  5 sent, 5 lost (100.000%), 0 dup (fwd 0 / rev 0), 0 reordered
  discarded 5 datagrams that arrived: 5 malformed
    malformed: shorter than the 41 octets of a reply, or not a reply. The test packets have 14 octets, and some reflectors answer with no more than they received: try a padding of at least 27 (-s 27)
  rtt      no reply could be used
  ```
- **Packets not sent**: with `--dont-fragment`, when the host refused packets for their size (`not_sent_too_large`, §7.2), a line after the loss line tells how many, the size of these IP packets, the MTU and the largest padding that fits. The one-line summaries and the NOTE column of a comparison have it as `N not sent, above the MTU of M`

  ```
  5 sent, 5 lost (100.000%), 0 dup (fwd 0 / rev 0), 0 reordered
  not sent 5 of them: IP packets of 1528 octets exceed the MTU of the sending host's interface, 1500; padding fits up to 1458
  ```
- **Send errors**: when packets could not be sent (`send_errors`, §7.2), the loss line ends in `, N could not be sent`. The one-line summaries and the NOTE column of a comparison have `N could not be sent`. When none could be sent, the `rtt` line reads `no packet could be sent`, and an error line tells the cause
- **No usable delay**: when replies were accepted and none has a delay (§7.6), the `rtt` line says so, with the number of replies for each reason: `the timestamps gave no usable delay: 3 with a negative round trip, 2 with an inconsistent format`
- `dscp/ecn reported by N of M replies` tells what the replies showed (RFC 7750), with the most frequent DSCP and the remarked and CE counts. The line is there when a reply reported them or when they should
- `format: ptpv2 (sender), ptpv2 (reflector); TAI offset 37 s` tells the timestamp formats on the wire. The line is there when either end used PTPv2; with an unknown TAI offset it ends in `TAI offset unknown: one-way delays not valid`
- **Thresholds**: the summary ends with a line per condition, and with a line on the clock error before them when there is an accuracy budget. The one-line summaries have `breached: CONDITION, …` and `not evaluated: CONDITION, …`. With JSON output and twping's formats, stderr has one line with the conditions behind the exit code

  ```
  accuracy of one-way delays: clock error 210µs, within the budget of 1ms
  threshold loss>1%: passed (0%)
  threshold rtt.p95>20ms: BREACHED (31.2ms)
  threshold fwd_delay.p95>10ms: not evaluated (reflector not synchronized)
  ```
- A gotwampd that does not know thresholds would leave them out and every result would pass. With `--fail-on`, `--min-samples` or `--accuracy-budget`, `ping`, `session add` and `session update` therefore first ask it with `ResolveTest`, and fail with exit code 4, before anything takes effect, when it does not
- **Comparisons** (`--compare`): the first line is that of the whole comparison, with the control server in Full and the reflector in Light. Per-packet lines start with the value of their row. The summary has the totals, a table with a line per row, and the thresholds of each row. `DSCP AT` tells the most frequent DSCP that the test packets had at the reflector, with `--dscp-ecn` or the Class of Service TLV, and that of the replies here, `-` where it is not known; other DSCPs seen are in the NOTE column, as is why a row lacks samples. `P95 VS BASE` is the difference of the p95 to the baseline, `-` where either has no usable one. The baseline is marked `*`. When the rows had a control connection each (§5.6.2), a line before the table says so, with the answer of the server

  ```
  TWAMP full 192.0.2.10:862: comparison of dscp be,af41,ef, 300 packets in turn, interval 100ms, padding 27
  --- 192.0.2.10 TWAMP comparison ---
  300 sent, 131 lost (43.667%), 3 rows of dscp, compared with be
  DSCP  SENT  LOST            MEDIAN  P95      P99      P95 VS BASE  DSCP AT REFLECTOR/SENDER  NOTE
  be *  100   0 (0.000%)      8.29ms  8.61ms   9.02ms   -            be/be                     -
  af41  100   31 (31.000%)    8.25ms  14.73ms  15.12ms  +6.12ms      be/be                     69 remarked on the way there
  ef    100   100 (100.000%)  -       -        -        -            -/-                       no replies
  af41: threshold rtt.p95>baseline+5ms: BREACHED (+6.12ms: 14.73ms against 8.61ms)
  ef: threshold rtt.p95>baseline+5ms: not evaluated (no replies)
  ```
- A run error reads `error in STAGE: MESSAGE [REASON]`, the reason being a lower-case name of §9.5, left out when the failure is not classified
- **`-i` and twping**: the suffixes are those of twping, in either case. Without one, the distribution is that of `sender.defaults` (fixed unless configured), where twping takes a plain number as the mean of an exponential distribution: `twping -i 0.1` is `gotwamp ping -i 0.1e`. twping's lists of several slots (`0.1e,1f`) are refused with exit code 2
- **`--dry-run`** resolves the test as the run would: the flags, `sender.defaults` of gotwampd (with `--direct`, the built-in defaults), and the same validation with the same exit codes. It opens no control connection and no test socket, sends no packet and **does not look the target up**, as a DNS query is traffic too; the output says so. Through gotwampd it uses `ResolveTest` (§9.5). A gotwampd that does not know the RPC makes it fail with exit code 4 and runs nothing. JSON output is the `ResolveTestResponse`
- `--ttl` is 1–255 and `-p` is 1–65535 (0 is not allowed)
- If a Full-only flag (`--security` other than unauthenticated, `--max-pbkdf2-count`, `--isc`, `--symmetrical`, `--reflect-octets`, `--padding-to-reflect`, `--require-extension`) is used in Light, or a Light-only flag (`--stamp`, `--ssid` and every `--stamp-…`) in Full, the test is refused with exit code 2, and nothing is sent. The same holds for `-p` in Light, which has no control connection. With `--light` or `--full` the CLI refuses the flag itself. Otherwise the CLI does not know the mode: the resolution of the test (§9.5) refuses the parameter, in gotwampd or, with `--direct`, in the CLI, and names where the mode comes from. `--dscp-ecn` and `--timestamp-format` apply to both
- `--isc=false` and `--symmetrical=false` turn the extension off next to the other one of the two (`--isc=false --symmetrical`), and with `--direct`. Otherwise they are refused with exit code 2, also with a `--profile` for Light, which has no extensions anyway: a request to gotwampd cannot ask for no extension, as an empty list stands for that of `sender.defaults`. They exclude `--require-extension` of the same extension
- `--control-timeout`, `--zero-addresses` and `--start-time` are Full-only too, and are refused next to `--light` on the command line, whatever their value (exit code 2). Where a peer profile or `sender.defaults` makes the test a Light one, they are accepted and have no effect, of which a warning tells (§9.5)
- `ping` prints the warnings about settings without effect (§9.5) on stderr, as `gotwamp: warning: …`, before the first result. Standard output and the exit code are those without them. Through gotwampd it asks `ResolveTest` for them before `RunTest`, and for `control_timeout`, which sets how long the set-up may take; with `--light` only when a flag was given that can have such a warning. An error, such as that of an older gotwampd, is ignored. `--direct` applies the same rules itself, and `--dry-run` prints them too
- If `reflected_mismatch` is non-zero, the summary includes a `reflect octets: N replies did not return …` line
- The CLI warns on stderr for test packets exceeding 1472 (IPv4) / 1452 (IPv6) octets. For ping, it decides based on the resolved padding received in RunStarted, the header size of the mode (Appendix B) and the peer's address family. `--symmetrical` counts as in use, although the server may not offer it. With `--dont-fragment` the warning says that the packets are dropped on such a path or not sent, instead of fragmented

**twping's formats** (`-M`, `-R`) are for tools written for perfSONAR's twping. They exclude each other and `--output json` / `jsonl`; `-R` excludes `-q`, and `-M` prints the same with and without it. Errors and warnings go to stderr, as with JSON, and the exit codes are those of §10.4. When events were dropped because the CLI, or what reads its output, was too slow to take them, a warning says how many packets the output lacks. The table output without `-q` has the same warning on stderr, and the JSON formats have the event `dropped`. gotwamp computes the delay statistics of `-M` from the packets by twping's definitions, so they differ slightly from those of its own summary.

`-M` prints `KEY<TAB>VALUE` lines in twping's order, then an empty line; the table groups the keys by meaning. Delays and errors are in seconds, in C's `%g`; times are 64-bit NTP timestamps (seconds × 2^32) as decimal numbers. "Same" means the definition of twping (owamp `stats.c`).

| Key | Value | Compared with twping |
|------|------|------|
| `SUMMARY` | `3.00`, the version of the format | Same |
| `SID` | SID in hexadecimal | Same. Left out for Light, which twping does not have |
| `FROM_HOST`, `TO_HOST` | Local address; target as given | **Differs**: twping prints the names from a reverse lookup, if any |
| `FROM_ADDR`, `FROM_PORT`, `TO_ADDR`, `TO_PORT` | Addresses and UDP ports of the test packets | Same |
| `START_TIME`, `END_TIME` | Start of the run; T1 of the packet with the highest number | **Differs**: twping prints the scheduled send times of the first and the last packet |
| `DSCP` | `0x2e` | Same |
| `LOSS_TIMEOUT` | Loss timeout × 2^32 | Same |
| `PACKET_PADDING` | Padding octets | Same |
| `SESSION_PACKET_COUNT`, `SAMPLE_PACKET_COUNT` | `--count` | Same |
| `BUCKET_WIDTH` | `0.0001` | Same as twping without `-b` |
| `SESSION_FINISHED` | 1, or 0 for a run that was aborted or is invalid | Same meaning, by gotwamp's criteria (§5.6) |
| `SENT`, `LOST` | Packets sent and lost | Same. gotwamp does not count packets it failed to send, except those of `not_sent_too_large` (§7.2), which are lost |
| `SYNC` | 1 when both clocks were synchronized for every reply | **Differs**: twping's stays 1 unless a packet was lost while its own clock was not synchronized |
| `MAXERR`, `MAXERR_FWD`, `MAXERR_BCK` | Largest sum of the error estimates of the timestamps of the delay | Same, but the error of T4 is taken to be that of T1, and lost packets do not count |
| `DUPS_FWD`, `DUPS_BCK` | Duplicates by direction | Same |
| `MIN`, `MAX` and the same with `_FWD`, `_BCK`, `_PROC` | Extremes of the round-trip time without the reflector's processing time, of both one-way delays and of the processing time, duplicates included. Left out without a reply | Same |
| `MEDIAN`, `MEDIAN_FWD`, `MEDIAN_BCK` | Lowest bucket that half of the packets **sent** do not exceed, times the width. Left out when too many were lost | Same |
| `PDV`, `PDV_FWD`, `PDV_BCK` | 95th percentile, found like the median, minus the median. Left out likewise | Same |
| `<BUCKETS>` … `</BUCKETS>` | `<TAB>bucket<TAB>round-trip<TAB>forward<TAB>backward`: packets per bucket, without duplicates; the bucket is the delay over the width, rounded away from 0. Left out when all packets were lost | Same. The lines are in ascending order; twping's have no particular one |
| `MINTTL_FWD`, `MAXTTL_FWD`, `MINTTL_BCK`, `MAXTTL_BCK` | Range of the TTLs of the test packets at the reflector and of the replies, without duplicates; 255 and 0 without a reply | Same. A TTL gotwamp does not know counts as 255 |
| `<TTLBUCKETS>` … `</TTLBUCKETS>` | `<TAB>TTL<TAB>forward<TAB>backward`: packets per TTL. Left out without a reply | Same |

`UNIX_START_TIME` and `UNIX_END_TIME`, which twping adds with `-U`, and the line `Approximately … seconds until results available`, which twping prints first, are not printed. Replies whose timestamps give no usable delay, such as a negative round-trip time after a clock step (§8.1), count in `MAXERR`, `SYNC` and the TTLs only; twping counts their delays too.

`-R` prints a line per reply, in the order of arrival and duplicates included, and one per lost packet when its loss is known:

```
SSEQ STIME SS SERR SRTIME SRS SRERR STTL RSEQ RSTIME RSS RSERR RTIME RS RERR RTTL
```

These are the Sender Sequence Number; T1 and T2, each with its synchronized flag (0 or 1) and error; the TTL of the test packet at the reflector; the reflector's Sequence Number; T3 and T4 likewise; and the TTL of the reply. T4 has the flag and error of T1, and an unknown TTL is 255. A lost packet has its T1, the TTLs 255, the errors 2.32831e-10 (2^-32 s) and 0 in every other field; twping puts the scheduled send time and, for the receive times, the state of its own clock there.

### 10.4 Exit Codes

| Code | Meaning |
|--------|------|
| 0 | Success (for ping, at least one packet received and every threshold passed) |
| 1 | All packets lost in ping, or none could be sent, or a general error (including when a daemon that is shutting down rejects an RPC with `Aborted`) |
| 2 | Invalid arguments or configuration |
| 3 | Cannot connect to the daemon, or the daemon stopped during a `watch` |
| 4 | Protocol/control error (Server refusal, timeout, Modes mismatch, a required extension that is not offered, no SSID in a reply with `--stamp-zero-ssid stop`, also when replies arrived) |
| 5 | ping: a threshold (`--fail-on`, §7.7) was breached, also when all packets were lost |
| 6 | ping: no threshold was breached, but at least one could not be evaluated |
| 130 | Interrupted (SIGINT or SIGTERM). ping prints the summary up to the point of interruption, and the cause when no packet could be sent until then |

The first SIGINT or SIGTERM stops a ping, which then prints its summary, and cancels any other command. The second ends the process within 1 s with code 130, also when it is stuck, such as in a write to a pipe that nobody reads or in the read of a pipe without data; what was not printed by then is lost.

Output that cannot be written (a closed pipe, a full disk) is a general error, code 1, for every command: a closed pipe does not end the process with SIGPIPE. A closed stderr loses the messages and changes nothing else; a subcommand that does not exist (`gotwamp config valdate`) is an invalid argument, code 2, with a message on stderr and nothing on stdout.

Codes 5 and 6 occur only with `--fail-on`. A failed or interrupted run keeps its own code whatever the thresholds say (2, 3, 4, 130), and when all packets were lost and no condition is breached, the code is 1. For a comparison (`--compare`), 5 means that a condition of any row was breached, 6 that none was and that at least one could not be evaluated, 1 that no row got a reply, and a row that failed gives the code of its failure. The exit codes are the same with `ping --direct`, where 3 does not occur. Those of `selftest` and `doctor` are in §10.6 and §10.7. `gotwamp capabilities` lists them.

### 10.5 `gotwamp ping --direct`

Carries out the measurement in the CLI's own process, for ad hoc use where no gotwampd runs: in containers, on a host under investigation (ADR 0019). `TARGET`, the test flags of §10.3, the output formats, the interruption behavior and the exit codes are those of a run through gotwampd: both use `internal/testrun` and the same printer.

- **Defaults**: flags left unset take the sender defaults of Appendix A, including the mode (Full, unless `--light` or a `--profile` for Light is given), the Sender Port range 49152–57343 and the padding of §5.9. No configuration file is read
- **Refused flags** (exit code 2): `--socket`, `--server`, `--tls-*` and `--rpc-timeout` together with `--direct`; `--keys-file` (as a flag), `--timestamping` and `--tai-offset` without it. The environment variables of the daemon's address are ignored. `--direct` has no environment variable, and `ping` never falls back to it by itself
- **Security modes**: `--security` other than unauthenticated, `--stamp-authenticated` and `--stamp-hmac-tlv` need `--key-id` and `--keys-file` (or `GOTWAMP_KEYS_FILE`). A file that others than its owner may read is refused, as gotwampd does (§9.2)
- **Timestamping and clock**: `auto` takes kernel timestamps and falls back to user space (§8.1). The clock state is read from the kernel (§8.3). Neither needs privileges
- **Interface**: `--interface` binds the sockets of the CLI's own process, without privileges since Linux 5.7 (§6.1.1)
- **Interruption**: the first Ctrl-C ends the run (Full sends Stop-Sessions) and prints the aborted summary. The second gives up on it; the process waits at most 0.5 s for the run to end
- **Results** go to the standard output only: they are neither stored nor exported (ADR 0009)
- `--count` is limited to 100,000, as in `RunTest`
- **`--dry-run`** works with it, without gotwampd. `--security` other than unauthenticated then reads the keys file too, to check that it has the key

### 10.6 `gotwamp selftest`

Starts a reflector in the CLI's own process and measures against it, with TWAMP Full and then with TWAMP Light, 5 packets each at 20 ms. It uses the reflector and server of gotwampd and the measurement of `ping --direct` (§10.5), and needs no daemon, configuration file or privileges.

- **Sockets**: the reflector listens on 127.0.0.1, or on ::1 on a host without IPv4 loopback; the kernel chooses its TCP port (Full) and UDP port (Light). The ports of the test packets are those of any measurement: 49152–57343 for the sender, 20000–29999 for the Full session. Nothing is sent to another host. All sockets are closed at the end, also on an interruption
- **Checks**: a list of checks in the form below, in this order: `reflector` (started); `full.control_connection` (up to Server-Start; it fails too when the connection is lost later), `full.session_request`, `full.test_packets` (sent), `full.replies`, `full.kernel_timestamps`; `light.test_packets`, `light.replies`, `light.kernel_timestamps`. After the first failed step of a mode, the later ones are `not_checked`. Lost packets when others are answered, and timestamps taken in user space or by the kernel for the received packets only, are a `warning`
- **Exit codes**: 0 when both modes got replies; otherwise that of the first mode that failed, as for ping (§10.4): 1 when there was no reply or a local failure, 4 for a control error. 1 when the reflector does not start. 130 interrupted, without a report
- **JSON**: `--output json` / `jsonl` print one document: `passed`, `checks`, and `probes` with the two measurements in the form of §10.7

**Form of a check** (also of `doctor`): `id`, which does not change between versions; `result`, one of `ok`, `warning`, `failed` and `not_checked`; `detail`, what was found, or why it was not checked; and `suggestion`, left out when there is none. `detail` and `suggestion` are for people and may change.

### 10.7 `gotwamp doctor`

Without TARGET, checks this host only: it sends nothing to another host, binds sockets to loopback addresses only, closes all it opens, and changes no setting. The checks, all of them always and in this order:

| `id` | What is checked | Other than `ok` |
|------|------|------|
| `clock.sync` | The kernel reports the clock as synchronized (adjtimex, §8.3) | `warning` when it does not |
| `clock.max_error` | The bound of the clock error is less than 16 s | `warning`; `not_checked` when the clock is not synchronized |
| `timestamps.userspace` | A datagram goes over loopback to the socket that sent it | `failed`: nothing can be measured |
| `timestamps.kernel_receive`, `timestamps.kernel_transmit` | The kernel timestamps that datagram (SO_TIMESTAMPING, §8.1) | `warning`: gotwamp falls back to user space |
| `timestamps.hardware` | Which interfaces report that their card timestamps every packet (ETHTOOL_GET_TS_INFO, which only reads). It is not tried, and optional: `ok` also without any | `not_checked` when the interfaces cannot be listed |
| `ports.privileged` | This user may bind UDP port 862, tried for a moment on loopback. A port in use counts as allowed | `warning`: only a reflector on the default port needs it |
| `buffers.receive` | The kernel grants the receive buffer (`net.core.rmem_max`): the default of 1 MiB, or with `-f` the larger one of `sender.read_buffer` and `reflector.read_buffer` | `warning` |
| `network.ipv4`, `network.ipv6` | A socket opens, and an interface other than loopback has an address that is not link-local | `warning` |
| `daemon.api` | A gotwampd answers `GetStatus` at `--socket` within 2 s | `warning`, since `ping --direct` needs none; `not_checked` with `--server`, which would leave the host |

**Probes**: with TARGET, two measurements follow, first Full and then Light, from the CLI's own process as `ping --direct` does: unauthenticated, 5 packets at 100 ms, a loss timeout of 1 s, a control timeout of 5 s, and at most 15 s for each probe. Light is measured whatever the outcome of Full, unless TARGET does not resolve.

- **Last stage** (`last_stage`): the last step known to have succeeded: `none`, `connect`, `greeting`, `setup`, `request`, `start`, `packets_sent`, `replies`. Light has only `none`, `packets_sent` and `replies`. `packets_sent` tells that this host sent them, not that any arrived
- **Suggestions** follow from the reason of the error (`RunErrorReason`, §9.5), or from the discarded replies as in the ping summary (§10.3). They name possibilities. When no reply arrives, the probe says that this does not tell which direction lost the packets, nor where, and does not name a cause such as a packet filter as found
- **JSON**: one document with `ok` (the exit code is 0), `checks`, `target` (empty without one) and `probes`. A probe has `mode` (`full` / `light`), `last_stage`, `local`, `remote`, `summary` and `error` (`Endpoint`, `RunSummary` and `RunError` of the API as in `ping --json`; null when there is none), `failure` (the text of what ended it early, left out when nothing did), `timed_out` and `suggestions`

| Flag | Default | Meaning |
|--------|------|------|
| `-f, --file FILE` | none | Configuration file of gotwampd to take the receive buffers from |
| `-p, --control-port N` | 862 | Full control port |
| `--light-port N` | 862 | Reflector-side UDP port of Light |
| `-4` / `-6` | automatic | Address family |

**Exit codes**: 0 when no check failed (warnings do not count) and, with TARGET, at least one of the modes got a reply, since many reflectors have only one. Without a reply in either mode, that of the Full probe as for ping: 4 for a control error, 1 otherwise. 1 when a check failed. 2 for wrong arguments, a configuration file that does not load, a flag other than `-f` without TARGET, and a TARGET that does not resolve. 130 interrupted.

### 10.8 `gotwamp mcp`

A server of the Model Context Protocol (MCP): an MCP client, such as an AI agent, starts the command and calls its tools. It is a client of gotwampd's API with the connection flags of every command (§10.1). It offers tools only, and they only read (ADR 0020), unless it is started with `--allow-tests`: then `run_test` is there too, which has gotwampd run a measurement within the bounds of `daemon.delegation` (ADR 0026). [docs/ops/mcp.md](ops/mcp.md) tells how to set it up.

**Transport**: stdio. Each line of stdin and stdout is one JSON-RPC 2.0 message in UTF-8. stdout holds nothing else; the log goes to stderr as text. `--output` has no effect.

**Protocol revisions**: 2026-07-28, in which every request names its revision in `_meta`, and 2025-11-25 and 2025-06-18, which open with `initialize`. Both kinds may use one process.

- `initialize` with another revision is answered with 2025-11-25. A request that names another revision in `_meta` gets the error -32022 with the supported one
- Served: `initialize`, `ping` (handshake revisions), `server/discover` (2026-07-28), `tools/list` (one page, no `listChanged`), `tools/call`, and the notification `notifications/cancelled`, which ends the call and its RPC; the call is not answered. A call with a `progressToken` in `_meta` gets `notifications/progress` while `run_test` runs, at most one per second. Other notifications are ignored. Any other method, `subscriptions/listen` included, gets -32601

**Tools**. Each is named after its RPC (§9.5). A name that is not in this list gets -32602.

| Tool | Arguments (* required) | Result |
|------|------|------|
| `get_status` | | `GetStatusResponse` |
| `get_capabilities` | | `GetCapabilitiesResponse` |
| `list_sessions` | `limit` (5, at most 100), `page_token` | `ListSessionsResponse` |
| `get_session` | `name`* | `GetSessionResponse` |
| `get_session_stats` | `name`*, `last` (5, at most 100), `since`, `page_size` (at most 100), `page_token` | `GetSessionStatsResponse` |
| `watch_results` | `sessions` (all), `max_events` (5, at most 100), `max_seconds` (30, at most 300) | `events` (`TestEvent`), `dropped_events`, `ended_by`, `error` |
| `resolve_test` | The fields of `TestSpec`, `target`* | `ResolveTestResponse` |
| `get_reflector_status` | | `GetReflectorStatusResponse` |
| `list_reflector_sessions` | `kind`, `limit` (50, at most 1000), `page_token` | `ListReflectorSessionsResponse` |
| `run_test` (only with `--allow-tests`) | The fields of `TestSpec`, `target`* | `run_id`, `summary` (`RunSummary`), or `comparison` (`ComparisonSummary`) for a test with `compare`, `error` (`RunError`, if the test failed after it had results) |

- **Arguments** are the request in the JSON form of Protocol Buffers. The input schema of a tool describes each of them and refuses others. A value above its maximum is an error, not cut
- **Results** have the shapes of [docs/ops/output.md](ops/output.md), as `structuredContent` and as the first text block. Further text blocks are notes for the model: that there are more entries, with the page token that leads to them, that there are older summaries, or that events were dropped. The characters that can act on a terminal are escaped as in the output of the other commands (§10.1), in the structured content, in the text blocks and in the texts of errors, as a client may show them in one
- `get_session_stats` returns at most 100 summaries: `last` bounds the answer, and a page has at most 100 whatever its token says. `page_size` and `page_token` split what `last` selects; without them the answer is one message
- `watch_results` ends after `max_events` events or `max_seconds` seconds (`ended_by`), with an empty list if nothing came. If the stream breaks after the first event, the result has the events up to then, `ended_by: error` and the reason. It has no per-packet events. While it runs it counts towards `max_watchers`
- `run_test` answers when the test is over. It first asks for `GetStatus` and `ResolveTest`, and refuses a test that can take more than 5 minutes (`count × interval + timeout`, with the bound of §9.2 for an exponential schedule, and `end_delay` in Full), and any test if gotwampd does not report the delegated level: an older one would not bound it. A test that `ResolveTest` refuses is asked for all the same, so that `RunTest` refuses it and leaves an audit record. Beyond the length of the test, the call waits for three times `--rpc-timeout` and, in Full, for `control_timeout` for each answer of the server, as `ping` does (§10.1), so a silent server is reported as such. A test does not outlive its call: canceling the call, or the end of the process, stops it, so there is no tool to stop one. A test that ended early has its aborted summary and a note; one without a summary is an error with the stage, the reason and the message. Per-packet events are not returned. The `warnings` of `ResolveTest` (§9.5) are a member of the result, left out when there are none. A test with `compare` is refused if the resolved test does not have it, as that of an older gotwampd: one stream would be measured
- **Annotations**: `run_test` has `readOnlyHint: false`, `destructiveHint: false`, `idempotentHint: false` and `openWorldHint: true`; the other tools have `readOnlyHint: true` and `openWorldHint: false`
- **Errors**: wrong arguments, a gotwampd that cannot be reached or that refuses, and an RPC that an older gotwampd does not know are results with `isError` and the reason, so that the model sees them. The server goes on. Each call has its own connection to gotwampd, so a gotwampd that comes back, and a renewed client certificate, need no restart. `--rpc-timeout` applies to each RPC other than `WatchResults` and `RunTest`
- **Access**: the read-only tools can reach the RPCs that a client in `read_only_names` may call, and no others; `run_test` can reach `RunTest` as well. Every call also asks gotwampd for no more than the read-only level, or the delegated level with `--allow-tests` (§9.5), so the bounds and the audit records hold over the UDS too, where the connection itself has full access
- **Bounds that the agent sees**: `get_status` and `get_capabilities` have those of the client and of all clients together in `access.delegation`, and what is left of each. The descriptions tell the agent that a refusal with a key that ends in `_per_client` is about its own share, that one with `max_concurrent` or `budget_packets` is about all clients, and that it says when there is room
- **Robustness**: a line that is not JSON gets -32700; one that is no request (a batch, an id that is neither a string nor an integer) or is longer than 1 MiB gets -32600. The server goes on with the next line, also when the client has closed its stderr. At most 8 calls are in progress; one more gets an error result, and a line in the log like any other call that fails. A call with the id of one in progress gets -32600

**Exit codes**: 0 at the end of stdin; calls in progress have 2 s to finish and are then canceled. 1 when stdin or stdout fails. 2 for wrong arguments and unusable TLS files. 130 interrupted.

---

## 11. Interoperability Requirements and Compatibility Knobs

Requirements derived from the research notes (research/oss-implementations.md, research/vendor-*.md). The default is RFC-compliant; deviations are made through explicit configuration.

### 11.1 Characteristics of Interoperability Targets (Summary)

| Peer | Role | What gotwamp needs to be aware of | Source |
|------|------|--------------------------|------|
| perfSONAR twampd / twping | Full Server+Reflector / Client+Sender. **No TWAMP Light support** | twping requests a Receiver Port equal to its own Sender Port, default padding 27, real time in Start Time, Timeout ≈ RTT upper bound + 2s, addresses 0 with `-Z`. twampd returns an alternate port if the requested port is outside the `testports` range. Reflected packet length = max(received length, 41). Only the Sender address is verified. Authentication modes A/E/O (+Mixed) | oss §1 |
| Cisco IOS-XE / IOS-XR / NX-OS | **Reflector only** (no RFC 5357 Control-Client). Light on some XE platforms and XR, plus the TWAMP Light sender of PM (Performance Measurement) | Unauth only. Test port as requested (XR is documented to fail above 57343). XE uses the negotiated value for reflected DSCP, BE for Light. Older NX-OS returns Error Estimate Multiplier=0. XE RSP3 uses Hop Limit 64 on IPv6 reflected packets. timer inactivity / timeout default 900s. XE Light requires an exact match on remote-ip/port | vendor-cisco |
| Juniper Junos (testable with vJunos-router) | Full Client+Server, Light Client+Server (21.1R1+). Evolved is Unauth only | The Server requires `client-list` (ACL). The Client uses Sender Port = Receiver Port, TTL default 64, padding 60–1400 (pseudo-random), and with test-count 0 keeps using the same control connection, repeating Request/Start/Stop. TCP keepalive 120/5/6. Known ACX bug where Start-Ack is delayed by 10 seconds. Full on Junos OS is IPv4 only | vendor-juniper |
| Nokia SR Linux (free container) | **Full Server+Reflector** (default network-instance only, offers Unauth + mode bits 16/32/64), STAMP reflector (23.7+), STAMP sender (24.7+, OAM-PM IP). No Control-Client | Full: accepts only Receiver Port 862 or 49152–65535. Refuses/drops non-zero MBZ/SID, excessive Timeout, non-local Receiver Address, and arrivals before Start Time (`enforce-test-session-start-time`). `client-connection` prefix required. Padding is assumed to be 27 or more. The STAMP reflector uses ports 862 / 64364–64373 and identifies STAMP TLVs by `100xxxxx` at offset 44. Whether the features are enabled in the container version is unconfirmed; without a license there is a 1000pps cap | vendor-others §1 |
| Nokia SR OS (vSIM requires a license) | Full Server+Reflector, Light reflector (ports 862 / 64364–64373 only, prefix required, inactivity 10–100s default 100s, stateful), OAM-PM Light sender (source ports 64374–64383) | DSCP is reply-in-kind (copies the received value). Replies in the format matching the Z bit. IPv6 UDP checksum 0 is dropped by default | vendor-others §3 |
| Arista EOS / cEOS-lab | Only link-delay for IS-IS FlexAlgo (TWAMP Light, R3-series hardware only, IPv4 only). No general-purpose TWAMP server/reflector | **Cannot be used as a test target with cEOS-lab** | vendor-others §2 |
| Huawei NE/CX (no free image) | Full Server+Reflector, Light sender/responder (session defined by 4-tuple, period 10/100/1000/30000ms, default padding 128, timeout 5s) | `client acl`, `tcp port` default 862. The Light responder requires a match down to the sender's IP and port | vendor-others §4 |
| SONiC (VS image; whether a twamp container is included is unconfirmed) | Light sender/reflector (HLD 2023-06). Ports 862/863/1025–65535, interval 10/100/1000ms, timeout 1–10s, NTP/PTP format | Session defined by 4-tuple | vendor-others §5 |
| VyOS (rolling is free) | Full server (862) via perfSONAR twampd | Same behavior as perfSONAR | vendor-others §5 |
| asmie/stamp-suite 1.1.0 (open source, Rust) | STAMP sender and reflector, unauthenticated and authenticated, with the TLVs of RFC 8972 | The reflector is stateless unless started with `--stateful-reflector`, pads requests below 44 octets to the base packet, copies the SSID, processes the TLVs that gotwamp asks with (its Direct Measurement counts the replies before the present one), answers in NTP whatever the format of the request, and sends with TTL 255 and DSCP 0. The sender accepts a zero SSID in the reply with a warning. In its authenticated mode (`-A A --hmac-key`, 16 octets or more) both directions work with the authenticated mode of §6.7, and a gotwampd without it answers with packets that it discards. It answers an HMAC TLV, and puts the Extra Padding TLV in front of it; without a key it returns the TLVs beside one with the I flag | [ops/interop.md](ops/interop.md), oss-implementations |
| cerfcast/teaparty, commit `7fb2bde` (open source, Rust, no releases) | STAMP sender and reflector, unauthenticated and authenticated, with TLVs | The reflector is stateful by default and counts from 1, sends its replies with TTL 64 (gotwamp reports about 191 hops too many in reverse), answers in NTP, and drops requests below 44 octets, those with non-zero MBZ octets and those with a TLV of Length 0 (`padding` 4). It processes the TLVs that gotwamp asks with except Direct Measurement, and reports only the source address in the Location TLV. The sender sends one packet and computes no RTT. It requires zeros at offsets 41–43 of the reply, so it needs `light.stamp: true` when it sends an SSID. In the authenticated mode (`--authenticated KEY`, the characters of the argument as the key) both directions work with that of §6.7. Its reflector has the key of a session only when it was told of the session before, over a REST API; for the others the key is one zero octet (`00` in the keys file), and an HMAC TLV comes back with the HMAC of the request, which does not verify. Its sender adds an HMAC TLV only on request, so gotwampd in the authenticated mode returns other TLVs with the I flag | [ops/interop.md](ops/interop.md), oss-implementations |
| getCUJO/twamp-light 1.4.4 (open source, C++) | TWAMP Light client and server. No TWAMP-Control | The server copies the Sender Sequence Number (stateless), cuts every reply to the length of the request even below 41 octets (use a padding of 27 or more), puts the TOS octet it received at offset 41 (present from padding 28; with `dscp_ecn_monitoring` use a padding of 30 or more, as gotwamp requires the 44 octets of RFC 7750), zeroes the reply padding, sends replies with its own `-T` DSCP, always sends Error Estimate 0x8001, ignores payloads above 1472 octets, and defaults to port 443. The client sends at least 42 octets, and in its `raw` / `clockcorrected` formats pairs replies by the Reflector Sequence Number, so it needs `light.sequence: copy_sender` when it reuses a source port within `flow_timeout`. The peer does not claim RFC 7750: the octet at offset 41 is not evidence of interoperability with that RFC | [ops/interop.md](ops/interop.md), oss-implementations |
| nokia/twampy 1.3.2 (open source, Python) | TWAMP Light responder and sender, TWAMP-Control client (`controller`, `controlclient`). Unauth only, no TWAMP-Control server. Its README names STAMP, but the code has neither its packet formats nor its TLVs | The responder's reply ends after the Sender Error Estimate, at 38 octets, and gotwamp discards it as `malformed`: **start it with `--padding 3` or more**. That is the padding of its replies, whatever the length of the request, so octet 40 is a zero and not a Sender TTL (`fwd_hops` is meaningless). It numbers its replies itself, from 0 again at a Sender Sequence Number of 0 or after 30s, puts one time in both timestamps, and sends TTL 64, S=0 and its own `--tos` (default 0x88). The sender uses source port 20000 by default and expects Reflector Sequence Numbers from 0, so a second run within `flow_timeout` needs `light.sequence: copy_sender` to report the loss of each direction. The control client connects to port 862 only, requests zero addresses with Type-P 0, does not read the Port of Accept-Session (`honor_requested_port` must be on and the port free), ends with a Stop-Sessions for 0 sessions, and as `controller` over IPv6 writes IPVN 4, which gotwampd refuses | [ops/interop.md](ops/interop.md), oss-implementations §3.1 |
| emirica/twamp-protocol, commit `d682c7d` (open source, C, no releases) | TWAMP Full client and server, unauthenticated only, with Reflect Octets, Symmetrical Size (RFC 6038) and DSCP and ECN Monitoring (RFC 7750) | Port 862 only, on both sides. The server returns no padding, so `padding_to_reflect` counts every reply in `reflected_mismatch`, and its replies are never longer than the request beyond 41 octets: with `dscp_ecn_monitoring` use a padding of 30 or more, or of 2 or more with Symmetrical Size. It offers Individual Session Control when told to, but has none of its commands | [ops/interop.md](ops/interop.md), oss-implementations §9 |

### 11.2 Compatibility Knob List

| ID | Setting | Default | Purpose | Origin | Verified against |
|----|------|------|------|------|------|
| CMP-01 | `zero_addresses` | false | Set the Sender/Receiver Address in Request-TW-Session to 0 to traverse NAT | twping `-Z`, twamp-gui #15/#16 | perfSONAR twampd (`perfsonar/I-01`) |
| CMP-02 | `start_time` | zero | Whether Start Time is 0 (immediate) or the real time. Default 0 to avoid drops caused by a lagging Server clock on Servers that enforce Start Time (SR Linux, etc.). gotwampd's reflector does not enforce Start Time by default, so if the peer is gotwampd neither value causes drops (CMP-26) | SR Linux `enforce-test-session-start-time`, twping | perfSONAR twampd with zero (`perfsonar/I-01`). The real time: from documentation |
| CMP-03 | `receiver_port` | 0 (= same as Sender Port) | Explicit Receiver Port to request. Requesting 862 is also possible | twping, Junos, RFC 8545 | perfSONAR twampd with the default (`perfsonar/I-01`). emirica server, 862 (`emirica/I-15`) |
| CMP-04 | `accept_alternate_port` | true | Adopt the alternate port returned by the Server | RFC 5357 §3.5, perfSONAR | perfSONAR twampd, true and false (`perfsonar/I-01`, `perfsonar/I-04`) |
| CMP-05 | `tolerate_zero_multiplier` | true | Do not drop packets with Error Estimate Multiplier=0 | NX-OS CSCwa79808 | From documentation |
| CMP-06 | `ttl` | 255 | Sender's IP TTL. For comparison with the Junos default of 64 and for path constraints | Junos `ttl` | getCUJO/twamp-light server, which read 255 and 64 (`twamplight/I-16`). stamp-suite and teaparty reflectors, the same (`stamp/I-13`) |
| CMP-07 | `padding_fill` | auto | Random for Full and inside the Extra Padding TLV of STAMP, 0 for TWAMP Light. Avoids collision with the Nokia reflector's STAMP detection (`100xxxxx` at offset 44), and an all-zero option that the RFC makes a MUST | RFC 5357 §4.2.1, RFC 8762, Nokia OAM guide, Junos `data-fill-with-zeros` | getCUJO/twamp-light server answers zero and random padding (`twamplight/I-16`). teaparty as a STAMP reflector does not answer random padding of a Light packet, nor 100 zeros; stamp-suite answers both (`TestLightToReflector`). The detection at offset 44 by Nokia: from documentation |
| CMP-08 | reflector `light.dscp_policy` | copy | Choose the DSCP of Light reflected packets between copying the received value and a fixed value | RFC 7750, Cisco XE uses fixed BE. Verified with getCUJO/twamp-light (copy and fixed, IPv4) | getCUJO/twamp-light client, copy and fixed (`twamplight/I-16`) |
| CMP-09 | reflector `control.verify_sender` | address | Strength of source verification (none in PAT environments) | perfSONAR #99/#100 | perfSONAR twping with address (`perfsonar/I-02`). nokia/twampy controller with address and none (`twampy/I-14`). address_port: from documentation |
| CMP-10 | reflector `light.sequence` | per_flow | Choose the Light Sequence Number between an own counter and copying the Sender's | RFC 5357 App. I, RFC 8762 stateful/stateless. Verified with getCUJO/twamp-light, whose client needs `copy_sender` when it reuses a source port | getCUJO/twamp-light client (`twamplight/I-16`) and nokia/twampy sender (`twampy/I-14`), per_flow and copy_sender. stamp-suite and teaparty senders, both values (`stamp/I-12`) |
| CMP-11 | `control_timeout` | 15s | Tolerate a slow Start-Ack (the 10-second ACX delay) | Junos PR1556829 | From documentation |
| CMP-12 | (fixed behavior) | — | Accept a reflected packet whose length differs from the sent length as long as it is at least 41 octets | Differences in truncation among vendors. getCUJO/twamp-light answers paddings below 27 with replies under 41 octets, which are discarded | perfSONAR twampd: replies longer than the 14 octets sent (`perfsonar/I-01`, padding 0). getCUJO/twamp-light server: 14 and 40 octets discarded (`twamplight/I-16`). nokia/twampy responder: 38 and 40 octets discarded, 41 and more used, shorter and longer than the request (`twampy/I-14`) |
| CMP-13 | (fixed behavior) | — | Ignore unknown Modes bits and look only at the security mode (bits 0–3) and the feature bits we support (bits 4–6, 8 and 9). As the Server, also ignore feature bits that were not offered (§5.4) | RFC 4656 §3.1, tcaine #24 | From documentation |
| CMP-14 | `sender_port` | 0 | Fix the source port (when the peer defines the test session by 4-tuple) | Cisco XE Light, Huawei, SONiC | getCUJO/twamp-light server (`twamplight/I-16`). A peer that defines the session by 4-tuple: from documentation |
| CMP-15 | (fixed behavior) / reflector `light.stamp` | false | The Light reflector does not refuse based on received length and also reflects 44-octet STAMP packets. With `light.stamp: true` it replies in STAMP format (copying the SSID, MBZ at 41–43, TLVs) (§6.7) | RFC 8762 §4.6, RFC 8972 | stamp-suite sender, true and false. teaparty sender, true, and false without an SSID: with one it refuses the reply, whose octets 41–43 then hold part of the SSID (`stamp/I-12`). A TLV sent without the U flag comes back without it. The Nokia sender: from documentation |
| CMP-16 | `control_dscp` | 0 | DSCP of the control connection | RFC 5357 §3.1, perfSONAR #100 | From documentation |
| CMP-17 | reflector `control.honor_requested_port` | true | Use the requested port if it is free even when outside the range, except those below 1024 other than 862 (§5.8) (perfSONAR only within the range) | perfSONAR | nokia/twampy controller, which works with true only (`twampy/I-14`). `perfsonar/I-02` does not check which port was used |
| CMP-18 | `end_delay` | 0s | Wait between the last packet and Stop-Sessions (twping uses 1s) | twping `-E` | From documentation |
| CMP-19 | (fixed behavior) | — | For IPv4 addresses in Request-TW-Session, always set the remaining 12 octets to 0 (a case where Junos MX refused) | GEANT report (UNVERIFIED) | perfSONAR twampd accepts it (`perfsonar/I-01`). A peer that refuses other values: from documentation |
| CMP-20 | (fixed behavior) | — | The Server accepts a new Request-TW-Session on the same connection after Stop-Sessions | Junos client behavior | From documentation |
| CMP-21 | `sender_port_range` | 49152-57343 | Range of the default source port and the requested Receiver Port. SR Linux / Junos Evolved accept only 862 or 49152–65535, and IOS-XR is documented to fail above 57343 | SR Linux YANG, Junos Evolved, Cisco XR | From documentation. No peer that restricts the port has run |
| CMP-22 | reflector `light.listeners` | 862 | Receives the Nokia sender's default destination 862. Arbitrary ports, such as 64364–64373 for SR OS reflector compatibility, can be added | Nokia SR OS / SR Linux | getCUJO/twamp-light client, with 862 and another port (`twamplight/I-16` and by hand). The Nokia sender: from documentation |
| CMP-23 | (fixed behavior) | — | The Light sender does not change its source port during a run (one socket per session) | Huawei / SONiC 4-tuple sessions | getCUJO/twamp-light server, which printed one source port for the run (by hand). A peer that defines the session by 4-tuple: from documentation |
| CMP-24 | reflector `light.timestamp_format` | match_sender | The Light reflector replies in the timestamp format matching the Z bit of the received packet (reply-in-kind). `ntp` / `ptpv2` fix the format (§6.6). Full negotiates it (§5.4). The sender's format is `timestamp_format`, default `ntp` | Nokia SR OS, SONiC (PTP format) | stamp-suite sender with match_sender, in NTP and PTPv2, and with `ntp` and `ptpv2` against a sender of the other format (`stamp/I-12`). The sender's `timestamp_format: ptpv2`: stamp-suite and teaparty reflectors, which answer in NTP, and stamp-suite answering in PTPv2 (`stamp/I-13`). Nokia, SONiC: from documentation |
| CMP-25 | (fixed behavior) | — | Always compute the IPv6 UDP checksum (Nokia drops 0 by default). Go UDP sockets always compute it | Nokia `allow-ipv6-udp-checksum-zero` | From documentation |
| CMP-26 | reflector `control.enforce_start_time` | false | Whether the Full reflector drops packets arriving before the Start Time of Request-TW-Session as `not_started`. The default false reflects everything after Start-Sessions, preventing loss of the first packets due to the sender's clock running ahead (twping runs a few ms ahead due to an NTP offset being adjusted) (§6.4). true matches the SR Linux default behavior. | Interoperability testing with perfSONAR twping (2026-10), SR Linux `enforce-test-session-start-time` | perfSONAR twping with false (`perfsonar/I-02`). true: from documentation |
| CMP-27 | (fixed behavior) | — | In STAMP mode the Light reflector tells sessions of one address and port apart by the SSID, when the MBZ octets behind it are zero (§6.7) | RFC 8972 §3 | stamp-suite sender, two SSIDs from one port (`TestSessionsBySSID`). teaparty sender with one SSID (`stamp/I-12`) |
| CMP-28 | `stamp_tlvs`, `stamp_reply_dscp`, `stamp_hmac_tlv` / reflector `light.stamp`, `light.stamp_location` | (none), (empty), false / false, true | The TLVs of RFC 8972 that the sender asks with and the reflector answers. A peer that does not know one returns it with the U flag, and the measurement goes on (§6.7) | RFC 8972 §4 | stamp-suite and teaparty, both directions (`stamp/I-12`, `stamp/I-13`): stamp-suite all of them, teaparty all but Direct Measurement, which it has as neither sender nor reflector and returns as not understood. `stamp_location: false`: gotwamp's own tests only. SR Linux: unverified |

### 11.3 Unverified Items to Confirm by Testing

- Each Cisco OS: Start Time=0 vs. real time, response to Modes=2/4, multiple sessions on the same connection, acceptance of Sender Address=0
- Junos: how connections from outside client-list are refused, DSCP/TTL of reflected packets, Modes value in the Server Greeting
- RFC 5938: no usable open-source peer was found as of 2026-12-27 (research/oss-implementations.md §9), so it has no run with another implementation. RFC 6038 and RFC 7750 have run with emirica/twamp-protocol in unauthenticated mode (below); no open-source peer was found that has either of them with a security mode (research/oss-implementations.md §9.5), so their authenticated and encrypted formats, and the return of the octets to be reflected, are not verified. STAMP has run with stamp-suite and teaparty (below). None of these has run with a network operating system or a device. perfSONAR, getCUJO/twamp-light and nokia/twampy do not support any of them; the TOS octet the second puts at offset 41 is not RFC 7750. Confirm with SR Linux (mode bits 16/32/64 and STAMP reflector, and which TLVs it answers)
- Hardware timestamping: confirmation on a physical NIC (the development environment is virtio)
- General: consistency of IPVN and Receiver Address when listening on IPv4-mapped IPv6, with a client other than gotwamp's own. gotwamp's client and server agree (`TestIPv4MappedControlConnection`)
- SR Linux: whether the `twamp` / `stamp` / `oam-pm-ip` feature flags are enabled in the container version on `ixr-x1b` (`info from state system features`): 26.7.2 has no `/oam` on `ixr-d3l` and `ixr-d2l`, and `ixr-x1b` did not start on 2026-12-26 (evidence record `srlinux-start`). Also the threshold for the Full server's `timeout-too-large`, DSCP/TTL reflection by the STAMP reflector
- SONiC-VS: whether the image includes the twamp container
- vJunos-router: whether the RPM TWAMP client/server works in a virtual environment (no primary source)

Closed:

- perfSONAR, requested ports outside `testports`: twampd accepts the request with a port of its own, which gotwamp uses, or refuses with `accept_alternate_port: false` (evidence records `perfsonar-open-sender` and `perfsonar-alternate-port-refused`)
- perfSONAR, the authenticated, encrypted and mixed modes: both directions, IPv4 and IPv6 (evidence records `perfsonar-*-sender` and `perfsonar-*-reflector`)
- RFC 6038 and RFC 7750 in TWAMP Full, unauthenticated: negotiation, the packet formats, the least paddings and S-DSCP-ECN, both directions with emirica/twamp-protocol, IPv4 (evidence records `emirica-server` and `emirica-client`). RFC 6038 also over IPv6, as the client (`emirica-server-ipv6`)
- STAMP base packet, SSID, the TLVs and the integrity protection of §6.7 with independent software: both directions with stamp-suite and teaparty, IPv4 (evidence records `stampsuite-*` and `teaparty-*`)

The evidence records are in `docs/conformance/evidence.yaml`; [ops/interop.md](ops/interop.md#compatibility) has the table made of them.

### 11.4 Peer Profiles

A peer profile holds what §11.1 and §11.2 say of one kind of peer, for the tests that gotwamp sends to it: the settings it needs, what it does not take, and what backs either (ADR 0021). Profiles are YAML files in `internal/profile/data`, embedded in both binaries. A profile describes one peer in one mode.

| Name | Peer, mode | Sets | Refuses anything but | Backed by |
|------|------|------|------|------|
| `perfsonar` | perfSONAR twampd, Full | `accept_alternate_port: true` | `require_extensions`: none | Evidence, 5.2.6 |
| `twamp-light` | getCUJO/twamp-light server, Light | `reflector_sequence: copy_sender` | `padding` 27–1458; `stamp: false` | Evidence, 1.4.4 |
| `srlinux` | Nokia SR Linux TWAMP server, Full | `start_time: zero` | `security: unauthenticated`; Receiver Port 862 or 49152–65535; `padding` ≥ 27; `require_extensions`: `individual_session_control`, `reflect_octets`, `symmetrical_size` | Documentation |
| `srlinux-stamp` | Nokia SR Linux STAMP session-reflector, Light | `stamp: true`, `reflector_sequence: stateful` | Receiver Port 862 or 64364–64373 | Documentation |
| `junos` | Juniper Junos OS server, Full | `control_timeout: 15s` | — | Documentation |
| `junos-light` | Juniper Junos OS and Junos OS Evolved light server, Light | `reflector_sequence: copy_sender` | Receiver Port 862–65535 | Documentation |
| `junos-evolved` | Juniper Junos OS Evolved managed server, Full | — | `security: unauthenticated`; `control_port` and Receiver Port 862 or 49152–65535 | Documentation |
| `cisco-ios-xe` | Cisco IOS XE responder (ASR 900, ASR 920), Full | — | `security: unauthenticated` | Documentation |
| `cisco-ios-xe-light` | Cisco IOS XE twamp-light responder, Light | — | `sender_port` 1–65535 (a fixed one) | Documentation |
| `cisco-ios-xr` | Cisco IOS XR responder (NCS 540, NCS 560), Full | — | `control_port` and Receiver Port up to 57343 | Documentation |
| `cisco-nx-os` | Cisco NX-OS responder (Nexus 9000), Full | `tolerate_zero_multiplier: true` | — | Documentation |

**Application.** A profile applies on request only: `ping --profile` (§10.3), the key `profile` of a session or of `sender.defaults` (§9.2), or `TestSpec.profile` (§9.5). gotwamp never chooses one from what a peer answers.

- **Precedence** of each parameter: the value of the test itself (flag, session key or field of the request), then the profile, then `sender.defaults`, then the built-in default (Appendix A)
- **Mode**: a test that sets no mode takes that of the profile, which comes before `sender.defaults.mode`. This includes `gotwamp ping` and `session add` without `--light` and `--full`: with a Light profile in `sender.defaults`, a plain `gotwamp ping TARGET` is a Light test. The other mode is refused (`--full` with a Light profile, `--light` with a Full one)
- **Constraints** hold for the resolved parameters, whether the test sets them or inherits them from `sender.defaults`. A violation is an error before anything is sent: exit code 2 in the CLI, a problem in `config validate`, InvalidArgument in the API. gotwamp never replaces the value
- **Receiver Port** means the port the test may ask for: `receiver_port`; if it is 0, 862 in Light, and in Full `sender_port` or, if that is 0 too, all of `sender_port_range`
- **Security**: a profile sets neither `security`, `key_id` nor `require_extensions`. A security mode that the peer does not have is refused, never lowered. TWAMP Light ignores the security mode and the required extensions that it inherits (§9.2); where the mode comes from the profile and not from the test itself, they are an error instead

**Origin.** `ping --dry-run` names `profile NAME` as the source of a value, `ResolveTest` reports `PARAMETER_ORIGIN_PROFILE`, and `config resolve` adds a comment. `gotwamp profile list` and `profile show` work without a gotwampd; they show the profiles of the CLI's binary, while a test through gotwampd takes those of gotwampd's.

**Reflector.** The settings of gotwampd's reflector belong to a listener, which serves every sender, so that a profile cannot apply them. `profile show` prints them as advice.

**Evidence.** A profile lists the records of `docs/conformance/evidence.yaml` about its peer. Each counts for the release and the direction it was made with, and for no other. A profile without a passed record comes from documentation, and says so. `version` is raised with every change of the settings or constraints. Tests check each profile against the configuration schema, the CMP rows and sections it cites, the table above and the evidence records.

---

## 12. Non-Functional Requirements in Detail

### 12.1 Performance Targets

| Item | Target | Measurement method |
|------|------|----------|
| Sender scale | 100 sessions × 10pps (1,000pps total) at less than 50% of one CPU core | `make soak SOAK_SESSIONS=100` |
| Reflector throughput | Light 10,000pps (padding 27) with zero misses on one core | `make load`: a paced generator in its own process over loopback (docs/ops/performance.md). `make load LOAD_RUN=TestLoadFull` measures TWAMP Full the same way, in each security mode (no separate target) |
| Send interval accuracy | Deviation p99 < 1ms (interval ≥ 10ms, no load) | `make soak` with `-soak.interval-stats`: differences of consecutive T1 (docs/ops/performance.md) |
| Added error | Median RTT error < 50µs with kernel timestamps | Comparison against a known delay with veth + netem |
| Memory | RSS < 80MiB + sessions × `result_history` × 3KiB once the result histories are full: a history entry takes about 1.5KiB of heap, and the heap may reach twice its live size before a collection. With the defaults (`result_history` 1440), 100 resident sessions stay below 500MiB; with `result_history: 360`, below 190MiB | `make soak` with `-soak.history` (the bound is its default `-soak.max-rss`; docs/ops/performance.md) |
| Startup time | Within 5 seconds with 1,000 configured sessions | `TestStartupThousandSessions` (`cmd/gotwampd`, part of `make test`): the real binary, from process start to `GetStatus` and all pages of a `ListSessions` of 1,000 (docs/ops/performance.md) |

### 12.2 Reliability

- In a 24-hour soak, memory, goroutines and fds do not grow continuously
- The Reflector does not panic on malformed packets, mass connections or malformed control messages (fuzz + load)
- A run failure is contained within its session and does not propagate to other sessions or the daemon (recover and log per goroutine)

### 12.3 Security

- External input (control messages, test packets, configuration, gRPC requests) is validated for length and range
- Reflector's exposed surface: ACL, limits, rate limits (per source in Light, per session in Full; both off by default), a cap on the flows of one source in Light (`max_flows_per_source`, off by default), reply length ≤ received length (except below 41; below 44 in STAMP mode, below 112 for A / E. §6.4, §6.6)
- Control connections: a peer that does not complete the set-up loses its connection after `setup_timeout`, and `max_connections_per_source` keeps one address from taking every slot, as `max_sessions_per_source` does for the session slots (§5.10). After an unauthenticated set-up a connection may still idle for SERVWAIT; the per-source limit and the ACL cover that
- Reflection loops and third parties: with the default `sender_address: any`, a client the ACL allows can make two Full reflectors loop, or point one at a third party. `sender_address: peer`, authenticated or encrypted modes only (not mixed), and an ACL limited to trusted clients each prevent it (§6.4.1)
- An unknown KeyID costs the same key derivation as a wrong passphrase and gets the same Accept, so neither the reply nor its timing tells which identities exist
- API clients: over TCP, `read_only_names` limits a client to the RPCs that change nothing (§9.5), and `delegated_names` to these and to ad hoc tests within `daemon.delegation`. The destinations are checked on the address the test really uses. By default only port 862 of them can be reached, by a TCP connection and by UDP (`control_ports`, `light_ports`), and besides it the UDP ports that a TWAMP server there names for its sessions: such a server is trusted for its own address. With other ports in the lists, a client can probe them with the address of gotwampd. A client cannot keep the others from measuring if `max_concurrent_per_client` and `budget_packets_per_client` are set. The name of a target that is refused has been looked up. What one client can make the daemon hold is bounded by `daemon.limits`: ad hoc tests (`max_concurrent_tests`), watches (`max_watchers`) and monitoring sessions (`max_sessions`), and by fixed limits: reflection streams, the RPCs of one connection, and the text of a status and of the audit record of a refused test, which quote the request (§9.5). Session lists are paged by number and size, so that no set of sessions makes them exceed the gRPC message limit; the one exception is a single session of more than 3 MiB, which is a page of its own. The summaries of a session are paged in the same way, and refused in one message above 4 MiB, so that a request for a long time makes gotwampd build no more than that
- Clients of the metrics server: one that stops sending or reading loses its connection after the time limits of §9.6
- AI agents: `gotwamp mcp` cannot make gotwampd send a packet or change anything (§10.8). With `--allow-tests` it can have it send test packets, within bounds that gotwampd enforces and that are off until `daemon.delegation.destinations` is set. An agent that can run other commands as a user with access to the UDS is not held by this: `gotwamp ping` has full access there. Give it a certificate in `delegated_names`, on an account without access to the socket. What it returns contains text of others, such as session labels and the error messages of peers, and a model may take such text for instructions. The server tells the model not to; what the agent can do with other tools is up to its operator
- Secrets are read from regular files of at most 1MiB that only their owner can access, checked on the open descriptor (§9.2; `--keys-file` of the CLI may be a pipe). The free text of the configuration, and of the sessions and tests of API clients, has no control characters, bidirectional controls or line separators, which would reach terminals and logs (§9.2)
- Dependency vulnerabilities are detected with govulncheck. The cryptography for Auth/Encrypted is limited to the standard library (`crypto/aes`, `crypto/hmac`, `crypto/sha1`, `crypto/pbkdf2`) (M7)
- TWAMP Light is unauthenticated only (RFC 5357 Appendix I does not define key distribution)

### 12.4 Operability

- Every configuration item has a default, and gotwampd runs with a minimal configuration (`reflector.enabled: true`)
- Health can be checked with `gotwamp status` and `/healthz`. `/healthz` returns 200 if it can connect to the API socket
- The reason for a run failure is always recorded in logs and metrics (NFR-06)

---

## 13. Design Reservations for Future Extensions

| Extension | Reservation |
|------|----------|
| Authenticated / Encrypted / Mixed (M7) | **Implemented (M7-1, §5.2–§5.4, §6.2–§6.4)**. wire / control / reflector / sender, key store (`internal/control/keystore`, perfSONAR pfs format), gotwampd's `security` / `key_id` / `keys_file` / `reflector.control.modes`, the CLI's `--security` / `--key-id` (ADR 0011). The cryptographic layer is separated from the "plaintext bytes ⇄ message" layer, and is an identity transform for Unauth |
| RFC 6038 Reflect Octets / Symmetrical Size | **Implemented (M7-2, §5.3–§5.5, §6.2, §6.4)**. `wire.PaddingLayout` (`SenderHeaderSize`, `Validate`). The Symmetrical Size MBZ (27, 64 for A / E) is not included in Padding Length; the sender's header is longer by that amount. The reflector does not move padding (the original reservation "include the MBZ in the padding" was wrong and was corrected in M7-2) |
| RFC 7750 DSCP/ECN monitoring | **Implemented** (`dscp_ecn_monitoring`, §5.4, §6.2–§6.4). S-DSCP-ECN at offset 41, or 81 for A / E. Light takes it from the configuration, Full negotiates Modes bit 8 (`wire.PaddingLayout.DSCPECN`, `server.SessionSpec.DSCPECNMonitoring`) |
| RFC 8186 PTPv2 timestamps | **Implemented** (`timestamp_format`, `clock.tai_offset`, §8.7). `internal/twamp/ptptime` alongside `ntptime`, `wire.TimeFormat` for the choice between them, Modes bit 9 in Full (`server.SessionSpec.PTPv2Timestamps`), reply-in-kind in Light and STAMP (CMP-24) |
| RFC 5938 Individual Session Control | **Implemented (M7-2, §5.3, §5.6, §5.7)**. Start-N / Stop-N (`wire.SessionControl`), per-SID start/stop on the server, `StartN` / `StopN` on the client. A run of gotwampd's sender has one session; several runs can share a connection (§5.6.1) |
| STAMP (RFC 8762/8972) | **Implemented (§6.7, ADR 0012, ADR 0024, ADR 0025)**. STAMP mode of the Light reflector and STAMP sending by the Light sender, sessions by SSID, the TLVs of RFC 8972 except Access Report, the authenticated mode and the HMAC TLV (`internal/twamp/wire/stamp.go`, `stampauth.go`, `stamptlv.go`, `tlvrequest.go`, `tlvreflect.go`). The hook on the Light reply path (`reflector.Deps.Hook`) is kept |
| Hardware timestamping | **Implemented (M7-4, §8.1, §8.4, ADR 0014)**. `tstamp`'s `ModeHardware`, `Options.Interface`, `RxMeta.Hardware` / `HardwareRejected`, `HardwareReporter`. Settings `timestamping: hardware` / `hardware_interface` / `clock.hardware_error`, proto `TIMESTAMPING_MODE_HARDWARE`. Correcting the difference between the PHC and CLOCK_REALTIME (PTP_SYS_OFFSET) is future work |
| Control connection reuse / multiple sessions | The Control-Client is kept as a state machine that can send multiple Request-TW-Session messages in the IDLE state (§5.6). If ISC (RFC 5938) is negotiated, sessions can also be added while ACTIVE (the client package supports this). **Implemented for monitoring sessions** with the same `control_group` (§5.6.1, ADR 0027; `client.Shared`). Without it, gotwampd's sender has one connection and one session per run (continuous uses a single connection for the whole run). **Implemented for the rows of a comparison** without ISC (§5.6.2, ADR 0031; `client.Joint`) |
| Remote management (gRPC over TCP + mTLS), OTLP | gRPC over TCP + mTLS is **implemented (M7-5, ADR 0010, §9.5, §9.10)**. OTLP export is **implemented (ADR 0018, §9.11)**. Further exports can be added via the `ResultSink` interface |
| Result persistence | **Implemented with SQLite (M7-7, §9.4, ADR 0013)**. Memory and SQLite are behind the same `store.Store` interface, and `sqlite.Store` has `store.Memory` in front of it. `since` in `GetSessionStats` reaches back as far as `retention`, with queries of the DB by time (`Store.Page`). Persistence of per-packet records and automatic VACUUM are out of scope |

---

## 14. Appendices

### Appendix A. Default Values

| Category | Item | Default |
|------|------|------|
| Common | Control port | 862/tcp |
| Common | Light reflection port | 862/udp |
| Common | sender.enabled / reflector.enabled | false / true |
| Sender | profile | (empty = none) |
| Sender | mode | full (with a profile: that of the profile) |
| Sender | count / interval / timeout | 100 / 100ms / 2s |
| Sender | interval_distribution | fixed |
| Sender | padding / padding_fill | 27 (A / E: see below) / auto (Full: random, Light: zero) |
| Sender | dscp / ttl | 0 / 255 |
| Sender | dont_fragment | false |
| Sender | sender_port_range | 49152-57343 |
| Sender | interface | (empty = not bound) |
| Sender | receiver_port (Full) | Same as Sender Port |
| Sender | sender_port | 0 (= one of sender_port_range) |
| Sender | zero_addresses / accept_alternate_port / tolerate_zero_multiplier / control_dscp | false / true / true / 0 |
| Sender | start_time | zero |
| Sender | control_timeout / end_delay | 15s / 0s |
| Sender | max_pbkdf2_count | 32768 |
| Sender | control_group (sessions only) | (empty = a control connection of its own) |
| Sender | Close of a shared control connection without a run | 600s (fixed, §5.6.1) |
| Sender | End of a continuous run on a shared control connection without a reply | The whole windows in 600s, at least one (fixed, §5.6.1) |
| Sender | tx_timestamp_wait | 1ms |
| Sender | reflector_sequence / dscp_ecn_monitoring | stateful / false |
| Sender | security / key_id / keys_file | unauthenticated / (empty) / (empty) |
| Sender | read_buffer | 0 (= 1MiB) |
| Sender | extensions / require_extensions / octets_to_reflect / padding_to_reflect | (none) / (none) / 0 / 0 |
| Sender | stamp / ssid / timestamp_format | false / 0 / ntp |
| Sender | stamp_tlvs / stamp_reply_dscp | (none) / (empty = `dscp`) |
| Sender | stamp_authenticated / stamp_hmac_tlv / stamp_zero_ssid | false / false / continue |
| Sender | thresholds / min_samples / accuracy_budget | (none) / 1 / 0 (no limit) |
| Sender | padding (A / E) | 64 when not specified (symmetric at 112 octets, §5.9, ADR 0015). Mixed: 27 |
| Reflector | setup_timeout / servwait / refwait / partial_message_timeout | 30s / 900s / 900s / 60s |
| Reflector | max_connections / max_connections_per_source / max_sessions_per_connection / max_sessions / max_sessions_per_source | 64 / 0 (no limit) / 16 / 1024 / 0 (no limit) |
| Reflector | ipv6_source_prefix | 64 (128 = each address) |
| Reflector | control.rate_limit_pps / light.rate_limit_pps | 0 (no limit) / 0 (no limit) |
| Reflector | test_port_range / control.honor_requested_port | 20000-29999 / true |
| Reflector | control.acl / light.acl | (empty = every source) / (empty = every source) |
| Reflector | control.interface / light.listeners[].interface | (empty = not bound) / (empty = not bound) |
| Reflector | verify_sender / sender_address | address / any |
| Reflector | light.sequence / flow_timeout / max_flows / max_flows_per_source | per_flow / 900s / 65536 / 0 (no limit) |
| Reflector | light.dscp_policy / light.dscp_fixed / light.dscp_ecn_monitoring | copy / 0 / false |
| Reflector | ttl | 255 |
| Reflector | max_packet_size / max_padding | 9000 / 9000 (Full returns Accept 3 when header length (14 / 48 for A and E) + padding > max_packet_size) |
| Reflector | dont_fragment | false |
| Reflector | read_buffer | 0 (= 1MiB) |
| Reflector | DSCP of the control connection | 0 (fixed. `control.dscp` is reserved) |
| Reflector | Greeting Count (pbkdf2_count) | 2048 |
| Reflector | Offered security modes (control.modes) / control.keys_file | empty = unauthenticated only if there is no keys_file, all four if there is one / (empty) |
| Reflector | Offered extensions (control.extensions) | individual_session_control, reflect_octets, symmetrical_size, dscp_ecn_monitoring, ptpv2_timestamp |
| Reflector | control.enforce_start_time | false (everything after Start-Sessions is reflected) |
| Reflector | light.stamp / light.stamp_location / light.timestamp_format | false / true / match_sender |
| Reflector | light.stamp_authenticated / light.stamp_keys_file | false / (empty) |
| Reflector | Client-IV reuse detection | Most recent 4096 |
| daemon | timestamping / clock.userspace_error / clock.kernel_error / clock.hardware_error | auto / 50µs (0 = 50µs) / 5µs (0 = 5µs) / 1µs (0 = clock.kernel_error) |
| daemon | clock.tai_offset / error added while it is unknown | auto (the kernel's) / 64s (constant) |
| daemon | hardware_interface | (empty. For the Light sender, the interface on the route to the destination) |
| daemon | UDS / metrics listen | /run/gotwamp/gotwampd.sock / 127.0.0.1:9862 |
| daemon | api.socket_mode / api.socket_group | 0660 / gotwamp |
| daemon | log.level / log.format | info / json |
| daemon | clock.sync / clock.max_error | auto / 0s |
| daemon | realtime.lock_os_thread | false |
| daemon | api.tcp.listen | (empty = disabled) |
| daemon | api.tcp.allowed_names / delegated_names / read_only_names | (empty = every certificate the CA signed has full access) |
| daemon | API over TCP: TLS handshake deadline / concurrency | 10s / 64 |
| daemon | API: from the connection (over TCP the end of the TLS handshake) to the HTTP/2 preface | 10s (constant) |
| daemon | result_history / max_samples_per_run | 1440 / 100,000 |
| daemon | max_concurrent_tests / max_watchers / max_sessions | 16 / 32 / 10,000 |
| daemon | delegation.destinations | (empty = nothing is delegated) |
| daemon | delegation: control_ports / light_ports / sender_ports | 862 / 862 / 1024-65535 |
| daemon | delegation: max_rate_pps / max_packets / max_duration / max_padding / max_concurrent | 50 / 1000 / 60s / 1400 / 2 |
| daemon | delegation: budget_packets / budget_period / time for the lookup of a target | 10,000 / 1h / 10s (constant) |
| daemon | delegation: max_concurrent_per_client / budget_packets_per_client / clients not in `delegated_names` counted apart | 0 / 0 (= the limits of all clients) / 1024 (constant) |
| daemon | export.jsonl: enabled / path / records / rotate.max_size / rotate.max_files / rotate.daily | false / /var/lib/gotwamp/results.jsonl / run_summary, window_summary, run_error (empty = these) / 100MiB (0 = 100MiB) / 10 (0 = none kept) / false |
| daemon | export.otlp: enabled / protocol / url_path / compression / tls.insecure / temporality | false / grpc / /v1/metrics / gzip / false / cumulative |
| daemon | export.otlp: timeout / queue_size / batch_size / flush_interval | 10s / 2048 / 64 / 5s |
| daemon | OTLP retry backoff / give-up time / request size limit / shutdown flush | 1s–30s / 5 min / 3 MiB / 2s (constants) |
| daemon | store.backend | memory |
| daemon | store.sqlite: path / retention / max_size / on_corrupt | /var/lib/gotwamp/results.db / 720h (30 days, 0 = unlimited) / 0 (no warning) / reset |
| daemon | SQLite writer: queue / records per transaction / retention deletion interval | 4096 records / 256 records / 1h (and at startup) |
| daemon | JSONL reopen wait / shutdown deadline | 1s / remainder of the shutdown budget (4.5s) but its last 0.5s, which are for the result store |
| daemon | Tolerance between NIC time and software time with timestamping: hardware | ±1ms |
| daemon | ListReflectorSessions: entries per response, default and maximum | 10,000 (constant) |
| daemon | GetSessionStats: summaries per page (maximum) / answer without pages (maximum) | 1,000 / 4 MiB (constants) |
| daemon | Metrics server timeouts: request header / request / answer / idle connection | 5s / 10s / 5m / 2m (constants) |
| daemon | ListSessions: sessions per response, default and maximum / size at which a page ends early | 400 / 3 MiB (constants) |
| CLI | RPC timeout | 30s |
| CLI | `reflector sessions --limit` | 1000 |
| CLI | `mcp`: message length / calls in progress / time to finish after the end of stdin | 1 MiB / 8 / 2s (constants) |
| CLI | `mcp` tools: sessions, summaries, events per call / reflector sessions per call / `watch_results` time | 5 (at most 100) / 50 (at most 1000) / 30s (at most 300s) |
| CLI | `mcp`: `--allow-tests` / longest test of `run_test` | false / 5 min (constant) |
| CLI, daemon | Comparison: rows / time from the last row that is ready to `t0` | 2–8 / 10 ms (constants) |
| CLI | `ping --direct`: timestamping / TAI offset / keys file / other test parameters | auto / auto / (empty) / the Sender rows above |

### Appendix B. Packet Size Quick Reference (Unauthenticated / Mixed)

| padding | Sender UDP payload | Reflector UDP payload | Notes |
|---------|----------------------|--------------------------|------|
| 0 | 14 | 41 | Reflected side is 27 octets larger |
| 27 | 41 | 41 | Default. Symmetric |
| 100 | 114 | 114 | Reflected side has 73 octets of padding |
| 1458 | 1472 | 1472 | Upper limit without fragmentation at IPv4 MTU 1500 |
| 1438 | 1452 | 1452 | Upper limit without fragmentation at IPv6 MTU 1500 |

Authenticated / Encrypted:

| padding | Sender UDP payload | Reflector UDP payload | Notes |
|---------|----------------------|--------------------------|------|
| 0 | 48 | 112 | Minimum. Reflected side is 64 octets larger (amplification factor 2.3) |
| 27 | 75 | 112 | Reflected side is 37 octets larger |
| 64 | 112 | 112 | Default. Symmetric |
| 1424 | 1472 | 1472 | Upper limit without fragmentation at IPv4 MTU 1500 |

RFC 6038 Symmetrical Size and STAMP (padding denoted P):

| Format | Sender UDP payload | Reflector UDP payload | Notes |
|------|----------------------|--------------------------|------|
| Symmetrical Size (Unauth / Mixed) | 41 + P | 41 + P | The 27-octet MBZ is not included in Padding Length. Padding is not moved |
| Symmetrical Size (A / E) | 112 + P | 112 + P | MBZ 64 |
| DSCP and ECN Monitoring (Unauth / Mixed / Light) | 14 + P | max(14 + P, 44) | Symmetric from P = 30; the default 27 gives 41 / 44. A / E: as without it |
| DSCP and ECN Monitoring with Reflect Octets of L (Unauth / Mixed) | 14 + P (P ≥ 27 + L) | max(14 + P, 44 + L) | Symmetric from P = 30 + L; up to 3 octets longer below that (a test packet shorter than negotiated: up to 30, the difference of the headers) |
| DSCP and ECN Monitoring with Symmetrical Size (Unauth / Mixed) | 42 + P | max(42 + P, 44) | MBZ 28 (RFC 7750 Figure 4) |
| STAMP (Light, `stamp`) | 44 + T + P (P is 0 or at least 4, Extra Padding TLV) | 44 + T + P | T: the octets of `stamp_tlvs`, 60 + 8 + 8 + 16 + 20 = 112 for all. 20 more with an HMAC TLV. A reflector in STAMP mode uses max(received length, 44) |
| STAMP, authenticated mode (Light, `stamp_authenticated`) | 112 + T + P, 20 more with TLVs of `stamp_tlvs` (HMAC TLV) | The same | The default P = 27 gives 139. Requests below 112 octets are dropped |

### Appendix C. References

- RFC 5357, 4656, 5618, 5938, 6038, 7717, 7750, 8186, 8545, 8762, 8972 (protocols)
- RFC 2681, 3393, 3550, 4737, 5481, 6673, 7679, 7680 (metrics)
- docs/research/rfc-twamp-protocol.md (RFC review, Errata, UNVERIFIED list)
- docs/research/oss-implementations.md (survey of perfSONAR and other OSS implementations)
- docs/research/vendor-cisco.md, vendor-juniper.md, vendor-others.md (survey of vendor implementations)
- Linux: `socket(7)` SO_TIMESTAMPING (Documentation/networking/timestamping.rst), `adjtimex(2)`, `ip(7)` IP_RECVTTL / IP_TOS, `ipv6(7)` IPV6_RECVHOPLIMIT / IPV6_TCLASS
