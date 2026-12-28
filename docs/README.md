# gotwamp documentation

This directory holds the design and operations documents of gotwamp. Start with the
[project README](../README.md) for installation and a quick tour; come here for the details.

## Index

### Specification and plan

- [SPEC.md](SPEC.md): the implementation specification. How gotwamp behaves on the wire (TWAMP-Control,
  TWAMP-Test, STAMP), how it measures, and the daemon, API, CLI and defaults (Appendix A). The reference
  for any behaviour question; it follows the RFCs and records where it deliberately deviates.
- [PLAN.md](PLAN.md): the implementation plan. Goals, design decisions from the initial interview,
  repository layout, the value phase (P1–P5) with its status, test strategy, the interoperability test plan
  and quality criteria.
- [PLAN-history.md](PLAN-history.md): the finished milestones M0–M7 and the phase after them (N1–N7), with their tasks,
  DoD and results.

### Research notes ([research/](research/))

Background surveys written before the implementation (2026-10-03); the specification cites them by section.

- [rfc-twamp-protocol.md](research/rfc-twamp-protocol.md): the TWAMP protocol family (RFC 5357, 4656 and
  extensions, STAMP) message by message, with errata and the ambiguities the specification had to decide.
- [oss-implementations.md](research/oss-implementations.md): open-source TWAMP / STAMP implementations
  (perfSONAR and others), their designs, and the pitfalls and bugs seen in them.
- [vendor-cisco.md](research/vendor-cisco.md): TWAMP and TWAMP Light on Cisco IOS-XE, IOS-XR and NX-OS.
- [vendor-juniper.md](research/vendor-juniper.md): TWAMP and TWAMP Light on Junos OS, Junos OS Evolved and
  cRPD, and the free lab images.
- [vendor-others.md](research/vendor-others.md): Nokia SR Linux and SR OS, Arista EOS, Huawei, SONiC, VyOS,
  OpenWrt and containerlab.

### Architecture Decision Records ([adr/](adr/))

One file per decision: the context, the decision, the options considered and the consequences.
New records start from [0000-template.md](adr/0000-template.md).

| ADR | Decision |
|-----|----------|
| [0001](adr/0001-grpc-over-uds.md) | The daemon and the CLI talk gRPC over a Unix domain socket |
| [0002](adr/0002-timestamping-strategy.md) | Prefer kernel software timestamps (SO_TIMESTAMPING), fall back to user space |
| [0003](adr/0003-light-reflector-per-flow-sequence.md) | The TWAMP Light reflector numbers its replies per flow |
| [0004](adr/0004-declscope.md) | declscope is a required lint |
| [0005](adr/0005-grpc-api-field-presence.md) | Unset API fields take the daemon defaults; scalars where 0 matters are `optional` |
| [0006](adr/0006-stoptest.md) | A StopTest RPC stops an ad hoc measurement midway |
| [0007](adr/0007-full-continuous-control-connection.md) | A continuous TWAMP Full session keeps one control connection |
| [0008](adr/0008-reload-scope.md) | What a configuration reload applies |
| [0009](adr/0009-adhoc-not-exported.md) | Ad hoc measurement results are not stored or exported |
| [0010](adr/0010-remote-management.md) | The gRPC API is also served over TCP with mTLS |
| [0011](adr/0011-auth-layer-and-keystore.md) | Authenticated modes as a separate crypto layer; keys in pfs-format files |
| [0012](adr/0012-stamp-compatibility-scope.md) | STAMP as base-packet compatibility of TWAMP Light (superseded in part by 0024) |
| [0013](adr/0013-sqlite-result-store.md) | Results persist in SQLite behind an in-memory front |
| [0014](adr/0014-hardware-timestamping-phc.md) | Hardware timestamping only when asked for; the PHC must follow CLOCK_REALTIME |
| [0015](adr/0015-auth-default-padding.md) | 64 octets of default padding in the authenticated and encrypted modes |
| [0016](adr/0016-drop-and-discard-reasons.md) | HMAC mismatches are their own drop reason; the sender counts discarded replies by reason |
| [0017](adr/0017-release-and-image-publication.md) | Releases are published from a tag; the container image is on ghcr.io |
| [0018](adr/0018-otlp-export.md) | Run and window summaries are exported as OTLP metrics, with the protocol's own Go package |
| [0019](adr/0019-direct-mode.md) | `gotwamp ping --direct` measures without gotwampd, on the daemon's own run code |
| [0020](adr/0020-mcp-server.md) | `gotwamp mcp` serves read-only tools to AI agents, on a protocol layer of our own |
| [0021](adr/0021-peer-profiles.md) | Peer profiles are embedded data, applied to the sender on request, and never lower what is asked for |
| [0022](adr/0022-json-output-stability.md) | The JSON output is additive between releases of v0.x; renames and removals are announced a minor version ahead |
| [0023](adr/0023-thresholds.md) | Thresholds have exit statuses of their own; one that cannot be evaluated is neither a pass nor a breach |
| [0024](adr/0024-stamp-tlvs-and-ssid-sessions.md) | STAMP: TLVs of RFC 8972 and sessions by SSID; authentication stays out |
| [0025](adr/0025-stamp-authentication.md) | STAMP has an authenticated mode and an HMAC TLV of its own; the reflector finds the key by the SSID |
| [0026](adr/0026-delegated-measurements.md) | Delegated measurements: bounded ad hoc tests for clients such as AI agents, and `gotwamp mcp --allow-tests` |
| [0027](adr/0027-shared-control-connections.md) | Monitoring sessions that share a control connection (`control_group`, RFC 5938) |
| [0028](adr/0028-comparisons.md) | Comparisons: DSCP values or packet sizes in one ad hoc test with shared traffic, and thresholds against a baseline |
| [0029](adr/0029-dont-fragment.md) | Test packets that are not fragmented (DF): `PROBE` instead of `DO`, and a packet that the host refuses for its size is lost, not an error |
| [0030](adr/0030-delegation-per-client-and-ports.md) | Delegated measurements: limits per client beside the totals, and lists of the ports that a test may use |
| [0031](adr/0031-comparison-on-one-control-connection.md) | A comparison in Full on one control connection: one Start-Sessions and one Stop-Sessions of RFC 5357 for all rows, and separate connections where the server refuses |

### Operations ([ops/](ops/))

- [config.md](ops/config.md): the configuration reference: every key of `gotwampd.yaml`, its default and
  validation, keys files and certificates.
- [output.md](ops/output.md): the JSON output of every command, errors and exit statuses, for scripts and AI
  agents.
- [mcp.md](ops/mcp.md): connecting an AI agent to gotwampd with `gotwamp mcp`: client configuration, the tools, and
  what the agent can and cannot do.
- [metrics.md](ops/metrics.md): the Prometheus metrics and example alerts; an example Grafana dashboard is
  [grafana-dashboard.json](ops/grafana-dashboard.json).
- [troubleshooting.md](ops/troubleshooting.md): exposing a reflector safely, privileges, timestamping and
  clocks, and how to isolate common failures.
- [performance.md](ops/performance.md): how the send-interval accuracy, the reflector load and the 24-hour soak are measured, and
  the results.
- [interop.md](ops/interop.md): interoperability tests (perfSONAR automated; SR Linux and vJunos-router in
  containerlab) and the known differences between implementations.
- [accuracy.md](ops/accuracy.md): how accurate the measured RTT is, how that is measured (veth + netem), and the
  results against the 50 µs guideline.
- [staging.md](ops/staging.md): a docker compose test bench with a sender, three reflectors and impaired links.
- [release.md](ops/release.md): cutting a release from a tag, what the workflow produces, and how to verify it.

## Glossary

The definitions are in [SPEC §3](SPEC.md) (terms, T1–T4, RTT and delay metrics). This list fixes the
spelling the documents use and separates terms that are easy to confuse.

| Term (preferred spelling) | Meaning | Not used / notes |
|---------------------------|---------|------------------|
| **TWAMP Full**, Full | TWAMP with TWAMP-Control (RFC 5357 §3–§4); `mode: full` | not "Full TWAMP", "TWAMP-Full" |
| **TWAMP Light**, Light | TWAMP-Test only, configured on both ends (RFC 5357 Appendix I); `mode: light` | not "TWAMP-Light" (kept only inside quotations of vendor documents) |
| **STAMP** | RFC 8762 / RFC 8972; gotwamp implements it as a mode of TWAMP Light (`stamp`) | |
| **sender** | The gotwampd role that measures: Control-Client and Session-Sender in Full, Session-Sender in Light; the `sender` section of the configuration | Capitalized at the start of a sentence or when naming the protocol endpoint; same meaning |
| **reflector** | The gotwampd role that answers: Server and Session-Reflector in Full, a Session-Reflector on configured ports in Light; the `reflector` section | gotwamp does not use "responder"; it appears only as the product term of other implementations (Cisco IP SLA responder, Huawei responder, twampy `responder`) |
| **Control-Client**, Client | The RFC 5357 endpoint that opens TWAMP-Control and requests sessions. In SPEC §5, "Client" is short for Control-Client and pairs with "Server" | Not the gRPC client: the CLI and other API users are "API clients" |
| **Server** | The RFC 5357 endpoint that accepts TWAMP-Control (part of the reflector role) | |
| **Session-Sender**, **Session-Reflector** | The RFC 5357 endpoints of TWAMP-Test | always hyphenated |
| **test session** | One TWAMP test stream, identified by its SID in Full (one Request-TW-Session) | |
| **monitoring session** | A named measurement defined in the configuration or through the API, run on a schedule | "session" alone where the context is clear |
| **ad hoc measurement** | A one-off measurement started by `gotwamp ping` (RunTest); not stored or exported | not "ad-hoc", "adhoc" (except in identifiers) |
| **run** | One execution of a measurement: in Full one control connection, in Light `count` packets. Periodic sessions start one run per `frequency`; an ad hoc measurement is one run | |
| **window** | The span (`window`) that cuts a continuous run into statistics; it ends in a window summary | |
| **run summary**, **window summary**, **run error** | The results of a run or window; JSON Lines types `run_summary`, `window_summary`, `run_error` | |
| **flow** | What the TWAMP Light reflector keeps state for: (source address, source port, destination address, destination port), with the interface that its listener is bound to and the SSID of a STAMP packet | |
| **timestamping mode** | How receive (and the sender's transmit) times are taken: `auto`, `kernel`, `hardware`, `userspace` (`daemon.timestamping`, metric `gotwamp_timestamping_mode`, proto `TimestampingMode`). Write the values in code font | not "timestamping method" or "timestamp source" |
| **hardware timestamping** | The `hardware` timestamping mode: timestamps from the NIC's PTP hardware clock | "timestamp" is one word |
| **method error** | The part of the Error Estimate that a timestamping mode adds (`userspace_error`, `kernel_error`, `hardware_error`) | |
| **security mode** | `unauthenticated`, `authenticated`, `encrypted`, `mixed` (A / E / M for the last three) | "authenticated modes" means A, E and M together |
| **extension** | A TWAMP feature negotiated in the Modes field: Individual Session Control (ISC, RFC 5938), Reflect Octets and Symmetrical Size (RFC 6038), DSCP and ECN Monitoring (RFC 7750), PTPv2 timestamps (RFC 8186) | |
| **compatibility knob** | A setting that absorbs a difference between implementations, numbered `CMP-xx` (SPEC §11.2) | |
