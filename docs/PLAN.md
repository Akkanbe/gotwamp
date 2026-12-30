# gotwamp Implementation Plan

| Item | Value |
|------|------|
| Version | 0.26 |
| Created | 2026-10-03 |
| Updated | 2026-12-30 |
| Target specification | [docs/SPEC.md](SPEC.md) v0.23 |
| Research notes | [docs/research/](research/) (RFC review / OSS implementation survey / vendor implementation survey) |

Version history:

| Version | Date | Summary of changes |
|----|------|----------|
| 0.1 | 2026-10-03 | Initial version (draft) |
| 0.2 | 2026-10-14 | Records where the project stands after M0–M7 and the publication on GitHub. §6: the status of each milestone (dates, each DoD clause met or not, and why), the status of each M7 item, and a new plan for the next phase (N1–N7, each with a DoD). §11: the open questions updated (publication, persistence, remote management and others). §3 and §5: the deliverables and the repository layout match the actual tree (`deploy/staging`, `internal/store/sqlite`, `docs/README.md`, …). §1.3 and §2 #10: notes on what has changed since the interview (M7 scope, documentation now in English) |
| 0.3 | 2026-12-26 | Records where the project stands after the first pass over the next phase (N1–N7). §6: dated notes (2026-12-26) on the milestone table and on the Result clauses that changed, M7 items 5 and 6 done, and a Status block for each of N1–N7 that takes its tasks and DoD clause by clause. §11: rows 2, 5, 9, 10, 11 and 12 closed (ADRs 0015–0019), rows 13–17 new. §3 and §5: the deliverables and the layout match the tree (`internal/testrun`, `internal/export/otlp`, `test/load`, `release.yml`, `fuzz.yml`, docs/ops accuracy / performance / release) |
| 0.4 | 2026-12-26 | Second pass of the day, after the first one was merged. §6: M7 item 2 (RFC 7750 in TWAMP Full) done; N7 status with the TWAMP Full load figures, the memory measurement with full histories, and the startup and SIGTERM measurements on the real binary. §11: rows 13, 14 and 15 closed, rows 18 and 19 new. §3 and §5: the real-binary tests of `cmd/gotwampd`, `make load LOAD_RUN=TestLoadFull`; the older load harness in `internal/reflector` is removed |
| 0.5 | 2026-12-26 | Third pass of the day: an independent review and a security review of the code merged on 2026-12-26, a release dry run and the staging OTLP run. The status paragraph and the N1 status record them. §11: row 19 decided, rows 20–23 new. Target specification v0.8 |
| 0.6 | 2026-12-26 | Fourth pass of the day: the two review findings left open (the size of the reflector session list, the number of API-created sessions) are implemented, and a review of the fixes of the third pass found four low-severity defects, fixed. §11: rows 22 and 23 decided, row 20 has a test of the loop, row 24 new. Target specification v0.9 |
| 0.7 | 2026-12-26 | Fifth pass of the day: the session list is paged and the default of `max_sessions` is 10,000 again; the API over TCP has a read-only level and re-reads its certificates on a reload; the release workflow signs the checksums and the image (not run yet); the search of OTLP error texts is bounded. The result-store change merged as #13 was reviewed after the merge. §11: rows 7, 17, 23 and 24 updated, row 25 new. Target specification v0.10 |
| 0.8 | 2026-12-26 | A plan for the phase after N1–N7, from an assessment of the repository for its users (people and AI agents), its generality, its standing among similar software and its coverage of the specifications. §6: the assessment and the new items P1–P5, each with tasks and a DoD; they take over what N1, N2, N3, N6 and N7 leave open. §8: free open-source peers that run in Docker (§8.1) and cases I-13 to I-15 (§8.3). §11: rows 26–29 new. §1.3: a note on the non-goals that P4 and P5 would revisit. No code changed |
| 0.9 | 2026-12-26 | §6 connects first use, measurement quality, peer profiles and agent access to P1–P5. §8 adds independent Light tests and tracks RFC requirements separately from evidence of interoperability. §11 adds open questions on result quality, delegated measurements, connection reuse and scale. |
| 0.10 | 2026-12-26 | First pass over the value phase, by agents working in parallel on the items that no open question of §11 gates. §6: Status blocks of P1, P2 and P3 (README and project files; getCUJO/twamp-light interoperability and pinned peers; negotiated features in results, required extensions and reason codes; the JSON Schema of the configuration and gRPC reflection). §8.5: the RFC inventory exists, with its totals. A second pass on the same day: the corrections the inventory called for, discarded replies in summaries with `selftest` and `doctor`, the exponential send schedule and twping's output formats, `capabilities` with the dry run and docs/ops/output.md, interface and VRF binding (P3); the evidence records of getCUJO/twamp-light, the generated compatibility table and captures (P2); RFC 8186 (P4). §11: rows 34–38 new. Target specification v0.11 |
| 0.11 | 2026-12-26 | Second pass over the value phase. §11: #34–#38 are decided (a rate limit for Full sessions, off by default; the passphrase and Reflect Octets checks stay; a key for the maximum Count; the JSON output is additive from v0.1.0 on, ADR 0022). §6: the read-only MCP server (P3 item 2, ADR 0020), peer profiles (P2, ADR 0021), and interoperability suites for nokia/twampy, stamp-suite and teaparty (P2: four independent peers). §8.5: new totals. The finished milestones M0–M7 and N1–N7 moved to [PLAN-history.md](PLAN-history.md). Target specification v0.12 |
| 0.12 | 2026-12-26 | Third pass over the value phase. §11: #25, #28 and #30 are decided (the per-packet records follow the latest summary; STAMP TLVs and sessions by SSID now, the authenticated mode later; thresholds with exit statuses of their own). §6: P3 item 1 (thresholds, without the comparisons) and the quality per metric are done; in P4 the STAMP TLVs and the sessions by SSID are done. Also since 0.11: `ping` takes its mode from the profile or `sender.defaults` (`--full`), and a Light test reports `unauthenticated` where it inherits a security mode |
| 0.13 | 2026-12-27 | §8.5: RFC 8762 and 8972 are in the requirement inventory, with a profile and totals of their own, and the STAMP runs are linked to the requirements they verify. §5: the interop suites share `test/interop/interoptest` |
| 0.14 | 2026-12-27 | Second pass of the day. §11: #31 is decided (ADR 0026) and the rest of #28 (ADR 0025). §6 P3 item 2: delegated measurements and `gotwamp mcp --allow-tests`. §6 P4: the STAMP authenticated mode, the HMAC TLV and `stamp_zero_ssid`; eight of the nine STAMP gaps of the inventory are closed or named as a deviation. §8.5: new STAMP totals. Target SPEC v0.14 |
| 0.15 | 2026-12-27 | Third pass of the day. §11: #32 is decided (ADR 0027); #27 and Kubernetes (§6 P3 item 6) are deferred. §6 P3 item 1: the comparisons (ADR 0028). §6 P4: shared control connections. Target SPEC v0.15 |
| 0.16 | 2026-12-27 | Fourth pass of the day. §6 P3 item 1: `dont_fragment` (ADR 0029) lifts the limit of the padding comparisons. Target SPEC v0.16 |
| 0.17 | 2026-12-27 | Fifth pass of the day, about evidence and not features. §6 P2: emirica/twamp-protocol verifies RFC 6038 and RFC 7750 in part, RFC 5938 is recorded as having no usable peer, and the nightly jobs of the peers are no longer unverified. §8.5: RFC 8186 and RFC 8545 have requirement files. §6 P3 item 1: `dont_fragment` on Linux 5.4 to 7.0 and over IPv6. §11: #39 is decided. Stale statements of §6 corrected. Target SPEC v0.17 |
| 0.18 | 2026-12-27 | Sixth pass of the day. §6 P3 item 1: a comparison in Full on one control connection (ADR 0031). §6 P3 item 2: delegated measurements bounded per client and by port (ADR 0030). §6 P2 and §8.5: evidence for RFC 8186 and RFC 8545, IPv6 with the peers, and no peer for RFC 6038 / RFC 7750 with a security mode. §11: #40 and #41 are decided. Target SPEC v0.18 |
| 0.19 | 2026-12-27 | Seventh pass of the day: an audit of the whole implementation for defects, performance and maintainability, with no new feature. The status paragraph says what it covered; §7 and §9: fuzzing runs nightly and the coverage limits are enforced; §11: rows 42–49 hold what the audit found and did not change, because it needs a decision. Target SPEC v0.19 |
| 0.20 | 2026-12-27 | Eighth pass of the day: §11 #42–#49, which the audit had left open, are decided and implemented, and the documents were compared with the implementation and corrected (§3, §4, §5, §7, §8.4 here). The status paragraph says what was done; §11: rows 50–52 hold what this pass found and left. Target SPEC v0.20 |
| 0.21 | 2026-12-28 | §11 #50–#52, which the pass of v0.20 had found and left, are decided and implemented; the two settings of the repository in #52 stay with the owner. The status paragraph says what was done; §11: row 53 holds what this pass found and left. Target SPEC v0.21 |
| 0.22 | 2026-12-28 | Second pass of the day: §11 #53 is decided point by point; five points are implemented, two stay as they are with a reason, and one was no defect. Target SPEC v0.22 |
| 0.23 | 2026-12-28 | Third pass of the day: the test strategy for a public repository (§7, §9, §11 #54). What was checked by hand before a pull request runs in CI for every pull request; a short mode for local work; the slow tests take half the time |
| 0.24 | 2026-12-28 | Fourth pass of the day: an audit of the whole implementation in two rounds before the first release, which is v0.9.0 and not v0.1.0 (§6 P1, §11 #26, #55), and what a public release needs beside the code (licenses of the linked modules, release notes from the CHANGELOG, a CHANGELOG with a section for the release). Target SPEC v0.23 |
| 0.25 | 2026-12-30 | v0.9.0 is released, after the release candidate v0.9.0-rc.1: the release workflow ran for both without a failure, and their files, signatures and images were verified (§6 N1). §11 #55: what waited for the release is done. The CI installs the rpm too, and leaves a slow package mirror |
| 0.26 | 2026-12-30 | Second pass of the day: the test that the conformance inventory names is checked for every entry that has one, by breaking the behaviour, and corrected where it did not fail (§11 #55). One defect found and fixed: the M flag of a STAMP sub-TLV |

Status as of 2026-12-26 in one paragraph: M0–M7 are implemented, OTLP export and `gotwamp ping --direct` included (they were the two
open M7 items). On `main`, the scheduled `ci.yml` has passed 14 times in a row since 2026-12-12 and `interop.yml` every night since
2026-12-10. The first pass over the next phase (N1–N7) was made on 2026-12-26 in a development container (4 vCPUs, root, netns and veth,
but no IPv6, no netem and no systemd): the code and the workflows of N1, N2, N4, N5 and N7 are written, and so is the code part of N6.
A second pass on the same day added RFC 7750 in TWAMP Full, the read-buffer settings, the exporters in the status, the TWAMP Full
load test and tests of the real binary (1,000 sessions, SIGTERM), and settled the memory target (§11 #13–#15). A third pass reviewed
that code: an independent review and a security review found no high-severity defect, and the findings that were fixed are listed in
the CHANGELOG (§11 #19–#23 hold the decisions and what stays open). A release dry run with the tag name `v0.1.0-rc.1` built every
artifact locally, with binaries that report the tag and the commit, and the staging OTLP scenario passed. A fourth pass paged the
reflector session list, capped the monitoring sessions (§11 #22, #23), and reviewed the fixes of the third pass: four low-severity
defects, fixed (CHANGELOG). A fifth pass paged the session list, added a read-only level and certificate reload to the API over TCP,
and signing to the release workflow (§11 #7, #17, #24; the signing is unverified until a tag is pushed). The result-store change
merged as #13 was reviewed after the merge, with no medium or high finding (§11 #25 held what it left open; decided and fixed on 2026-12-26). Nothing had been
released: the release workflow had not run on a tag. N3 (real devices), the real-NIC part of N6 and the 24-hour soak of N7 are not
done. The Status block of each item in §6 "Next phase" says what is done, what is unverified and what remains. What comes after is
planned in §6 "Value phase" (P1–P5). See [Delivery order](#delivery-order) for the next work and its dependencies. A first pass
over the value phase on 2026-12-26 did the parts of P1, P2 and P3 that need no decision of §11 and no release: their Status blocks
say what is done, and §8.5 has the totals of the new RFC inventory. A second pass on the same day did the items of P3 that
need no decision, the first task of P4 (RFC 8186) and the evidence part of P2. A third pass did what §11 #25, #28 and #30 gated:
thresholds and the quality per metric (P3), the STAMP TLVs and sessions by SSID (P4), and the per-packet records of the store.
Everything was verified in the development container
only: on loopback, IPv4, without Docker; what a nightly job, IPv6 or another implementation has to confirm is listed in the Status
blocks.

An audit on 2026-12-27 (v0.19) read the whole implementation in eight areas (protocol and statistics; sockets and reflector; control
and sender; test runs and scheduler; daemon; configuration, store and exporters; CLI and MCP; tests, CI and packaging) for defects,
performance and maintainability. Its rules: a fix needs a test that fails without it, a faster path needs a measurement, a
refactoring must leave the code plainly simpler, and documented behaviour is not changed but reported. About 45 defects were fixed
(CHANGELOG, "Fixed" and "Security"); the most serious were false loss when the sender falls behind, measurements ending or carrying
stale timestamps when the send buffer fills, a healthy SQLite database moved aside because it was locked, a second gotwampd writing
into the files of the first, and a read-only client that could exhaust memory. What changed for users is in the CHANGELOG under
"Changed" and in SPEC "Changes in 0.19"; what the audit found and left for a decision is in §11 #42–#49. Verified in the development
container, with the peers of §8 (stamp-suite, teaparty, twamp-light, twampy, emirica, perfSONAR built from source) and on Linux 5.4,
5.15, 6.5, 6.8 and 7.0 in QEMU, over IPv4 and IPv6 there; not verified: the changed workflows on GitHub, a real network card.

Later on 2026-12-27 (v0.20) the eight open questions of that audit were decided and implemented (§11 #42–#49): limits per source on the
reflector with IPv6 sources counted by /64; CLI flags that had no effect are refused and an explicit flag beats the environment;
the configuration refuses fractions for integers and control characters in free text; `GetSessionStats` answers in pages and the
metrics server has time limits; secret files are checked on the descriptor that is read; the limits of a comparison are in the SPEC
and its refusals name the request; a release needs a passed CI run, the actions are pinned by commit and three more parsers are
fuzzed; clock steps no longer reach the sender's timeouts, the times of its windows or the Light flows. In the same pass every
document was compared with the implementation, mechanically where possible (configuration keys against the schema, flags against
`--help`, the proto listing, metric names, quoted messages, file paths, links), and corrected; the code was right in every case but
a few messages. What changed for users is in the CHANGELOG and in SPEC "Changes in 0.20". The workflows changed by the audit ran on
GitHub since: CI on every push, and the nightly interoperability run with all five peers, perfSONAR included. Not verified: the
release workflow (no tag yet), a real clock step other than in QEMU with TWAMP Light, IPv6 sources on real sockets.

On 2026-12-28 (v0.21) what that pass had found and left was decided and implemented (§11 #50–#52). Settings that a test does not use
give warnings instead of silence: one table of rules serves the configuration check, the API (`warnings` in the answers of
`ResolveTest`, `CreateSession` and `UpdateSession`) and `gotwamp ping --direct`, and the CLI and `gotwamp mcp` pass them on. Where
both halves of a contradiction are on the command line, the CLI refuses it. The outputs escape bidirectional controls, and the JSON
output the control characters above U+007E. `Store.Range` is removed, `SESSION_STATE_CREATED` deprecated, and `gotwamp stats` has
its timeout for each page. A scrape allocates less than half as much for the same octets, and docs/ops/metrics.md says what one
costs. Every checkout of the workflows keeps no token. What changed for users is in the CHANGELOG and in SPEC "Changes in 0.21".
Not done, because only the owner of the repository can: the ruleset for `v*` tags and the policy that requires pinned actions
(docs/ops/release.md has both).

Later on 2026-12-28 (v0.22) the points of §11 #53 were decided. Implemented: the timeout for each page of `gotwamp session list`
and `reflector sessions`; U+2028 and U+2029 escaped in the table output, so that every output escapes the same characters, and
those characters refused in the free text of the configuration and of API requests; `end_delay` left out of the time limit that
the CLI gives a Light test; the answer to a scrape written in pieces of 64 KiB, which takes a third off a scrape without
compression. Kept, each with its reason in the row: the warnings for the output of `gotwamp config resolve` used as a file, and
the run errors that stay in the database for `retention`. No defect: the help already quotes the defaults from the environment;
a test now holds that.

Still on 2026-12-28 (v0.23) the test strategy was revised for a repository that takes contributions (§7, §11 #54). The
checks that were made by hand before each pull request are jobs of CI: the interoperability suites (until now nightly),
the binaries of the base with and against those of the pull request (`test/compat`), the benchmarks against those of the
base, and the tests on other kernels. Locally `make test-quick` runs the tests without the slow ones in under a minute, and
the full run takes half the time it took (124 s to 68 s on 4 vCPUs).

Last on 2026-12-28 (v0.24) the whole implementation was audited again before the first release, v0.9.0 (§11 #55). Two rounds of
finders, with a second agent that tried to refute each finding: 22 areas first, then the six gaps that the first round had left
(IPv6 and VRFs in QEMU, TLS at run time, clock steps, results field by field, concurrent management, the evidence of the
conformance inventory) and the interplay of the fixes. About 130 findings, with duplicates, were confirmed; the CHANGELOG has what
changed for users, SPEC "Changes in 0.23" where. The most serious were a session on a shared control connection that reported 100%
loss for good after an outage longer than REFWAIT, one API request that could make gotwampd use gigabytes, a reflector that
answered itself without end, false loss where a driver gives no transmit timestamps, and packets that could not be sent and were
shown nowhere. Not verified, because it cannot be here: a NIC with a PHC, routers of vendors, a run of days, the release workflow
on a tag.

---

## 1. Purpose and Goals

### 1.1 Purpose

Develop **gotwamp**, an implementation of TWAMP (Two-Way Active Measurement Protocol, RFC 5357) in Go.
It takes on both the Sender (Control-Client + Session-Sender) and Reflector (Server + Session-Reflector) roles,
and supports both TWAMP Full, which uses the control protocol, and TWAMP Light, which does not.
The Sender side is split into a resident daemon (`gotwampd`) and a CLI (`gotwamp`), providing both continuous monitoring like IP SLA / RPM
and ad hoc measurement like ping / twping.

### 1.2 Goals (scope achieved in the initial releases v0.1–v0.3)

- RFC 5357-compliant TWAMP-Control / TWAMP-Test (Unauthenticated mode) Sender and Reflector implementation
- TWAMP Light Sender / Reflector (equivalent to RFC 5357 Appendix I, with RFC 8545 port 862 support)
- `gotwampd`: a resident daemon whose sender / reflector roles can be enabled via configuration
- `gotwamp`: a CLI that operates the daemon via gRPC over a Unix domain socket
- Continuous monitoring sessions (periodic / continuous execution) and ad hoc measurement from the CLI (streaming display)
- Kernel timestamp acquisition via Linux SO_TIMESTAMPING (software), with fallback on unsupported environments
- Prometheus exporter and JSON Lines output
- Interoperability verification with perfSONAR (twampd / twping) and freely available NOS images (Nokia SR Linux, Juniper vJunos-router, etc.)

### 1.3 Non-goals (not covered in the initial releases)

- Authenticated / Encrypted / Mixed (RFC 5618) modes → later phase (M7). However, extension points are reserved in the design from the start
- Implementation of OWAMP (RFC 4656) itself (only the parts TWAMP reuses are implemented)
- Support for OSes other than Linux (macOS / Windows)
- Hardware timestamping (NIC PHC) → later phase
- STAMP (RFC 8762 / 8972) TLV extensions → to be considered later. However, base packet compatibility is taken into account
- GUI / Web UI, long-term history DB (left to Prometheus)

Update (v0.2 of this plan): M7 has since implemented the authenticated modes (A / E / M), hardware timestamping, the STAMP base packet
(with the RFC 8972 SSID) and a SQLite result store with retention (ADR 0011–0014). STAMP TLV processing, OWAMP, OSes other than Linux and a
GUI remain out of scope.

Update (v0.12 of this plan): the STAMP TLVs of RFC 8972 and sessions by SSID are implemented (ADR 0024, §11 #28). The STAMP
authenticated mode stays out until it has an ADR of its own.

Update (v0.8 of this plan): §6 "Value phase" proposes to revisit two of these: STAMP TLV processing and the STAMP authenticated mode (P4),
and other OSes for `gotwamp ping --direct` only (P5). Both stay non-goals until §11 #28 and #29 are decided. OWAMP and a GUI stay out of
scope.

---

## 2. Interview Results and Design Decisions

Decisions confirmed in the interview on 2026-10-03. See SPEC §2 for the detailed rationale.

| # | Item | Decision | Reason / impact |
|---|------|------|-----------|
| 1 | Supported modes | **TWAMP Full + TWAMP Light** | To interoperate with both vendor equipment (mostly Light) and perfSONAR (Full). Implement both the Full Server/Control-Client and the Light stateless reflector |
| 2 | Security modes | **Unauthenticated first**, Auth/Encrypted in a later phase | Most real-world deployments are Unauth. A mode abstraction is placed in the packet encoding layer from the start so that key derivation (PBKDF2) / AES-CBC / HMAC-SHA1 can be added later |
| 3 | Sender use cases | **Both continuous monitoring and ad hoc measurement** | The daemon has a session scheduler, result store and exporter; ad hoc measurements from the CLI are also performed by the daemon on its behalf and streamed back |
| 4 | Interop targets | **Freely available OSS / containers** (perfSONAR, Nokia SR Linux, Arista cEOS, etc.) | Do not assume physical hardware; build a reproducible test environment with containerlab + Docker. Research showed cEOS has no general-purpose TWAMP, so it is out of scope and vJunos-router is added instead (§8) |
| 5 | daemon–CLI IPC | **gRPC over Unix domain socket** | Typed API and server streaming. Extensible to remote management over TCP+TLS in the future |
| 6 | Measurement result output | **Prometheus exporter + JSON Lines** | Supports both visualization in Grafana and ingestion into other systems. OTLP to be considered later |
| 7 | Timestamps | **SO_TIMESTAMPING (SW) + time.Now() fallback** | Eliminates user-space jitter. The Error Estimate value also varies with the timestamping mode |
| 8 | Platform | **Linux only** (amd64 / arm64) | Focus on SO_TIMESTAMPING, systemd and container distribution |
| 9 | Binary layout | **2 binaries: `gotwampd` + `gotwamp`** | The daemon enables roles (sender / reflector / both) via configuration. The CLI is a thin gRPC client |
| 10 | Language | **Documentation in Japanese; code / comments / commits in English** → since 2026-10-14, **everything in English**, documentation included (CLAUDE.md) | Keep it readable when published as OSS. All documents were translated for the publication on GitHub |
| 11 | Dependency policy | **Well-established libraries are allowed** (cobra, grpc/protobuf, prometheus/client_golang, x/sys, yaml.v3) | Protocol implementation (encoding, cryptography) is written with the standard library only, keeping dependencies out of the inner layers |
| 12 | License | **Apache-2.0** | Go module path is `github.com/Akkanbe/gotwamp` (finalized 2026-10-04. Public repository) |

---

## 3. Deliverables

Status as of 2026-12-27 (v0.19 of this plan). What has not run yet is said in each row; §6 "Next phase" has the details.

| Deliverable | Description |
|--------|------|
| `gotwampd` | Resident daemon. Sender role (Control-Client / Session-Sender / scheduler / result store / exporter), reflector role (Server / Session-Reflector / Light reflector, STAMP mode), gRPC API over the UDS and optionally TCP + mTLS, Prometheus HTTP (`/metrics`, `/healthz`), JSON Lines writer, OTLP export (ADR 0018), result store in memory or SQLite |
| `gotwamp` | CLI. `ping` (ad hoc measurement), `session list\|show\|add\|update\|remove\|start\|stop`, `stats`, `watch`, `status`, `reflector status\|sessions`, `config validate\|resolve\|schema\|reload`, `profile list\|show`, `selftest`, `doctor`, `capabilities`, `mcp` (ADR 0020), `version`; `--server` / `--tls-*` for a remote daemon; `ping --direct` measures without the daemon (ADR 0019) |
| `api/proto/gotwamp/v1/*.proto` | gRPC API definitions (`daemon`, `sender`, `reflector`, `types`); the generated code is in `internal/api/gen/gotwamp/v1` |
| `internal/twamp` and other libraries | Protocol implementation. Structured so it can later become a public API under `pkg/` |
| `deploy/systemd/gotwampd.service` | systemd unit (CAP_NET_BIND_SERVICE, dedicated user, hardening). The CI `package` job installs the deb, and the rpm in a container of AlmaLinux 9, and runs the unit under systemd (`.github/scripts/verify-package.sh`) |
| `deploy/config/gotwampd.yaml` | Example configuration installed by the packages |
| `deploy/docker/` | distroless-based container image (`Dockerfile`, `gotwampd.yaml`; `make docker`). Published to `ghcr.io/akkanbe/gotwamp` by the release workflow (ADR 0017); no tag has been pushed yet |
| `.goreleaser.yaml`, `deploy/nfpm/` | linux/amd64 and arm64 tar.gz, deb and rpm (with the systemd unit), checksums. `release.yml` runs goreleaser on a `v*` tag (docs/ops/release.md); so far built only locally (snapshot, and a locally tagged clone) |
| `deploy/containerlab/` | Interop topology (`gotwamp-interop.clab.yml`: perfSONAR / SR Linux / vJunos-router), the lab image, and NOS configurations (`configs/srl.cli`, `configs/vjunos.set`). Not yet deployed |
| `deploy/staging/` | docker compose test bench on one host: a sender, three reflectors (default, authenticated modes, extensions + STAMP), tc / netem impairment, scenarios, optional perfSONAR and Prometheus + Grafana (`make staging-*`, docs/ops/staging.md) |
| `test/` | `golden/` (byte sequences from the RFC figures), `component/` (netns + netem, tshark, the accuracy measurement; `make test-component`, `make accuracy`), `soak/` (`make soak`, with send-interval statistics), `load/` (reflector load, TWAMP Light and Full, `make load`), `interop/` (perfSONAR, twamp-light, twampy, emirica and the STAMP peers in Docker, `make interop` and `make interop-*`), `conformance/` (the RFC inventory of docs/conformance), `mcp/` (the MCP server against a daemon), `kernels/` (the socket tests on other kernels, `make test-kernels`) |
| `docs/` | Documentation index and glossary (README.md), specification (SPEC.md), this plan, research notes (research/), ADRs 0001–0031 (adr/), the RFC conformance inventory (conformance/), operations guide (ops/: config with a JSON Schema, metrics with an example Grafana dashboard, output, mcp, troubleshooting, interop, staging, accuracy, performance, release) |
| `README.md`, `CHANGELOG.md`, `LICENSE` | Project overview and quick start, the change log (Keep a Changelog; everything is still under "Unreleased"), Apache-2.0 |
| CI | GitHub Actions: `ci.yml` (build for amd64 / arm64, unit tests with race and coverage, component with the accuracy measurement, short soak and load, lint including declscope, proto, govulncheck, `package`: the deb and the rpm under systemd; also nightly), `interop.yml` (perfSONAR and the open-source peers, a job each, nightly), `fuzz.yml` (every fuzz target, nightly) and `release.yml` (on a `v*` tag). `ci.yml` and `interop.yml` are green on `main` (see §6, N2); `fuzz.yml` runs every night, and `release.yml` has released v0.9.0 |

---

## 4. Development Environment and Toolchain

| Category | Tool | Notes |
|------|--------|------|
| Language | Go 1.27 (development machine: go1.27.5 linux/amd64) | The `go` directive in `go.mod` is 1.27.5. No CGO required (`CGO_ENABLED=0`) |
| Main dependencies | `google.golang.org/grpc`, `google.golang.org/protobuf`, `github.com/spf13/cobra`, `github.com/prometheus/client_golang`, `golang.org/x/sys`, `gopkg.in/yaml.v3`, `modernc.org/sqlite`, `go.opentelemetry.io/proto/otlp` | The protocol layer (`internal/twamp`) uses the standard library only |
| proto generation | `buf` (`buf generate`, `buf lint`, `buf breaking`) | `protoc-gen-go`, `protoc-gen-go-grpc` |
| Static analysis | `golangci-lint`, `go vet`, `govulncheck`, `gofumpt` | Required in CI |
| Testing | `go test -race`, `go test -fuzz`, `testing/synctest` (Go 1.25+) | Time-dependent logic is verified deterministically with synctest |
| Packet verification | `tcpdump`, `tshark` (Wireshark's `twamp` dissector) | Used for third-party verification of the on-wire format |
| Interoperability | Docker, containerlab, vrnetlab, `perfsonar/testpoint` image, Juniper vJunos-router, Nokia SR Linux (`ghcr.io/nokia/srlinux`), and the open-source peers of §8.1 | See §8 for details |
| Network emulation | `tc netem` (injecting delay, loss, reordering, duplication) | Used in component tests |
| Release | `goreleaser` (linux/amd64, linux/arm64, deb/rpm, containers) | SBOM (syft) is optional |

---

## 5. Repository Layout

The actual tree as of 2026-12-27 (v0.19 of this plan; v0.1 showed the planned layout).

```
gotwamp/
├── cmd/
│   ├── gotwampd/            # daemon entry point (wiring only); tests of the real binary (1,000 sessions, SIGTERM)
│   └── gotwamp/             # CLI entry point (cobra)
├── api/
│   └── proto/gotwamp/v1/    # gRPC / protobuf definitions (managed by buf)
│       ├── daemon.proto     # DaemonService
│       ├── sender.proto     # SenderService (RunTest, StopTest, Session*, Stats, Watch)
│       ├── reflector.proto  # ReflectorService
│       └── types.proto      # TestSpec, PacketResult, Summary, etc.
├── internal/
│   ├── twamp/               # protocol core (pure functions, no I/O, standard library only)
│   │   ├── wire/            # encode/decode of Control / Test messages, Modes, Accept, ISC, RFC 6038, STAMP, security layer
│   │   ├── ntptime/         # NTP 64-bit timestamp conversion (era-aware)
│   │   ├── ptptime/         # PTPv2 timestamp conversion (RFC 8186)
│   │   ├── errest/          # Error Estimate computation and encoding
│   │   └── deviate/         # exponential deviates of the send schedule (RFC 4656 §5)
│   ├── control/
│   │   ├── client/          # Control-Client state machine (with ISC)
│   │   ├── server/          # Server state machine (limits, ports, authenticated modes, ISC)
│   │   └── keystore/        # keys files (perfSONAR pfs format)
│   ├── sender/              # Session-Sender: send/receive loop, seq matching, timeouts, T1', per-run aggregation
│   ├── reflector/           # Session-Reflector (Full) and Light reflector (flow table, seq, rate limit, STAMP)
│   ├── tstamp/              # socket abstraction: SO_TIMESTAMPING (kernel / hardware) / cmsg (TTL, TOS) / fallback
│   ├── clock/               # sync state and maximum error via adjtimex
│   ├── stats/               # RTT/OWD/IPDV/PDV/loss/reorder/dup, percentile
│   ├── schedule/            # periodic / continuous scheduler for monitoring sessions
│   ├── store/               # result store interface, in-memory ring buffer, fan-out to sinks
│   │   ├── sqlite/          # SQLite result store (ADR 0013; pure-Go modernc.org/sqlite)
│   │   └── storetest/       # contract tests shared by the memory and SQLite stores
│   ├── export/
│   │   ├── prom/            # Prometheus collector
│   │   ├── jsonl/           # JSON Lines writer (rotation)
│   │   └── otlp/            # OTLP metrics exporter (ADR 0018; gRPC and HTTP)
│   ├── config/              # YAML schema, validation, diff application
│   ├── profile/             # peer profiles, embedded data (ADR 0021)
│   ├── testrun/             # one test run, shared by gotwampd and `gotwamp ping --direct` (ADR 0019)
│   ├── daemon/              # gotwampd service wiring, gRPC server (UDS, TCP + mTLS), signals/reload
│   ├── cli/                 # gotwamp subcommand implementations (gRPC client + display, direct mode)
│   ├── mcp/                 # protocol layer of `gotwamp mcp` (ADR 0020; standard library only)
│   ├── api/gen/gotwamp/v1/  # generated protobuf / gRPC code
│   ├── buildinfo/           # version / commit / Go version shared by both binaries
│   ├── ulid/                # run IDs
│   └── testpki/             # test certificates for the mTLS tests
├── deploy/
│   ├── systemd/gotwampd.service
│   ├── config/gotwampd.yaml # example configuration for the packages
│   ├── docker/              # Dockerfile, gotwampd.yaml
│   ├── nfpm/                # deb / rpm install scripts
│   ├── containerlab/        # interop lab definition, lab image and NOS configurations
│   └── staging/             # docker compose staging: configs, test-only keys, netem.sh, scenarios/, observability/
├── test/
│   ├── golden/              # fixed byte sequences derived from RFC figures (encode/decode verification)
│   ├── component/           # integration tests using loopback / netns + netem, tshark decoding, accuracy measurement
│   ├── soak/                # soak test (make soak), send-interval statistics
│   ├── load/                # reflector load test, Light and Full (make load, LOAD_RUN=TestLoadFull)
│   ├── conformance/         # checks and generates the RFC inventory of docs/conformance
│   ├── mcp/                 # the MCP server against a daemon, with read-only access
│   ├── kernels/             # runs the socket tests on other kernels in QEMU (make test-kernels)
│   └── interop/             # perfsonar, twamplight, twampy, emirica, stamp (stamp-suite, teaparty); interoptest (shared helpers); fixtures (captures)
├── docs/
│   ├── README.md            # documentation index and glossary
│   ├── SPEC.md              # implementation specification
│   ├── PLAN.md              # this document
│   ├── adr/                 # Architecture Decision Records
│   ├── research/            # RFC / OSS / vendor research
│   ├── conformance/         # requirement files of the RFCs, evidence records and the generated tables
│   ├── PLAN-history.md      # earlier states of this plan
│   └── ops/                 # operations guide (configuration, metrics, output, mcp, troubleshooting, interop, staging, accuracy, performance, release)
├── .github/workflows/       # ci.yml, interop.yml, fuzz.yml, release.yml
├── .github/scripts/         # helpers of the workflows (fuzz.sh, coverage.sh, race-detector.sh, go-test-json.sh, go-test-report.sh)
├── Makefile                 # build / test / lint / proto / fuzz / soak / load / test-component / accuracy / interop / staging / release-snapshot
├── buf.yaml, buf.gen.yaml
├── .golangci.yml, .declscope.yaml
├── .goreleaser.yaml
├── go.mod, go.sum
├── CHANGELOG.md
├── CLAUDE.md                # development guidelines
├── AGENTS.md                # instructions for coding agents, with a map of where a change goes
├── CONTRIBUTING.md, SECURITY.md
├── LICENSE (Apache-2.0)
└── README.md
```

Dependency direction principle (SPEC §4.3): `cmd` → `daemon`/`cli` → `testrun` → (`schedule`, `store`, `export`, `config`) → (`control`, `sender`, `reflector`) → (`tstamp`, `clock`, `stats`) → `twamp` (innermost layer).
The `twamp` package is a pure encoding layer that does not depend even on `net`, and is hardened with fuzz tests and golden tests.

---

## 6. Milestones and Phases

Each milestone is delimited by "something that works". Effort is an estimate for one person working on it full-time (S: up to 2 days, M: 3–5 days, L: 1–2 weeks).

**Status (v0.2 of this plan, 2026-10-14; the notes dated 2026-12-26 are from v0.3).** M0–M7 were built by several agents working in parallel, so the effort estimates above were not
used as a schedule. The dates below are those of the completion reports. Every check ran on one development host (a QEMU VM with 4 vCPUs and
a virtio NIC, without root or passwordless sudo, shared with other work); Docker was available, containerlab was not. Each milestone below
ends with a **Result** that takes its DoD clause by clause.

| Milestone | Completed | DoD |
|-----------|-----------|-----|
| M0 | 2026-10-04 | Met (2026-12-26): local yes; `ci.yml` is green on `main` |
| M1 | 2026-10-04 | Partly met: golden vectors yes; fuzzing 12.2 minutes in total but about 1 minute per target; tshark not run. 2026-12-26: the tshark test passes (in the development container; in CI by indirect evidence, N2); 10 minutes per target waits for the first `fuzz.yml` run |
| M2 | 2026-10-04 | Partly met: loopback yes; netem tests never run; SR Linux STAMP not achieved. 2026-12-26: the `component` job is green on `main` (direct proof with the strict run pending, N2); SR Linux still not achieved (N3) |
| M3 | 2026-10-04 | Partly met: perfSONAR in both directions passes locally in Docker, not yet in CI; SR Linux / vJunos-router not run; tshark not run. 2026-12-26: perfSONAR passes nightly in CI; SR Linux / vJunos-router still not run (N3) |
| M4 | 2026-10-04 | Partly met: fallback tests yes; the 50µs RTT-error measurement on veth + netem not done. 2026-12-26: met; the median error is 15µs with kernel timestamps on a GitHub runner (N2, docs/ops/accuracy.md) |
| M5 | 2026-10-04 (longer soak 2026-10-05) | Partly met: reload yes; the 24-hour soak not run (10 minutes and 2 × 30 minutes passed). 2026-12-26: NFR-03 on the reflector side is met; the 24-hour soak still not run (N7) |
| M6 | 2026-10-04 (follow-ups 2026-10-05) | Not met: no release on a tag, nightly interop never run; v0.1.0 not released. 2026-12-26: nightly interop runs and passes; the release workflow is written, no tag pushed yet (N1) |
| M7 | 2026-10-04 to 2026-10-05 | 5 of 7 items done; OTLP export and `--direct` not done (table at the end of M7). 2026-12-26: all 7 done (ADR 0018, ADR 0019) |

The tasks, the DoD and the Result of each milestone are in [PLAN-history.md](PLAN-history.md).

### Next phase (from 2026-10-14)

N1–N7 closed DoD clauses that the table above lists as not met. Their tasks and Status blocks are in
[PLAN-history.md](PLAN-history.md); what they left open is carried by the value phase.

| Item | State on 2026-12-26 | Carried by |
|------|---------------------|------------|
| N1: Preparing the first release | Done: v0.9.0 was released on 2026-12-30 | P1, §11 #26 |
| N2: Stabilizing CI | `ci.yml` and `interop.yml` pass on `main` every night; the strict component run is the remaining proof | P1 |
| N3: Interoperability with real devices | Not done: SR Linux does not start in the development container, no vJunos image | P2 |
| N4: OTLP export | Done (ADR 0018, SPEC §9.11) | – |
| N5: Deciding on `--direct` | Done; the answer is yes (ADR 0019, SPEC §10.5) | – |
| N6: Hardware timestamping on a real NIC | Partly done: the rejected-timestamp counter exists; no NIC with a PHC was available | §11 #21, on demand |
| N7: 24-hour soak and load | Partly done: NFR-03 is met, NFR-02 is not shown on a suitable host, the 24-hour soak has not run | P1, §11 #33 |

### Value phase (from 2026-12-26)

Added in v0.8 of this plan. N1–N7 close the DoD clauses of M0–M7; this phase asks what makes the repository worth more to those who
would use it. It starts from an assessment made on 2026-12-26 and orders the work as: release it (P1), prove that it interoperates (P2),
widen its use (P3), deepen the protocol coverage (P4), and other OSes on demand (P5). P1–P5 take over what N1, N2, N3, N6 and N7 leave
open; the Status blocks of those items stay the record of what was done.

#### Delivery order

P1–P5 group work by purpose. Only P1 sets the scope of the first release. Commands and fields below are proposals until specified in SPEC.

| When | Work | Evidence of completion |
|------|------|------------------------|
| Release (P1) | Verify the packages and give a first-time user a short path to a measurement | A clean install and a reproducible loopback example |
| Start alongside P1 | Record the capabilities actually used (P3) and pin the independent peers (P2) | Direct and daemon runs report the same fallback in case I-17 |
| Next | Use those results in diagnostics, thresholds and comparisons (P3). Turn verified peer settings into profiles (P2) | A user and a script can both tell a failed measurement from a missed objective or an unavailable feature |
| With those foundations | Expose the tested operations to agents through MCP (P3). Verify new packet formats against independent peers (P4) | MCP access tests and published interop results |
| On demand | Extend platform support (P5) and evaluate larger deployments (§11) | Reproducible platform and load tests for the requested use case |

Track progress in the release notes using the clean-install result, number of independent peers tested in each direction,
the RFC inventory (§8.5) and the longest successful soak with its workload. Count virtual NOS and hardware runs separately.

#### Assessment (2026-12-26)

What was looked at: the documents, the code and the tree at commit `6b7213d`; the state of the repository on GitHub; and the two
binaries, built and run on loopback (`gotwamp ping --direct` in Full and Light, `--json`, the exit status of a refused connection,
`gotwamp status --json` against a gotwampd with the reflector role).

Facts:

- Size: 26,186 lines of Go without the tests and the generated code, and 33,080 lines of tests. M0–M7 are implemented, and `ci.yml` is
  green on `main`
- Not released: the repository has no tag, no release and no topics. Of the four ways to install in the README, the deb / rpm packages
  and `docker pull ghcr.io/akkanbe/gotwamp:latest` do not exist yet; `go install` and a build from source work
- Interoperability is automated against one implementation, perfSONAR. The compatibility knobs of SPEC §11.2 (CMP-01 to CMP-26) come
  from vendor documentation; none has been checked against a device of Cisco, Juniper or Nokia (N3 is not done)

| Viewpoint | Strengths | Gaps |
|-----------|-----------|------|
| Use by people | Output like ping, twping's flags, `ping --direct` without privileges, `config validate`, the operations guide, exit statuses with a meaning, the staging environment | Nothing to install but the source. No threshold on a result (Junos has thresholds and traps; here only the example alerts of docs/ops/metrics.md). No output in twping's `-M` / `-R` formats, which third-party tools parse. No CONTRIBUTING.md or SECURITY.md |
| Use by AI agents | `--json` / `--output jsonl` on every command, errors with the stage of the run, a typed gRPC API, `config validate`. For work on the code: CLAUDE.md, SPEC, ADRs, the declscope skills | No MCP server, no gRPC reflection, no JSON Schema of the configuration. The JSON output is protojson as it comes (64-bit integers and durations are strings), not documented and without a stability promise. No AGENTS.md for agents other than Claude Code. This plan carries the dated notes of five passes, so the open work is hard to pick out |
| Generality | Both roles, Full and Light, IPv4 and IPv6, amd64 and arm64, Prometheus / OTLP / JSON Lines / SQLite | Linux only. Every package is under `internal/`, so nothing can be imported as a Go library. No `SO_BINDTODEVICE` (interfaces, VRFs; twping `-B`). The API is gRPC only. No Kubernetes manifests. Fixed send intervals only (twping's default is exponential) |
| Standing among similar software | None of the 17 implementations in the matrix of research/oss-implementations.md §4 has all of: the four roles, Full and Light, the four security modes, the extension RFCs, kernel and hardware timestamps, and a monitoring daemon with exporters | No users and no release yet. For STAMP TLVs, stamp-suite and teaparty go further; as a Go library, ncode/twamp does |
| Coverage of the specifications | Both Full roles, four security modes and four extension bits. The table below and §8.5 distinguish implementation from independent verification | RFC 5938 has no independent test and no usable peer (2026-12-27); RFC 6038 and RFC 7750 have them in unauthenticated mode only. Until 2026-12-27 this cell also named STAMP beyond the base packet and the PTPv2 timestamp format, which are implemented since |

| RFC | Subject | State |
|-----|---------|-------|
| 5357, 8545 | TWAMP, TWAMP Light, port 862 | Implemented; perfSONAR in both directions (Full) |
| 4656 (the parts TWAMP uses), 5618 | Authenticated, Encrypted, Mixed | Implemented; perfSONAR in both directions. TWAMP Light is unauthenticated only |
| 5938, 6038, 7750 | Individual Session Control, Reflect Octets and Symmetrical Size, DSCP and ECN monitoring | Implemented. RFC 6038 and RFC 7750 run with emirica/twamp-protocol (unauthenticated; IPv4, and RFC 6038 over IPv6 as client; 2026-12-27), and have no usable peer with a security mode; RFC 5938 has no usable peer |
| 8762 | STAMP | The base packet in the unauthenticated and the authenticated mode (HMAC-SHA-256, keys by SSID; 2026-12-27, ADR 0025), with sessions by SSID |
| 8972 | STAMP optional extensions | The SSID and the TLVs Extra Padding, Location, Timestamp Information, Class of Service, Direct Measurement and Follow-Up Telemetry, in the reflector and the sender (2026-12-26, ADR 0024). Access Report is returned with the U flag. The HMAC TLV and `stamp_zero_ssid` since 2026-12-27 (ADR 0025). Not done: the fields a user-space reflector cannot fill (SPEC §6.7) |
| 8186 | PTPv2 timestamp format | Implemented for Full (Modes bit 9), Light and STAMP (P4), with a requirement file since 2026-12-27. Verified with no other software in the inventory. SR OS and SONiC can use the format (SPEC §11.1, §11.2) |
| 7717 | IKEv2-derived key | Not implemented. The vendor research names no implementation |
| 8913, 9533; 9503, 9534 | The TWAMP YANG model, LAG micro-sessions; STAMP for segment routing and for LAG | Not implemented |

A loopback check at `8689941` illustrates why results matter. With `reflector.control.extensions: []`, a Full
`gotwamp ping --direct --isc --symmetrical --dscp-ecn -c 3 -q --output jsonl -p 18622 127.0.0.1` received three replies and exited successfully.
The JSON retained the requested features in `spec`. It gave no explicit list of features in use. A script could mistake a
successful RTT measurement for evidence that the reflector reported DSCP. P3 makes that distinction visible, and P2 uses it
to decide whether a peer passed an extension test.

#### P1: Release v0.9.0 and the public face

Takes over the open clauses of N1 and N2 and the 24-hour soak of N7. P2 and P3 can use local builds while the release is prepared.

- **Tasks**:
  - Push `v0.9.0-rc.1` (the maintainer's action, §11 #26); the first run of `release.yml`; check the signatures as in
    docs/ops/release.md and the `sigstore/cosign-installer` pin (§11 #17); make the ghcr.io package public. Then tag
    v0.9.0, whose section of the CHANGELOG is written
  - A ruleset that restricts who can create `v*` tags (§11 #17)
  - The first run of `fuzz.yml`: 10 minutes for each target (N2)
  - The 24-hour soak, with the SQLite store, on a host without other load (N7)
  - Lead the README with `ping --direct` and a one-host example using a loopback reflector on unprivileged ports. Show the
    expected loss and RTT fields. Explain why publishing 862/tcp and 862/udp alone can leave Full's negotiated UDP port
    unreachable. Link to scoped listener, ACL and rate-limit examples before exposing a reflector
  - Until release, mark which installation methods are available. Check each on a clean host after release. Remove the duplicate
    staging guide link and correct the unauthenticated-only comments in `api/proto/gotwamp/v1/types.proto`
  - The repository: a description and topics, CONTRIBUTING.md (the commands of CLAUDE.md for people), SECURITY.md (how to report a
    vulnerability; the exposure of a reflector is in docs/ops/troubleshooting.md), issue and pull-request templates, and automatic
    updates of the Go modules and of the pinned Actions
- **DoD**:
  - v0.9.0 is released with the tar.gz, deb, rpm, signed checksums and the signed image, and the DoD of N1 and N2 is met
  - Each documented installation method has been tried on a clean host or in CI. The one-host example works without root,
    an external peer or a pre-existing daemon
  - The 24-hour soak is recorded in docs/ops/performance.md and meets the DoD of M5
  - The files above exist, and the repository has a description and topics
- **Status (2026-12-26)**: the documentation tasks are done; the release itself is not (§11 #26).
  - Done: the README leads with a one-host example without root (`ping --direct` against a loopback reflector, run as written, with
    its output), says which installation methods exist before the first release, and has "TWAMP Full behind published ports" and
    "Before you expose a reflector". CONTRIBUTING.md, SECURITY.md, AGENTS.md, issue and pull-request templates and
    `.github/dependabot.yml` exist. The duplicate staging link and the comments of `types.proto` are corrected
  - Found on the way: behind published ports a Full session fails for two reasons, not one. The Receiver Address the client names
    is not local to the container (Accept 3; the client needs zero addresses), and the negotiated port is the one the client asks
    for when it is free (`honor_requested_port`), so publishing `test_port_range` is not enough. Reproduced with destination NAT in
    a network namespace; Docker itself was not available. docs/ops/troubleshooting.md has the case
  - Open: everything that needs a tag (the release, the clean-install checks, the ghcr.io package), the tag ruleset, the first run
    of `fuzz.yml`, the 24-hour soak, and the settings only the maintainer can change (description, topics, private vulnerability
    reporting, which SECURITY.md relies on)
  - Reported, not decided: gotwampd does not start with its default listeners on a kernel without IPv6 (`[::]:862` cannot be bound)

#### P2: Proof of interoperability

Takes over N3. The aim is a published table that says, for each peer, what was tested and what happened: for someone who runs network
equipment, that table decides whether to try gotwamp.

- **Tasks**:
  - Run independent peers nightly in Docker (§8.1, I-12 to I-18 where supported). Start with getCUJO/twamp-light in both directions, then
    twampy, stamp-suite, teaparty and a Go peer for RFC 5938/6038. Pin each peer, including perfSONAR, to an image digest
    or source commit. Run any check against `latest` separately. Use peers only for tests
  - SR Linux under containerlab on a GitHub-hosted runner, as a nightly job. Unverified whether it starts there: in the development
    container it failed for the missing CAP_SYS_RESOURCE (N3), which a runner's virtual machine should not lack. Then the tasks of N3:
    the feature check on `ixr-x1b`, `configs/srl.cli`, cases I-05 and I-06
  - vJunos-router by hand, when an image is at hand (cases I-09 and I-10); it stays out of CI
  - Generate the compatibility table in docs/ops/interop.md from the evidence in §8.5. Link it from the README
  - Turn recurring SPEC §11 settings into versioned peer profiles. Start with perfSONAR, SR Linux and Junos, then add Cisco
    by platform and OS release. Expose defaults, port constraints and evidence through `profile list` and `profile show`.
    Apply a profile only on request. Explicit options win over defaults. Reject conflicts with constraints and never lower
    the requested security mode. Allow users to inspect the resolved settings offline (P3)
  - SPEC §11.2 gets a column that says, for each knob, against which peer it was verified, or "from documentation"; the items of
    SPEC §11.3 are closed or narrowed to named devices
  - Captures of the runs go to `test/interop/fixtures/` (§7)
- **DoD**:
  - At least three implementations besides perfSONAR run nightly against gotwamp; a peer that cannot be made to work is recorded with
    the evidence
  - STAMP, RFC 5938 and RFC 6038 are each tested against one other implementation, or recorded as having no usable peer. RFC 7750
    stays open if no peer supports it (§11 #18, #19)
  - The DoD of N3 is met
  - The compatibility table is published, and SPEC §11.2 says what is verified. Replaying a verified profile reproduces
    its case. Tests cover an explicit override, an invalid port and a security conflict
- **Status (2026-12-26)**: four independent peers run (the DoD asks for three), on IPv4 and with native builds only; peer profiles exist; no NOS yet.
  - Done: `test/interop/twamplight` runs getCUJO/twamp-light 1.4.4 (pinned by commit) in both directions, case `plan/I-16`, with
    `make interop-twamplight` and a nightly job. On IPv4 loopback with a native build it found no defect in gotwamp. What the peer
    cannot do is asserted as observed: its server answers paddings below 27 with replies under 41 octets, which gotwamp discards
    (CMP-12), and its client sends at least 42 octets. Its server writes the TOS it received at offset 41, and
    `gotwamp ping --light --dscp-ecn` reads it from padding 30 on; the peer does not claim RFC 7750, so §11 #18 and `plan/I-18` stayed
    open until emirica/twamp-protocol ran them for the open mode of TWAMP Full (2026-12-27). SPEC §11.1 has the peer. The perfSONAR image is pinned by digest in the interop suite, the staging environment and the
    containerlab topology
  - Done: the compatibility table of docs/ops/interop.md is generated from the evidence records of §8.5 and linked from the README;
    SPEC §11.2 has the column "Verified against"; the perfSONAR items of SPEC §11.3 are closed and others narrowed; captures of the
    twamp-light runs are in `test/interop/fixtures/`, decoded by a test without build tag
  - Evidence: nine records for twamp-light. 21 of the 65 TWAMP Light requirement-role pairs are now verified (7 of 21 as
    Session-Sender, 14 of 44 as Session-Reflector). Six of them rest on two runs made by hand through a router in network
    namespaces, because on loopback a TTL of 255 cannot be told from the peer's fallback value; no test repeats those runs
  - Unverified: the Docker image of the peer and the nightly job (no Docker in the development container), every IPv6 case, and the
    perfSONAR suite with the pinned image
  - Done: `test/interop/twampy` runs nokia/twampy 1.3.2 (case I-14) with `make interop-twampy` and a nightly job. twampy's sender and
    its TWAMP-Control client measure against gotwampd without loss. Its responder answers with 38 octets by default, which gotwamp
    discards as `malformed` whatever the padding (CMP-12); with `--padding 3` or more on the responder every reply is used. Its
    controller ignores the port of Accept-Session. No defect of gotwamp was found
  - Done: `test/interop/stamp` runs asmie/stamp-suite 1.1.0 and cerfcast/teaparty (pinned by commit) with `make interop-stamp` and a
    nightly job. I-13 passes with both: base packet, SSID, Extra Padding TLV, PTPv2, and the loss split with a stateful reflector.
    I-12 passes with stamp-suite; teaparty accepts gotwampd's replies but computes no RTT. Recorded as observed: teaparty answers
    no packet of the TWAMP Light format except one with 30 zero octets of padding, refuses a reply in TWAMP mode when it sent an
    SSID. Both peers lost every packet in STAMP's authenticated mode until gotwamp had it (2026-12-27, ADR 0025); they now exchange
    authenticated packets with gotwamp in both directions. One deviation of
    gotwamp is recorded: a TLV that a sender sends without the U flag comes back without it (SPEC §6.7; RFC 8972 §4 has the
    reflector set it), because gotwampd tells TLVs from TWAMP padding by that flag. The maintainer confirmed it on 2026-12-26:
    only a sender that breaks its own MUST is affected, and TWAMP Light senders with padding keep working on the same port
  - Done: peer profiles (ADR 0021, SPEC §11.4): `gotwamp ping --profile`, the key `profile`, `gotwamp profile list` / `show`.
    Eleven ship. `perfsonar` and `twamp-light` are backed by evidence records; those for SR Linux, Junos and Cisco come from
    documentation and say so. The twamp-light suite runs its cases through the profile; the perfSONAR script does too, and that run
    has not been made
  - Evidence: 31 more records. Verified requirement-role pairs: Full 73 of 348, Light 26 of 65 (§8.5)
  - Done (2026-12-27): requirement files for STAMP. RFC 8762 and 8972 are in the inventory with a profile of their own (179
    requirements, 234 applicable requirement-role pairs: 170 implemented, 18 partial, 46 not implemented); the runs with stamp-suite
    and teaparty verify 67 of them. Most of the open ones are the authenticated mode and the HMAC TLV, which gotwamp does not
    have. The reading of the RFCs against the code found nine gaps that no document recorded
  - Done (2026-12-27, second pass): the authenticated mode and the HMAC TLV (P4), and the nine gaps: seven are fixed, the SSID /
    MBZ rule is named as a deviation in SPEC §6.7, and one stays partial (the sender validates every TLV that answers one of its
    own, but does not look at octets behind the reply to a packet that had no TLV). STAMP now has 215 of 234 pairs implemented,
    12 partial, 7 not implemented, and 97 verified with stamp-suite and teaparty
  - Done (2026-12-27, fifth pass): `test/interop/emirica` runs emirica/twamp-protocol (C, pinned by commit) with
    `make interop-emirica` and a nightly job, case `plan/I-15`: TWAMP Full with RFC 6038 and RFC 7750, both directions,
    unauthenticated, IPv4. It found no defect in gotwamp. Recorded as observed: the peer's server returns no padding to be
    reflected, and its RFC 7750 replies are too short for requests below 44 octets. No usable peer exists for RFC 5938 (DoD):
    ncode/twamp and halacs/twamp_nc have commands of their own instead of 7 to 10, and emirica has the mode bit without the
    commands (docs/research/oss-implementations.md §9, 34 repositories read). In its place the sessions of a `control_group` run
    against a server written in a test from the RFC alone, which is not independent verification
  - The nightly jobs: on 2026-12-26 the jobs of perfSONAR, twamp-light, twampy and STAMP passed at `7f53d23`, with their Docker
    images and with the IPv6 cases (twampy skipped six that its controller cannot do over IPv6). CI now sets
    `GOTWAMP_REQUIRE_IPV6` where the runner has IPv6, so that a test fails where it would skip, and lists every skipped test
  - Done (2026-12-27, sixth pass): RFC 8186 and RFC 8545 have evidence: PTPv2 in both directions with stamp-suite, the Error
    Estimate as teaparty reads it, the Receiver Port 862, alternate ports, access lists and default ports with emirica,
    twampy, twamp_nc, twamp-light and stamp-suite. In a QEMU guest over IPv6 (Linux 7.0): RFC 6038 with emirica's server, the
    twamp-light suite, and the STAMP suite with stamp-suite both ways and with teaparty's sender. **RFC 6038 and RFC 7750
    with authenticated, encrypted or mixed mode have no usable open-source peer** (docs/research/oss-implementations.md
    §9.5): emirica has no cryptography, and halacs/twamp_nc derives the Token key wrongly and lacks RFC 7750. Do not repeat
    the search until a new project appears or that defect is fixed. Found on the way: teaparty's reflector panics on a
    Location TLV over IPv6, where the STAMP suite expected an answer; the suite now asserts what the peer does
  - The jobs of all five peers, emirica included, passed on 2026-12-27 on `main` and run for every pull request since (§11 #54)
  - Unverified: RFC 6038 and RFC 7750 with a
    security mode (no peer), RFC 7750 over IPv6 and RFC 6038 over IPv6 as Server (defects of emirica); teaparty's
    reflector over IPv6 (in the guest it failed over IPv4 too: it reads one datagram per wake-up)
  - Open: SR Linux in CI; vJunos; captures of the perfSONAR runs

#### P3: Wider use

Start with the result shared by the direct CLI, the daemon and monitoring. The numbered items can ship separately once their
inputs are available. New configuration keys, flags and API fields go to SPEC first. The owner adds new dependencies to `go.mod`.

##### Measurement results and diagnostics

- Preserve `spec` as the resolved request. For Full, add the offered modes, selected security mode and negotiated extensions
  to the start event and summary. Distinguish these from observed data such as the number of replies carrying S-DSCP-ECN.
  For Light, identify configured assumptions explicitly. Older stored results have unknown negotiation state
- Keep optional fallback and show a warning naming each skipped extension. A required extension (`--require-extension`)
  missing from the greeting ends the run before any test packets are sent. Expose a stable reason code alongside the
  existing stage, Accept value and human explanation
- Report quality per metric. Retain `owd_valid` and `loss_split_valid`. For one-way delay, show clock synchronization,
  whether the error bound is known and whether it meets the caller's accuracy budget. A missing bound cannot satisfy a
  finite budget. RTT can remain usable when a one-way result is unavailable (§11 #30)
- Package the P1 example as `gotwamp selftest` for Full and Light. `gotwamp doctor` checks clocks, timestamp sources,
  permissions and buffers locally. Only an explicit target enables a bounded probe. Report the last successful stage,
  selected ports and suggested checks without inferring an ACL failure from silence
- **DoD**: run the fallback example above through both execution paths and repeat with the extensions enabled and required.
  Assert matching reasons in table, JSON, JSON Lines and gRPC output. Test unknown clock error, exceeded budget, no replies
  and a legacy SQLite record. The local checks finish without external traffic and release their sockets

##### Applications and integrations

1. **Thresholds.** `gotwamp ping` takes conditions on the summary (for example `--fail-on 'loss>1%,rtt.p95>20ms'`; the syntax is the
   SPEC's to settle) and tells a breach by its exit status, so that scripts, CI jobs and agents need not parse the output. A
   monitoring session takes the same conditions as `thresholds`; a breach shows as a metric, a log record and an event of
   `WatchResults` and JSON Lines. Define a separate outcome for insufficient samples or unusable metrics. A missing value
   cannot pass a threshold. Add DSCP and payload-size comparisons with the same schedule, a shared traffic budget and per-row
   sample counts, loss, RTT percentiles and observed DSCP where available. These work with separate connections before P4
   - DoD: the exit status of a breach differs from those of SPEC §10.4 and is the same with `--direct`. Test a comparison
     where only one class breaches and another lacks samples. Document an alert in docs/ops/metrics.md
2. **Entry points for AI agents.**
   - Publish `capabilities --json` for local or daemon support. Provide offline configuration resolution and a ping dry run
     that show defaults and profile overrides, redact secrets and leave peer capabilities unknown
   - Start the stdio MCP server (`gotwamp mcp`) with status, stats and paged lists. Follow page tokens and report any
     dropped events. Keep `RunTest` outside read-only access (ADR 0010). Enable active tools only with explicit authority,
     destination and traffic limits, bounded duration and an audit record (§11 #31)
   - gRPC reflection on the API, classified as a read-only RPC
   - A JSON Schema of the configuration file, generated from the configuration types, checked in CI against docs/ops/config.md's keys
   - A document of the JSON output (docs/ops/output.md): the shape of each command's output, protojson's conventions (64-bit integers
     and durations as strings, enum names), and from which version the shape is kept stable
   - AGENTS.md that points to CLAUDE.md and maps common changes to the relevant SPEC sections, packages and test commands
   - This plan: the Result and Status blocks of finished items move to a history document, so that the open work comes first
   - DoD: a read-only MCP client lists sessions across pages, reads statistics and cannot send packets. An authorized client completes a
     bounded test and is refused outside policy. `grpcurl` lists services without proto files. Check the schema in an editor
     and test the output document against real success, fallback and error responses
3. **A public Go library.** `internal/twamp/{wire,ntptime,errest}` and `internal/stats` move to `pkg/` (§3 has planned for it; they
   use the standard library only and do no I/O). An ADR settles the import paths, what v0.x promises, and how `declscope shrink`
   treats identifiers that are exported for other modules. The sender and the reflector stay internal for now (§11 #27)
   - DoD: an example program outside the module encodes, decodes and computes statistics with the library; the packages have package
     documentation and examples on pkg.go.dev; coverage stays at 90% or more
4. **Binding to an interface.** `--interface` and an `interface` key for the sender's control and test sockets and for the reflector's
   listeners (`SO_BINDTODEVICE`; a VRF is bound by its master device). The privileges it needs on each kernel are documented
   - DoD: a component test with two VRFs in a network namespace; `ping --direct --interface` works
5. **Parity with twping.** The exponential send schedule of RFC 4656 §5 in twping's `-i` syntax (`0.1e`, `1f`), checked against the
   test vectors of its Appendix B, with the randomness injected as an `io.Reader`; and output in twping's `-M` and `-R` formats
   (research/oss-implementations.md §1.9), so that tools written for twping read gotwamp's results
   - DoD: the deviates match the test vectors; a test compares the keys of `-M` with twping's on the same run in the perfSONAR
     interop suite
6. **Kubernetes.** Example manifests in `deploy/kubernetes/`: the reflector as a DaemonSet, a sender with its configuration in a
   ConfigMap, a NetworkPolicy covering negotiated UDP ports and the scrape configuration. Add a Helm chart on demand
   - DoD: the manifests are applied to a kind cluster in a CI job, and a measurement between two nodes succeeds

- **Status (2026-12-26)**: done except what §11 gates and Kubernetes.
  - Measurement results: `Negotiation` in the start event and in run and window summaries (gRPC, JSON, JSON Lines, the text
    summary's `features` line) has the offered modes, the selected security mode and the extensions in use and skipped; TWAMP
    Light lists configured assumptions; a stored result of an earlier version reads as not known. A skipped extension gives a
    warning. `--require-extension` / `require_extensions` end a Full run in the greeting, before a session is requested. Run errors
    have a reason code (`RunErrorReason`). Case `plan/I-17` runs over both execution paths (`TestExtensionFallback`), and the
    example of the assessment above now warns and lists the three extensions as skipped
  - Diagnostics: summaries count the replies that arrived and were not measured, by reason (`replies_discarded`), and the text
    summary names the usual cause, so a reflector that answers too short no longer looks like plain loss. `gotwamp selftest`
    measures Full and Light against a reflector in its own process. `gotwamp doctor` checks clock, timestamp sources, ports,
    buffers, address families and the API socket without external traffic; with a target it makes one bounded probe per mode and
    reports the last stage reached. Done on 2026-12-26: `quality` in every summary says for each metric whether it can be used and
    why not, with the accuracy of the one-way delays against `accuracy_budget` (SPEC §7.7, ADR 0023)
  - Item 1, thresholds: done except the comparisons (ADR 0023, SPEC §7.7). `gotwamp ping --fail-on` exits with 5 on a breach and 6
    when a threshold could not be evaluated, the same with `--direct`; sessions take `thresholds`, `min_samples` and
    `accuracy_budget`, and a breach shows as a metric, a log record and in the events and JSON Lines. Without thresholds the exit
    statuses are unchanged. `ping` does not inherit `sender.defaults.thresholds`. Unverified: one-way delays between clocks that
    really are synchronized, and the alert rules in a real Prometheus. Comparisons (2026-12-27, ADR 0028):
    `gotwamp ping --compare` over DSCP values or packet sizes, through gotwampd, with `--direct` and in the MCP tools; the rows
    share the traffic of one test, and a condition can compare a row with the first. The DoD case is tested. Checked with the
    real binaries on loopback and in a network namespace that drops one class or large packets. With `dont_fragment`
    (ADR 0029, SPEC §6.1.2) the test packets carry the DF bit and are never fragmented, so that a padding comparison finds
    the path MTU whether ICMP errors come back or not; `reflector.dont_fragment` does the same for the replies. Checked in
    network namespaces with a Linux router and a link of 1400 octets, IPv4 only. A comparison in Full uses one control
    connection, or one per row where the server refuses that (2026-12-27, ADR 0031): checked against gotwampd with one
    connection per client, perfSONAR's twampd in the four security modes (8 connections became 1) and emirica's server.
    Limit: a row that is lost does not tell the direction when both ends forbid fragments. Verified on 2026-12-27 under QEMU (`make test-kernels`): `dont_fragment`, the transmit timestamps after a refused packet,
    and TWAMP Full, Light and `--direct` over IPv4 and IPv6 on Linux 5.4, 5.15, 6.5, 6.8 and 7.0; the kernels before 6.8
    count the refused packet, as ADR 0029 says. Open: a comparison on
    a real network and through a tunnel, and the PromQL examples in a real Prometheus
  - Item 2, entry points for AI agents: done are gRPC reflection (v1 and v1alpha, read-only, checked with `grpcurl`), the JSON
    Schema of the configuration (`gotwamp config schema`), `gotwamp capabilities` (RPC `GetCapabilities`), `gotwamp config resolve`
    and `gotwamp ping --dry-run` (RPC `ResolveTest`; no socket to the target and no DNS query, tested), docs/ops/output.md with
    tests that compare its examples with real runs, and AGENTS.md. `gotwamp mcp` (ADR 0020, SPEC §10.8, docs/ops/mcp.md) serves
    nine read-only tools over stdio, on a protocol layer written with the standard library; a test shows that every tool calls
    read-only RPCs only, and another runs them with a read-only certificate, lists sessions over several pages and finds no packet
    sent. Checked with the official Python SDK (2.4.1 and 1.30.0) against the real binaries; no AI application was tried. The JSON
    output has its stability rule (ADR 0022, §11 #38), and the finished milestones of this plan are in PLAN-history.md
  - Item 2, the active tools (2026-12-27, ADR 0026, §11 #31): a delegated access level between read-only and full. gotwampd
    enforces `daemon.delegation` for all clients together (destinations after the lookup, rate, packets, duration, padding, tests
    at once, a packet budget) and writes an audit record for every test, also a refused one; nothing is delegated until
    `destinations` is set. `gotwamp mcp --allow-tests` offers `run_test` at that level, also over the socket. Checked with the
    Python SDK 2.4.1 against the real binaries: every bound refuses with a reason, and no packet is sent on a refusal. Since
    2026-12-27 (ADR 0030, §11 #40) the bounds also hold per client (`max_concurrent_per_client`,
    `budget_packets_per_client`) and by port (`control_ports` and `light_ports`, 862 by default; `sender_ports`), and the whole
    test packet is bounded: `max_padding` alone had let the STAMP header and TLVs push a packet over the MTU, into fragments
    that the budget did not count. Checked with two client certificates against the real binaries. Known limits: a refused
    name has still been looked up, and the test port that a Full server names is not bounded (it is at the address of the
    control connection). Unverified: IPv6, network namespaces and VRFs, an AI application
  - Item 3, the public library: deferred (2026-12-27, §11 #27)
  - Item 4, interface binding: done for the sender (control connection and test socket), the Full reflector and each Light
    listener, with `--interface` / `-B` and the `interface` keys. The component test with two VRFs passes on Ubuntu kernels 6.8 and
    5.4 under QEMU; the development container's kernel has no VRF support, where it skips. `ci.yml` now loads the `vrf` module
    (unverified until the job runs). Limits, in SPEC §6.1.1: one interface for `reflector.control`, no IPv6 link-local target
    inside a VRF, and the lookup of the target's name is not bound
  - Item 5, parity with twping: the exponential schedule is done and matches the vectors of RFC 4656 Appendix B
    (`interval_distribution`, `ping -i 0.1e`). `ping -M` / `-R` are written from twping's source and **have not been compared with
    the output of a real twping**: the DoD is open until `TestMachineKeys` and `TestRawFields` pass in `make interop`
  - Item 6, Kubernetes: deferred (2026-12-27). It cannot be checked without a cluster, and nobody has asked for it

#### P4: Protocol depth

Begin RFC 8186 independently of the STAMP decision (§11 #28). Track the on-wire format, clock synchronization and timestamp
source separately in the P3 results. The STAMP work needs the peers of P2 and an ADR superseding ADR 0012.

- **Tasks**:
  - RFC 8186, the PTPv2 timestamp format. Add `ptptime` beside `ntptime`, with the TAI offset supplied by the caller. Negotiate
    Modes bit 9 in Full. Configure the format for Light and STAMP and support reply-in-kind where applicable (CMP-24).
    Include boundary vectors, NTP fallback and inconsistent format indicators
  - Reuse a Full control connection for compatible sessions (§11 #32). Exercise RFC 5938 with multiple SIDs, including
    a DSCP comparison where one session stops while another keeps reporting. Keep separate connections for peers without ISC
  - STAMP beyond the base packet (RFC 8762, RFC 8972). Why: SR Linux and Junos OS Evolved implement STAMP (§8.1), and most of the
    extensions published since RFC 8762 are for STAMP (RFC 8972, 9503, 9534), not for TWAMP
    - The reflector identifies sessions by the SSID
    - TLVs, generated by the sender and interpreted on both sides: Class of Service, Timestamp Information, Location, Direct
      Measurement, Follow-Up Telemetry and HMAC. Access Report keeps being returned with the U flag
    - The authenticated mode: HMAC-SHA-256 truncated to 128 bits, with the keys of the keys file. It is not the authentication of
      TWAMP and does not interoperate with it
    - Golden files from the RFC figures, fuzz tests of the TLV decoder, and the cases of §8.3 against stamp-suite and teaparty
  - Hardware timestamping on a NIC with a PHC (N6), and the correction of the difference between the PHC and CLOCK_REALTIME
    (SPEC §13)
- **Not planned**, with the reason: RFC 7717 (the vendor research names no implementation to test against), the YANG model of
  RFC 8913 (gotwampd has no NETCONF or gNMI server to carry it), RFC 9533 / 9534 and RFC 9503 (they measure LAG member links and
  segment-routing paths, which is a router's work), authentication for TWAMP Light (no key distribution is defined; the STAMP
  authenticated mode is the answer), OWAMP (§1.3)
- **DoD**:
  - A new ADR supersedes ADR 0012, and SPEC §6.7 and §13 follow it
  - gotwamp and one other STAMP implementation exchange each TLV above and authenticated packets, in both directions
  - A reflector answers a PTPv2 sender in PTPv2 and an NTP sender in NTP; the one-way delays agree between the formats within the
    Error Estimate
  - Two SIDs start and stop independently. Losing a shared connection invalidates the affected runs and releases all sockets
  - The DoD of N6 is met
- **Status (2026-12-27)**: RFC 8186, the STAMP TLVs, the sessions by SSID and the STAMP authenticated mode are done, and
  so is connection reuse except for a check against another implementation of RFC 5938
  - Shared control connections (ADR 0027, SPEC §5.6.1): monitoring sessions with the same `control_group` run on one
    TWAMP-Control connection when the reflector offers Individual Session Control, and on separate ones otherwise. Off by
    default. The DoD is tested: two SIDs start and stop independently with DSCP 0 and 46, and losing the connection invalidates
    the runs on it and releases every test socket. Checked with two real gotwampd on loopback (one connection for three
    sessions, a stop of one, a killed and restarted reflector) and against perfSONAR's twampd, which does not offer RFC 5938
    and gets separate connections. Unverified: sharing with any implementation other than gotwamp, which none of the open-source ones allows
    (2026-12-27: no usable peer for RFC 5938; a group also runs against a server written from the RFC,
    `TestControlGroupRFC5938Server`), IPv6, a long run of a group. Commands are not pipelined, so RFC5938-3.2-07 stays not implemented
  - STAMP authentication (ADR 0025, SPEC §6.7): the authenticated base packets and the HMAC TLV, HMAC-SHA-256 truncated to 128
    bits; the sender takes the key of `key_id` from its keys file, the reflector finds it by the SSID in
    `reflector.light.stamp_keys_file`; a packet that fails is dropped and counted, never reflected. Exchanged in both directions
    with stamp-suite and teaparty, IPv4, peers built natively. `stamp_zero_ssid` (continue, stop) is the sender's control of a
    reply with a zero SSID. Limits: `stamp_authenticated` belongs to the reflector role, so one gotwampd does not serve TWAMP
    Light and authenticated STAMP together; the keys file is read at startup. Unverified: the Docker images, IPv6, any device
  - STAMP (ADR 0024, SPEC §6.7): a TLV codec with golden sequences and fuzz tests; the reflector processes Extra Padding, Location,
    Timestamp Information, Class of Service, Direct Measurement and Follow-Up Telemetry and tells sessions apart by SSID; the sender
    asks with `stamp_tlvs` and reports the answers. Exchanged in both directions with stamp-suite (every TLV) and teaparty (all but
    Direct Measurement, which it does not have), IPv4, with the peers built natively. Unverified: the Docker images, IPv6, any
    device. Not done: the fields a user-space reflector cannot fill (source MAC, the synchronization source, the kernel transmit
    time in Follow-Up Telemetry)
  - RFC 8186: `internal/twamp/ptptime`; Modes bit 9 negotiated in Full and offered by gotwampd by default, with fallback to NTP
    and `ptpv2_timestamp` in `require_extensions`; `timestamp_format` for the sender; the Light and STAMP reflector answers in
    kind by default (CMP-24). The TAI offset comes from the kernel or from `daemon.clock.tai_offset` / `--tai-offset`; when it is
    not known, round-trip times stay exact and one-way delays are marked invalid. Results report the format of each end. The DoD
    case passes on loopback (`TestTimestampFormatsAgree`: medians within 0.2 µs between the formats)
  - Unverified: any other implementation of the format (SR OS, SONiC), a kernel that knows its TAI offset, and PTPv2 in the
    authenticated modes from the sender's side

#### P5: CLI on other OSes (on demand)

- **Tasks**: first assess whether the remote client alone meets the request (§11 #29). If local measurements are needed,
  support `ping --direct` with user-space timestamps and report the timestamp source and clock uncertainty separately.
  Keep gotwampd, the production reflector and kernel timestamps on Linux. Test each supported CLI in CI and ship archives
- **DoD**: for remote access, test mTLS against a Linux daemon. For direct measurement, run loopback tests on macOS and Windows
  against an in-process test peer. The README states which operations and timestamp sources each platform supports
- **Status (2026-12-26)**: not started; taken up only when someone asks for it (§11 #29)

---

## 7. Test Strategy

| Layer | Target | Method | Where run |
|--------|------|------|----------|
| Unit (golden) | `twamp/wire`, `ntptime`, `errest` | Exact match against byte sequences derived from RFC figures, boundary values (minimum length / maximum padding / IPv6), round-trip property | `go test` (every PR) |
| Unit (fuzz) | All decoders and parsers of outside input, files and the command line included | The seed corpus runs as unit tests; `go test -fuzz` runs every target in `fuzz.yml`, which keeps the corpus between runs | Every PR (seeds) / nightly (fuzzing) |
| Unit (logic) | `stats`, `schedule`, `store`, `config` | Expected values for known inputs, time determinism via `testing/synctest` | Every PR |
| Compatibility | The binaries of the base commit with and against those of the tree | The four pairs of `gotwamp` and `gotwampd` over the API, each sender against each reflector, the example configurations, the JSON output, the metrics, the JSON Lines records and the MCP tools; the base is the reference, and a break on purpose is a line with a reason in `test/compat/accepted-differences.txt` | Every PR (`compat`); locally `make test-compat` |
| Component | sender ⇄ reflector (Light / Full) | Same-process loopback, `netns` + `veth` + `tc netem` (delay, jitter, loss, duplication, reordering), resilience to source spoofing and malformed packets | Every PR and nightly, in CI with netns and netem; locally `make test-component` (sudo) |
| Interoperability | perfSONAR, open-source peers, NOS containers | Bring up the §8 topologies with containerlab / docker compose, measure bidirectionally and check against thresholds | Every PR and nightly (perfSONAR and the open-source peers) / manual (NOS) |
| Accuracy | `tstamp`, send loop | Distribution of differences against known delay (netem), kernel vs userspace, degradation under load (CPU contention) | Manual + report |
| Performance / endurance | Whole daemon | Scaling of sessions × pps, 24h soak, allocation checks with pprof, `-race` | Every PR (short soak and load) / before release |
| Benchmarks | The packages with a benchmark | Base and head run in turns on one runner; the comparison is in the summary of the run. Fails when a benchmark allocates more often per operation; the times fail nothing | Every PR (`bench`); locally `make bench-compare` |
| Other kernels | The tests that open sockets | Ubuntu kernels from Linux 5.4 on in QEMU, with IPv6 (`test/kernels`) | A PR that changes the sockets, the timestamps or the protocol, and nightly (`kernels`); locally `make test-kernels` |
| Static | Everything | golangci-lint, govulncheck, buf lint/breaking | Every PR |

Two tiers (v0.23). **Locally**, `make test-quick` (`go test -race -short`) is what a contributor runs while working: it leaves out the tests whose cost is the size of their data or a wait in real time, and takes under a minute. **CI** runs every layer above for every pull request, in parallel jobs, so that nothing has to be checked by hand before a merge and a contributor needs no Docker, QEMU or root. A test has to pass on a busy machine: it waits for an event and not for a time, and does not give back a port that it binds again later.

Test data handling: pcaps and expected values obtained from interop are stored in `test/interop/fixtures/` and used as the basis for regression judgments.

---

## 8. Interoperability Test Plan

### 8.1 Targets and priorities (updated with research results)

Research notes: research/oss-implementations.md, research/vendor-cisco.md, research/vendor-juniper.md, research/vendor-others.md (supplementary research).

| Priority | Target | How to obtain | Roles that can be paired with gotwamp | Notes |
|------|------|----------|-------------------------------|------|
| Required | perfSONAR `twampd` / `twping` | Docker `perfsonar/testpoint` (free) | **Full only**: twping → gotwampd reflector, gotwamp sender → twampd | OSS reference. **Does not support TWAMP Light**, so it cannot be used for Light verification. Main target for CI automation |
| Required | gotwamp ⇄ gotwamp | — | All Full / Light combinations | Foundation for regression tests. Fault injection with netem |
| High (P2) | getCUJO/twamp-light, nokia/twampy | Pinned source, Docker | Light sender and reflector | Check both directions independently. A 38-octet twampy reply (issue #17) falls below CMP-12's minimum |
| High (P2) | stamp-suite, teaparty | Pinned source, Docker | STAMP sender and reflector | Test the base packet first, then each P4 extension separately |
| High (P2) | emirica/twamp-protocol | Pinned source, Docker | Full client and server, unauthenticated | RFC 6038 and RFC 7750 (I-15), since 2026-12-27. ncode/twamp and halacs/twamp_nc were examined and are not used: neither has the commands of RFC 5938 (research §9) |
| High | Juniper vJunos-router | juniper.net (free download, containerized with vrnetlab) | **Full Client+Server, Light Client+Server** (vMX-based, Light is 21.1R1+) | The only freely available device that "has an RFC 5357 Control-Client". The Server requires `client-list` (allowed CIDRs). Full on Junos OS is IPv4 only. Behavior on vJunos is not confirmed by primary sources (UNVERIFIED) |
| High | Nokia SR Linux | `ghcr.io/nokia/srlinux` (free, no account required) | **Full Server+Reflector** (Unauth, default network-instance only), **STAMP reflector** (23.7+), **STAMP sender** (24.7+, OAM-PM IP). No Control-Client. STAMP is wire-compatible with TWAMP Light | Unconfirmed whether the `twamp` / `stamp` / `oam-pm-ip` feature flags are enabled in the container version (check with `info from state system features`). Without a license, the datapath is limited to 1000pps with weekly restarts. Receiver Port must be 862 or 49152–65535 |
| Out of scope | Arista cEOS-lab | arista.com (free account) | EOS TWAMP is only link-delay for IS-IS FlexAlgo (TWAMP Light, 7280R3/7500R3/7800R3 hardware only, IPv4 only); there is no general-purpose server/reflector | Cannot be verified on cEOS-lab, so it is removed from the plan |
| Medium | Cisco XRd (Control-Plane) | cisco.com (containerlab documentation states a service account is required) | PM (Performance Measurement) **TWAMP Light sender/responder** is supported with software timestamps from 24.3.1. Presence of `ipsla server/responder twamp` is unconfirmed | Cisco OSes **do not have an RFC 5357 Control-Client** (reflector only). Can act as a Light sender to verify the gotwampd reflector |
| Medium | Cisco CSR1000v / C8000V | cisco.com (evaluation license) | IP SLA TWAMP responder (**Full Server+Reflector**). TWAMP Light is not supported on the ASR1k family | For verifying gotwamp sender → Cisco reflector (Full). Unauthenticated only |
| Medium | Juniper vJunosEvolved | juniper.net (free) | `services monitoring twamp` (Evolved). STAMP (RFC 8762) as well | Timestamping on the virtual PFE (RE time with `offload-type none`) needs to be checked |
| Low | Cisco N9Kv | cisco.com | Presence of an NX-OS TWAMP responder is unconfirmed | Known bug of Error Estimate Multiplier=0 in older versions. IPv6 reflection defect (10.2(4)) |
| Low | SONiC-VS | Free (Azure pipeline artifact) | TWAMP Light sender/reflector (HLD 2023-06, ports 862/863/1025–65535, interval 10/100/1000ms) | Unconfirmed whether the VS image includes the twamp container |
| Low | VyOS (rolling) | Free | Full server (862) via perfSONAR twampd | Equivalent to perfSONAR. optional |
| Low | Nokia SR OS (vSIM) | License required | Full server, Light reflector (862 / 64364–64373, prefix required), OAM-PM Light sender | Only if a license is available |

Key points:

- perfSONAR twping exercises gotwampd's **Full server and reflector** today. Junos and the Go clients above are candidates
- For **Light**, try Junos and Cisco XR PM in both directions and SONiC as a sender where supported. Record runs against
  SR Linux STAMP as cross-protocol tests. They do not establish native Light support on that platform
- Some free images still require an account or entitlement on the vendor site, so in CI perfSONAR and gotwamp-to-gotwamp are required, while NOS tests "run if the image is available"
- The open-source peers need no account and run in Docker, so they can run nightly beside perfSONAR (P2). They are the only peers at hand for STAMP TLVs and RFC 6038 until SR Linux runs; none of them has RFC 5938

### 8.2 Topology

```
                 containerlab bridge (mgmt + data)
   +-----------+        +-----------+        +-----------+
   | gotwamp   |--------|  netem    |--------| peer      |
   | (sender/  |        | (optional)|        | perfSONAR |
   |  reflector|        |           |        | vJunos    |
   +-----------+        +-----------+        | SR Linux  |
                                             | XRd ...   |
                                             +-----------+
```

- Assign both IPv4 / IPv6 on the data plane and run each case in both address families (Full on Junos OS is IPv4 only)
- gotwamp participates as a container rather than on the host network, so the distributed image itself is verified
- NOS-side configurations (Junos `client-list`, Cisco `ip sla responder twamp`, Light test-sessions, etc.) are stored in `deploy/containerlab/configs/`

### 8.3 Case list (excerpt)

Use suite-qualified IDs in reports. For example, `plan/I-05` below covers NOS Light, while `perfsonar/I-05` in
[the existing suite](ops/interop.md) covers Full security modes. Keep historical IDs in their respective suites.

| ID | Direction | Mode | Content | Pass criteria |
|----|------|--------|------|------|
| I-01 | gotwamp → perfSONAR twampd | Full | Default parameters, 100 packets | loss 0, RTT consistent with ping |
| I-02 | perfSONAR twping → gotwampd | Full | Default, variable `-s` padding, `-D` DSCP, `-Z` | twping exits normally and the `-M` statistics are reasonable |
| I-03 | gotwamp → perfSONAR | Full | IPv6 | Same as above |
| I-04 | gotwamp → perfSONAR | Full | Invalid Modes / timeout / mid-session disconnect | Exits with an appropriate error and no goroutines remain |
| I-05 | gotwamp → NOS Light reflector | Light | Port 862 / vendor default port, padding 0 / 27 / 1400 | The reflector replies and TTL/DSCP reflection matches the expectations in SPEC §11 |
| I-06 | NOS Light sender (Cisco PM querier / Junos light client / SR Linux, etc.) → gotwampd | Light | Session configured on the NOS side | NOS-side statistics are reasonable |
| I-07 | gotwamp ⇄ gotwamp | Full / Light | netem loss 5% / duplication / reordering / delay 10ms±2ms | Statistics within ±1% of injected values, median RTT error < 50µs (kernel timestamp) |
| I-08 | any → gotwampd | Full | 50 concurrent connections / 4 sessions each | Limit settings work, and excess is refused with Accept=4/5 |
| I-09 | vJunos client (test-count 0) → gotwampd | Full | Long-running test repeating Request/Start/Stop on the same control connection, TCP keepalive | Sessions are established every time with no leaks |
| I-10 | gotwamp → vJunos server | Full | Inside/outside client-list, port 862/non-862, multiple sessions, server-inactivity-timeout | Accepted / refused as expected |
| I-11 | gotwamp → Cisco IP SLA TWAMP responder | Full | Start Time real time/0, Modes=2/4, explicit Receiver Port | Record the acceptance conditions and update SPEC §11.3 |
| I-12 | STAMP sender (stamp-suite / teaparty) → gotwampd light | Light | 44-octet base packet | Reflected, and the sender obtains RTT |
| I-13 | gotwamp `--light --stamp` → STAMP reflector (stamp-suite / teaparty) | Light | Base packet with and without an SSID, padding as an Extra Padding TLV | Reflected with the SSID copied and the same length; RTT obtained |
| I-14 | nokia/twampy sender → gotwampd; gotwamp → twampy responder | Light | Default parameters, IPv4 and IPv6 | twampy reports its statistics with no loss. The other direction is recorded as it turns out: a 38-octet reply is discarded by gotwamp (§8.1) |
| I-15 | gotwamp ⇄ emirica/twamp-protocol | Full | Unauthenticated: RFC 6038 Reflect Octets and Symmetrical Size, RFC 7750, alone and combined. A / E and RFC 5938 Start-N / Stop-N have no usable peer | Check negotiation and the resulting control messages, reflected octets and lengths separately for each direction |
| I-16 | gotwamp ⇄ getCUJO/twamp-light | Light | Fixed ports, padding 0 / 27 / 1400, IPv4 and IPv6 where available | Match replies to requests, check lengths, TTL and DSCP, and record the reflector sequence policy |
| I-17 | gotwamp → perfSONAR or a local peer offering no extensions | Full | Request ISC, Symmetrical Size and DSCP monitoring, then require each separately | Optional requests report fallback. Required requests fail before test traffic. Neither counts as a passed extension test |
| I-18 | gotwamp ⇄ peer offering RFC 7750 | Full | With and without Reflect Octets, check padding around 27 + L and 30 + L for open and Mixed (§11 #18–#19) | Compare S-DSCP-ECN and returned octets with the packet capture. Document any length differences and the open mode runs with emirica/twamp-protocol (I-15); Mixed stays open until a peer runs |

### 8.4 Automation

- `make interop` runs perfSONAR with Docker Compose, and `INTEROP_CLI=1` adds the CLI script. `interop.yml` has a job of
  its own for each independent peer (`make interop-twamplight`, `-twampy`, `-emirica`, `-stamp`). containerlab is not automated. Keep licensed runs such as vJunos manual
- Check captures against expected fields and retain sanitized fixtures from isolated labs. Record unsupported features,
  unavailable images and skipped runs separately from failures

### 8.5 Coverage and evidence (P2)

The [IANA TWAMP registries](https://www.iana.org/assignments/twamp-parameters/twamp-parameters.xhtml) give two
implementation counts at `c51a39c`. Full supports 8 of 10 assigned Modes bits (0–6 and 8) and 7 of 8 operational command
numbers (2, 3, 5 and 7–10, excluding reserved, forbidden and experimental values). Bit 7 (RFC 7717), bit 9 (RFC 8186)
and command 11 (RFC 9533) are defined but unsupported in sessions. These counts measure feature breadth. RFC conformance requires evidence
for individual requirements, and STAMP has its own scope.

- Start a machine-readable inventory with RFC 5357 and the extensions in I-15, I-17 and I-18. Give each requirement a
  stable ID, RFC section and errata, role, MUST or SHOULD, applicability, implementation status and test references
- Record peer and version, platform or image digest, direction, address family, settings, negotiated features, observed
  behavior, outcome, date and evidence link. Distinguish documentation, loopback, independent software, virtual NOS and
  hardware. A profile inherits only the evidence for its tested version and direction
- Generate per-role totals for implemented, tested and independently verified requirements. Show the applicable
  denominator and unreviewed sections. CI checks IDs, test references and generated tables. A skip, fallback or missing
  peer cannot increase the verified count

Status (2026-12-26): the inventory exists in [docs/conformance](conformance/README.md), checked and regenerated by
`go test ./test/conformance`. It holds 480 requirements of RFC 4656 (the parts TWAMP uses), 5357, 5618, 5938, 6038, 7750 and,
since 2026-12-27, 8186, 8545, 8762 and 8972, bound to roles. STAMP is a profile of its own (Session-Sender and Session-Reflector), so its
open requirements do not change the totals of TWAMP Light. "Implemented" is a reading of the code; "tested" needs a test that cannot skip; "verified" needs a passed run
against other software.

| Profile | Applicable | Implemented | Partial | Not implemented | Tested | Verified |
|---------|-----------:|------------:|--------:|----------------:|-------:|---------:|
| TWAMP Full | 385 | 357 | 18 | 10 | 331 | 122 (perfSONAR, twampy, emirica, twamp_nc) |
| TWAMP Light | 78 | 75 | 2 | 1 | 68 | 39 (twamp-light, twampy, stamp-suite, teaparty) |
| STAMP | 241 | 222 | 12 | 7 | 219 | 113 (stamp-suite, teaparty) |

- The first version of the inventory listed eight open requirements at MUST level and places where SPEC disagreed with an RFC or
  with itself. Each was checked against the RFC text. Fixed: the Server ignores Mode bits other than the security modes
  (RFC 4656 §3.1), answers every unexpected command with Accept 3 (RFC 5357 §3.5), accepts the Stop-Sessions count after REFWAIT
  either way, and the Reflect Octets bound and the Server octets follow RFC 6038. Written down as deliberate, with the reason: the
  Timeout cap at REFWAIT, passphrases of arbitrary octets (as perfSONAR), the short padding without Symmetrical Size, and the
  conflict between RFC 6038 §4.3 and RFC 7750 §2.2.2. The decisions this left to the maintainer are made (§11 #34–#37)
- Checked by hand against perfSONAR's twampd and twping 5.2.6 built from source, IPv4, four security modes, both directions: no
  loss in 36 runs. The Docker suite of CI has not run on these changes
- RFC 5938 has no independent verification and no usable peer (§6 P2). RFC 6038 and RFC 7750 are verified in part with
  emirica/twamp-protocol since 2026-12-27 (11 of 52 and 10 of 14 requirement-role pairs of TWAMP Full), unauthenticated only;
  RFC 6038 also over IPv6 as client. With a security mode they have no usable peer (§6 P2). STAMP has run against stamp-suite and teaparty (§6 P2), and those runs
  verify 113 requirement-role pairs of the STAMP profile: 63 of 116 for the Session-Sender and 50 of 125 for the
  Session-Reflector. Unverified there: teaparty's reflector over IPv6, and a TWAMP Light sender against `light.stamp`. No run against a network OS or
  hardware has passed
- The two IANA counts above held when they were written; with RFC 8186, Full now supports 9 of the 10 assigned Modes bits (0–6, 8
  and 9). RFC 8186 and RFC 8545 have requirement files since 2026-12-27 (17 and 13 requirements; reading them against the code found
  no defect, and one MAY that gotwamp has in part: a setting that uses PTPv2 without the negotiation). RFC 8186 is verified
  for 6 of 20 implemented pairs in Full, 8 of 8 in Light and 4 of 4 in STAMP; RFC 8545 for 14 of 15, 5 of 5 and 3 of 3. What
  is left of RFC 8186 needs a TWAMP Full peer with PTPv2 timestamps, which none of the peers has. RFC 7717, 8913, 9503, 9533 and 9534 have no requirement file

---
## 9. Quality Criteria and Development Process

- **Coding conventions**: `gofumpt` formatting, golangci-lint defaults + `errcheck`, `gosec`, `revive`. Doc comments on exported identifiers
- **Test criteria**: coverage of 90% or more for `internal/twamp` and `stats`, 70% or more overall; `make cover` and CI fail below them (`.github/scripts/coverage.sh`). `-race` required. A test of more than about two seconds is skipped with `-short` (§7)
- **Commits**: Conventional Commits (`feat:`, `fix:`, `docs:` …), in English. Green CI required per PR
- **Branches**: `main` is protected, feature branches + PRs. Breaking changes are allowed during v0.x but must be noted in the CHANGELOG
- **Versioning**: SemVer. The gRPC API keeps `gotwamp.v1`; breaking changes go into a `v2` package (detected with `buf breaking`)
- **ADR**: design decisions (IPC method, timestamping strategy, Light reflector sequence scheme, etc.) are recorded in `docs/adr/`
- **Security**: run govulncheck in CI. Because the reflector by default has no ACL and port 862 open, document the exposure surface (amplification factor, REFWAIT, limits)

---

## 10. Risks and Mitigations

| Risk | Impact | Mitigation |
|--------|------|------|
| Send-timing jitter caused by the Go runtime (GC / scheduler) | Errors of tens to hundreds of µs in measured values | Obtain send/receive times with kernel timestamps and use them in calculations. Make the hot path allocation-free, and document `GOGC` guidelines and the systemd `CPUSchedulingPolicy` option |
| TX timestamps arrive asynchronously (MSG_ERRQUEUE) | T1 in the packet differs from the actual send time | Put the user-space time just before sending in the packet, and use the kernel TX time obtained afterwards for RTT calculation. Error Estimate declares the error of the user-space method |
| Bind permission for port 862 (<1024) | Fails when run as non-root | Grant `CAP_NET_BIND_SERVICE` via systemd / the container. Also allow an alternative port via configuration |
| NOS images have limited TWAMP support, or it does not work in the container version (cEOS found to be unsupported, SR Linux feature flags unconfirmed, no primary sources for vJunos) | Light / Full NOS interop tests cannot be performed | Pin supported releases based on research results. Make gotwamp-to-gotwamp + perfSONAR the main targets, and run NOS tests "if available" |
| One-way delay (T2−T1, etc.) depends on clock synchronization | Presenting incorrect values | Determine validity from the S bits at both ends and the adjtimex sync state; when invalid, make it explicit in the UI (the value is shown but flagged). Document that IPDV does not require synchronization |
| NTP timestamp 2036 era problem, leap seconds, clock steps | Broken time conversion, negative RTT | Era-aware conversion and unit tests. Count negative RTTs and display them separately |
| Dynamic Receiver Port allocation in Full mode does not work well with firewalls / NAT | Interop failure | Port range setting on the reflector side, explicit specification on the sender side, NAT relaxation (source validation off) option |
| Cardinality explosion of Prometheus metrics | TSDB load | Limit labels to `session`, `target`, `mode`, and user-defined labels (with an upper bound). Per-packet data goes to JSONL |
| Differences in TWAMP interpretation between vendors (padding truncation, Sender Address required/forbidden, Light size validation, etc.) | Cannot communicate with some devices | Implement the pitfalls in research/vendors.md as configuration overrides (compatibility knobs), with RFC-compliant defaults |
| Permission management for the Unix domain socket | Any user can operate the daemon | Socket is 0660 with a dedicated group, created via systemd `RuntimeDirectory` |
| Vendor devices do not have an RFC 5357 Control-Client (Cisco is reflector only) | Hard to verify gotwampd's Server/Reflector with external clients | Use perfSONAR twping and the Junos client as Full verification peers, and verify Cisco on the sender side (gotwamp → Cisco reflector) and with the PM Light sender |
| Conditions for obtaining free images (Cisco requires entitlement, Arista/Juniper require an account) | Automated interop in CI is limited | Make perfSONAR + gotwamp-to-gotwamp required in CI, and run NOS tests optionally in nightly / manually |
| Known bugs in vendor reflectors (NX-OS Multiplier=0, XE RSP3 Hop Limit 64, ACX 10-second Start-Ack delay) | Misinterpreted measurements or failed runs | Set compatibility knobs (SPEC §11.2) to the lenient side by default, and log a warning when detected |
| Sending malformed packets to third-party equipment | Device reboots (CVE-2025-20154, etc.) | Limit fuzz and error-path tests to gotwamp-to-gotwamp; send only normal traffic in interop tests |
| Constraints of the free SR Linux container (presence of feature flags, 1000pps limit, weekly restarts) | Light / Full NOS interop cannot be performed, or long-running tests are interrupted | Check features right after startup to decide whether to skip, keep the interop rate at 10pps or below, and run long-running tests gotwamp-to-gotwamp |
| Receiver Port constraints of vendor Servers (SR Linux / Junos Evolved require 862 or 49152–65535, IOS-XR 57343 or below) | The default requested port is refused | Set the default range of the source port and requested Receiver Port to 49152–57343 (SPEC CMP-21) |

---

## 11. Open Questions / To Be Confirmed

Updated on 2026-12-26 (v0.9 of this plan). Rows 1–8 come from v0.1, 9–12 from v0.2, 13–17 from v0.3 and 18–19 from v0.4.
Version 0.5 decided row 19 and added rows 20–23. Version 0.6 decided rows 22 and 23 and added row 24.
Version 0.7 decided rows 17 and 24, completed row 7 and added row 25. The value phase in §6 introduced rows 26–29 in v0.8
and rows 30–33 in v0.9.

| # | Item | Current choice / status | Decision timing |
|---|------|--------------|----------|
| 1 | Go module path / GitHub owner, publication | `github.com/Akkanbe/gotwamp`, Apache-2.0. Published on GitHub on 2026-10-14, in one initial commit. SPEC.md, PLAN.md and research/ are now part of the public repository (the .gitignore exclusion was removed), and every document is in English | Decided |
| 2 | Default padding | 27 octets for Unauthenticated, Mixed and Light (symmetric: sender 41 B / reflector 41 B). 64 octets for Authenticated / Encrypted when `padding` is not set (symmetric: 112 B / 112 B; ADR 0015, SPEC Appendix A). A written value is always honoured | Decided (2026-12-26) |
| 3 | Light reflector sequence number scheme | Per-flow counter (default) + `copy_sender` option (ADR 0003) | Decided |
| 4 | Whether to use multiple sessions per control connection in Full mode | The Control-Client can request several sessions on one connection and supports ISC (RFC 5938). The daemon still runs one session per run; a continuous Full session keeps one control connection (ADR 0007) | Decided (one session per run; since 2026-12-27 several runs can share a connection, ADR 0027) |
| 5 | Daemon-independent CLI mode | `gotwamp ping --direct` (ADR 0019, N5) | Decided (2026-12-26) |
| 6 | Result persistence | `store.backend`: `memory` (default) or `sqlite` (ADR 0013), with retention and a size limit. Per-packet records are not persisted | Decided (M7) |
| 7 | Remote exposure of gRPC (TCP + mTLS) | Opt-in `daemon.api.tcp` with mutual TLS 1.3 and `allowed_names` (ADR 0010); the UDS stays the default. Since 2026-12-26: `read_only_names` gives certificates a read-only level (every RPC is classified, and an unclassified one needs full access), and a reload re-reads the certificate, key and CA files, keeping those in use if the new ones cannot be used. What stays: the name lists and the other `daemon.api` keys take a restart, and so does closing the open connections of a client that was dropped | Decided (M7; authorization and certificate reload 2026-12-26) |
| 8 | Final list of NOS interop targets | perfSONAR (required), vJunos-router and SR Linux (high), SONiC-VS / VyOS (optional). cEOS is out of scope. SR Linux v26.7.2 has no `/oam` on its default models (7220 IXR-D3L / D2L) when run alone in Docker; the service-provider models remain to be checked under containerlab | Decided (the SR Linux feature check remains, N3) |
| 9 | OTLP export | Implemented as OTLP metrics over gRPC or HTTP (ADR 0018, SPEC §9.11) | Decided (2026-12-26, N4) |
| 10 | `reflector.control.enforce_start_time` | Wired (SPEC CMP-26; default false, a change takes a restart) | Decided (2026-12-26, N1) |
| 11 | Metrics: `DROP_REASON_AUTH`, splitting `packets_stray_total` | The reflector has the reason `auth`. `gotwamp_sender_replies_discarded_total{reason}` (malformed, auth, late, stray, foreign_source) replaces `packets_stray_total`, without an alias (ADR 0016, SPEC §9.6) | Decided (2026-12-26, N1) |
| 12 | Container image publication | `ghcr.io/akkanbe/gotwamp`, pushed by `release.yml` on a tag (ADR 0017). The package has to be made public after the first push | Decided (2026-12-26, N1) |
| 13 | `daemon.limits.result_history` default against the RSS target | The default stays 1440. The history keeps compact entries (about 1.44KiB per result), and the target of SPEC §12.1 is restated as RSS < 80MiB + sessions × `result_history` × 3KiB: below 500MiB for 100 sessions (measured 437–464MiB), below 190MiB with 360 | Decided (2026-12-26, by the maintainer) |
| 14 | A read-buffer setting for gotwampd | `reflector.read_buffer` and `sender.read_buffer` (unset: 1MiB; 4KiB–512MiB). gotwampd logs at startup when `net.core.rmem_max` caps the buffer (SPEC §8.6, §9.2) | Decided (2026-12-26) |
| 15 | The OTLP exporter in `gotwamp status` | Shown, with the JSON Lines exporter: `GetStatusResponse.otlp` and `.jsonl` (SPEC §9.5, §10.2) | Decided (2026-12-26) |
| 16 | `CLAUDE.md` dependency diagram | `internal/testrun` added between `internal/{daemon,cli}` and `internal/{schedule,store,export,config}`, as in SPEC §4.3 and §5 of this plan (2026-12-26) | Decided |
| 17 | Signing of the release artifacts | `checksums.txt` and the image are signed with keyless cosign by `release.yml` (ADR 0017); no package-level GPG signatures, no provenance attestation. Unverified until a tag is pushed: the signing steps have never run, and every action of the workflows, `sigstore/cosign-installer` (v4.1.4) included, is pinned by the commit that its version tag named on 2026-12-27, which Dependabot keeps up to date. A ruleset restricting who can create `v*` tags is recommended: whoever pushes one gets a validly signed release | Decided (2026-12-26); check at the first tag |
| 18 | RFC 7750: the unauthenticated sender packet with Symmetrical Size | 28 MBZ octets, as in the figure of the published RFC; the research notes had recommended 30. Checked on 2026-12-26 against rfc7750.txt from www.rfc-editor.org: bit 8, S-DSCP-ECN at 41 / 81 with 2 / 14 MBZ octets after it, and the 28 MBZ octets of Figure 4 are as implemented. The RFC has no errata, so its inconsistency (a sender packet of 42 octets against a reflector header of 44; "by 4 octets" in the text, 3 in Figure 2) is uncorrected | Checked with emirica/twamp-protocol on 2026-12-27: its client sends the 42-octet packet with 28 MBZ octets and gotwampd answers it; its server reads gotwamp's. Open mode only; the authenticated and encrypted layouts have not run with other software |
| 19 | RFC 7750 with Reflect Octets (Unauthenticated / Mixed, no Symmetrical Size): the padding lower bound | 27 + L is accepted, as in RFC 6038 (30 + L until 2026-12-26, which refused peers sending 27 + L to 29 + L). The reply is max(received, 44 + L) octets, so that the L octets are never cut: up to 3 octets longer than the request below 30 + L. This is our interpretation, since neither RFC defines the combination; with Symmetrical Size the bound stays 2 + L | Decided (2026-12-26). emirica's client accepted the longer reply on 2026-12-27 without comparing lengths, and its server returns no padding, so the run says nothing for or against our reading |
| 20 | Sender Address of TWAMP Full sessions | `reflector.control.sender_address`: `any` (default) or `peer`. With `any`, a client that the ACL allows can name another host as the sender, and can make two unauthenticated Full reflectors reflect to each other without end (SPEC §6.6, §12.3). `peer` refuses such requests but breaks clients behind NAT and clients whose test packets come from another host than the control connection. Whether `peer` becomes the default is open. Since 2026-12-26 a test shows the loop on loopback without spoofing (`TestReflectLoop`: more than 1,000 reflections from one packet, ended by ending a session) and the refusal with `peer` (`TestReflectLoopPeer`); `peer` with `verify_sender: none` gives no protection; the configuration check warns of it | Before v1.0 |
| 21 | Limits on control connections before the set-up | `setup_timeout` 30s (a silent client held a slot for SERVWAIT, 900s, before). `max_connections_per_source` 0, no limit, so that existing deployments behave as before | Decided (2026-12-26). Revisit the per-source default before v1.0 |
| 22 | Size of the `ListReflectorSessions` response | Paged: at most 10,000 entries a page (`limit`, `page_token`, totals), oldest first, so that a page stays under 3MiB; `gotwamp reflector sessions --limit N` (default 1000, 0: all). Before, a full Light flow table (65,536 flows) gave about 4.7MB, above gRPC's default limit of 4MiB. An older client gets the first 10,000 entries and no sign that there are more | Decided (2026-12-26) |
| 23 | Number of sessions created through the API | `daemon.limits.max_sessions`, default 10,000 (1–100,000), counts configured and API-created sessions together: `CreateSession` beyond it gets ResourceExhausted, and a configuration or reload beyond it is refused. It was 5,000 for a few hours, until row 24 was decided. With 10,000 sessions the real binary started in 0.97s and the answer to a reload replacing them all is 2.5MB; above the default, that answer can pass gRPC's 4MiB, and more than 8,192 test sockets at once need a wider `sender_port_range` (read from the code, not tested). An API client that fills the limit blocks a reload that adds sessions | Decided (2026-12-26) |
| 24 | Size of the `ListSessions` response | Paged, by name: at most 400 sessions a page (6,312 octets per session with every field at its longest), and a page ends before it exceeds 3MiB, because label names and error texts have no length limit; `sessions_total`. `gotwamp session list` follows the pages and shows every session. A gRPC client that does not follow the pages sees the first 400 | Decided (2026-12-26) |
| 25 | The per-packet records when no reply arrives | The store keeps the records of "the latest run or window", but three cases disagree: a run that fails before sending keeps the records of the run before, a run that loses every packet leaves none, and a continuous run aborted just after a window opened discards the records of the window before. Nothing reads them through the API today (the store's `Packets` has no caller outside the tests and the SQLite store). Found by the review of #13 | Decided and implemented 2026-12-26 (SPEC §9.4): the records are always those of the run or window of the latest summary in the history. A run that fails before it sends has a run_error and no summary, so it changes nothing. Records are not persisted: after a restart a session has none until its next summary, which an API that exposes them must tell apart from "nothing sent" |
| 26 | When to push the first release candidate | Proposed: now, before P2. The release workflow, the signing and the ghcr.io package can only be verified by running them on a tag, and a release candidate promises nothing about interoperability. The alternative is to wait for the compatibility table of P2, so that the first release carries it | Decided 2026-12-28: the first release is v0.9.0, with the compatibility table, and the maintainer makes it |
| 27 | The scope of a public Go library | Proposed: the protocol layer first (`wire`, `ntptime`, `errest`, `stats`), which uses the standard library only and does no I/O; the sender and the reflector stay internal until their interfaces have settled, because a public API of them has to be kept stable through every refactoring of the daemon | Deferred (2026-12-27); the proposal stands for when a user of the library appears |
| 28 | STAMP beyond the base packet | ADR 0012 limits STAMP to the base packet and the SSID. P4 proposes TLV processing, the authenticated mode and sessions by SSID, which reverses that decision and needs a new ADR. The reason to reconsider: STAMP is what SR Linux and Junos OS Evolved implement beside TWAMP, and where most new extensions go | Decided 2026-12-26 (ADR 0024): TLV processing and sessions by SSID. Decided 2026-12-27 (ADR 0025): the authenticated mode and the HMAC TLV, with the keys of the keys files and the reflector's key chosen by the SSID. The rule that tells TLVs from TWAMP padding by the U flag stays |
| 29 | Other OSes | A non-goal since v0.1 (§1.3). For macOS and Windows, decide whether to start with remote access to Linux or also support local `ping --direct` with user-space timestamps | Open on demand (P5) |
| 30 | Result quality and thresholds | Decide how callers specify an accuracy budget and minimum sample count. Define how unavailable observations, unknown clock bounds, partial runs and threshold breaches appear in the API and CLI. Preserve the current exit statuses for invocations without thresholds | Decided 2026-12-26 (ADR 0023): without thresholds nothing changes; a breach has exit status 5 and a threshold that cannot be evaluated 6, and neither passes. `min_samples` and `accuracy_budget` say which results count; a one-way delay with an unknown error bound is never usable |
| 31 | Delegating measurements | ADR 0010 already separates read-only and full clients. Decide how to authorize bounded measurements without granting session writes or reloads. Enforce allowed destinations after resolution and limit rate, concurrency and duration at the daemon across clients | Decided 2026-12-27 (ADR 0026): a delegated access level; off by default on both sides; gotwampd enforces destinations, rate, packets, duration, concurrency and a packet budget for all clients together and audits every test |
| 32 | Sharing Full connections | Define which peer, source, security identity and negotiated features must match. Specify cancellation, reconnect and failure handling per SID before sharing a connection across runs | Decided (2026-12-27): opt-in with `control_group`, RFC 5938 required, otherwise separate connections (ADR 0027) |
| 33 | Multi-site monitoring | Before building a mesh controller, test a small site matrix over existing mTLS APIs. Budget aggregate packets per second, ports, history and exporter capacity. Distinguish the 10,000 configured sessions of #23 from sustained concurrent measurements. Record drops, timing error and memory over a 72-hour follow-up to N7 | On demand after P3 |
| 34 | A capacity limit for Full sessions | RFC 4656 §6.5 wants a limit on the network capacity a Server lets clients use, on by default. Connections, sessions and sizes are limited; the packet rate of a Full session is not (SPEC §5.10). Proposed: a packets-per-second key under `reflector.control`, off by default, which keeps the requirement at "partial"; on by default would comply and could break high-rate users | Decided 2026-12-26: `reflector.control.rate_limit_pps`, a token bucket for each Full session, off by default. Implemented; the requirement stays partial |
| 35 | A newline in a passphrase | Since the RFC inventory, a keys file with a text passphrase that contains CR or LF stops gotwampd at startup (RFC 5357 §3.1, MUST NOT). Such a file, shared with perfSONAR, worked before. The alternative is a warning | Decided 2026-12-26: it stays an error |
| 36 | The Reflect Octets bound with nothing to reflect | A session with `extensions: [reflect_octets]` and an explicit padding below the bound of RFC 6038 §4.2 (27; 64 in authenticated and encrypted mode) now fails; the defaults are not affected | Decided 2026-12-26: it stays as implemented |
| 37 | The maximum Count | RFC 5357 §6: "SHOULD have a configuration control to limit the maximum Count value". It is fixed at 32768, the default the RFC recommends; a key would meet the requirement | Decided 2026-12-26: `max_pbkdf2_count` (sender defaults, sessions, `ping --max-pbkdf2-count`), default 32768. Implemented |
| 38 | Stability of the JSON output | docs/ops/output.md describes the output and promises only what the CHANGELOG does (breaking changes are allowed in v0.x and listed). Proposed for the first release: fields are added, not renamed or removed, between minor versions | Decided 2026-12-26: additive between releases from the first one (v0.9.0) on; a rename or removal is announced one minor version ahead (ADR 0022) |
| 39 | 862/udp and concurrent Full sessions | RFC 8545 §5.3 expects that the reallocated port does not hinder concurrent test sessions between the same test points. gotwampd opens one socket per Full session, so one session at a time gets 862/udp at an address, and none where a Light listener holds it; the others get an alternate port, which RFC 8545 §5.1 permits. Sharing one socket by the 4-tuple would be a new feature | Decided 2026-12-27: kept as it is, described in SPEC §5.8. A firewall in front of a Full reflector lets `test_port_range` through as well |
| 40 | Defaults of the bounds of delegated measurements | ADR 0030 adds bounds per client and by port. Restrictive defaults change what an existing delegation allows; permissive ones leave the gap open | Decided 2026-12-27: `control_ports` and `light_ports` are 862 only; `sender_ports` is 1024-65535; the limits per client are off by default, with a warning when two or more `delegated_names` have none; the ports of `sender.defaults` get no exemption; the test port a Full server names is not bounded |
| 41 | A comparison in Full on one control connection | ADR 0031: when to fall back to a connection per row, and what a failed row does | Decided 2026-12-27: fall back after any refusal but Accept 3 (perfSONAR answers 1, gotwampd 4, emirica 5 at their limits); a failed row keeps its session until the common stop; no flag forces separate connections; requests go one at a time; `ping` names the connections only when they were separate |
| 42 | Limits per source on the reflector | Found by the audit, not changed. One source can use up `max_sessions` with sessions that drain until REFWAIT, and `max_flows` with ports or SSIDs (new flows are then stateless for up to `flow_timeout`); the rate limit per source counts one IPv6 address, so a /64 passes it. Each needs a new key or a changed default | Decided 2026-12-27 (v0.20): `reflector.control.max_sessions_per_source` and `reflector.light.max_flows_per_source`, both off by default, and every limit per source counts an IPv6 source by `reflector.ipv6_source_prefix` bits (64). Implemented. A configuration with a per-source limit now shares it over a /64: `ipv6_source_prefix: 128` restores a limit per address |
| 43 | CLI flags that are ignored or lose silently | Found by the audit, not changed, as scripts may rely on them. `session add -f FILE` ignores `--count`, `--target` and the other test flags; `--continuous` ignores `--frequency` and `--jitter`, and `--window` is ignored without it; an explicit `--socket` loses to `GOTWAMP_SERVER`; `GOTWAMP_SERVER` without the TLS variables makes `version` and `selftest` fail; a negative `--rpc-timeout` is accepted | Decided 2026-12-27 (v0.20): refused with exit code 2 (`-f` with session flags, `--continuous` with `--frequency` / `--jitter` / `--count`, `--window` without `--continuous`, a negative `--rpc-timeout`, and the contradictions found on the way: `--port` with `--receiver-port`, `--json` with another `--output`, `--socket` with `--server`); a flag on the command line beats the environment; only commands that connect check the connection settings. Implemented. Pairs that stay accepted are in #50 |
| 44 | Configuration values accepted without a word | Found by the audit, not changed. `export.jsonl.rotate.max_files: 0` keeps 10 files although the reference allows 0, `max_size: 0` means 100MiB and `records: []` the default; fractions are cut (`count: 99.9` is 99); labels that begin with `__` pass validation and are missing from Prometheus; labels may hold control characters, which `session show` prints as they are (a terminal can be made to act on them) | Decided 2026-12-27 (v0.20): `max_files: 0` keeps none; fractions for integers and control characters in free text are errors, also in API requests; `__` labels and an empty `records` warn; zeros that mean a default are documented; the table output of the CLI escapes control characters. Implemented. A configuration with `count: 99.9` or a tab in a label value no longer starts |
| 45 | Large answers and slow readers of the API | Found by the audit. `GetSessionStats` with `since` is one message: the CLI now accepts up to 2GiB, other clients fail above their 4MiB default (8,000 summaries); the metrics server has a header timeout only | Decided 2026-12-27 (v0.20): `GetSessionStats` in pages (`page_size`, `page_token`), one message only up to 4 MiB; the metrics server closes slow connections (10s request, 5 minutes answer, 2 minutes idle; the answer has 5 minutes and not 60s, as a scrape of the largest configuration takes 10s here and grows with the sessions). Implemented |
| 46 | Checks of secret files | Found by the audit, not changed. Keys files and private keys are checked for their mode, not for their owner, through symbolic links, and before they are opened (a file can be exchanged in between); `headers_file` has no size limit | Decided 2026-12-27 (v0.20): opened once and checked on the descriptor; regular files of at most 1MiB, symbolic links followed; a warning for another owner than root, the process and `gotwamp`. `--keys-file` of the CLI still takes a pipe. Implemented |
| 47 | Limits of a comparison that name values the user did not type | Found by the audit. `--compare` with `-i 40m` and two rows is refused as "test.interval: 1h20m0s exceeds 1h0m0s"; SPEC §7.7.1 does not list the limit | Decided 2026-12-27 (v0.20): the limits stay; SPEC §7.7.1 lists them with their reasons, and a refusal names the rows and the interval that were asked for. Implemented |
| 48 | Release workflow and fuzz targets | Found by the audit. `release.yml` does not require that CI passed on the tagged commit and pins actions by tag, not by commit; the keys file parser, the payload decoder of the SQLite store and `--compare` have no fuzz target; where the race detector cannot run, CI tests without it and only warns | Decided 2026-12-27 (v0.20): the release needs a passed run of `ci.yml` on the tagged commit; actions pinned by commit, checked by `make lint`; fuzz targets for the keys file, the stored results and `--compare`; a race detector that cannot start fails CI. Implemented; the release workflow is unverified until a tag is pushed. ADR 0017 still says that a tag does not wait for CI |
| 49 | Clock steps outside the Full reflector | Found by the audit. The audit made the Full reflector independent of clock steps (SPEC §6.4). Still on the wall clock: the sender retires packets in flight after a step forward, and a step forward of `flow_timeout` or more restarts the sequence numbers of the Light flows | Decided 2026-12-27 (v0.20): the sender gives up packets by the monotonic clock and tells the times of its windows by the clock as it reads now; the idle time of a Light flow is monotonic. Implemented, and checked with a real step of one hour in QEMU (Light, kernel timestamps). Delays measured across a step stay wrong by the step, and a reply that crosses a step forward by more than the timeout is late |
| 50 | Flags and keys that are still accepted without effect | Found on 2026-12-27. Not refused, because a default or a profile may supply the other half: `--light` with `--control-timeout`, `-Z` or `--start-time`; `--key-id` for a Full test without `--security`, and `key_id` in a session of the file whose mode has no protection; `frequency` in a session with `type: continuous`; `--min-samples` without `--fail-on`. `--rpc-timeout 0` leaves no time for an answer and helps nobody. A label name with `__` in a `CreateSession` request gives no warning, as requests have none. The `--tls-key` of the CLI is not checked for its mode. The JSON output leaves U+007F–U+009F as they are, and no output escapes bidirectional controls | Decided 2026-12-28 (v0.21): a warning where a default or a profile can supply the other half, a refusal where both halves are on the command line. Implemented: `warnings` in `ResolveTestResponse`, `CreateSessionResponse` and `UpdateSessionResponse`, from one table of rules (`internal/config/noeffect.go`) that the configuration check and `ping --direct` use too, for what a session or request sets itself: `key_id` in an unauthenticated Full test, the settings of TWAMP-Control in Light, `count`, `frequency` and `jitter` in a continuous session, `window` in a periodic one, `min_samples` without thresholds (it still decides what the results call usable, and the warning says so), label names with `__`. The CLI refuses `--light` with `--control-timeout`, `-Z` or `--start-time`, and `--rpc-timeout 0`; `--tls-key` is read like every secret file; bidirectional controls are escaped everywhere, U+007F–U+009F, U+2028 and U+2029 in JSON. `key_id` in a Light session without STAMP protection was an error already and stays one |
| 51 | Leftovers of the paged statistics | Found on 2026-12-27. No production code calls `Store.Range` any more, only tests. `SESSION_STATE_CREATED` is never reported. A scrape of 10,000 sessions with 8 labels has 534 MB (6 MB with gzip) and takes about 10s, the default `scrape_timeout` of Prometheus. `gotwamp stats` reads all pages within one `--rpc-timeout` | Implemented 2026-12-28 (v0.21): `Store.Range` is removed (porting its tests to `Page` showed that the SQLite `Page` started at 1970 for an earlier `since`: fixed). `SESSION_STATE_CREATED` is deprecated, its number kept. `gotwamp stats` gives each page `--rpc-timeout`. The scrape: the series of a session share their label pairs, 6.0 → 5.1 s and 1.3 → 0.54 GB allocated for 10,000 sessions with 8 labels, with the same octets (`TestExposition`); with gzip it has about 14 MB, not 6 MB; docs/ops/metrics.md says how to choose `scrape_timeout`. The peak memory of gotwampd during such a scrape did not go down |
| 52 | Settings of the repository for releases | Found on 2026-12-27. The workflows cannot set them: a ruleset for who may create `v*` tags, GitHub's policy that requires actions pinned by commit, `persist-credentials: false` for the checkouts of `release.yml` | Partly implemented 2026-12-28 (v0.21): every `actions/checkout` of every workflow has `persist-credentials: false`, and `make lint-actions` fails for one without. **Open, for the owner**: the ruleset for `v*` tags and the policy "Require actions to be pinned to a full-length commit SHA"; docs/ops/release.md has the steps for both |
| 53 | Found while implementing #50–#52, left | Found on 2026-12-28. `gotwamp session list` and `reflector sessions` follow their pages within one `--rpc-timeout` (at most 10,000 sessions, so far from the limit). The table output leaves U+2028 and U+2029 as they are, and the configuration accepts bidirectional controls, U+2028 and U+2029 in free text. `--help` prints defaults taken from the environment unescaped. The time limit that the CLI gives a Light test counts `end_delay`, which the test does not use. The output of `gotwamp config resolve`, used as a file, gives warnings for inherited values (docs/ops/config.md says so). Run errors older than `result_history` stay in the SQLite database until `retention`, and no method reads them. An uncompressed scrape goes out in many small writes (Prometheus asks for gzip) | Decided 2026-12-28 (v0.22), point by point. **Implemented**: `session list` and `reflector sessions` give each page `--rpc-timeout` (one helper with `stats`); the table output escapes U+2028 and U+2029, and free text of the configuration and of API requests may not have bidirectional controls, U+2028 or U+2029 (an error that names the code point: what the outputs escape is what the input refuses); the time limit of a Light test leaves out `end_delay`; the answer to a scrape goes out in pieces of 64 KiB (10,000 sessions with 8 labels without compression 4.9 → 3.4 s, with gzip unchanged, the same octets). **No defect**: `--help` quotes string defaults (pflag prints them with `%q`); `TestHelpHostileEnvironment` holds it. **Kept**: the output of `config resolve` gives the warnings when it is used as a file, because a session "gives" what differs from the built-in default, and a rule that looked at `sender.defaults` instead would silence the session that repeats a default it does not use; run errors stay in the database for `retention` like the summaries, which bounds them, and the file can be read with SQLite: an API for them waits for a need |
| 54 | Test strategy for a public repository | Decided and implemented on 2026-12-28 (v0.23). The checks made by hand before a pull request, an hour or more each time, are in CI: `interop.yml` runs for every pull request (the peer images are kept under the hash of their files), `ci.yml` has `compat`, `bench.yml` compares the benchmarks and fails on more allocations per operation (label `allocs-accepted`), `kernels.yml` runs `make test-kernels`. `make test-quick` is the local tier. The full run with the race detector went from 124 s to 68 s: slow tests in parallel, data built once, a short mode. Found on the way and fixed: the umask of the process after two API sockets opened at once; tests that gave back a port and bound it later (`address already in use` beside the senders of other processes); a test that read `/metrics` before the collector had the summary; `BenchmarkPublish`, which failed with the default `-benchtime` | **Open**: two failures seen once under load (`TestRunTestSTAMPAuthenticated` "received 0", `TestDelegatedComparison`) were not reproduced in over 1,400 runs under load; their timeouts have more room, which is no proof. `freePort` of `internal/sender` still gives back the port it found (two uses). The new workflows run on GitHub only: their times and the cache of the images are known after the first pull request |
| 55 | Audit before the first release | Found on 2026-12-28 in two rounds (the status paragraph names the areas) | Decided and implemented on 2026-12-28 (v0.24): the confirmed findings are fixed, each with a test, or stated as a limit in the document where a user meets it. **Open**: after a single EPERM a continuous session has no kernel transmit timestamps until it is started again (SPEC §8.2); the quality reasons in the JSON name the consequence and not `time_scale_unknown` when the TAI offset is unknown (§7.7); `--tls-ca` and `export.otlp.tls.ca` skip a damaged certificate in a bundle, as those of the API did; loops between two addresses of a prefix that is local as a whole (§6.6). The tests that the conformance inventory names are checked for every entry since 2026-12-30, not only for the sample (docs/conformance/README.md). The exemption in `buf.yaml` is removed (2026-12-30), as v0.9.0 is the base. **For the owner**: the settings in docs/ops/release.md, a code of conduct |

---

## 12. References

- RFC 5357 A Two-Way Active Measurement Protocol (TWAMP)
- RFC 4656 A One-way Active Measurement Protocol (OWAMP)
- RFC 5618 Mixed Security Mode for TWAMP
- RFC 5938 Individual Session Control Feature for TWAMP
- RFC 6038 TWAMP Reflect Octets and Symmetrical Size Features
- RFC 7717 IKEv2-Derived Shared Secret Key for OWAMP/TWAMP
- RFC 7750 Differentiated Service Code Point and Explicit Congestion Notification Monitoring in TWAMP
- RFC 8186 Support of the IEEE 1588 Timestamp Format in TWAMP
- RFC 8545 Well-Known Port Assignments for OWAMP and TWAMP
- RFC 8913 TWAMP YANG Data Model, RFC 9533 OWAMP and TWAMP Extensions for Performance Measurement on a Link Aggregation Group
- RFC 8762 Simple Two-Way Active Measurement Protocol (STAMP), RFC 8972 STAMP Optional Extensions
- RFC 3393 IP Packet Delay Variation Metric, RFC 5481 Packet Delay Variation Applicability Statement, RFC 4737 Packet Reordering Metrics
- perfSONAR owamp/twamp (https://github.com/perfsonar/owamp)
- Research notes: docs/research/rfc-twamp-protocol.md (RFC review), oss-implementations.md (OSS), vendor-cisco.md, vendor-juniper.md, vendor-others.md (vendors)
