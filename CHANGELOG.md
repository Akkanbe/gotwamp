# Changelog

This file records the notable changes of the project. Its format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and versioning follows [Semantic Versioning](https://semver.org/spec/v2.0.0.html).
Breaking changes are allowed during v0.x; when one happens, it is stated here. From v0.9.0 on, a rename or removal in
the JSON output is announced under "Deprecated" at least one minor version earlier ([ADR 0022](docs/adr/0022-json-output-stability.md)).

## [Unreleased]

### Fixed

- STAMP: a Location or Timestamp Information TLV with the M flag on one of its sub-TLVs only is malformed, for the sender and for the reflector, and what follows it is not processed (RFC 8972 §4.2.1). The sender read the other sub-TLVs and the TLVs behind it, and the reflector answered as if the flag were not there.

## [0.9.0] - 2026-12-30

The first release: a TWAMP (RFC 5357) and STAMP (RFC 8762) sender and reflector for Linux, as the daemon `gotwampd` and
the CLI `gotwamp`.

[Verify the download](docs/ops/release.md#verifying-a-release), unpack the tar.gz for your CPU and run
`./gotwamp selftest`. For a live comparison of three traffic classes, run `./deploy/demo.sh` with Bash and jq.
Both use loopback and need no root privileges.
The [quick start](README.md#quick-start) shows how to measure between hosts and check loss and latency in CI.

### Added

- **TWAMP Full** (Control-Client / Session-Sender and Server / Session-Reflector) and **TWAMP Light**, over IPv4 and IPv6. Unauthenticated, authenticated, encrypted and mixed modes with the keys files of perfSONAR (RFC 4656, 5357, 5618).
- **Extensions**: Individual Session Control (RFC 5938), Reflect Octets and Symmetrical Size (RFC 6038), DSCP and ECN Monitoring (RFC 7750), PTPv2 timestamps (RFC 8186).
- **STAMP** on the Light side: base packet, SSID, TLVs of RFC 8972, the authenticated mode and the HMAC TLV.
- **Measurements**: RTT, one-way delays, jitter, loss in each direction, duplicates, reordering, hop counts, and whether each of them can be used (`quality`). Kernel timestamps by default.
- **`gotwamp ping`** measures without a daemon (`--direct`) or through gotwampd, with thresholds (`--fail-on`), comparisons of DSCP values and packet sizes (`--compare`), profiles for the devices of vendors (`--profile`) and output in the formats of twping. `gotwamp selftest` and `gotwamp doctor` check a host and a target.
- **`gotwampd`** runs monitoring sessions and the reflectors, keeps results in SQLite, and exports them to Prometheus, JSON Lines and OTLP. It is managed with a gRPC API over a Unix socket or TCP with mutual TLS.
- **`gotwamp mcp`** gives MCP clients the state and results of a gotwampd, and measurements within limits that gotwampd sets.
- Static binaries for amd64 and arm64, deb and rpm packages with a systemd unit, and a container image, with signatures ([how to verify them](docs/ops/release.md#verifying-a-release)).

### Known limits

- Hardware timestamping (`timestamping: hardware`) has not been verified on a NIC with a PTP hardware clock.
- The profiles for routers of vendors come from their documents, not from measurements with the devices. [docs/ops/interop.md](docs/ops/interop.md) lists the implementations that gotwamp was tested with.
- A daemon has run for 30 minutes under load in tests, not yet for days.
- By default the reflector answers every client on port 862 without a rate limit. Read [Reflector exposure](docs/ops/troubleshooting.md#1-reflector-exposure) before it is reachable from the Internet.

## Development before 0.9.0

What changed on `main` before the first release, for those who built gotwamp from source.

### Added

- **Protocol**: the Unauthenticated mode of TWAMP (RFC 5357). TWAMP-Control Control-Client / Server, Session-Sender / Session-Reflector (Full), and the TWAMP Light sender / reflector (per-flow Reflector Sequence Number, ACL, rate limiting, DSCP reflection; ADR 0003). IPv4 / IPv6
- **Measurement**: RTT, one-way delays (valid only when both ends are synchronized), IPDV / PDV / RFC 3550 jitter, loss (round-trip and estimated per direction), duplication, reordering, hop counts. Kernel transmit and receive timestamps (SO_TIMESTAMPING, T1' included) with a fallback to user space (ADR 0002), and the Error Estimate from adjtimex
- **gotwampd**:
  - Configuration file (YAML: defaults, inheritance from `sender.defaults`, validation of every problem at once, with paths)
  - Reflector role (TWAMP-Control server + Full reflector, Light reflector)
  - Monitoring sessions (periodic / continuous; a continuous Full session keeps one control connection, ADR 0007)
  - Result store, Prometheus (`/metrics`, `/healthz`), JSON Lines (size / daily rotation, with the SID of Full runs)
  - Changes applied by SIGHUP / `ReloadConfig` (ADR 0008), graceful shutdown
- **gRPC API** `gotwamp.v1` over a Unix domain socket (ADR 0001, 0005): `DaemonService`, `SenderService` (`RunTest`, `StopTest` (ADR 0006), CRUD / Start / Stop of monitoring sessions, `GetSessionStats`, `WatchResults`), `ReflectorService`
- **gotwamp CLI**:
  - `ping` (Full by default, Light with `--light`; Ctrl-C stops the measurement and prints the summary)
  - `session list|show|add|update|remove|start|stop`, `stats`, `watch`, `status`, `reflector status|sessions`, `config validate|reload`, `version`
  - `--output table|json|jsonl`. Exit statuses as in SPEC §10.4
  - Results of ad hoc measurements are not exported (ADR 0009)
- **Distribution**: systemd unit, distroless container image (`make docker`), tar.gz / deb / rpm by goreleaser
- **Tests**:
  - Golden tests from the RFC figures, fuzzing of the decoders
  - Loopback integration tests, netns + netem component tests (`make test-component`)
  - Soak test (`make soak`)
  - Interoperability tests with perfSONAR (`make interop`; both directions, the released binaries included)
- **Development infrastructure**: Makefile, golangci-lint / declscope (ADR 0004) / buf, GitHub Actions (build / test / component / soak / lint / proto / vulncheck, nightly interop)
- **Remote management** (ADR 0010):
  - `daemon.api.tcp` also serves the gRPC API over TCP. Mutual TLS 1.3 is required, and `allowed_names` narrows the allowed names (CN / SAN). Refused connections are logged. The UDS stays the default
  - The CLI gains `--server host:port`, `--tls-ca` / `--tls-cert` / `--tls-key` / `--tls-server-name` (environment variables `GOTWAMP_SERVER` / `GOTWAMP_TLS_*`)
  - gotwampd does not start when a private key or a keys file is accessible beyond mode 0600
- **Security modes** (Authenticated / Encrypted of RFC 4656 / 5357, Mixed of RFC 5618; TWAMP Full only):
  - Keys come from `sender.keys_file` and `reflector.control.keys_file` (perfSONAR pfs compatible, read at startup). A session naming a KeyID without a key is refused at startup and on reload
  - Sender: `sender.defaults.security` / `key_id` and per-session settings, `TestSpec.security` / `key_id` in the API, `--security auth|encrypted|mixed` and `--key-id` in ping
  - Reflector: `reflector.control.modes` selects the modes offered (by default all four when a keys file is set). `gotwamp reflector sessions` shows the mode of each session
  - Interoperability with perfSONAR (twampd / twping) checked in both directions (`make interop INTEROP_CLI=1` gains the cases through the CLI)
- **Hardware timestamping**: `daemon.timestamping: hardware`, `daemon.hardware_interface`, `daemon.clock.hardware_error`. A NIC without support falls back to kernel timestamps, with the reason logged. Shown by `gotwamp status` and the metric `gotwamp_timestamping_mode{mode="hardware"}`
- **Daily rotation of JSON Lines**: `export.jsonl.rotate.daily`
- **TWAMP extensions and STAMP compatibility**: Individual Session Control (RFC 5938), Reflect Octets / Symmetrical Size (RFC 6038), STAMP (RFC 8762 / the SSID of RFC 8972)
  - Sender: the test parameters `extensions`, `octets_to_reflect`, `padding_to_reflect` (Full), `stamp`, `ssid` (Light). `--isc`, `--symmetrical`, `--reflect-octets`, `--padding-to-reflect`, `--stamp`, `--ssid` in ping
  - Reflector: `reflector.control.extensions` (all three offered by default), `reflector.light.stamp`
  - Results: `reflected_mismatch` (API, JSON Lines, `gotwamp_sender_reflected_mismatch_total`)
- **Result persistence (SQLite, ADR 0013)**: `store.backend: sqlite` keeps the summaries of runs and windows and the run errors in SQLite (`internal/store/sqlite`, on the pure-Go modernc.org/sqlite; `CGO_ENABLED=0` still holds).
  - Settings: `store.sqlite.path` / `retention` / `max_size` / `on_corrupt`.
  - After a restart, the latest `result_history` entries and time-range queries remain available; `gotwamp stats --since` reads back from the database up to the retention.
  - WAL, schema versioning, deletion by retention, a warning at the size limit, and moving a corrupt database aside.
  - Writes are asynchronous and never hold up a measurement (what falls behind is counted).
  - Result rows are stored without their zero-valued fields, compressed with DEFLATE and a preset dictionary (schema version 2, about 0.6 KB per entry; rows in the JSON of version 1 are still read).
  - `gotwamp status` shows the store, and the metrics `gotwamp_store_results_*_total` are added.
  - The same contract tests (`internal/store/storetest`) run against both memory and SQLite.
- **ADRs**: 0011 (separation of the security layer, and the key store), 0012 (scope of STAMP compatibility), 0013 (persistence in SQLite), 0014 (hardware timestamping and the PHC assumptions)
- **Documentation**: docs/ops gains:
  - How to make a keys file
  - How to make the mTLS certificates
  - The procedure for authenticated interoperability
  - Troubleshooting of the extensions, STAMP and the security modes
  - Rows for STAMP / the security modes in the amplification table
  - Alert examples (`tx_timestamp_invalid`, `reflected_mismatch`)
- **`reflector.control.enforce_start_time`** (default false): the Full reflector drops test packets that arrive before the Start Time of their request, as `not_started` (SPEC CMP-26). A change takes a restart.
- **Drop and discard reasons** (ADR 0016): the reflector drop reason `auth` (`DROP_REASON_AUTH`) counts HMAC mismatches of Authenticated / Encrypted test packets apart from `malformed`.
- **Rejected hardware timestamps** (ADR 0014): `gotwamp_timestamping_hardware_rejected_total`, `GetStatusResponse.hardware_timestamps_rejected`, the timestamping line of `gotwamp status` and a rate-limited Warn log show the NIC receive timestamps rejected because the PHC is not synchronized.
- **OTLP export** (`export.otlp`; ADR 0018, SPEC §9.11):
  - Run and window summaries, failed and skipped runs of the monitoring sessions are sent as OTLP metrics over gRPC or HTTP to an OpenTelemetry Collector, with TLS / mTLS, headers from a file, a bounded queue and retries. A slow or unreachable collector never holds up a measurement; what is dropped is counted
  - Metrics `gotwamp_otlp_results_{sent,dropped,failed}_total` and `gotwamp_otlp_points_rejected_total`
  - Staging: an OpenTelemetry Collector in the `observability` profile, and the scenario `otlp.sh`
- **`gotwamp ping --direct`** (ADR 0019, SPEC §10.5): measures from the CLI's own process, without gotwampd and without privileges, with the same output and exit statuses. `--keys-file` (`GOTWAMP_KEYS_FILE`) and `--timestamping` go with it.
- **Release** (ADR 0017, docs/ops/release.md): pushing a `v*` tag publishes tar.gz, deb, rpm and checksums on GitHub Releases, and the container image `ghcr.io/akkanbe/gotwamp` (linux amd64 / arm64). CI installs the deb and checks the service under systemd (the `package` job).
- **Tests and measurements**:
  - Nightly fuzzing of every fuzz target (`fuzz.yml`, `make fuzz`)
  - RTT accuracy measurement over veth + netem (`make accuracy`, docs/ops/accuracy.md), published by CI
  - `make load`: a load test of the TWAMP Light reflector that accounts for every lost packet (NFR-03). `make load LOAD_RUN=TestLoadFull` loads the TWAMP Full reflector through real control connections, in the mode `LOAD_SECURITY` names (`unauthenticated`, `authenticated`, `encrypted`)
  - The real `gotwampd` binary is tested with 1,000 configured sessions (startup, reload, `gotwamp config validate`, shutdown) and for its exit after SIGTERM with Full runs in progress (NFR-05)
  - Statement coverage of `internal/testrun` by its own tests went from 69% to 98%
  - The soak test measures the send-interval error (`-soak.interval-stats`, `-soak.max-interval-p99`, NFR-02)
  - docs/ops/performance.md: how performance and endurance are measured, with results
- **DSCP and ECN monitoring in TWAMP Full** (RFC 7750): the Control-Client and the server negotiate Modes bit 8, and the reflector returns the DSCP and ECN it received in S-DSCP-ECN. The server offers it by default (`dscp_ecn_monitoring` in `reflector.control.extensions`). A test asks for it with `dscp_ecn_monitoring: true` or `gotwamp ping --dscp-ecn`, and runs without it when the server does not offer it.
- **`reflector.read_buffer` and `sender.read_buffer`**: the receive buffer (SO_RCVBUF) of the test sockets, 4KiB–512MiB; unset is the built-in 1MiB. At startup gotwampd logs when `net.core.rmem_max` caps the buffer: a warning for a written setting, information for the default.
- **Exporters in the status**: `gotwamp status` and `GetStatus` (`GetStatusResponse.otlp`, `GetStatusResponse.jsonl`) show the OTLP exporter (endpoint, protocol, results sent / dropped / failed, rejected points, queue length, latest error and its time) and the JSON Lines exporter (path, records written / dropped, latest error).
- **ADRs**: 0015 (default padding of the authenticated modes), 0016 (drop and discard reasons), 0017 (release and image publication), 0018 (OTLP export), 0019 (direct mode)
- `reflector.control.setup_timeout` (default 30s): closes a control connection whose Set-Up-Response is not complete in time.
- `reflector.control.max_connections_per_source` (default 0, no limit): caps the concurrent control connections of one client address.
- `reflector.control.sender_address` (`any` by default, or `peer`): `peer` refuses, with Accept 3, requests that name a sender other than the peer of the control connection.
- `ListReflectorSessions` answers in pages of at most 10,000 entries (`limit`, `page_token`, `next_page_token`, `full_sessions_total`, `light_flows_total`), oldest first, and `gotwamp reflector sessions` has `--limit N` (default 1000, 0: all).
- `daemon.limits.max_sessions` (default 10,000, 1–100,000) caps the monitoring sessions, configured and API-created together. `CreateSession` beyond it gets `ResourceExhausted`, and a configuration or reload beyond it is refused.
- `ListSessions` answers in pages of at most 400 sessions, by name (`limit`, `page_token`, `next_page_token`, `sessions_total`); a page also ends before it exceeds 3MiB. `gotwamp session list` follows the pages and still shows every session. A gRPC client that does not follow `next_page_token` gets only the first 400.
- `daemon.api.tcp.read_only_names`: client certificates that may only call the RPCs that change nothing and send no test packet; other calls get `PermissionDenied` (ADR 0010).
- A configuration reload re-reads the certificate, key and CA files of `daemon.api.tcp`. Files that cannot be used fail the reload, and the certificates in use stay.
- **Signed releases** (ADR 0017, docs/ops/release.md): `checksums.txt` and the container image are signed with Sigstore cosign, keyless, by the release workflow. `checksums.txt.sigstore.json` is a release asset; docs/ops/release.md has the commands to verify both. Not verified until the first tag is pushed.
- Tests: `TestReflectLoop` shows on loopback, without spoofing, that with `sender_address: any` one packet between two TWAMP Full reflectors that name each other gives more than 1,000 reflections, until a session ends; `TestReflectLoopPeer` shows that `peer` refuses the request with Accept 3 and that the reflector does not answer the other host.

- The configuration check warns when `reflector.control.sender_address: peer` is set with `verify_sender: none`, which gives no protection.
- Tests: the contract shared by the result stores covers the bounds of `Range` (results of one time, empty and reversed ranges, bounds outside the times a backend can store).
- **Negotiated features in results** (SPEC §9.5, §9.7, §10.3):
  - Results tell which TWAMP features a run used: `negotiation` in the run start event and in run and window summaries (gRPC, JSON, JSON Lines) has the modes the server offered, the security mode selected, and the extensions in use and skipped. TWAMP Light lists configured assumptions instead. Results stored by earlier versions have no `negotiation`: not known
  - `gotwamp ping` warns when the server does not offer a requested extension, and the summary has a `features` line. `gotwamp session list` and `gotwamp stats` note the skipped extensions of monitoring sessions
  - `--require-extension` and `require_extensions` make a Full test fail before any test packet when the server lacks an extension
  - Run errors have a stable `reason` code beside stage, message and Accept value
- **Diagnostics** (SPEC §10.6, §10.7):
  - `gotwamp selftest` measures against a reflector in its own process, on loopback, to check that gotwamp works on a host. It needs no gotwampd, configuration or privileges
  - `gotwamp doctor [TARGET]` checks the clock, timestamps, ports, buffers, network and API socket of a host. With a target it shows how far a Full and a Light measurement come, and what to look at next
  - Summaries count the datagrams that arrived but were not measured, by reason (`replies_discarded` in the API and JSON Lines)
- **PTPv2 timestamps** (RFC 8186, SPEC §8.7): `timestamp_format: ptpv2` / `--timestamp-format ptpv2`, negotiated with Modes bit 9 in TWAMP Full and falling back to NTP (`ptpv2_timestamp` in `require_extensions` makes that a failure). The Light and STAMP reflector answers in the sender's format (`reflector.light.timestamp_format`). `daemon.clock.tai_offset` and `--direct --tai-offset` override the kernel's TAI offset; when it is not known, round-trip times stay exact and one-way delays are marked invalid. Results report the timestamp format of each end apart from clock synchronization and timestamp source
- **Binding to a network interface or a VRF** (`SO_BINDTODEVICE`, SPEC §6.1.1): `gotwamp ping -B` / `--interface`, `interface` in `sender.defaults`, sessions and session files, `reflector.control.interface`, `reflector.light.listeners[].interface`, `TestSpec.interface`. One address can have a Light listener per VRF. No privilege is needed since Linux 5.7, `CAP_NET_RAW` before
- **Parity with twping**:
  - The exponential send schedule of RFC 4656 §5: `gotwamp ping -i 0.1e`, the configuration key `interval_distribution` and `TestSpec.interval_distribution`. The generator matches the test vectors of RFC 4656 Appendix B. The default stays a fixed interval, also for a plain `-i 0.1`
  - `gotwamp ping -M` / `--machine` and `-R` / `--raw` print the results in the formats of perfSONAR's `twping -M` and `-R` (written from twping's source; not yet compared with the output of a real twping)
- **Entry points for tools and AI agents**:
  - `gotwamp capabilities`: what this gotwamp and gotwampd support and have enabled, with the commands, output formats, exit statuses and reason codes (RPC `GetCapabilities`, read-only)
  - `gotwamp ping --dry-run`: the parameters of a test with every default resolved and where each comes from, without sending anything, not even a DNS query (RPC `ResolveTest`, read-only)
  - `gotwamp config resolve`: the configuration as gotwampd uses it, as YAML or JSON, with header values redacted
  - `docs/ops/output.md`: the JSON output of every command, checked by a test against real runs
  - `gotwamp config schema` prints a JSON Schema (draft-07) of the configuration file, generated from the configuration types, the defaults and the validation. A copy is in `docs/ops/gotwampd.schema.json`; editors with yaml-language-server complete and check `gotwampd.yaml` with it
  - gRPC server reflection (v1 and v1alpha) on the API, over the Unix domain socket and over TCP + mTLS: tools such as `grpcurl` list and describe the API without the proto files. Clients in `read_only_names` may use it
- **Project files**: CONTRIBUTING.md, SECURITY.md (private vulnerability reporting, supported versions, scope), AGENTS.md (a map from kinds of change to SPEC sections, packages and tests), issue and pull-request templates, and weekly grouped Dependabot updates of the Go modules and the Actions
- **RFC conformance inventory** in `docs/conformance`: the normative requirements of RFC 5357, 5938, 6038 and 7750, and those of RFC 4656 and 5618 that TWAMP uses, for each role with their implementation status, SPEC section, code and tests, and separate evidence records for each peer. `go test ./test/conformance` checks the references and generates the totals; only a passed run against other software counts as independent verification
- **Compatibility table** in `docs/ops/interop.md`, generated from the evidence records: peers, versions, directions, outcomes, and the RFCs without independent evidence. Evidence records for getCUJO/twamp-light 1.4.4 in both directions (TWAMP Light, IPv4), with captured exchanges in `test/interop/fixtures` that a plain `go test` decodes. SPEC §11.2 names, for each compatibility knob, the peers it was verified against
- Tests: interoperability tests with getCUJO/twamp-light 1.4.4, an independent TWAMP Light implementation, in both directions (`make interop-twamplight`, nightly job). The perfSONAR image of `make interop`, of the staging environment and of the containerlab topology is pinned by digest
- Tests: interoperability tests with nokia/twampy 1.3.2 (`make interop-twampy`, and a nightly job): TWAMP Light in both directions, and twampy's TWAMP-Control client with gotwampd. twampy's responder sends replies of 38 octets by default, which gotwamp discards; start it with `--padding 3` or more.
- Tests: interoperability tests for STAMP with stamp-suite 1.1.0 and teaparty, in both directions (`make interop-stamp`, and a nightly job). Shown over IPv4: the base packet, the SSID, the Extra Padding TLV, PTPv2 replies in kind and the loss split with a stateful reflector.
- Tests: interoperability tests with emirica/twamp-protocol (`make interop-emirica`, and a nightly job): TWAMP Full with Reflect Octets, Symmetrical Size (RFC 6038) and DSCP and ECN Monitoring (RFC 7750), in both directions, unauthenticated, over IPv4. The peer's server does not return the padding to be reflected, and needs a padding of 30 or more with `--dscp-ecn`. No usable open-source peer was found for RFC 5938 (docs/research/oss-implementations.md §9); the sessions of a `control_group` are tested against a server written from the RFC, which is not independent verification.
- Tests: `make test-kernels` runs the socket, sender, reflector and `dont_fragment` tests on Ubuntu kernels 5.4 to 7.0 in QEMU, over IPv4 and IPv6 (`test/kernels`). `GOTWAMP_REQUIRE_IPV6=1` makes a test fail that would skip for want of IPv6; CI sets it and lists every skipped test.
- The requirement inventory covers RFC 8186 (PTPv2 timestamps) and RFC 8545 (port 862). Both have evidence from runs with other implementations, and `gotwamp profile show twamp-light` lists the runs over IPv6 and on the default port.
- `gotwamp ping --fail-on 'loss>1%,rtt.p95>20ms'`: conditions the results must not meet. The exit status is 5 when one is breached, and 6 when none is but one could not be evaluated (too few samples, or a metric that cannot be used, such as a one-way delay between clocks that are not synchronized). `--min-samples` and `--accuracy-budget` say which results count. Without `--fail-on` the exit statuses are unchanged (ADR 0023, SPEC §7.7, §10.4).
- `thresholds`, `min_samples` and `accuracy_budget` for monitoring sessions (configuration, `session add` / `update`, API), with the metrics `gotwamp_sender_last_run_thresholds` and `gotwamp_sender_threshold_results_total` (also over OTLP), a log record for each breach, and `thresholds` in the results of `WatchResults` and JSON Lines. `gotwamp ping` does not inherit `sender.defaults.thresholds`.
- `quality` in every run and window summary (API, JSON, JSON Lines): whether each metric can be used and why not, and the accuracy of the one-way delays.
- The conformance inventory covers STAMP: the requirements of RFC 8762 and RFC 8972, with totals of their own, and the runs with stamp-suite and teaparty linked to the requirements they verify (`docs/conformance`).
- STAMP authenticated mode (RFC 8762 §4.4) and HMAC TLV (RFC 8972 §4.8) for the Light sender and reflector (ADR 0025): `stamp_authenticated` and `stamp_hmac_tlv` (`--stamp-authenticated`, `--stamp-hmac-tlv`, with `--key-id`), `reflector.light.stamp_keys_file` with one key per SSID or a `default`, and `reflector.light.stamp_authenticated`. A packet that fails the check is dropped and counted as `auth`. Exchanged with stamp-suite and teaparty in both directions. It is not the authentication of TWAMP.
- `stamp_zero_ssid` (`--stamp-zero-ssid continue|stop`): what the sender does with a reply whose SSID is zero (RFC 8972 §3). `stop` ends the run with `ssid_not_returned`.
- `ecn_received` per packet and `reply_ce` in the STAMP summary: the ECN of the replies (RFC 8972 §4.4).
- A warning for two sessions with the same `ssid`.
- STAMP TLVs (RFC 8972): with `reflector.light.stamp`, gotwampd answers Location, Timestamp Information, Class of Service, Direct Measurement and Follow-Up Telemetry, and returns Access Report, unknown types, and HMAC without a key for the session, as not understood. The sender asks with them through `stamp_tlvs` / `--stamp-tlv` and `stamp_reply_dscp` / `--stamp-reply-dscp`, and reports the answers in the text, JSON and JSON Lines output (ADR 0024, SPEC §6.7).
- `reflector.light.stamp_location: false` answers the Location TLV with zeros.
- `gotwamp reflector sessions` shows the SSID of STAMP sessions, and `gotwamp capabilities` the TLVs of the sender and the reflector.
- `gotwamp ping --full` (also `session add` / `update`): asks for TWAMP Full, as `--light` asks for Light, whatever `sender.defaults` says. It excludes `--light`, and a peer profile for Light refuses it (SPEC §10.3).
- Peer profiles: settings and limits of known TWAMP implementations (perfSONAR, getCUJO/twamp-light, Nokia SR Linux, Juniper Junos, Cisco IOS XE / IOS XR / NX-OS), with their sources. `gotwamp ping --profile NAME`, the key `profile` of a session and of `sender.defaults`, and `TestSpec.profile` apply one on request. Explicit values come first, a value the peer does not take is refused, and a profile never lowers the security mode. `gotwamp profile list` and `gotwamp profile show` print them without a gotwampd. Only `perfsonar` (5.2.6) and `twamp-light` (1.4.4) are backed by test runs; the others come from documentation (ADR 0021).
- `dont_fragment` (`sender.defaults`, sessions, the API, the MCP tools, `gotwamp ping --dont-fragment`, ADR 0029): test packets are sent with the DF bit and never fragmented, over IPv4 and IPv6. `--compare padding=...` then finds the path MTU, whether ICMP errors come back or not. Packets that the host refuses for their size count as lost and are reported (`not_sent_too_large`, `not_sent_mtu`, `gotwamp_sender_packets_not_sent_too_large_total`). `reflector.dont_fragment` does the same for the replies (drop reason `reply_too_large`). Off by default
- **Comparisons** (`gotwamp ping --compare dscp=be,af41,ef` or `--compare padding=0,500,1400`, ADR 0028): one ad hoc test measures 2 to 8 DSCP values or packet sizes at the same time, in turn, with the packets of a single test. It prints a row for each value and works through gotwampd, with `--direct`, and in the MCP tools `resolve_test` and `run_test`. `--fail-on` applies to every row, and a condition such as `rtt.p95>baseline+5ms` compares a row with the first one. Exit statuses 5 and 6 as before. The bounds of `daemon.limits` and `daemon.delegation` hold for the comparison as a whole In TWAMP Full the values share one TWAMP-Control connection (the commands of RFC 5357: one Start-Sessions and one Stop-Sessions for all), so a comparison works with servers that allow one connection per client; if the server does not take all sessions on one connection, each value gets its own and the result says why (`control_connections`, `control_separate`; ADR 0031).
- **Shared control connections** (ADR 0027): monitoring sessions with the same `control_group` run on one TWAMP-Control connection when the reflector offers Individual Session Control (RFC 5938), and on separate ones otherwise. Off by default. `gotwamp session show` and `GetSession` tell with whom a session shares, or why not. `gotwamp session add` and `update` take `--control-group`
- Delegated measurements (ADR 0026): clients in `daemon.api.tcp.delegated_names` may run ad hoc tests within `daemon.delegation` (destinations, rate, packets, duration, padding, tests at once, packet budget), enforced by gotwampd for all of them together, with audit records and `gotwamp_delegated_*` metrics. Off until `destinations` is set. `gotwamp mcp --allow-tests` offers the tool `run_test` within these bounds, over the socket too. `gotwamp status` and `gotwamp capabilities` show the access of the caller.
- Delegated measurements, per client and by port (ADR 0030): `daemon.delegation.max_concurrent_per_client` and `budget_packets_per_client`, so that one client cannot use up what all share. **Delegated tests reach port 862 only, unless the configuration lists other ports**: `control_ports` (TCP, TWAMP Full) and `light_ports` (UDP, Light and STAMP) default to `[862]`, and `sender_ports` to `[1024-65535]`; `[1-65535]` allows every port, with a warning. A whole test packet is bounded (1452 octets, or `max_padding` + 52 if that is more), not its padding alone, so that the STAMP header and TLVs cannot make a delegated test send fragments that the budget does not count. Refusals, `gotwamp status`, `gotwamp mcp`, the audit records and the metrics `gotwamp_delegated_client_*` tell the use of one client from that of all.
- `gotwamp mcp`: a server of the Model Context Protocol over stdio, with which AI agents read the status, monitoring sessions, results and reflector of a gotwampd. Without `--allow-tests` its tools only read: none sends a packet or changes anything. See docs/ops/mcp.md.
- `reflector.control.rate_limit_pps` limits the test packets per second that each TWAMP Full session reflects (RFC 4656 §6.5). Off by default. Excess packets are dropped and counted as `rate_limit` with `kind="full"`.
- `max_pbkdf2_count` (`sender.defaults`, sessions, session files, `TestSpec`, `gotwamp ping --max-pbkdf2-count`) sets the largest Count of a Server Greeting to accept (RFC 5357 §6). The default stays 32768.

- `reflector.control.max_sessions_per_source` (default 0, no limit) caps the TWAMP Full test sessions of one client address over all its control connections, those that still reflect after Stop-Sessions or a lost connection included. A request beyond it gets Accept 5, as for `max_sessions`, and the log names the source (PLAN §11 #42).
- `reflector.light.max_flows_per_source` (default 0, no limit) caps the Light flows with state of one source. New flows beyond it are answered statelessly and counted in `gotwamp_reflector_light_flows_overflow_total`, as beyond `max_flows`.
- `reflector.ipv6_source_prefix` (default 64, 32–128): the length of the prefix by which the limits per source count an IPv6 address. See "Changed".
- `GetSessionStats` answers in pages: `page_size` (at most 1,000 summaries) and `page_token` in the request, `next_page_token` in the response. `gotwamp stats` follows the pages, so that a long `--since` works whatever the number of results, and the tool `get_session_stats` of `gotwamp mcp` takes `page_size` and `page_token` and returns at most 100 summaries (PLAN §11 #45).
- Warnings of the configuration for an empty `export.jsonl.records`, for label names that begin with `__`, and for files of secrets that belong to another user than root, the user of the process or `gotwamp`.
- Fuzz targets for the keys file, the stored results of the SQLite store and the value of `--compare`; tests for the scripts of the workflows (`make test-scripts`).
- Warnings for settings that a test does not use (PLAN §11 #50). `gotwamp config validate`, the log of gotwampd at its start and at a reload, `gotwamp ping`, `gotwamp session add|update` and the `resolve_test` and `run_test` tools of `gotwamp mcp` report them, for what a session or a request sets itself: `key_id` in a TWAMP Full test with `security: unauthenticated`; `control_port`, `control_timeout`, `max_pbkdf2_count`, `control_dscp`, `end_delay`, `zero_addresses`, `start_time` and `accept_alternate_port` in a TWAMP Light test; `count`, `schedule.frequency` and `schedule.jitter` in a continuous session and `schedule.window` in a periodic one; `min_samples` without `thresholds`. Example: `gotwamp: warning: key_id has no effect: a TWAMP Full test with security unauthenticated uses no key`. The test runs all the same, and the standard output and the exit code are unchanged. What a session inherits from `sender.defaults` or a profile gives no warning, so the remedy is to remove the key or to move it there (docs/ops/config.md, "Settings Without Effect").
- API: `warnings` in `ResolveTestResponse`, `CreateSessionResponse` and `UpdateSessionResponse` carries those sentences, and for a session also the label names that begin with `__`. `gotwamp ping --dry-run --json` has the new member.
- docs/ops/metrics.md says what a scrape costs for each 1,000 sessions and how to choose the `scrape_timeout` of Prometheus.
- `THIRD_PARTY_LICENSES`, the licenses and notices of the Go library and of the modules in the binaries, in the archives, the packages and the image. The deb, the rpm and the image also have the license of gotwamp itself, which was missing.
- Packets that the host could not send (no route, a local packet filter, a full queue) are reported: `send_errors` in the run summary of the API and JSON output, `N could not be sent` in the summaries of the CLI, the metrics `gotwamp_sender_packets_send_errors_total` and `gotwamp.sender.packets.send_errors`, and a warning with the number and the cause in the log of gotwampd.

### Changed

- A Light test that sets a `key_id` and has no `stamp_authenticated` or `stamp_hmac_tlv` to use it is refused (`key_id: a TWAMP Light test uses a key only with …`), in `sender.sessions` and in requests. It was accepted and ran unprotected; only `gotwamp ping --light --key-id` was refused, on the command line, also where `sender.defaults` protected the test.
- The messages for refused API clients and RPCs name all three lists of `daemon.api.tcp`.
- The log tells changes of the thresholds of a monitoring session instead of repeating them for every run or window: `thresholds breached`, `thresholds not evaluated` and the new `thresholds passed` (Info) come with the first result and when the outcome changes. While a session stays breached or not evaluated, the record comes again once per hour, and `results` says for how many results it stands. The metrics, the events and the JSON Lines records still have every result.
- `jitter_rfc3550` is absent from the JSON output and the API when only one reply could be used, as it already was in the JSON Lines files, Prometheus and OTLP. It was 0 (`"0s"`), which a single sample cannot measure.
- The Light reflector in STAMP mode (`reflector.light.stamp`) tells the sessions of one address and port apart by their SSID (RFC 8972 §3); each is numbered from 0. They shared one sequence before.
- The Extra Padding TLV of a STAMP sender is filled with pseudorandom octets by default (`padding_fill: auto`; RFC 8972 §4.1). TWAMP Light padding stays zeros.
- The Light reflector's Sequence Number advances when a reply is sent, not when a packet arrives (RFC 8762 §4.3.1). A difference shows only after a reply the socket refused.
- The STAMP reflector sets the M flag on trailing octets, wrong Lengths and Private Use TLVs shorter than 4 octets, and checks it in every TLV. The STAMP sender validates every TLV that answers one of its own.
- The Light reflector in STAMP mode returns the Extra Padding TLV with the U flag cleared, as a TLV it understands. With `dscp_policy: copy`, a Class of Service TLV decides the DSCP of its reply.
- The mode of `gotwamp ping` and of `session add` / `update` with flags comes from the peer profile that applies, else from `sender.defaults.mode`, else it is Full, when neither `--light` nor `--full` is given. It was always Full without `--light`: where `sender.defaults` has `mode: light` or a profile for Light, a plain `gotwamp ping TARGET` is now a TWAMP Light test. Use `--full` (with `--profile ""` to drop an inherited profile) for the old behavior.
- A request that leaves the mode open (`RunTest`, `ResolveTest`, `CreateSession`, `UpdateSession`; `session add -f` included) and sets a parameter that the resulting mode does not have, such as `control_port` in Light, is refused with InvalidArgument (exit status 2) instead of ignoring it.
- From v0.9.0 on, the JSON and JSON Lines output is additive between releases of v0.x. Renames and removals are announced under "Deprecated" at least one minor version ahead (ADR 0022).
- The text of run errors ends in the reason in brackets, for example `[extension_not_offered]`.
- Changes that follow the RFC conformance inventory (SPEC §5, §6; each can change what a peer or a configuration that worked before gets):
  - The Server ignores Mode bits of the Set-Up-Response that are unassigned or belong to extensions it did not offer, instead of refusing the connection (RFC 4656 §3.1). Security modes that were not offered are refused as before
  - The Server answers every unexpected command with Accept-Session Accept 3 before it closes, also while sessions run (RFC 5357 §3.5)
  - With Reflect Octets in use, the padding must be at least 27 octets (64 in authenticated and encrypted mode; 1 with Symmetrical Size, 2 with DSCP and ECN Monitoring as well), also with nothing to reflect (RFC 6038 §4.2). The Server answers Accept 3, and the client fails before it sends the request
  - A keys file with a text passphrase that contains a newline (0a or 0d) is refused at load (RFC 5357 §3.1). A passphrase of other octets is accepted as before
- README: the quick start begins with a one-host example that needs no root (`gotwamp ping --direct` against a loopback reflector). It states which installation methods are available before the first release, explains why TWAMP Full does not work behind published container ports 862 alone and what does, and shows how to restrict a reflector before exposing it.
- gotwampd offers Modes bit 9 (PTPv2 timestamps) by default. The Light reflector answers PTPv2 senders in PTPv2, where it used NTP before. `unsupported_timestamp_format` counts only inconsistent format indicators, no longer every PTPv2 timestamp.
- `gotwamp reflector status` and `reflector sessions` have an INTERFACE column, and the `listener` metric label of a bound listener contains the interface. A page token of `ListReflectorSessions` issued by an earlier version is refused.
- A Light sender port failure that another port would not fix is no longer reported as "no usable sender port".
- `make interop` runs the perfSONAR suite only; the getCUJO/twamp-light suite has its own target.
- JSON Lines: `tx_timestamps` moved to `clock.tx_timestamps`, as SPEC §9.7 says.
- A periodic run now logs two lines, "run started" and "run ended" (with the summary). A continuous session logs "window ended" for each window.
- The TWAMP-Control server logs why a connection ended (disconnect, SERVWAIT, partial message timeout, protocol violation) in one Info line per connection. Released sessions (packets received and reflected) are logged at Info too. An HMAC mismatch is a Warn.
- SIDs in the logs are hexadecimal strings (they were arrays of numbers in the JSON logs).
- Durations (time.Duration) in the JSON logs are strings such as `"43.5ms"`.
- `dscp` in the configuration accepts decimal or `0x`-prefixed hexadecimal only (a value with a leading 0 was read as octal).
- CLI error messages no longer show the gRPC code name. `DeadlineExceeded` points to `--rpc-timeout` instead.
- systemd unit: a configuration error (exit status 1) is not restarted over and over (`RestartPreventExitStatus=1`). The container image has a HEALTHCHECK.
- Filling in the build information (version / commit / Go version) moved to `internal/buildinfo`, shared by gotwampd and the CLI. ULID generation is in `internal/ulid` alone.
- Building needs Go 1.27 (it needed Go 1.26). The container images build with `golang:1.27`, and `make tools` no longer needs a toolchain switch to install declscope.
- Linting: declscope v0.28.0 (it was v0.14.0). The directive `//declscope:package` is now `//declscope:shared`, and the repository carries both declscope skills (`.claude/skills/`) (#2).
- Authenticated and encrypted tests that set no `padding` now send 64 octets of padding instead of 27, so both directions carry 112-octet packets (ADR 0015). Set `padding: 27` to keep the old size; a value in `sender.defaults` or on the test is always honoured.
- `gotwamp_sender_replies_discarded_total{reason="malformed|auth|late|stray|foreign_source"}` replaces `gotwamp_sender_packets_stray_total` (no alias, ADR 0016). `reason` is a reserved label name in `sender.sessions[].labels`.
- The code of a test run moved from `internal/daemon` to `internal/testrun`, shared by gotwampd and the CLI (ADR 0019). The error for an ad hoc count above 100,000 is reworded.
- Release binaries report the version with the tag's `v` (`v0.9.0`), as `make build` does. Pre-release deb / rpm file names use `-` instead of `~`.
- The CI component tests fail instead of skipping when a tool or a privilege is missing, and list their results.
- The soak test judges the growth of memory, goroutines and file descriptors by their trend over the second half of the run, writes its CSV as it goes, still reports when interrupted, and caps its in-memory history at 120 results per session.
- The Greeting of the TWAMP-Control server offers Modes bit 8 (RFC 7750) by default. A written `reflector.control.extensions` list has to name `dscp_ecn_monitoring` to offer it.
- `dscp_ecn_monitoring` is no longer refused for TWAMP Full tests. Full sessions now take it from `sender.defaults` like the Light ones.
- The error texts of an OTLP receiver are cut to 512 octets, and the header values they repeat are blanked, before they are logged or shown in the status.
- The in-memory result history keeps compact entries: about 1.44KiB per result instead of 1.86KiB (100 sessions × 1,440 results: 197MiB of heap instead of 256MiB).
- The memory target of SPEC §12.1 is now RSS < 80MiB + sessions × `result_history` × 3KiB once the histories are full, instead of 200MiB for 100 sessions. The default `daemon.limits.result_history` stays 1440: 100 sessions stay below 500MiB (measured 437–464MiB), and below 190MiB with 360. The soak test's default RSS limit follows the formula.
- The load test names the reason of every drop that is not a receive-buffer overflow.
- TWAMP Full with DSCP and ECN Monitoring and Reflect Octets, unauthenticated and mixed mode without Symmetrical Size: the reply is `max(request, 44 + L)` octets, up to 3 longer than the request below a padding of 30 + L (for a test packet of the negotiated length; a shorter one can get up to 30 octets more, the difference of the headers). Use 30 + L or more for equal lengths. A session whose replies would exceed `max_packet_size` is refused with Accept 3.
- A client that sends nothing after the Server Greeting is disconnected after `setup_timeout` (30s) instead of SERVWAIT (900s).
- `gotwamp reflector sessions`, JSON output included, shows the first 1,000 entries and says when there are more; use `--limit 0` for all.
- Listing the sessions no longer copies the whole result history of each session, unless its latest result is an error.
- The API over TCP no longer resumes TLS sessions, so every connection is checked against the CA in use.
- The error texts of an OTLP receiver are searched for header values in their first 8KiB only, cut at a space; a longer text without a space is not shown.
- The sender does less work for each packet when many packets are in flight, and for each summary; `ping -M` sorts its histogram once. Results do not change.

From the audit of the whole implementation (2026-12-27, SPEC 0.19). What a user or a script can see:

- **Exit codes**: output that cannot be written (a closed pipe, a full disk) ends every command with code 1; it was 2. A subcommand that does not exist (`gotwamp config valdate`) is an error with code 2; the help of the parent was printed with code 0.
- `session add|update -f`: `ttl: 0` and `control_port: 0` in the file are refused; they silently meant the defaults. `stats --since` refuses a negative duration, which it ignored. Durations given in seconds are rounded and no longer cut (`-i 1.001` was 1.000999999s).
- **SQLite store**: gotwampd does not start when the database is locked by another process, may not be opened or written, or its disk is full. With `on_corrupt: reset` it moved the healthy database aside and started with an empty history.
- **SQLite store**: a path with `#`, `?` or `%XX` names that file. Before, the path was read as a URI, so `a#b.db` opened `a`; history written by an earlier version is in the file with the cut name.
- A configuration file with a second YAML document gets a warning; the documents after the first were ignored without a word.
- gotwampd binds the sockets of its API before it opens the store, the exporters and the sessions. A second gotwampd started with the same configuration ends before it writes a record or sends a packet; it used to start a run and write its record into the JSON Lines file of the first.
- `RunTest` and `ReloadConfig` answer `Aborted` once the shutdown has begun (`RunTest` gave an OK stream with an error event, `ReloadConfig` `InvalidArgument`).
- `WatchResults` with more than 16 session names buffers 4,096 events; it had 256 for each name.
- Test sockets do not send to broadcast addresses. A measurement towards one sends nothing (it could never match a reply).
- Full reflector: a packet from another source than the session's counts as `unknown_session` also when it would not authenticate; it counted as `auth` or `malformed`.
- Faster, with the same results: percentiles by selection (a summary of 100,000 packets in 19 ms, was 79 ms); copies of one packet in a set (100,000 copies of one packet: 0.5 µs each, was 27 µs); the SQLite writer (18,600 summaries a second, was 4,500) and its hourly sweep (0.08 ms for 100,000 rows, was 74 ms; a new index, the schema version is unchanged); `GetSession` and `GetSessionStats` no longer copy the whole history; scrapes and readers of per-packet records no longer hold up the publication of results.
- **CI**: `make cover` fails below the coverage limits (90% for `internal/twamp` and `internal/stats`, 70% overall); the nightly interoperability run fails where a peer is missing (`GOTWAMP_INTEROP_STRICT=1`) and runs the perfSONAR release-binary script; every pull request runs a short load test; the fuzz corpus is kept between nightly runs.

- The limits per source of the reflector count an IPv6 address by its /64, not one by one (`reflector.ipv6_source_prefix`). This changes only configurations that set `reflector.light.rate_limit_pps` or `reflector.control.max_connections_per_source`: all hosts of one IPv6 /64 then share the limit, and all link-local hosts of one link. Raise the limit for the subnet, or set `ipv6_source_prefix: 128` for the old behaviour. IPv4 is unchanged; an IPv4-mapped address counts as its IPv4 address.
- `GetSessionStats` without `page_size` refuses an answer of more than 4 MiB (about 7,000 summaries) with `ResourceExhausted` and says to ask in pages; before, gotwampd built an answer of any size, which most clients then refused. A `gotwamp` older than `gotwampd` gets this error for such a `gotwamp stats --since`: update it, or use a shorter `--since` or `--last`.
- `export.jsonl.rotate.max_files: 0` keeps no rotated file: a rotation removes the full file. It meant 10 before, against the documented range; remove the key for the default.
- A number with a fraction or an exponent (`99.9`, `10.0`, `1e3`) for an integer key of the configuration file or of a session file is an error. It was cut to an integer before (`count: 99.9` ran as 99).
- Control characters (U+0000–U+001F, U+007F–U+009F) in label values, `key_id`, interface names, paths and the other free text are refused, in the configuration file and in the sessions and tests of API clients.
- Files of secrets (keys files, private keys, `export.otlp.headers_file`) must be regular files of at most 1MiB. A FIFO or a directory is refused at the validation; `gotwamp ping --direct --keys-file` still takes a pipe, as in `--keys-file <(command)`.
- `gotwamp session add|update -f FILE` refuses the flags that describe a session. They were ignored: put the values in the file.
- `gotwamp session add|update` refuses `--continuous` together with `--frequency`, `--jitter` or `--count`, and `--window` without `--continuous`. The flag without effect was ignored.
- `gotwamp ping` and `session add|update` refuse `--port` together with `--receiver-port`, and `--key-id` with `--full --security unauthenticated`, which measured without the key.
- `gotwamp` refuses `--json` together with another `--output`, `--socket` together with `--server`, and a negative `--rpc-timeout` or `--timeout` (exit code 2; it was "did not answer", exit code 1).
- A comparison that is refused for its interval or for `min_samples` names what was asked for: `compare: 2 rows with an interval of 40m0s make a cycle of 1h20m0s, above the limit of 1h0m0s; the interval can be at most 30m0s`. SPEC §7.7.1 lists the limits of a comparison with their reasons (PLAN §11 #47).
- The release workflow refuses a tag on a commit on which CI has not passed: push the commit to `main`, wait for CI, then tag; after a transient failure rerun CI and then the release (docs/ops/release.md). The workflows pin every GitHub Action by commit, which `make lint` checks, and a release is built without the shared build cache. CI fails when the race detector cannot start on its runner, instead of testing without it (PLAN §11 #48).
- The help of `gotwamp_jsonl_dropped_total` and of `gotwamp_reflector_light_flows_overflow_total` names every cause. The text of exit code 130 names SIGTERM as well.
- `gotwamp ping` and `session add|update` refuse `--control-timeout`, `--zero-addresses` (`-Z`) and `--start-time` next to `--light` (exit code 2): TWAMP Light has no control connection, and the flags were ignored. Leave out one of them. Where a profile or `sender.defaults` makes the test a Light one, the flags are accepted and a warning says that they have no effect (PLAN §11 #50).
- `gotwamp` refuses `--rpc-timeout 0` (and `--timeout 0` of the commands that have it as the same limit) with exit code 2, like a negative value: `--rpc-timeout 0s leaves gotwampd no time to answer: give a positive duration, such as 30s`. Commands that connect ended with exit code 1 before; `watch`, `version` and `capabilities` ran.
- **Can refuse a setup that worked**: the private key of `--tls-key` / `GOTWAMP_TLS_KEY` is checked like the secret files of gotwampd. A key that group or others may access is refused with exit code 2 (`chmod 600` the file), and one that belongs to another user gives a warning. A pipe is still accepted.
- The table output and stderr escape bidirectional controls (U+061C, U+200E, U+200F, U+202A–U+202E, U+2066–U+2069) as `\u202e`, like control characters: a label could show the text around it in another order. The JSON output writes DEL, U+0080–U+009F, the bidirectional controls, U+2028 and U+2029 as `\uXXXX`; a JSON reader gets the same text. The YAML of `gotwamp config resolve` and the results of `gotwamp mcp` do the same. `gotwamp config validate --json` no longer writes `<`, `>` and `&` as `\u003c` and so on.
- `gotwamp stats` gives each page of the statistics the time of `--rpc-timeout`; a long history was cut off after 30 s in all (PLAN §11 #51).
- A scrape of `/metrics` allocates less than half as much memory and is about a fifth faster with thousands of sessions: 10,000 sessions with 8 labels take 5.1 s instead of 6.0 s and allocate 0.54 GB instead of 1.3 GB. The output is the same, octet for octet. The peak memory of gotwampd during such a scrape is not lower.
- API: `SESSION_STATE_CREATED` is deprecated. gotwampd never reported it: a session is scheduled when it is created. Its number stays reserved.
- Every checkout in the workflows leaves no token in the git configuration (`persist-credentials: false`), and `make lint-actions` fails for a checkout without it. docs/ops/release.md lists the settings of the repository that a release relies on and that only its owner can set (PLAN §11 #52).
- **Tests for contributors** (PLAN §7, §11 #54):
  - `make test-quick` runs the tests without the slow ones (`go test -race -short`) in under a minute. The full run takes half the time: 124 s to 68 s on 4 vCPUs.
  - `make test-compat` runs the binaries of the base commit with and against those of the tree: an older `gotwamp` with this `gotwampd` and the reverse, an older sender against this reflector and the reverse, and the configurations, the JSON output, the metrics, the JSON Lines records and the MCP tools of the base ([test/compat/README.md](test/compat/README.md)). A break on purpose is a line with its reason in `test/compat/accepted-differences.txt`.
  - `make bench-compare` runs the benchmarks of the base commit and of the tree in turns, and fails when one allocates more often per operation.
  - CI runs both for every pull request, and the interoperability suites too, which ran at night only. `make test-kernels` runs in CI every night and for a pull request that changes the sockets, the timestamps or the protocol.
- **Can refuse a configuration that was valid**: free text (the values of `labels`, `key_id`, paths, the names and values of `export.otlp.resource_attributes` and the other texts without a pattern) may not have bidirectional controls (U+061C, U+200E, U+200F, U+202A–U+202E, U+2066–U+2069), U+2028 or U+2029, in the file and in API requests. Like a control character, one is an error that names the code point: `sender.sessions[0].labels.site: holds the bidirectional control U+202E; remove it`. They are the characters that the outputs of the CLI escape (PLAN §11 #53).
- The table output and stderr escape U+2028 and U+2029 too, as the JSON output does.
- `gotwamp session list` and `gotwamp reflector sessions` give each page the time of `--rpc-timeout`, as `gotwamp stats` does. A list that took longer than 30 s in all ended with "did not answer".
- The time that `gotwamp ping` waits for a run, and the 5 minutes that the `run_test` tool allows a test, no longer count `end_delay` for a TWAMP Light test, which does not wait for it.
- The answer to a scrape of `/metrics` is written in pieces of 64 KiB. A scrape without compression takes about a third less time (10,000 sessions with 8 labels: 4.9 s → 3.4 s); with gzip, as Prometheus asks for it, the time is unchanged. The output is the same.

- The loss of a run with packets that could not be sent is not usable, and a threshold on it no longer passes. It is breached when it would be even with a reply to every packet that was not sent, and otherwise not evaluated (reason `send_errors`, exit status 6 of `gotwamp ping --fail-on`).
- A run or window of which no packet could be sent counts as a failure: `last_run_success` is 0, `runs_total` has it as `error`, and `gotwamp ping` prints the cause.
- After a packet that the host did not permit (a packet filter or an IPsec policy), the round-trip times use the user-space send time for the rest of the run, and `tx_timestamp_missing` rises. A continuous session gets the kernel transmit timestamps back when it is stopped and started.
- The systemd unit is of `Type=notify`: `systemctl start gotwampd` returns once gotwampd serves, and fails if it does not start.
- `gotwamp watch` says on stderr when gotwampd has stopped and exits with 3. Before, it ended with exit code 0 and no message.
- `gotwamp session add -f` and `session update -f` refuse a file with more than one YAML document, of which only the first was read. They also refuse an empty list for `extensions`, `require_extensions` or `stamp_tlvs`, which took the list of `sender.defaults` without a word, unless the mode in the file has no use for the list.
- `--label` of `gotwamp session add` and `session update` takes exactly one `KEY=VALUE` and keeps the value as it is, quotes and commas included. `--label a=1,b=2` is now one label with the value `1,b=2`: give `--label` twice for two labels.
- `--isc=false` and `--symmetrical=false` were ignored when `sender.defaults` asks for the extension. They now turn it off next to the other extension flag, and are refused with exit code 2 where a request to gotwampd cannot say it.
- An `--rpc-timeout` (or `--timeout`) above 8760h, a year, is refused with exit code 2. Very large values made tests fail at once.
- A mistyped subcommand, such as `gotwamp session lst`, prints its error on stderr only. Before, the help of the parent command went to stdout.
- A source address with a zone, and in an ad hoc test a link-local one without `interface`, is refused with a message that says to set `interface`. Before, the errors were "not an IP address" and "bind: invalid argument". A session with such a link-local source gives a warning.
- The message of a run error of a monitoring session no longer starts with the stage, which has its own field. It is now the same as in `gotwamp ping`.
- The hop counts of a summary (`fwd_min`, `fwd_max`, `fwd`, `rev_min`, `rev_max`, `rev`) are left out of the JSON output when they are not known, and the table reads `unknown`. They were 0 before.
- The list of RFC requirements in docs/conformance names the right tests for the entries found wrong in a random sample, and says how many those were. The rule of RFC 5357 section 3.8 on results after a non-zero Accept is listed as partial: when the test socket fails, gotwamp marks its results as aborted, not as invalid.

### Removed

- `Range` of the internal result store (`store.Store`). No code called it since `GetSessionStats` reads in pages.
- The older reflector load harness in `internal/reflector` and its environment variables `LOAD_PPS`, `LOAD_SECONDS` and `LOAD_CPUPROFILE`. `make load` (`test/load`) replaces it; `LOAD_PPS` is now a Make variable.

### Fixed

- JSON Lines starts the retry delay when a write fails. A slow warning log could previously delay recovery.
  Shutdown accounts for the remaining queue in one step when the deadline expires.
- The container can read its example configuration and licenses even when the checkout used umask 077.
  The deb and rpm also install the license files with read access for all users.
- `gotwamp session list`, `reflector sessions` and `stats` stop with an error if the daemon repeats a page token. Previously they could keep requesting pages and accumulating duplicate results indefinitely.
- A session of a control group could be reported as sharing a control connection for a moment after that connection was lost: the status looked at the connection before the pool had noticed the loss. A run that started in that moment already opened a new connection.
- A process that opened two API sockets at the same moment, as tests do, could be left with the umask of a socket: a directory it created afterwards had no execute bits. gotwampd opens one socket and was not affected.
- Delegated tests keep their shared limit when an individual slot becomes free. A refusal now names the client limit when both concurrency limits are reached. Client and total packet charges expire together, keeping status and Prometheus counts consistent.
- `gotwamp` uses the literal Unix socket path even with `#`, `?` or `%` in the name. A write error in the built-in help or `--version` output now gives exit code 1.

Found by the reviews from the maintenance and operations point of view (A: statistics and monitoring, B: daemon / CLI / configuration / distribution, C: protocol and data path).

- The per-packet records in the result store always belong to the same run or window as the latest summary of the session: a run that loses every packet has a record of each, a window just opened no longer discards the records of the one before, and records go when their summary leaves the history. The records are internal: no API returns them yet.
- A TWAMP Light test that inherited `security` and `key_id` from `sender.defaults` reported them (`config resolve`, `ping --dry-run`, the `spec` of results and sessions), although it ran unauthenticated, as TWAMP Light always does. It now resolves to `security: unauthenticated` without a `key_id`. What is sent has not changed.
- JSON Lines: one failed write (a transient ENOSPC, for example) stopped the output until a restart. The file is now opened again a second later, and the failure and the recovery are logged.
- The RFC 4737 reordering check was wrong across a wrap of the Sequence Number (2^32), which long-running continuous sessions reach.
- A reload stopped the removed and changed sessions one at a time, so reloads were slow with many Full sessions.
- `gotwamp_sender_tx_timestamp_invalid_total` was missing from Prometheus.
- Failures to read adjtimex, and their recovery, were not logged.
- API over TCP + mTLS: a transient Accept failure (running out of file descriptors, for example) left the remote API stopped. Concurrent handshakes had no limit.
- `session add/update -f` refused `reflector_sequence`, `dscp_ecn_monitoring`, `security` and `key_id` as unknown keys.
- A failed reload through `gotwamp config reload` (RPC) was not logged by the daemon. A level overridden with `--log-level` was silently reverted by a reload.
- A configuration file placed at the default location after startup could not be read by SIGHUP.
- Sender: on hardware-timestamping sockets, the user-space error (50µs) was added to the Error Estimate.
- Reflector: persistent socket errors logged up to 100 Warn lines a second (now thinned to once a minute, with the number of lines left out).
- Reflector: the default listener list was shared between configurations (a change by a caller could leak into the defaults).
- Component tests: tcpdump was left running after a failure.
- Component tests: tshark could not open the capture file on the Ubuntu 26 runners (the capture is now piped to it).
- Light reflector: a wildcard listener replied from the address the route chose rather than from the destination it was reached at (senders on multihomed hosts discarded the replies).
- Full reflector: sessions whose padding did not fit max_packet_size were accepted and lost every packet (now refused with Accept 3).
- Sender (Full): invalid security settings, an unknown timestamping mode, a negative read buffer or timestamping error, and octets or padding to reflect that no negotiation can accept are now rejected before the control connection is opened, with the same control error stage as before (setup or request) (#1).
- Sender (Full): the summary of a bounded run, and those of aborted windows, were reported before EndDelay and Stop-Sessions could fail. They are now reported afterwards, marked invalid when the control connection was lost or Stop-Sessions failed; a control connection lost during EndDelay ends the wait at once (#1).
- Sender: an IPv4-mapped source address was refused with an IPv4 target, and a second `Close` returned an error (#1).
- ISC control client: a server closing the control connection after the Stop-N-Ack of the last session was reported as a lost connection (#1).
- Light reflector: `Close` did not stop a running `Serve`, which kept waiting for its context. `Close` now ends `Serve` and waits for its workers, and may be called repeatedly or concurrently (#1).
- Full reflector: a shutdown while the drain timer of a closed control connection was releasing a session could return before that session's UDP reader had stopped (#1).
- Tests: the kernel receive timestamp tests waited for nothing before measuring, and could see packets without a timestamp while Linux was still enabling receive timestamps (#1).
- SQLite result store: times read back from the database came back in the local zone of the host, and the times in summaries in the zone they were written in (the tests failed outside UTC). They are now read back in UTC.
- JSON Lines: after a failed write, `Dropped` could already count the lost records while `Err` still returned nil. The error is now recorded before the records are counted (`TestRecoverAfterWriteError` failed now and then in CI).
- Configuration: an empty item in `sender.sessions` (a bare `-`) crashed gotwampd at startup with an index out of range. It is now reported as an error (found by fuzzing `FuzzParse`).
- A monitoring run whose target cannot be resolved no longer reports the SID of the previous run.
- Tests: `TestSTAMPLoopback`, `TestShutdownStopsFullSessions` and `TestReflectorService` checked the far end before it had finished (the reflector counts a reply after sending it; the far end reads Stop-Sessions on its own goroutine), and failed now and then. They now wait for it.

Found by an independent review of the code merged on 2026-12-26:

- TWAMP Full with DSCP and ECN Monitoring (RFC 7750) and Reflect Octets (RFC 6038), unauthenticated and mixed mode without Symmetrical Size: a Padding Length of 27 to 29 octets more than the length to reflect was refused with Accept 3 by the server, and failed the run in the sender once a server offered Modes bit 8. The RFC 6038 minimum of 27 + L is now accepted, and all L octets are returned.
- OTLP export: with cumulative temporality, every result now carries the failure counts of all stages, and failures carry the packet counters too, so results that were dropped are made up for by the next one delivered.
- OTLP export: with `temporality: delta`, failed and skipped runs no longer produce data points whose time ranges overlap those of other runs.
- OTLP export: header values that a receiver repeats in quoted or JSON-escaped form are now blanked in the log and in `GetStatus`.
- OTLP export: `Retry-After` is also understood as an HTTP date.
- A reload that changes `sender.read_buffer` and starts sessions no longer lets a new session open its first socket with the old size.
- `gotwamp ping` warns of fragmentation based on the real header size in authenticated and encrypted mode, with `--stamp` and with `--symmetrical`.
- The configuration check warns of fragmentation based on the real header size in authenticated and encrypted mode.
- Errors in a keys file no longer quote the identity or passphrase column, which showed the passphrase when the columns were swapped.
- `gotwamp reflector sessions` failed with a full Light flow table, because the response exceeded gRPC's 4MiB message limit.

Found by a review of those fixes:

- The Set-Up-Response has to be complete within `setup_timeout` or SERVWAIT, whichever is shorter, also for a client that sends single octets; the shorter SERVWAIT applied to a silent client only.
- A TWAMP Full session whose Sender Address is the control peer's link-local IPv6 address takes the zone of the peer; its test packets were dropped as `unknown_session`.
- The fragmentation warnings of `gotwamp ping` and of the configuration check count a reply that DSCP and ECN Monitoring makes longer than the test packet (44 + `padding_to_reflect` octets).
- OTLP export, cumulative temporality: a skipped run sends only `gotwamp.sender.runs{result="skipped"}`, so the counts of the other results cannot go back in time when the summary of the run in progress follows.

- OTLP export: cleaning a receiver's long error text of header values could take seconds of CPU with some header values (1.7s for 64KiB of one letter and a 1,000-octet value of that letter).

In the result store (#13):

- `GetSessionStats` with `since` beyond the year 2262 returned the whole history with `store.backend: sqlite`. It now returns nothing.
- With `store.backend: memory`, `gotwamp stats --since` returns results in order of their end time, as with `sqlite`; it used the order of publication, which differs after the clock is stepped back.
- Result store: in continuous sessions, a late reply from the previous window discarded the per-packet records of the current one, and a window without replies left those of the window before (in-memory records, not exposed by the API).
- `gotwamp ping` no longer reports "no replies" when replies arrived and were discarded. It shows the counts and usual causes, such as a padding too small for reflectors that answer with no more octets than they received.
- TWAMP Full to an IPv6 link-local address was refused with Accept 3, because the server dropped the zone of the Receiver Address.
- Duration flags given in seconds refuse NaN and values out of range.
- The sender places the octets a Server asks for at the start of the padding whatever the length to reflect (RFC 6038 §4.3).
- A client that counts sessions ended by REFWAIT in Stop-Sessions is no longer disconnected (RFC 5357 §3.8).
- TWAMP Light rate limit (`reflector.light.rate_limit_pps`): after the clock was stepped back by more than a second, a source got no new tokens until the clock reached the time before the step.
- Loss was split wrongly between the forward and the reverse direction when a duplicate of a test packet supplied the first or the last sequence number the reflector reported, and at the border of two windows that closed at the same moment, where the second window did not take over the reflector's sequence number of the first.
- A reply with a reflected padding that does not match was counted in the window in which it arrived, not in the window of its test packet.
- When a test packet that could not be sent expired, the record of a later packet sent with the same sequence number was dropped with it, and the reply to that packet counted as stray.
- Documentation: `docs/ops/config.md` now lists the `store` section at the top level, says that a duration of zero needs a unit (`0s`), gives the upper bounds the validation enforces (1h for `interval`, `timeout`, `control_timeout` and `end_delay`, 1s for `tx_timestamp_wait`, 24h for the `schedule` durations, 15 octets for `hardware_interface`, 256 octets for `resource_attributes` values), and names `store` and `daemon.hardware_interface` among the keys that need a restart. `docs/ops/troubleshooting.md` explains Accept=3 from a gotwampd behind published container ports or destination NAT.
- Tests: the hardware-timestamping fallback test of a wildcard socket is skipped on a kernel without IPv6; it failed there.
- `ping` now exits with code 1 when a local error ends a measurement after replies have arrived, even when a threshold could not be evaluated.
- In a comparison, a shorter row starting last could cut the RPC short. The loss percentage now excludes packets still pending when the comparison ended, and the received DSCP counts exclude discarded replies.
- `ResolveTest` now reports the plan it checked even if the configuration is reloaded during the request.
- `gotwamp mcp` no longer starts a test after a failed `ResolveTest` RPC. Explicit refusals still go through `RunTest` for auditing. Incomplete test plans and comparison summaries now produce errors instead of panics in the CLI.

Found by the audit of the whole implementation (2026-12-27). Each has a test that fails without the fix.

- **Sender**: replies counted as lost when the process fell behind: once the read deadline had passed, packets were retired although their replies were waiting in the socket (10 packets: 1 received, 9 lost). A lost packet was not reported to the per-packet output when a late reply settled the last open packet.
- **Sender, reflector (sockets)**: with kernel transmit timestamps, a measurement ended with "not pollable" once its send buffer was more than half full (3,000 packets of 1,400 octets at 1 ms through a 4 Mbit/s shaper: stopped after 76). When the send buffer was full, a packet left with a T1 or T3 from before the wait (300–470 ms too old). After a refused send, the transmit timestamps went to the wrong packets from then on (Linux 6.8 and later for want of memory; any kernel for a packet filter).
- **Reflector (Full)**: every packet was dropped as `not_started` after the clock was set back to before the start of the session, and REFWAIT followed the wall clock. After a step back of the clock, a full rate-limiter table refused new sources for as long as the step.
- **Control**: cancelling a control exchange could wait for the whole control timeout (15 s), and a deadline that had passed could end a monitored connection silently. The server accepted a session between an IPv4 and an IPv4-mapped IPv6 address of different families; it answers Accept 3.
- **STAMP**: a Private Use sub-TLV shorter than its Enterprise Number was not treated as malformed (RFC 8972 §4).
- **gotwampd**: a panic while a shared control connection is set up, or in a comparison outside its rows, ended the process (SPEC §12.2 promises that it fails the run). SIGTERM during a reload did not stop the daemon. A client that does not read its stream used up the time for writing the last results at shutdown. A failure during the start could leave the daemon running without the failed part.
- **Comparison**: a row that ends early closes its test socket then, as SPEC §5.6.2 says, and not with the last row. A monitoring session stopped at the moment a run was due could still start that run.
- **JSON Lines**: the record after a line cut off by a crash was joined to that line; a daily rotation after an empty day split the day; a file removed underneath was reported as a failing output; a rotation that fails was tried again for every record.
- **Configuration**: of two `export.otlp.headers` that differ only in case, a random one won at each start; the remaining packets of a delegation budget could show as negative.
- **CLI**: responses above 4 MiB failed (`stats --since 720h` of a busy session); `gotwamp mcp` could not be stopped once its client stopped reading; `config validate` ended with code 0 when its verdict could not be written; `ping` interrupted before the run began printed a statistics header without a target; `doctor` named one of two wrong ports at random.
- **Tests**: two STAMP interoperability tests and `TestGRPCTimeout` (a data race in the test) failed now and then; the component tests failed instead of skipping where the kernel has no netem.

- The sender gives up packets without a reply by the monotonic clock. A step of the wall clock no longer retires the packets in flight at once, and one that is soon undone loses only the packets whose replies arrived in between. Replies that cross a step forward by more than the timeout are still `late`, as their timestamps say, and their packets lost; before, most of them were counted as `stray` (PLAN §11 #49). A reply whose arrival time is from the other side of a step gives up no packet, so that the replies that wait behind it in the socket are not lost.
- After a step of the wall clock, `started_at` and `ended_at` of the runs and windows that follow, and of the one with the step in it, are told by the clock as it reads now. Before, `started_at` of a continuous session stayed on the old clock until the session ended, a leap second included, and after a step back it was equal to `ended_at`.
- Setting the clock no longer restarts the Reflector Sequence Numbers of Light flows, nor keeps idle flows: the idle time of a flow is measured on the monotonic clock.
- The metrics server closes the connection of a client that stops sending or reading: 10s for a request, 5 minutes for an answer, 2 minutes between two requests. Before, only the request header had a limit.
- `gotwamp watch` escapes the name of the session like the other text output.
- `--socket` on the command line is used also when `GOTWAMP_SERVER` is set: a flag goes before the environment (PLAN §11 #43).
- Commands that do not connect to gotwampd (`version`, `help`, `completion`, `selftest`, `config validate`, `config resolve`, `config schema`, `profile`, and `doctor` with a server set) no longer fail when `GOTWAMP_SERVER` is set without the TLS files.
- gotwampd no longer hangs at its start, deaf to SIGTERM, when a keys file is a FIFO, and `gotwamp config validate` no longer calls a configuration valid whose keys file is a directory.
- Two tests that failed now and then: `TestDamagedIndex` wrote a fixed value over one octet of a stored time and failed when the octet had that value already (1 run in 256); `TestShutdownWithStalledWatch` failed under load when gotwampd stopped before the watch had sent its event.
- A YAML error of the configuration or of a session file no longer reads `yaml: yaml: line 19: …`.
- With the SQLite store, `GetSessionStats` with a `since` before 1970 left out the results from before 1970, which a host with an unset clock writes.
- Documents corrected against the code, with no change of behaviour: the flow key of the Light reflector, what a closed control connection releases, Receiver Ports below 1024, the conditions for a valid one-way delay, the percentile method, `session start` and `stop` (which were described the wrong way round), a `count` of 0 (refused, not the default), the levels of the log records, fields missing from the proto listing and the JSON Lines records, defaults missing from Appendix A, a metric name that does not exist (`gotwamp_reflector_drops_total`), and the state of PLAN §3 to §9. Tests now check every metric name in `docs/ops` and the README.

- `reflector.light.acl` and `reflector.control.acl` match link-local IPv6 sources, whose address has a zone. An entry with a zone is refused; it lost its zone without a word before.
- Replies that the reflector could not send are counted with the new drop reason `send_failed` and logged at most once a minute.
- With `stamp_authenticated` and an `ssid`, a reply that the key does not verify counts as `auth`, not as `foreign_source`.
- Where a network driver gives no transmit timestamps, short intervals no longer make the receiver fall behind and report loss that did not happen. `tx_timestamp_wait` now counts from the arrival of the reply.
- After a packet that the host did not permit, such as by an IPsec policy, later packets no longer get the transmit timestamp of another packet, which made the round-trip times too small.
- With `timestamping: hardware`, the transmit time of a network card whose clock is off is no longer used while its receive times are rejected; it could shorten the round-trip times unnoticed.
- A Light target with an IPv6 zone in digits, such as `fe80::1%2`, no longer loses every reply as `foreign_source`. An interface that has the digits as its name comes before the one with that index.
- In a continuous session, a late copy of a packet of an earlier window no longer makes the next window report forward loss as reverse loss. That window has no loss split.
- The summary of the CLI says that the timestamps gave no usable delay, and why, instead of `no replies` when replies did arrive.
- A continuous session with a control_group recovers after an outage longer than the reflector's REFWAIT. It used to report 100% loss until it was restarted; now a run without a reply for 10 minutes (counted in whole windows, at least one) ends with the error "no reply for 10m0s, the server may have ended the session", and the next run asks for a new session on the same connection.
- With Individual Session Control, a measurement whose session the reflector ended for want of packets (REFWAIT) is no longer marked invalid: the reflector acknowledges the first stop of such a session.
- A run on a shared control connection fails after control_timeout when the server is so slow over the commands of the other sessions that its own request or start does not get its turn. It used to wait without a limit; the connection and the other sessions go on.
- A comparison in Full no longer fails now and then against a reflector that takes one session per connection and limits the connections or sessions of a client to the number of rows. gotwamp waits, a second at most, until the reflector has closed the first connection before it opens one for each row.
- The text of an API error is at most 4,096 octets long. Longer ones, such as the list of problems of a refused reload, made the client close its connection; the log still has them all.
- `systemctl reload gotwampd` (SIGHUP) while gotwampd still starts no longer ends it: it reloads once it has started.
- A reload fails, as the start does, if `sender.defaults` name a key that gotwampd has not read, also with `sender.enabled: false`. It reported success before, and the tests on the defaults or the next restart then failed.
- The keys of `sender.defaults` are checked together with the profile named there: `ssid` or `stamp_tlvs` next to `profile: srlinux-stamp` are accepted, and values that the profile rules out are reported.
- A session or test with `stamp: false` also drops the `ssid` it inherits from `sender.defaults`, instead of being refused, and does so in TWAMP Full too.
- A reload no longer restarts a session, or asks for a restart of gotwampd, when a key is only written out with its default value, such as `labels: {}` or `ipv: auto`. The output of `gotwamp config resolve` loads without changes too.
- A monitoring session created while another client deletes the one of the same name no longer loses its first metrics. Its creation waits until the results and metrics of the deleted one are gone.
- The group of `daemon.api.socket_group` can reach the API socket when gotwampd creates its directory: the directory now gets that group.
- The JSON Schema of the configuration accepts a session name made of digits.
- systemd no longer logs a warning about the mode of `/etc/gotwamp` at every start of the service.
- gotwampd no longer hangs at startup, deaf to SIGTERM, when `export.jsonl.path` is a FIFO that no process reads. It starts, drops and counts the records, and writes them as soon as a process reads the FIFO.
- The JSON Lines output no longer rotates a FIFO, a device, `/dev/stdout` or `/dev/stderr`, which cut the reader off and went on in a regular file.
- `export.jsonl.path: /dev/stdout` or `/dev/stderr` now also works when it is a socket, such as the systemd journal, or a pipe of another user; gotwampd refused to start with these. When it is a file opened without append (`2>file`), the log no longer overwrites the records.
- On a full disk, the JSON Lines output no longer logs a recovery and a new failure every second, and its error stays in the status until records are written again.
- An error of writing the old JSON Lines file out during a rotation no longer stays as the exporter's error, and no longer makes gotwampd exit with status 3, once the new file works.
- After the target, mode or labels of a session change, `/metrics` no longer shows the counters, histograms and last-run values of the old definition under the new labels. The metrics of the session start from zero, as the OTLP ones already did.
- With cumulative OTLP metrics, the sum of the skipped runs no longer goes back in time when the summary of a run follows a run skipped meanwhile.
- A `store.sqlite.path` that begins with `//` no longer has the healthy database moved aside as corrupt.
- Deleting a session while another process locks the SQLite database, or while the disk is full, no longer leaves its results behind. gotwampd names the session in the log and deletes the results with the next ones it writes, every hour and on shutdown; a session created again under that name keeps its new results.
- After a full disk interrupts a batch of results, those that SQLite still stores are counted as written, not as failed.
- A second Ctrl-C or SIGTERM always ends `gotwamp` within a second with exit code 130, also when it is stuck writing to a pipe that nobody reads or reading from one without data.
- Output to a closed pipe, such as `gotwamp watch | head -1`, ends every command with exit code 1 as documented, instead of with SIGPIPE (141 in a shell). `gotwamp mcp` goes on when its client has closed stderr.
- `gotwamp watch --server` ends with exit code 3 within about 7 minutes when the host of gotwampd or the path to it is gone, instead of after about two hours.
- `--server` accepts an IPv6 address with a zone, such as `[fe80::1%eth0]:9443`.
- `gotwamp ping` through gotwampd and `run_test` of `gotwamp mcp` wait for the control timeout of the test, given or inherited, before they blame gotwampd. A silent server is reported as a control timeout (exit code 4 of `ping`) also with a long `control_timeout` or a short `--rpc-timeout`.
- `gotwamp ping` warns on stderr when packet lines are missing in the table output because the reader was too slow, as `-M` and `-R` do.
- `gotwamp ping -M` leaves replies with a negative round-trip time out of the delays, percentiles and buckets.
- The explanation of malformed replies names 112 octets for a reply in the authenticated mode of STAMP, not 41.
- `gotwamp stats`, `watch` and `session list` mark a run whose control connection failed as `invalid`.
- `gotwamp mcp` logs a call that it refuses because too many are in progress.
- A continuous session with `interface` measures again after its interface was deleted and created again. It sent nothing until it was stopped and started by hand. One to a link-local address with a zone and no `interface` sends again after about a second instead of up to a minute.
- A link-local target whose zone names no interface of the host is an error, as is one with neither a zone nor `interface`. A TWAMP Light test reported 100% loss, and could send its packets through another link. `gotwamp config validate`, `gotwamp session add` and `gotwamp session update` warn of a session whose link-local target has neither.
- TWAMP Light tests to an IPv6 address with a zone that is not link-local (`2001:db8::1%eth0`), and to a link-local address through an alternative interface name of at most 15 octets, no longer count every reply as `foreign_source`.
- A client that connects to the API of gotwampd and sends nothing no longer holds up the shutdown for up to 2 minutes. gotwampd stops within 5 seconds, and disconnects such a client after 10 seconds.
- gotwampd refuses a `ca` or `cert` file of `daemon.api.tcp` with a certificate that is damaged or cut off, at the start and on a reload. Before, it left that certificate out without a word, and a reload could shut out clients.
- On shutdown every monitoring session is told to end at once, also while a session is being stopped, changed or deleted. The sessions stay visible until the end, and creating, changing or deleting one is answered with `Aborted`.
- A JSON Lines output that stalls no longer takes the time in which the result store is closed on shutdown. With the memory store the false warning about lost results is gone.
- With the SQLite database locked by another process, a reload that removes many sessions waits for the lock once and not for each session, and the metrics of the removed sessions are gone at once.
- After the clock was set back, a restart with the SQLite store loads the results that were stored last, not those with the latest times.
- Results of a deleted session that were dated ahead of the clock no longer come back after the SQLite database had refused the deletion at first.
- The error of a reload for a session whose key gotwampd does not have says that a new key in `sender.keys_file` takes a restart.
- The directory that gotwampd creates for the API socket has mode 0750 under any umask, so that the group of the socket can reach it.
- The OTLP exporter over HTTPS opens a new connection after a failed request. It went on using a dead HTTP/2 connection.
- `export.otlp.endpoint` takes an IPv6 address with a zone, such as `[fe80::1%eth0]:4317`, with gRPC and with TLS. gotwampd passed the configuration check and then did not start.
- The cumulative sums of OTLP start anew when the clock is set back to before their start. They had a start time later than their time.
- The remote end of a TWAMP Full test has the port of the control connection in `control_port`. It was always 0.
- The table of a ping tells why the one-way delays are not valid. It said that the clocks are not synchronized also when the TAI offset was not known, an end did not tell its clock error or a delay was negative.
- A packet of the next window that is reflected before the last one of a window no longer turns a forward loss into a reverse one. The direction of the loss of that window is then reported as not known.
- A `gotwamp ping` that is interrupted before any packet could be sent tells the cause. The exit status stays 130.
- `gotwamp ping` says that gotwampd did not answer within `--rpc-timeout`, as the other commands do, and not that the test was canceled.

### Security

- Go 1.26.9 (`go` directive) and golang.org/x/net v0.61.0: fixes GO-2026-6607 (crypto/tls), GO-2026-6608 (net/textproto), GO-2026-6611 / 6612 / 6613 / 6617 (net/http and the HTTP/2 framer that gRPC uses).
- Go 1.27.4 (`go` directive): fixes GO-2026-6809 (crypto/x509) and GO-2026-6859 (net/http).
- Go 1.27.5 (`go` directive): fixes GO-2026-7037 (net/http, mime/multipart), GO-2026-7038 (encoding/json), GO-2026-7039 (mime/multipart), GO-2026-7051 (net/http) and GO-2026-7052 (net/http/internal/http2), which govulncheck reported as called.
- `google.golang.org/grpc` v1.85.0: carries the fix for GO-2026-6443 (the affected path was not called). govulncheck reports nothing.
- `golang.org/x/net` v0.64.0 (with `golang.org/x/sys` v0.50.0 and `golang.org/x/text` v0.44.0): fixes GO-2026-7051, which the HTTP client of the OTLP exporter made reachable.
- An unknown KeyID now takes the same key derivation as a wrong passphrase, so the response time no longer reveals which identities exist.
- A client that sends nothing after the Server Greeting now holds a connection slot for 30s (`setup_timeout`) instead of SERVWAIT (900s); `max_connections_per_source` can limit one address further.
- Documented how two TWAMP Full reflectors can be made to loop, and how `sender_address: peer` or the authenticated and encrypted modes prevent it (SPEC §6.6, §12.3).

- A client that may only read (`read_only_names`, or anyone who may open the socket) could make gotwampd use gigabytes: 32 `WatchResults` streams of 1,024 session names each took 3.6 GiB and 33,000 goroutines, and slowed every result. A stream is one subscription with a bounded buffer now (69 MiB and 188 goroutines in the same test).
- The reflectors answered a packet whose source was forged to be a broadcast address, so that every host of the link got the reply. Test sockets may no longer send to broadcast addresses.
- A Full reflector decrypted and authenticated a packet before it looked at its source, so anyone who knew the port could make it do that work. The source is checked first, as SPEC §6.4 orders the steps.
- Many copies of one test packet cost the sender time that grew with their square (100,000 copies: 2.3 s), which a peer or someone forging its replies could use to slow a measurement. The copies are kept in a set.
- New tests bound the amplification of the Light and Full reflectors over every format, extension, TLV set and length: one reply at most, and never longer than the larger of the request and the header, except where SPEC §6.4 says so (DSCP and ECN Monitoring with Reflect Octets, without Symmetrical Size).

- Keys files, `export.otlp.headers_file`, the OTLP client key and the key of the API's certificate are checked on the open descriptor they are read from. Before, the mode was checked by path and the file opened again, so that a file exchanged in between was read unchecked (PLAN §11 #46).
- The text output of `gotwamp` escapes control characters and octets that are not UTF-8 in labels, names, addresses and messages (`\x1b`, `\u009b`), so that text from gotwampd, a peer or a file cannot act on the terminal or pass for lines of the output. The JSON output writes them as `\uXXXX` (docs/ops/output.md).
- One client can no longer take every session slot of a Full reflector or every flow of a Light reflector, where the new limits per source are set, and a host with an IPv6 /64 no longer passes a limit per source by changing its address.
- SQLite store: a corrupt result row that would unpack to more than 1MiB is skipped with a warning. A row of 65 kB could be made to unpack to 64 MiB.

- A reflector drops a packet whose source is an address of its own host with the port of one of its listeners (drop reason `loop`). One such forged packet made it answer itself, or one listener answer the other, without end.
- The TWAMP-Control server refuses a Receiver Address that is multicast, broadcast or the wildcard address with Accept 3. A multicast one opened the test socket on every address of the host, and could take the packets of another UDP service that shares its port.
- One API request can no longer make gotwampd use gigabytes of memory: lists of extensions and STAMP TLVs that are too long are refused at once, and a validation error lists at most 1,000 problems. A client with read-only access could do this.
- gotwampd limits the RPCs in progress on one connection, and the open gRPC reflection streams of all clients together to 32.

[Unreleased]: https://github.com/Akkanbe/gotwamp/compare/v0.9.0...HEAD
[0.9.0]: https://github.com/Akkanbe/gotwamp/releases/tag/v0.9.0
