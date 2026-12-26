# gotwamp Implementation Plan: History

The finished milestones of [PLAN.md](PLAN.md) §6, as they stood when the value phase began: the tasks, the DoD, and the
Result or Status block of each. They moved here on 2026-12-26 (v0.11 of the plan), so that the plan opens with the work
that is still to do. Nothing here is updated any more: what M0–M7 and N1–N7 left open is carried by P1–P5 in the plan,
and the table at the start of its §6 says where. Section numbers (§6, §8, §11) are those of PLAN.md.

## Milestones M0–M7 (2026-10-04 to 2026-10-05)

### M0: Project foundation (S)

- **Tasks**: `go mod init`, directory skeleton, Makefile, `buf` configuration and empty proto, golangci-lint / govulncheck configuration, GitHub Actions (build / test / lint), LICENSE, README, ADR template, CLAUDE.md (development conventions)
- **Deliverables**: an empty repository on which CI is green
- **Definition of Done (DoD)**: `make build test lint proto` succeeds locally and in CI
- **Result (2026-10-04)**: Makefile, golangci-lint / declscope / buf configuration, the `gotwamp.v1` proto with generated code, the GitHub
  Actions workflow, LICENSE, README, CHANGELOG and the first ADRs.
  - Locally: met. `make build test lint` passed on 2026-10-04 and again on 2026-10-14 (lint includes `buf lint`). A separate `make proto`
    run is not recorded; the CI `proto` job checks that the generated code is up to date.
  - In CI: not met. No GitHub Actions run has been recorded (the CI jobs are now in `.github/workflows/ci.yml`; see "Next phase", N2)
  - 2026-12-26: met in CI. The scheduled `ci.yml` has passed on `main` 14 times in a row since 2026-12-12

### M1: Protocol core (M)

- **Tasks**:
  - `internal/twamp/wire`: encode/decode of Server Greeting / Set-Up-Response / Server-Start / Request-TW-Session / Accept-Session / Start-Sessions / Start-Ack / Stop-Sessions (Unauth. Fields for Auth/Encrypted are also kept in the types, with HMAC zero-filled)
  - encode/decode of Sender / Reflector test packets (Unauth format). For the Auth/Encrypted formats, only types and size constants are defined up front
  - `ntptime`: `time.Time` ⇔ NTP 64-bit conversion (1900 epoch, 2036 era rollover, monotonicity)
  - `errest`: Error Estimate computation (S/Z/Scale/Multiplier) and decoding (conversion to seconds)
  - Modes / Accept / Command constants and IANA-registered values
  - `stats`: computation of RTT / one-way delay / IPDV / PDV / loss / reorder (RFC 4737) / duplicate, percentile
- **Deliverables**: unit tests (golden byte sequences), fuzz tests, known-input tests for `stats`
- **DoD**: all golden vectors derived from RFC figures match, and fuzzing of the decoders runs for 10+ minutes without crashing. tshark correctly interprets generated packets as TWAMP
- **Result (2026-10-04)**: `wire` (every control message and the Unauthenticated test packets), `ntptime`, `errest` and `stats`. Coverage:
  wire 100%, ntptime 100%, errest 95.8%, stats 99.6% (99.7% after the quality gate added two missing tests).
  - Golden vectors: met. The 14 golden files of M1 match in both directions (encode and decode); M7 added more.
  - Fuzzing: partly met. The quality gate ran 12 decoder targets for about 61 seconds each: 12.2 minutes in total, about 22.6 million
    executions, no crash. No decoder target has run for 10 minutes on its own. Only the control server's `FuzzServerConn` has
    (2.67 million executions, no crash).
  - tshark: not met. tshark is not installed on the development host. `TestFullDecodedByTshark` (test/component) exists but has never run,
    and its dissector field names were written from memory
  - 2026-12-26: the fuzz targets number 28 and `fuzz.yml` runs each for 10 minutes nightly (first run pending); a 20-second run of each
    found one crash, in `config.Parse` (fixed, N2). `TestFullDecodedByTshark` was fixed on CI runners on 2026-11-15 and passes in the
    development container

### M2: TWAMP Light (the first end-to-end working form) (L)

- **Tasks**:
  - `tstamp`: UDP socket abstraction (user-space timestamp version). Setting IP_TTL/IPV6_UNICAST_HOPS=255 and IP_TOS/IPV6_TCLASS, receiving IP_RECVTTL/IPV6_RECVHOPLIMIT and IP_RECVTOS/IPV6_RECVTCLASS
  - `reflector`: Light reflector (multiple listeners, flow table and per-flow sequence, DSCP reflection, TTL reflection, ACL, flow expiry equivalent to REFWAIT)
  - `sender`: Session-Sender loop (send schedule based on absolute time, receive matching, timeout determination, per-run aggregation)
  - `daemon`: minimal `gotwampd` (config loading, reflector role, gRPC `RunTest` streaming, `GetStatus`)
  - `cli`: `gotwamp ping` (streaming display of per-packet lines + final summary, `--json`), `gotwamp status`
- **Deliverables**: `gotwampd` (reflector) ⇄ `gotwamp ping --light` works over loopback and netns
- **DoD**: integration tests that inject delay/loss/duplication/reordering with netem produce the expected statistics. Light measurement works against the SR Linux STAMP session-reflector (if the feature is enabled in the container), and gotwampd's Light reflector replies to packets from the SR Linux STAMP sender
- **Result (2026-10-04)**: `tstamp` (user space), `clock`, the Light reflector (flow table, per-flow sequence, ACL, rate limit, DSCP and TTL
  reflection), the sender loop, and a minimal daemon and CLI. The real binaries ran `gotwamp ping --light` over IPv4 and IPv6 loopback with
  every packet answered.
  - netem tests: not met. They exist (`test/component`, build tag `integration`) but have never run. The development host has no root, no
    passwordless sudo and no unprivileged user namespaces, and no CI run has been recorded.
    - Related, but not this suite: on 2026-10-14 the docker compose staging (§3) ran tc / netem inside its containers, and the statistics
      followed the impairments. Examples: delay 10ms ± 2ms gave a Light RTT of 10.27ms, and 10% loss gave 98 of 1000 lost.
  - SR Linux STAMP: not met. SR Linux v26.7.2 was started alone in Docker:
    - The default models (7220 IXR-D3L and D2L) have no `/oam` tree, so neither the STAMP reflector nor the TWAMP server could be enabled.
    - The service-provider models did not finish booting without containerlab, which is not available on the development host.
  - 2026-12-26: the netem tests run in the CI `component` job, which is green on `main`; its logs do not list the tests, so the direct
    proof waits for the strict run (N2). SR Linux: still not met (N3)

### M3: TWAMP Full (control protocol) (L)

- **Tasks**:
  - `control/client`: Control-Client state machine (Greeting → Set-Up-Response → Server-Start → Request-TW-Session → Accept-Session → Start-Sessions → Start-Ack → measurement → Stop-Sessions), per-stage timeouts, Modes evaluation, error formatting
  - `control/server`: Server (TCP 862 listener, per-connection state machine, SERVWAIT, Modes=0 refusal handling, ACL, connection and session count limits, Receiver Port allocation and port range configuration)
  - `reflector`: Full-mode Session-Reflector (UDP socket bound to the session, source validation and NAT relaxation option, REFWAIT, cleanup on Stop-Sessions / disconnect)
  - `sender`: Full-mode run (one control connection per run, pre-binding and announcing the Sender Port, defaults and overrides for Request fields)
  - CLI: make Full the default for `gotwamp ping <host>`, Light with `--light`
- **Deliverables**: bidirectional interop of perfSONAR `twping` → `gotwampd` reflector and `gotwamp ping` → perfSONAR `twampd`. If possible, bidirectional with vJunos-router's RPM TWAMP client/server as well
- **DoD**: bidirectional interop tests with perfSONAR run automatically in CI (Docker) and succeed. Also succeeds against the SR Linux TWAMP Full server (if enabled) and vJunos-router's RPM TWAMP server/client. Wireshark correctly interprets both control and test traffic
- **Result (2026-10-04)**: the Control-Client and Server state machines, the Full Session-Reflector, the sender's Full run, and Full as the CLI
  default.
  - Tests: real-socket loopback over IPv4 and IPv6 (50 of 50 packets). Robustness tests: `FuzzServerConn` for 10 minutes, slow clients,
    limits.
  - perfSONAR in CI: partly met. The interop suite (built in M6) passes in both directions against perfSONAR testpoint 5.2.6 in Docker,
    run locally with `make interop`:
    - gotwamp → twampd: 8 cases; twping → gotwampd: 10 cases. Each case sends 100 packets with no loss.
    - M7 added the authenticated modes. The last full run with `INTEROP_CLI=1` passed on 2026-10-14.
    - An intermittent loss seen with twping was traced to the reflector enforcing the Start Time. It is off by default since then (SPEC
      CMP-26).
    - The nightly workflow (`interop.yml`) exists, but no run has been recorded.
  - SR Linux / vJunos-router: not met. Neither has been run. SR Linux: see M2. The vJunos-router configuration
    (`deploy/containerlab/configs/vjunos.set`) follows the vendor documentation but is unverified, because containerlab is not available.
  - Wireshark: not met (see M1, tshark)
  - 2026-12-26: `interop.yml` has passed every night since 2026-12-10, so the perfSONAR clause is met in CI. Wireshark: see M1.
    With the changes of 2026-12-26 (the default padding of 64 for A / E, `--direct`), the suite was run once in Docker on the
    development container against perfSONAR testpoint, over IPv4 only (the container has no IPv6): every IPv4 case of the Go tests
    passed in both directions, and so did `run.sh` with I-01, I-02, I-05 and I-06, the `--direct` cases included (100 packets each,
    none lost). The IPv6 cases wait for the nightly run
    SR Linux / vJunos-router: still not met (N3)

### M4: Measurement accuracy (M)

- **Tasks**:
  - `tstamp`: implementation of SO_TIMESTAMPING (RX: SCM_TIMESTAMPING, TX: MSG_ERRQUEUE + OPT_ID/OPT_TSONLY), capability detection and automatic fallback, setting `timestamping: auto|kernel|userspace`
  - `clock`: sync determination (S bit) and maximum error (maxerror) via adjtimex, reflected in Error Estimate
  - Improving send-loop accuracy (absolute deadlines, buffer pool, eliminating allocations on the hot path), GC tuning guidelines
  - Validity determination for one-way delay (shown as valid only when S=1 at both ends)
- **Deliverables**: accuracy evaluation report (error over loopback / veth + netem, kernel vs userspace comparison)
- **DoD**: median RTT error under 50µs against veth + netem 10ms delay (with kernel timestamps, as a guideline). Tests exist for the fallback path
- **Result (2026-10-04)**:
  - Delivered: SO_TIMESTAMPING on receive and transmit (T1'), `auto` / `kernel` / `userspace` with automatic fallback, and the adjtimex sync
    state (S bit) and maximum error. The packet path has no allocations (0 B/op, about 0.9µs per packet).
  - Fallback tests: met. Failures of each setsockopt are injected, and the loopback tests run both kernel and user space timestamping on
    IPv4 and IPv6.
  - Accuracy report: partly met. It was measured on loopback only (QEMU VM, 4 vCPUs) and kept in the development report; there is no
    accuracy document in docs/.
    - User-space timestamps make the RTT about 12–20µs longer than kernel timestamps. Medians over 5 runs: receive 7.3–17.5µs, transmit
      4.0–5.5µs.
    - The worst cases were 4.3ms on receive and 0.57ms on transmit (garbage collection and scheduling).
  - Median RTT error < 50µs on veth + netem: not measured. It needs root for veth and netem (N2)
  - 2026-12-26: `TestAccuracyVethNetem` and docs/ops/accuracy.md exist. On a bare veth the median error is 3.3–3.7µs with kernel
    timestamps and 32–33µs with user-space timestamps (N2 has the table). The netem figures wait for the first CI run

### M5: Continuous monitoring daemon features (L)

- **Tasks**:
  - `config`: monitoring session definitions (periodic / continuous), default inheritance, validation, reload via SIGHUP / gRPC with diff application
  - `schedule`: per-session scheduler, startup jitter spreading, prevention of overlapping runs
  - `store`: ring buffers for run summary / window summary, queries for recent statistics
  - `export/prom`: metric definitions (histograms + recent-summary gauges + counters + runtime info), `/metrics` `/healthz`
  - `export/jsonl`: summary / packet record output, rotation (size / daily)
  - gRPC: `CreateSession/UpdateSession/DeleteSession/ListSessions/GetSession/StartSession/StopSession/GetSessionStats/WatchResults`
  - CLI: `gotwamp session ...`, `gotwamp stats`, `gotwamp config validate|reload`
- **Deliverables**: a daemon that continuously measures multiple destinations defined in the configuration file and can be visualized in Grafana
- **DoD**: 100 sessions × 10pps run continuously for 24 hours with no memory/goroutine leaks (soak test). Configuration reload does not interrupt unrelated sessions
- **Result (2026-10-04)**:
  - Delivered: configuration with reload by difference, scheduler, result store, Prometheus and JSON Lines exporters, the session RPCs and
    the CLI, and the soak harness (`make soak`) with goroutine leak checks.
  - Reload: met. A 500-packet run carries on through a reload of other sessions (`TestReloadAppliesDifferences`).
  - 24-hour soak: not met. It was planned as a manual run (`make soak SOAK_SESSIONS=100 SOAK_DURATION=24h`) and has not been carried out.
    Shorter runs at 100 sessions × 10pps passed with no loss and no leaks:
    - 10 minutes, on 2026-10-04: 502,930 packets. Goroutines stayed at 222–227 and RSS at 56–64MiB, using 23% of a core. Goroutines and file
      descriptors returned to their starting values after the stop.
    - 2 × 30 minutes, on 2026-10-05: one run with the memory store and one with SQLite. RSS was at most 84MiB, using 26–27% of a core, and
      memory was flat after the result history filled.
    - CI runs a short soak: 20 sessions × 10pps for 60 seconds.
  - Scale (NFR-03): the sender side is met; the reflector side is not shown.
    - Sender: 100 sessions × 10pps use 23–27% of one core.
    - Reflector, 10,000 pps with no loss: 11 of 17 runs (10 seconds each, one of 60 seconds) lost nothing; the others lost 0.37–10.2%.
    - Every loss was a receive-buffer overflow while other users kept the host's CPU busy: `rmem_max` 212,992 gives about 44ms of buffering
      at 10k pps.
    - The reflector itself used about 20% of a core, with no allocations per packet.
  - 2026-12-26: NFR-03 is met on the reflector side: 10,000 pps for 60 seconds, 600,000 of 600,000 reflected (N7). The 24-hour soak
    is still not run

### M6: Operability, distribution, interop suite (M)

- **Tasks**:
  - systemd unit (dedicated user, `AmbientCapabilities=CAP_NET_BIND_SERVICE`, hardening), Dockerfile, goreleaser, deb/rpm
  - containerlab topologies (perfSONAR / SR Linux / vJunos-router / optionally XRd, CSR1000v, SONiC, VyOS) and `make interop`
  - Operations documentation (configuration reference, metrics list, example Grafana dashboard, troubleshooting)
  - Release v0.1.0
- **DoD**: pushing a tag produces each artifact, and the interop suite runs nightly
- **Result (2026-10-04, follow-ups 2026-10-05)**:
  - Delivered: the systemd unit, the container image (39.7MB, binds port 862 as nonroot), goreleaser and nfpm, the perfSONAR interop suite
    (`make interop`, `interop.yml`), the operations documents, the containerlab topology, the CI `component` and `soak` jobs, and ADRs
    0006–0009.
  - Artifacts on a tag: not met. goreleaser has run only as a local snapshot, and no workflow runs it on a tag (N1). No container registry
    is configured.
    - The snapshot built tar.gz, deb and rpm for both architectures, plus checksums. The deb installed on Debian 12 and the rpm on
      Rocky Linux 9.
    - The snapshot binaries reported `commit none`.
    - The systemd unit has not been started under a real systemd.
  - Nightly interop: not verified. `interop.yml` is scheduled, but no run has been recorded. Update (2026-12-26): it has run 72 times,
    every night since 2026-12-10 with success.
  - Release v0.1.0: not done. There is no tag, and CHANGELOG.md keeps everything under "Unreleased". The steps above (a release workflow and
    green CI) come first (N1, N2)
  - 2026-12-26: `release.yml` runs goreleaser on a `v*` tag and publishes the image to ghcr.io (ADR 0017); no tag has been pushed. The
    snapshot's `commit none` was goreleaser's placeholder for a tree without a commit (the snapshot predates the first commit), not a
    configuration fault. The nightly interop runs and passes. The CI `package` job starts the unit under systemd (passed on 2026-12-26, run 51905574610: active, `gotwamp status` answers, port 862 bound with CAP_NET_BIND_SERVICE only)

### M7 (later): Extensions

Priorities are revisited based on usage.

1. Authenticated / Encrypted modes (RFC 4656 key derivation, AES-CBC, HMAC-SHA1, RFC 5618 Mixed), a keys file equivalent to `twampd.pfs`, authenticated interop with perfSONAR
2. RFC 6038 Reflect Octets / Symmetrical Size, RFC 7750 DSCP/ECN monitoring, RFC 5938 Individual Session Control
3. STAMP (RFC 8762) base packet compatible reflector / sender mode
4. Hardware timestamping (SOF_TIMESTAMPING_RX/TX_HARDWARE, PHC)
5. Exposing gRPC over TCP + mTLS (remote management), OTLP export
6. Whether to have a daemon-independent CLI mode (`gotwamp ping --direct`)
7. Result persistence (SQLite, etc.), long-term history

**Result (2026-10-04 to 2026-10-05)**: items 1, 2, 3, 4 and 7 are implemented and wired into the daemon and the CLI (SPEC 0.3 and 0.4). Item 5 is
half done (mTLS yes, OTLP no), and item 6 is not done. Update (2026-12-26): OTLP export and item 6 are done; see rows 5 and 6.

| # | Item | Status | How it was verified | What remains |
|---|------|--------|---------------------|--------------|
| 1 | Authenticated / Encrypted / Mixed, keys file, authenticated interop with perfSONAR | Done (ADR 0011) | Key derivation, AES-CBC and HMAC match vectors made independently with Python / openssl. Loopback tests. perfSONAR in both directions: A / E / M × IPv4 / IPv6 × padding 27 and 1000, and a wrong key refused | TWAMP Light authentication and RFC 7717 are not supported. A / E default to padding 64 since 2026-12-26 (ADR 0015) |
| 2 | RFC 6038, RFC 7750, RFC 5938 | RFC 6038, RFC 7750 (Light and Full) and RFC 5938: done (RFC 7750 in Full on 2026-12-26) | Golden files from the RFC figures and independent A / E vectors, negotiation tests, loopback tests (measured lengths), daemon and CLI tests, `FuzzServerConn` | perfSONAR does not support these extensions, so they are untested against other implementations (N3). The RFC 7750 layouts agree with the RFC Editor's text (§11 #18); the padding bound with Reflect Octets is the 27 + L of RFC 6038 (§11 #19). An ISC Stop-N cannot ask to discard results |
| 3 | STAMP base-packet reflector / sender | Done: base packet and the RFC 8972 SSID (ADR 0012) | Golden files, loopback and daemon tests | TLV processing and STAMP authentication are out of scope. Untested against other implementations, SR Linux included (N3) |
| 4 | Hardware timestamping | Implemented and wired; not verified on hardware (ADR 0014) | A fake ioctl for the code paths. The real ioctl on loopback falls back to kernel timestamps. The development host's virtio NIC has no PHC | Verification on a NIC with a PHC. Timestamps rejected by the PHC guard are exported since 2026-12-26 (`gotwamp_timestamping_hardware_rejected_total`, N6) |
| 5 | gRPC over TCP + mTLS; OTLP export | mTLS: done (ADR 0010). OTLP: done on 2026-12-26 (ADR 0018, N4) | `TestRemoteAPI` and the CLI tests on loopback. The CLI with `--server` and certificates made with openssl. A test between two hosts was not run. OTLP: an in-process receiver in the tests, and a real OpenTelemetry Collector v0.167.0 run locally | The Docker staging scenario `otlp.sh` passed against real containers on 2026-12-26 (IPv4 only, N4). A test between two hosts was not run |
| 6 | Daemon-independent CLI (`gotwamp ping --direct`) | Done on 2026-12-26 (ADR 0019, N5) | `TestDirectMatchesDaemon`: 27 cases compare the output, the JSON shape and the exit status with and without the daemon. The real binary as an unprivileged user | The perfSONAR `--direct` cases of `run.sh` and the IPv6 case have not run |
| 7 | Result persistence (SQLite) | Done (ADR 0013) | Contract tests shared with the memory store, the 30-minute soak, `gotwamp stats --since` reading back to the retention. The fixes of Codex review round 4 (lock order, cache bound, recovery after a failed commit) have regression tests | Per-packet records stay in memory only. No test of disk failure or power loss |

Also left from M7: the configuration key `reflector.control.enforce_start_time` (SPEC CMP-26) is not wired; the reflector's default (no
enforcement) applies (N1).
Update (2026-12-26): the key is wired (config, daemon, a daemon-level test), and the HMAC-mismatch and rejected-timestamp counters of rows 1
and 4 exist (ADR 0016).

## Next phase N1–N7 (from 2026-10-14)

Ordered by priority. Each item closes DoD clauses that §6 lists as not met.

Each item ends with a **Status (2026-12-26)** block (v0.3 of this plan). "Unverified" means written but not yet run where it has to run;
the block names the workflow or job that will show it. The work of 2026-12-26 was done in a development container: 4 vCPUs, root,
netns and veth, Docker; no IPv6, no netem qdisc, no systemd.

### N1: Preparing the v0.1.0 release

- **Tasks**:
  - A release workflow that runs goreleaser on a `v*` tag, with the Go version of `go.mod` (the snapshot was built with Go 1.27.1 and
    reported `commit none`)
  - Decide where the container image is published, and publish it from the same workflow
  - Wire `reflector.control.enforce_start_time` (SPEC CMP-26, Appendix A), or remove the key from SPEC
  - Update `google.golang.org/grpc` to v1.85.0 or later once it is released (GO-2026-6443): done 2026-11-14 (v1.85.0)
  - Install the deb on a host with systemd: `systemctl enable --now`, binding port 862 with CAP_NET_BIND_SERVICE only, adjtimex under
    the unit's `SystemCallFilter`
  - Move the CHANGELOG "Unreleased" section to `[0.1.0]`
- **DoD**: a pre-release tag (e.g. `v0.1.0-rc.1`) produces the tar.gz, deb, rpm, checksums and the container image from CI. The binaries
  report the tag's version and commit. The packaged unit starts under systemd and the daemon answers `gotwamp status`

- **Status (2026-12-26)**:
  - Release workflow: done, unverified on GitHub. `release.yml` makes a draft release with goreleaser, fails unless the amd64 binaries
    report the tag and the commit, builds and pushes the image, and publishes the release last (docs/ops/release.md). Locally:
    `goreleaser check`, a snapshot, and a clone tagged `v0.1.0-rc.1` whose binaries report `v0.1.0-rc.1` and the commit
  - Container image: decided, `ghcr.io/akkanbe/gotwamp`, amd64 and arm64, `latest` only for releases that are not pre-releases
    (ADR 0017). Unverified until a tag is pushed. A new ghcr.io package starts private: it has to be made public once
  - `enforce_start_time`: done. Wired through the configuration and the daemon, with a daemon-level test
  - grpc v1.85.0: done (2026-11-14)
  - The deb under systemd: done as the CI `package` job (install, `enable --now`, `gotwamp status`, port 862 and its owner, the
    capability sets, a journal check for adjtimex and seccomp failures, removal); unverified until its first run. Locally the daemon
    from the deb ran as `nobody` with CAP_NET_BIND_SERVICE only, and every system call it made is in the unit's filter
  - CHANGELOG: not done on purpose. "Unreleased" moves to `[0.1.0]` when v0.1.0 is tagged, not for the release candidate
  - Decisions due before v0.1.0 (§11): #2 A / E default padding 64 (ADR 0015), #11 drop and discard reasons (ADR 0016), #12 the registry
    (ADR 0017). All done
  - Release dry run (2026-12-26, development container): `goreleaser check` and `actionlint` are clean. With a local tag `v0.1.0-rc.1`
    (deleted afterwards, never pushed) `goreleaser release --skip=publish` built the tar.gz, deb and rpm for amd64 and arm64 and the
    checksums. The deb's version is `0.1.0~rc.1`, which sorts below `0.1.0`. The version check of `release.yml` passes on the amd64
    binaries (`v0.1.0-rc.1 (commit …)`). The image push, the draft release and the rpm metadata remain for the first real run
  - DoD: not met yet. Remaining: push `v0.1.0-rc.1` (the maintainer's action), the first run of `release.yml` (the `package` job passed on 2026-12-26, run 51905574610),
    and making the ghcr.io package public
### N2: Stabilizing CI

- **Tasks**:
  - Run every job of `ci.yml` and `interop.yml` on GitHub runners and fix what fails. These would be the first runs of the netem
    component tests and of `TestFullDecodedByTshark`; fix the tshark field names if they are wrong
  - Measure the M4 accuracy on the runners: veth + netem 10ms with kernel timestamps; record the RTT error (median and p99)
  - Nightly fuzzing: `-fuzztime=10m` for each decoder target
  - Find and fix flaky tests (rerun with `-count`)
  - Tag v0.1.0 once N1 and this item are done
- **DoD**:
  - `ci.yml` passes on `main` 10 times in a row without reruns
  - `interop.yml` passes 7 nights in a row
  - Every decoder target fuzzes 10 minutes without a crash
  - The tshark test passes
  - The M4 measurement is recorded. A median error of 50µs or more is explained, or the guideline is revised
  - v0.1.0 is released

- **Status (2026-12-26)**:
  - Runs on GitHub: on `main`, the scheduled `ci.yml` has passed 14 times in a row since 2026-12-12, and `interop.yml` every night since
    2026-12-10. Of the 72 scheduled CI runs before that, 28 failed, most on vulncheck or component. These counts are for the code before
    the changes of 2026-12-26 and must hold again after they are merged
  - Component and tshark tests: the old logs cannot prove that they ran, because the job printed only `ok` (the indirect evidence is
    strong: netem loaded, the tools installed, and the same job failed inside these tests before their fixes). `-component.strict` now
    turns a skip for a missing tool or privilege into a failure, and the job lists every test. Verified on 2026-12-26 (run 51905574610): 19 tests passed and none was
    skipped, `TestFullAcrossNetem` (IPv4 and IPv6) and `TestFullDecodedByTshark` among them
  - M4 accuracy: `TestAccuracyVethNetem`, `make accuracy` and docs/ops/accuracy.md are done. Measured in the development container on a
    bare veth, on a busy machine (median / p99 error): Light kernel 3.7 / 14.1µs, Full kernel 3.3 / 5.6µs, Light user space
    32.3 / 74.2µs, Full user space 33.2 / 71.9µs. The veth + netem 10ms figures come from the first `component` run with the
    test (2026-12-26, run 51905574610, GitHub-hosted runner; in docs/ops/accuracy.md): with kernel timestamps a median error of 15.3µs
    (Light) and 15.1µs (Full), p99 77.4µs and 27.7µs; with user-space timestamps a median of 45.6µs and 45.3µs. The 50µs guideline
    of M4 and NFR-01 is met
  - Nightly fuzzing: `fuzz.yml` and `make fuzz` are done, 28 targets, one job each. Unverified until its first run. A 20-second run of
    each target found one crash: `config.Parse` on an empty item of `sender.sessions`, which crashed gotwampd at startup. Fixed, with
    the input kept as a regression case
  - Flaky tests: three found and fixed, all checks made before the far end had finished: `TestSTAMPLoopback` (failed in CI on 10-14,
    10-18 and 10-22), `TestShutdownStopsFullSessions` (11-10) and `TestReflectorService` (2 of 60 runs locally)
  - Lint: plain `declscope ./...` does not see the files behind the build tags `soak`, `load`, `integration` and `interop`. They are
    clean when run with the tags; CI does not run that yet
  - DoD: 10 CI runs and 7 interop nights in a row: met for the code before 2026-12-26. Fuzzing 10 minutes per target: not yet (first
    `fuzz.yml` run). tshark test: passes (directly in the development container, in CI by the evidence above). M4 measurement: not yet
    (first `component` run). v0.1.0: not released
### N3: Interoperability with real devices

- **Tasks**:
  - Deploy `deploy/containerlab/gotwamp-interop.clab.yml` on a host with containerlab and root
  - SR Linux: check `info from state system features` on the service-provider model (`ixr-x1b`), and verify `configs/srl.cli`
  - vJunos-router: obtain the image and verify `configs/vjunos.set`
  - Run cases I-05, I-06, I-09, I-10 and I-12 (§8.3). Where a peer supports them, test STAMP, RFC 6038 and RFC 5938 too
  - Record the results and the differences in docs/ops/interop.md and SPEC §11.3, and add compatibility knobs where needed
- **DoD**:
  - The SR Linux and vJunos-router clauses of M2 and M3 are met. Where a feature is missing from the container image, that is recorded
    with the evidence
  - The CHANGELOG TODO on real-device interoperability of STAMP, RFC 6038 and RFC 5938 is closed, or narrowed to named devices

- **Status (2026-12-26)**: not done.
  - SR Linux: a second attempt on 2026-12-26 pulled the image (26.7.2-519) and deployed a two-node lab (gotwamp and `srl`, type
    `ixr-x1b`) with containerlab v0.83.0, but SR Linux does not start in the development container: that container's capability
    bounding set has no CAP_SYS_RESOURCE, which `sr_app_mgr` and four more SR Linux binaries require (`Operation not permitted`; with
    the capability taken off the files, `sr_app_mgr` exits with "Insufficient permissions to run this program!"). So `configs/srl.cli`
    and the `/oam` tree of `ixr-x1b` are still unchecked. containerlab itself needed three local changes to get that far, all
    because of that container: no `/proc/modules`, no IPv6 sysctls, and an IPv4-only management network. The container also has no
    netem
  - vJunos-router: the image needs a download from Juniper with an account
  - Nothing in `deploy/containerlab` changed. The item needs a host with containerlab, root and unrestricted access to the images
### N4: OTLP export

- **Tasks**:
  - An exporter that implements `store.ResultSink` (ADR 0010), in the outer layers only
  - Configuration keys
  - SPEC: §1 lists OTLP as out of scope and §13 as deferred; update them, §9 and Appendix A
  - An ADR on the mapping of run and window summaries to OTLP
- **DoD**:
  - Run and window summaries reach an OpenTelemetry Collector in an automated test
  - A slow or unreachable collector never holds up a measurement; drops are counted
  - docs/ops/config.md and metrics.md are updated

- **Status (2026-12-26)**: done (ADR 0018, SPEC §9.11).
  - `internal/export/otlp` sends run and window summaries and failed and skipped runs as OTLP metrics, over gRPC or HTTP, with TLS /
    mTLS and headers from a 0600 file. It uses `go.opentelemetry.io/proto/otlp` directly, not the SDK. The metric names are those of
    `/metrics`; a test checks the parity. Any change to `export.otlp` takes a restart
  - DoD, collector in an automated test: met with an in-process OTLP receiver. In addition gotwampd ran against a real OpenTelemetry
    Collector v0.167.0 locally, over gRPC and HTTP. The Docker staging (`observability` profile, `scenarios/otlp.sh`) passed
    against real containers on 2026-12-26, all 19 checks, delivery and a collector stopped for 40 s included. That run was IPv4 only (the
    development container has no IPv6; `r1-light-v6` ran over IPv4) and used the binaries of `main` on an Ubuntu base image, because
    `deb.debian.org` is not reachable there
  - DoD, never holds up a measurement: met. `Publish` only counts and queues; a full queue drops the newest result and counts it;
    retries back off from 1 s to 30 s
  - DoD, documents: met (docs/ops/config.md, metrics.md, staging.md)
  - Not included: the delay histograms; `gotwamp status` does not show the exporter (§11 #15)
### N5: Deciding on `--direct`

- **Tasks**: an ADR that decides whether `gotwamp ping` gets a mode that runs without the daemon. It weighs the convenience for ad hoc use
  against duplicated wiring, the privileges needed for timestamping and port binding, and keeping the CLI a thin gRPC client
- **DoD**:
  - The ADR is accepted and §11 #5 is closed
  - If the answer is yes: `--direct` gives the same output and exit statuses as through the daemon, with tests

- **Status (2026-12-26)**: done; the answer is yes (ADR 0019, SPEC §10.5). §11 #5 is closed.
  - The code of one test run moved from `internal/daemon` to `internal/testrun`, which gotwampd and the CLI share; `ping` prints from
    one event source interface in both modes
  - DoD, same output and exit statuses: met. `TestDirectMatchesDaemon` compares 27 cases. The real binary ran as an unprivileged user
    with kernel timestamps
  - Flags: `--direct`, `--keys-file` (`GOTWAMP_KEYS_FILE`), `--timestamping auto|kernel|userspace`. The daemon's connection flags are
    refused with `--direct`. No config file is read, nothing is stored or exported, at most 100,000 packets
  - Unverified: the `--direct` cases added to `test/interop/perfsonar/run.sh` (next nightly `interop.yml`), and the IPv6 case
### N6: Hardware timestamping on a real NIC

- **Tasks**:
  - On a NIC with hardware timestamping and a PHC kept in step with CLOCK_REALTIME (phc2sys), follow docs/ops/troubleshooting.md §3
  - Compare RTT and the Error Estimate with kernel timestamping on the same path
  - Show the timestamps rejected by the PHC guard in metrics and logs
- **DoD**:
  - `gotwamp status` and `gotwamp_timestamping_mode` show `hardware` on that NIC
  - The comparison with kernel timestamping is recorded
  - The rejected-timestamp counter is exported
  - ADR 0014's assumptions are confirmed or revised

- **Status (2026-12-26)**: partly done.
  - The rejected-timestamp counter: done. `gotwamp_timestamping_hardware_rejected_total`, `GetStatusResponse.hardware_timestamps_rejected`,
    the timestamping line of `gotwamp status`, and a Warn log at most once a minute. Tested with synthetic control messages, not on a NIC
  - The other clauses (status shows `hardware` on a real NIC, the comparison with kernel timestamping, ADR 0014's assumptions): not
    done. No NIC with a PHC is available
### N7: 24-hour soak and load

- **Tasks**:
  - `make soak SOAK_SESSIONS=100 SOAK_DURATION=24h` with the SQLite store, on a host without other load. Record samples, e.g. every
    10 minutes (`-soak.sample=10m -soak.csv=…`)
  - Reflector load: 10,000 pps for 60 seconds with `net.core.rmem_max` raised (e.g. 8MiB)
  - Measure the send-interval accuracy (NFR-02), which the soak harness does not measure yet
- **DoD**:
  - M5's DoD is met: memory, goroutines and file descriptors stop growing once the result history is full, with no loss
  - NFR-03 is met: the reflector handles 10,000 pps for 60 seconds with no loss
  - NFR-02 is measured, and the results are recorded
- **Status (2026-12-26)**: partly done. The harnesses are written (docs/ops/performance.md). NFR-03 is met, NFR-02 is measured but
    not on a host that can show it, and the 24-hour soak is not run.
  - NFR-03: met. `make load` on 2026-12-26: 10,000 pps for 60 seconds over 10 flows, 600,000 of 600,000 reflected, 0 lost. The
    reflector used 11.7% of one core (11.7µs per packet) with 0.0011 allocations per packet. `rmem_max` 8MiB, SO_RCVBUF 2MiB in
    effect, a container with 4 vCPUs, host load 1.6
  - TWAMP Full under the same load (`make load LOAD_RUN=TestLoadFull`, no target of its own; 2026-12-26, load 0.0–0.6): each flow is
    a session set up over its own control connection. All three runs reflected 600,000 of 600,000 with 0.0009 allocations per
    packet: Light 12.3% of one core (12.3µs per packet), Full unauthenticated 22.3%, Full encrypted 23.6%. The difference to Light
    comes with the ten sockets, not with the Full path: with one flow, Full takes 12.2µs per packet and Light 13.2µs
  - NFR-02: the soak harness measures the send-interval error from T1 of consecutive packets (`-soak.interval-stats`,
    `-soak.max-interval-p99`). So far it was measured only on a loaded host (load average 6–27): p50 about 0.3ms, p99 1.4–4.2ms,
    above the 1ms bound. A 10-minute run on the same container
    with no other load (2026-12-26, 100 sessions × 10pps, SQLite; 505,807 intervals, every T1 a kernel timestamp) gave mean 330µs,
    p50 262µs, p99 1.016ms, max 5.9ms: not below 1ms, by a hair. The host itself is the limit here: a bare Go timer on an absolute
    100ms deadline wakes up late by 0.5–0.65ms at the median and 1.19ms at p99 in this VM, before any gotwamp code runs. NFR-02 is
    therefore neither met nor refuted; it has to be measured on a host whose timers are better than the bound (bare metal, or a VM
    with a high-resolution clock event device). The same run lost nothing of 508,852 packets and showed no growth trend
  - 24-hour soak: not run. The command needs no attendance now: the CSV is written as it goes, an interrupted run still reports, and
    growth is judged by the trend over the second half of the run
  - Finding: the harness history grew with the duration (370MiB of heap for 24 hours); it is capped at 120 results per session now.
    The product default had the same problem: `daemon.limits.result_history` 1440 with 100 sessions and a full history held at least
    254MiB of heap, against the RSS target below 200MiB of SPEC §12.1 (§11 #13)
  - Memory with full histories (2026-12-26): the history now keeps compact entries, about 1.44KiB per result instead of 1.86KiB. A
    50-minute soak with 100 sessions × 10pps, one-second windows and `-soak.history=1440` (memory store) filled every history after
    24 minutes (144,000 entries). From then on the live heap stayed at 211–216MiB and RSS at 437–464MiB, flat, with no loss in
    2,999,533 packets and about 20% of one core. Decision (the maintainer, 2026-12-26): the default stays 1440 and the target is
    restated as RSS < 80MiB + sessions × `result_history` × 3KiB (SPEC §12.1; 502MiB for this run). The soak test's default RSS
    limit follows the formula
  - Startup and shutdown on the real binary (2026-12-26, `cmd/gotwampd` tests): 0.16–0.18 seconds from process start to a
    `ListSessions` of 1,000 configured sessions, RSS 76–81MiB, a reload in 37–49ms, `--validate` in 35–42ms. After SIGTERM the
    process exits in 3–4ms with three reflected Full runs in progress, each ended with Stop-Sessions, and in 14–17ms with 1,000
    runs (NFR-05)
  - Finding, closed: gotwampd had no read-buffer setting; `reflector.read_buffer` and `sender.read_buffer` exist now (§11 #14)
