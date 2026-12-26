# gotwamp Implementation Plan

| Item | Value |
|------|------|
| Version | 0.10 |
| Created | 2026-10-03 |
| Updated | 2026-12-26 |
| Target specification | [docs/SPEC.md](SPEC.md) v0.11 |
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
merged as #13 was reviewed after the merge, with no medium or high finding (§11 #25 holds what it left open). v0.1.0 has not been
released: the release workflow has not run on a tag. N3 (real devices), the real-NIC part of N6 and the 24-hour soak of N7 are not
done. The Status block of each item in §6 "Next phase" says what is done, what is unverified and what remains. What comes after is
planned in §6 "Value phase" (P1–P5). See [Delivery order](#delivery-order) for the next work and its dependencies. A first pass
over the value phase on 2026-12-26 did the parts of P1, P2 and P3 that need no decision of §11 and no release: their Status blocks
say what is done, and §8.5 has the totals of the new RFC inventory. A second pass on the same day did the items of P3 that
need no decision, the first task of P4 (RFC 8186) and the evidence part of P2. Everything was verified in the development container
only: on loopback, IPv4, without Docker; what a nightly job, IPv6 or another implementation has to confirm is listed in the Status
blocks.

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

Status as of 2026-12-26 (v0.4 of this plan). What has not run yet is said in each row; §6 "Next phase" has the details.

| Deliverable | Description |
|--------|------|
| `gotwampd` | Resident daemon. Sender role (Control-Client / Session-Sender / scheduler / result store / exporter), reflector role (Server / Session-Reflector / Light reflector, STAMP mode), gRPC API over the UDS and optionally TCP + mTLS, Prometheus HTTP (`/metrics`, `/healthz`), JSON Lines writer, OTLP export (ADR 0018), result store in memory or SQLite |
| `gotwamp` | CLI. `ping` (ad hoc measurement), `session list\|show\|add\|update\|remove\|start\|stop`, `stats`, `watch`, `status`, `reflector status\|sessions`, `config validate\|reload`, `version`; `--server` / `--tls-*` for a remote daemon; `ping --direct` measures without the daemon (ADR 0019) |
| `api/proto/gotwamp/v1/*.proto` | gRPC API definitions (`daemon`, `sender`, `reflector`, `types`); the generated code is in `internal/api/gen/gotwamp/v1` |
| `internal/twamp` and other libraries | Protocol implementation. Structured so it can later become a public API under `pkg/` |
| `deploy/systemd/gotwampd.service` | systemd unit (CAP_NET_BIND_SERVICE, dedicated user, hardening). The CI `package` job installs the deb and starts the unit under systemd (passed on 2026-12-26, run 51905574610) |
| `deploy/config/gotwampd.yaml` | Example configuration installed by the packages |
| `deploy/docker/` | distroless-based container image (`Dockerfile`, `gotwampd.yaml`; `make docker`). Published to `ghcr.io/akkanbe/gotwamp` by the release workflow (ADR 0017); no tag has been pushed yet |
| `.goreleaser.yaml`, `deploy/nfpm/` | linux/amd64 and arm64 tar.gz, deb and rpm (with the systemd unit), checksums. `release.yml` runs goreleaser on a `v*` tag (docs/ops/release.md); so far built only locally (snapshot, and a locally tagged clone) |
| `deploy/containerlab/` | Interop topology (`gotwamp-interop.clab.yml`: perfSONAR / SR Linux / vJunos-router), the lab image, and NOS configurations (`configs/srl.cli`, `configs/vjunos.set`). Not yet deployed |
| `deploy/staging/` | docker compose test bench on one host: a sender, three reflectors (default, authenticated modes, extensions + STAMP), tc / netem impairment, scenarios, optional perfSONAR and Prometheus + Grafana (`make staging-*`, docs/ops/staging.md) |
| `test/` | `golden/` (byte sequences from the RFC figures), `component/` (netns + netem, tshark, the accuracy measurement; `make test-component`, `make accuracy`), `soak/` (`make soak`, with send-interval statistics), `load/` (reflector load, TWAMP Light and Full, `make load`), `interop/perfsonar/` (perfSONAR in Docker, `make interop`) |
| `docs/` | Documentation index and glossary (README.md), specification (SPEC.md), this plan, research notes (research/), ADRs 0001–0019 (adr/), operations guide (ops/: config, metrics with an example Grafana dashboard, troubleshooting, interop, staging, accuracy, performance, release) |
| `README.md`, `CHANGELOG.md`, `LICENSE` | Project overview and quick start, the change log (Keep a Changelog; everything is still under "Unreleased"), Apache-2.0 |
| CI | GitHub Actions: `ci.yml` (build for amd64 / arm64, unit tests with race and coverage, component, short soak, lint including declscope, proto, govulncheck, `package`: the deb under systemd; also nightly), `interop.yml` (perfSONAR, nightly), `fuzz.yml` (every fuzz target, nightly) and `release.yml` (on a `v*` tag). `ci.yml` and `interop.yml` are green on `main` (see §6, N2); `fuzz.yml`, `release.yml` and the `package` job have not run yet |

---

## 4. Development Environment and Toolchain

| Category | Tool | Notes |
|------|--------|------|
| Language | Go 1.27 (development machine: go1.27.4 linux/amd64) | The `go` directive in `go.mod` is 1.27. No CGO required (`CGO_ENABLED=0`) |
| Main dependencies | `google.golang.org/grpc`, `google.golang.org/protobuf`, `github.com/spf13/cobra`, `github.com/prometheus/client_golang`, `golang.org/x/sys`, `gopkg.in/yaml.v3`, `modernc.org/sqlite`, `go.opentelemetry.io/proto/otlp` | The protocol layer (`internal/twamp`) uses the standard library only |
| proto generation | `buf` (`buf generate`, `buf lint`, `buf breaking`) | `protoc-gen-go`, `protoc-gen-go-grpc` |
| Static analysis | `golangci-lint`, `go vet`, `govulncheck`, `gofumpt` | Required in CI |
| Testing | `go test -race`, `go test -fuzz`, `testing/synctest` (Go 1.25+) | Time-dependent logic is verified deterministically with synctest |
| Packet verification | `tcpdump`, `tshark` (Wireshark's `twamp` dissector) | Used for third-party verification of the on-wire format |
| Interoperability | Docker, containerlab, vrnetlab, `perfsonar/testpoint` image, Juniper vJunos-router, Nokia SR Linux (`ghcr.io/nokia/srlinux`), Arista cEOS-lab | See §8 for details |
| Network emulation | `tc netem` (injecting delay, loss, reordering, duplication) | Used in component tests |
| Release | `goreleaser` (linux/amd64, linux/arm64, deb/rpm, containers) | SBOM (syft) is optional |

---

## 5. Repository Layout

The actual tree as of 2026-12-26 (v0.3 of this plan; v0.1 showed the planned layout).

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
│   │   └── errest/          # Error Estimate computation and encoding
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
│   ├── testrun/             # one test run, shared by gotwampd and `gotwamp ping --direct` (ADR 0019)
│   ├── daemon/              # gotwampd service wiring, gRPC server (UDS, TCP + mTLS), signals/reload
│   ├── cli/                 # gotwamp subcommand implementations (gRPC client + display, direct mode)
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
│   └── interop/perfsonar/   # perfSONAR interop tests (compose, Go tests, run.sh, twampd configuration)
├── docs/
│   ├── README.md            # documentation index and glossary
│   ├── SPEC.md              # implementation specification
│   ├── PLAN.md              # this document
│   ├── adr/                 # Architecture Decision Records
│   ├── research/            # RFC / OSS / vendor research
│   └── ops/                 # operations guide (configuration, metrics, troubleshooting, interop, staging, accuracy, performance, release)
├── .github/workflows/       # ci.yml, interop.yml, fuzz.yml, release.yml
├── .github/scripts/         # helpers of the workflows (fuzz.sh, go-test-report.sh)
├── Makefile                 # build / test / lint / proto / fuzz / soak / load / test-component / accuracy / interop / staging / release-snapshot
├── buf.yaml, buf.gen.yaml
├── .golangci.yml, .declscope.yaml
├── .goreleaser.yaml
├── go.mod, go.sum
├── CHANGELOG.md
├── CLAUDE.md                # development guidelines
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

### Next phase (from 2026-10-14)

Ordered by priority. Each item closes DoD clauses that §6 lists as not met.

Each item ends with a **Status (2026-12-26)** block (v0.3 of this plan). "Unverified" means written but not yet run where it has to run;
the block names the workflow or job that will show it. The work of 2026-12-26 was done in a development container: 4 vCPUs, root,
netns and veth, Docker; no IPv6, no netem qdisc, no systemd.

#### N1: Preparing the v0.1.0 release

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
#### N2: Stabilizing CI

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
#### N3: Interoperability with real devices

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
#### N4: OTLP export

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
#### N5: Deciding on `--direct`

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
#### N6: Hardware timestamping on a real NIC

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
#### N7: 24-hour soak and load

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

### Value phase (from 2026-12-26)

Added in v0.8 of this plan. N1–N7 close the DoD clauses of M0–M7; this phase asks what makes the repository worth more to those who
would use it. It starts from an assessment made on 2026-12-26 and orders the work as: release it (P1), prove that it interoperates (P2),
widen its use (P3), deepen the protocol coverage (P4), and other OSes on demand (P5). P1–P5 take over what N1, N2, N3, N6 and N7 leave
open; the Status blocks of those items stay the record of what was done.

#### Delivery order

P1–P5 group work by purpose. Only P1 sets the scope of v0.1.0. Commands and fields below are proposals until specified in SPEC.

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
| Coverage of the specifications | Both Full roles, four security modes and four extension bits. The table below and §8.5 distinguish implementation from independent verification | STAMP base compatibility only. No PTPv2 timestamp format. RFC 5938, RFC 6038, RFC 7750 and STAMP lack independent tests |

| RFC | Subject | State |
|-----|---------|-------|
| 5357, 8545 | TWAMP, TWAMP Light, port 862 | Implemented; perfSONAR in both directions (Full) |
| 4656 (the parts TWAMP uses), 5618 | Authenticated, Encrypted, Mixed | Implemented; perfSONAR in both directions. TWAMP Light is unauthenticated only |
| 5938, 6038, 7750 | Individual Session Control, Reflect Octets and Symmetrical Size, DSCP and ECN monitoring | Implemented; untested against another implementation |
| 8762 | STAMP | The unauthenticated base packet. No authenticated mode (HMAC-SHA-256) |
| 8972 | STAMP optional extensions | The SSID and the Extra Padding TLV; other TLVs are returned with the U flag, not processed |
| 8186 | PTPv2 timestamp format | Not implemented: the Z bit is decoded, and that is all (CMP-24). SR OS and SONiC can use the format (SPEC §11.1, §11.2) |
| 7717 | IKEv2-derived key | Not implemented. The vendor research names no implementation |
| 8913, 9533; 9503, 9534 | The TWAMP YANG model, LAG micro-sessions; STAMP for segment routing and for LAG | Not implemented |

A loopback check at `8689941` illustrates why results matter. With `reflector.control.extensions: []`, a Full
`gotwamp ping --direct --isc --symmetrical --dscp-ecn -c 3 -q --output jsonl -p 18622 127.0.0.1` received three replies and exited successfully.
The JSON retained the requested features in `spec`. It gave no explicit list of features in use. A script could mistake a
successful RTT measurement for evidence that the reflector reported DSCP. P3 makes that distinction visible, and P2 uses it
to decide whether a peer passed an extension test.

#### P1: Release v0.1.0 and the public face

Takes over the open clauses of N1 and N2 and the 24-hour soak of N7. P2 and P3 can use local builds while the release is prepared.

- **Tasks**:
  - Push `v0.1.0-rc.1` (the maintainer's action, §11 #26); the first run of `release.yml`; check the signatures as in
    docs/ops/release.md and the `sigstore/cosign-installer` pin (§11 #17); make the ghcr.io package public. Then tag v0.1.0 and move
    the CHANGELOG "Unreleased" section to `[0.1.0]`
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
  - v0.1.0 is released with the tar.gz, deb, rpm, signed checksums and the signed image, and the DoD of N1 and N2 is met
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
    reporting, which SECURITY.md relies on). The README's "Nothing has been released yet" note and the matching sentence of
    SECURITY.md are to be deleted at the release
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
- **Status (2026-12-26)**: one independent peer of the three; no NOS yet.
  - Done: `test/interop/twamplight` runs getCUJO/twamp-light 1.4.4 (pinned by commit) in both directions, case `plan/I-16`, with
    `make interop-twamplight` and a nightly job. On IPv4 loopback with a native build it found no defect in gotwamp. What the peer
    cannot do is asserted as observed: its server answers paddings below 27 with replies under 41 octets, which gotwamp discards
    (CMP-12), and its client sends at least 42 octets. Its server writes the TOS it received at offset 41, and
    `gotwamp ping --light --dscp-ecn` reads it from padding 30 on; the peer does not claim RFC 7750, so §11 #18 and `plan/I-18` stay
    open. SPEC §11.1 has the peer. The perfSONAR image is pinned by digest in the interop suite, the staging environment and the
    containerlab topology
  - Done: the compatibility table of docs/ops/interop.md is generated from the evidence records of §8.5 and linked from the README;
    SPEC §11.2 has the column "Verified against"; the perfSONAR items of SPEC §11.3 are closed and others narrowed; captures of the
    twamp-light runs are in `test/interop/fixtures/`, decoded by a test without build tag
  - Evidence: nine records for twamp-light. 21 of the 65 TWAMP Light requirement-role pairs are now verified (7 of 21 as
    Session-Sender, 14 of 44 as Session-Reflector). Six of them rest on two runs made by hand through a router in network
    namespaces, because on loopback a TTL of 255 cannot be told from the peer's fallback value; no test repeats those runs
  - Unverified: the Docker image of the peer and the nightly job (no Docker in the development container), every IPv6 case, and the
    perfSONAR suite with the pinned image
  - Open: twampy, stamp-suite, teaparty and a Go peer; SR Linux in CI; vJunos; peer profiles; captures of the perfSONAR runs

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

- **Status (2026-12-26)**: done except what §11 gates, the MCP server and Kubernetes.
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
    reports the last stage reached. Not started: the per-metric quality report and the accuracy budget (§11 #30)
  - Item 1, thresholds: not started (§11 #30)
  - Item 2, entry points for AI agents: done are gRPC reflection (v1 and v1alpha, read-only, checked with `grpcurl`), the JSON
    Schema of the configuration (`gotwamp config schema`), `gotwamp capabilities` (RPC `GetCapabilities`), `gotwamp config resolve`
    and `gotwamp ping --dry-run` (RPC `ResolveTest`; no socket to the target and no DNS query, tested), docs/ops/output.md with
    tests that compare its examples with real runs, and AGENTS.md. Open: the MCP server (its active tools await §11 #31), the
    split of this plan's history, and the stability rule of the JSON output (§11 #38)
  - Item 3, the public library: not started (§11 #27)
  - Item 4, interface binding: done for the sender (control connection and test socket), the Full reflector and each Light
    listener, with `--interface` / `-B` and the `interface` keys. The component test with two VRFs passes on Ubuntu kernels 6.8 and
    5.4 under QEMU; the development container's kernel has no VRF support, where it skips. `ci.yml` now loads the `vrf` module
    (unverified until the job runs). Limits, in SPEC §6.1.1: one interface for `reflector.control`, no IPv6 link-local target
    inside a VRF, and the lookup of the target's name is not bound
  - Item 5, parity with twping: the exponential schedule is done and matches the vectors of RFC 4656 Appendix B
    (`interval_distribution`, `ping -i 0.1e`). `ping -M` / `-R` are written from twping's source and **have not been compared with
    the output of a real twping**: the DoD is open until `TestMachineKeys` and `TestRawFields` pass in `make interop`
  - Item 6, Kubernetes: not started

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
- **Status (2026-12-26)**: RFC 8186 is done; the rest is not started. The STAMP work awaits §11 #28 and connection reuse awaits #32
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
| Unit (fuzz) | All decoders | `go test -fuzz`, short in CI, long in nightly | Every PR / nightly |
| Unit (logic) | `stats`, `schedule`, `store`, `config` | Expected values for known inputs, time determinism via `testing/synctest` | Every PR |
| Component | sender ⇄ reflector (Light / Full) | Same-process loopback, `netns` + `veth` + `tc netem` (delay, jitter, loss, duplication, reordering), resilience to source spoofing and malformed packets | Every PR (loopback) / nightly (netns, requires root or CAP_NET_ADMIN) |
| Interoperability | perfSONAR, NOS containers | Bring up the §8 topologies with containerlab / docker compose, measure bidirectionally and check against thresholds | nightly / manual |
| Accuracy | `tstamp`, send loop | Distribution of differences against known delay (netem), kernel vs userspace, degradation under load (CPU contention) | Manual + report |
| Performance / endurance | Whole daemon | Scaling of sessions × pps, 24h soak, allocation checks with pprof, `-race` | nightly / before release |
| Static | Everything | golangci-lint, govulncheck, buf lint/breaking | Every PR |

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
| High (P2) | ncode/twamp or halacs/twamp_nc | Pinned source, Docker | Full client and server | Confirm RFC 5938 and 6038 support at the selected revision before running I-15. Record which fork was used |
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
- The open-source peers need no account and run in Docker, so they can run nightly beside perfSONAR (P2). They are the only peers at hand for STAMP TLVs, RFC 5938 and RFC 6038 until SR Linux runs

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
| I-15 | gotwamp ⇄ Go peer from §8.1 | Full | Unauthenticated and A / E, RFC 5938 Start-N / Stop-N, RFC 6038 Reflect Octets and Symmetrical Size | Check negotiation and the resulting control messages, reflected octets and lengths separately for each direction |
| I-16 | gotwamp ⇄ getCUJO/twamp-light | Light | Fixed ports, padding 0 / 27 / 1400, IPv4 and IPv6 where available | Match replies to requests, check lengths, TTL and DSCP, and record the reflector sequence policy |
| I-17 | gotwamp → perfSONAR or a local peer offering no extensions | Full | Request ISC, Symmetrical Size and DSCP monitoring, then require each separately | Optional requests report fallback. Required requests fail before test traffic. Neither counts as a passed extension test |
| I-18 | gotwamp ⇄ peer offering RFC 7750 | Full | With and without Reflect Octets, check padding around 27 + L and 30 + L for open and Mixed (§11 #18–#19) | Compare S-DSCP-ECN and returned octets with the packet capture. Document any length differences and keep independent verification open until a peer runs |

### 8.4 Automation

- Today `make interop` runs perfSONAR with Docker Compose. `INTEROP_CLI=1` adds the CLI script. P2 adds separate jobs for
  independent peers and containerlab, each producing the same result format. Keep licensed runs such as vJunos manual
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
`go test ./test/conformance`. It holds 271 requirements of RFC 4656 (the parts TWAMP uses), 5357, 5618, 5938, 6038 and 7750,
bound to roles. "Implemented" is a reading of the code; "tested" needs a test that cannot skip; "verified" needs a passed run
against other software.

| Profile | Applicable | Implemented | Partial | Not implemented | Tested | Verified |
|---------|-----------:|------------:|--------:|----------------:|-------:|---------:|
| TWAMP Full | 348 | 320 | 17 | 11 | 292 | 68 (perfSONAR) |
| TWAMP Light | 65 | 62 | 2 | 1 | 55 | 21 (getCUJO/twamp-light) |

- The first version of the inventory listed eight open requirements at MUST level and places where SPEC disagreed with an RFC or
  with itself. Each was checked against the RFC text. Fixed: the Server ignores Mode bits other than the security modes
  (RFC 4656 §3.1), answers every unexpected command with Accept 3 (RFC 5357 §3.5), accepts the Stop-Sessions count after REFWAIT
  either way, and the Reflect Octets bound and the Server octets follow RFC 6038. Written down as deliberate, with the reason: the
  Timeout cap at REFWAIT, passphrases of arbitrary octets (as perfSONAR), the short padding without Symmetrical Size, and the
  conflict between RFC 6038 §4.3 and RFC 7750 §2.2.2. Decisions left to the maintainer: §11 #34–#37
- Checked by hand against perfSONAR's twampd and twping 5.2.6 built from source, IPv4, four security modes, both directions: no
  loss in 36 runs. The Docker suite of CI has not run on these changes
- RFC 5938, 6038, 7750 and STAMP have no independent verification, and no run against a network OS or hardware has passed
- The two IANA counts above held when they were written; with RFC 8186, Full now supports 9 of the 10 assigned Modes bits (0–6, 8
  and 9). RFC 7717, 8186, 8545, 8762, 8913, 8972, 9503, 9533 and 9534 have no requirement file

---
## 9. Quality Criteria and Development Process

- **Coding conventions**: `gofumpt` formatting, golangci-lint defaults + `errcheck`, `gosec`, `revive`. Doc comments on exported identifiers
- **Test criteria**: coverage of 90% or more for `internal/twamp` and `stats`, 70% or more overall as a guideline. `-race` required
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
| 4 | Whether to use multiple sessions per control connection in Full mode | The Control-Client can request several sessions on one connection and supports ISC (RFC 5938). The daemon still runs one session per run; a continuous Full session keeps one control connection (ADR 0007) | Decided for now (one session per run) |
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
| 17 | Signing of the release artifacts | `checksums.txt` and the image are signed with keyless cosign by `release.yml` (ADR 0017); no package-level GPG signatures, no provenance attestation. Unverified until a tag is pushed: the signing steps have never run, and the pin `sigstore/cosign-installer@v4.0.0` was written without access to that repository, for the owner to check. A ruleset restricting who can create `v*` tags is recommended: whoever pushes one gets a validly signed release | Decided (2026-12-26); check at the first tag |
| 18 | RFC 7750: the unauthenticated sender packet with Symmetrical Size | 28 MBZ octets, as in the figure of the published RFC; the research notes had recommended 30. Checked on 2026-12-26 against rfc7750.txt from www.rfc-editor.org: bit 8, S-DSCP-ECN at 41 / 81 with 2 / 14 MBZ octets after it, and the 28 MBZ octets of Figure 4 are as implemented. The RFC has no errata, so its inconsistency (a sender packet of 42 octets against a reflector header of 44; "by 4 octets" in the text, 3 in Figure 2) is uncorrected | Check against another implementation (N3) |
| 19 | RFC 7750 with Reflect Octets (Unauthenticated / Mixed, no Symmetrical Size): the padding lower bound | 27 + L is accepted, as in RFC 6038 (30 + L until 2026-12-26, which refused peers sending 27 + L to 29 + L). The reply is max(received, 44 + L) octets, so that the L octets are never cut: up to 3 octets longer than the request below 30 + L. This is our interpretation, since neither RFC defines the combination; with Symmetrical Size the bound stays 2 + L | Decided (2026-12-26). Check against another implementation (N3) |
| 20 | Sender Address of TWAMP Full sessions | `reflector.control.sender_address`: `any` (default) or `peer`. With `any`, a client that the ACL allows can name another host as the sender, and can make two unauthenticated Full reflectors reflect to each other without end (SPEC §6.6, §12.3). `peer` refuses such requests but breaks clients behind NAT and clients whose test packets come from another host than the control connection. Whether `peer` becomes the default is open. Since 2026-12-26 a test shows the loop on loopback without spoofing (`TestReflectLoop`: more than 1,000 reflections from one packet, ended by ending a session) and the refusal with `peer` (`TestReflectLoopPeer`); `peer` with `verify_sender: none` gives no protection; the configuration check warns of it | Before v1.0 |
| 21 | Limits on control connections before the set-up | `setup_timeout` 30s (a silent client held a slot for SERVWAIT, 900s, before). `max_connections_per_source` 0, no limit, so that existing deployments behave as before | Decided (2026-12-26). Revisit the per-source default before v1.0 |
| 22 | Size of the `ListReflectorSessions` response | Paged: at most 10,000 entries a page (`limit`, `page_token`, totals), oldest first, so that a page stays under 3MiB; `gotwamp reflector sessions --limit N` (default 1000, 0: all). Before, a full Light flow table (65,536 flows) gave about 4.7MB, above gRPC's default limit of 4MiB. An older client gets the first 10,000 entries and no sign that there are more | Decided (2026-12-26) |
| 23 | Number of sessions created through the API | `daemon.limits.max_sessions`, default 10,000 (1–100,000), counts configured and API-created sessions together: `CreateSession` beyond it gets ResourceExhausted, and a configuration or reload beyond it is refused. It was 5,000 for a few hours, until row 24 was decided. With 10,000 sessions the real binary started in 0.97s and the answer to a reload replacing them all is 2.5MB; above the default, that answer can pass gRPC's 4MiB, and more than 8,192 test sockets at once need a wider `sender_port_range` (read from the code, not tested). An API client that fills the limit blocks a reload that adds sessions | Decided (2026-12-26) |
| 24 | Size of the `ListSessions` response | Paged, by name: at most 400 sessions a page (6,312 octets per session with every field at its longest), and a page ends before it exceeds 3MiB, because label names and error texts have no length limit; `sessions_total`. `gotwamp session list` follows the pages and shows every session. A gRPC client that does not follow the pages sees the first 400 | Decided (2026-12-26) |
| 25 | The per-packet records when no reply arrives | The store keeps the records of "the latest run or window", but three cases disagree: a run that fails before sending keeps the records of the run before, a run that loses every packet leaves none, and a continuous run aborted just after a window opened discards the records of the window before. Nothing reads them through the API today (the store's `Packets` has no caller outside the tests and the SQLite store). Found by the review of #13 | Open; before the API exposes the records |
| 26 | When to push `v0.1.0-rc.1` | Proposed: now, before P2. The release workflow, the signing and the ghcr.io package can only be verified by running them on a tag, and a release candidate promises nothing about interoperability. The alternative is to wait for the compatibility table of P2, so that the first release carries it | Open; the maintainer (P1) |
| 27 | The scope of a public Go library | Proposed: the protocol layer first (`wire`, `ntptime`, `errest`, `stats`), which uses the standard library only and does no I/O; the sender and the reflector stay internal until their interfaces have settled, because a public API of them has to be kept stable through every refactoring of the daemon | Open; before P3 item 3 |
| 28 | STAMP beyond the base packet | ADR 0012 limits STAMP to the base packet and the SSID. P4 proposes TLV processing, the authenticated mode and sessions by SSID, which reverses that decision and needs a new ADR. The reason to reconsider: STAMP is what SR Linux and Junos OS Evolved implement beside TWAMP, and where most new extensions go | Open before the STAMP part of P4 |
| 29 | Other OSes | A non-goal since v0.1 (§1.3). For macOS and Windows, decide whether to start with remote access to Linux or also support local `ping --direct` with user-space timestamps | Open on demand (P5) |
| 30 | Result quality and thresholds | Decide how callers specify an accuracy budget and minimum sample count. Define how unavailable observations, unknown clock bounds, partial runs and threshold breaches appear in the API and CLI. Preserve the current exit statuses for invocations without thresholds | Open before P3 thresholds |
| 31 | Delegating measurements | ADR 0010 already separates read-only and full clients. Decide how to authorize bounded measurements without granting session writes or reloads. Enforce allowed destinations after resolution and limit rate, concurrency and duration at the daemon across clients | Open before active MCP tools |
| 32 | Sharing Full connections | Define which peer, source, security identity and negotiated features must match. Specify cancellation, reconnect and failure handling per SID before sharing a connection across runs | Open before P4 reuse |
| 33 | Multi-site monitoring | Before building a mesh controller, test a small site matrix over existing mTLS APIs. Budget aggregate packets per second, ports, history and exporter capacity. Distinguish the 10,000 configured sessions of #23 from sustained concurrent measurements. Record drops, timing error and memory over a 72-hour follow-up to N7 | On demand after P3 |
| 34 | A capacity limit for Full sessions | RFC 4656 §6.5 wants a limit on the network capacity a Server lets clients use, on by default. Connections, sessions and sizes are limited; the packet rate of a Full session is not (SPEC §5.10). Proposed: a packets-per-second key under `reflector.control`, off by default, which keeps the requirement at "partial"; on by default would comply and could break high-rate users | Open |
| 35 | A newline in a passphrase | Since the RFC inventory, a keys file with a text passphrase that contains CR or LF stops gotwampd at startup (RFC 5357 §3.1, MUST NOT). Such a file, shared with perfSONAR, worked before. The alternative is a warning | Implemented as an error; confirm or change before v0.1.0 |
| 36 | The Reflect Octets bound with nothing to reflect | A session with `extensions: [reflect_octets]` and an explicit padding below the bound of RFC 6038 §4.2 (27; 64 in authenticated and encrypted mode) now fails; the defaults are not affected | Implemented; confirm before v0.1.0 |
| 37 | The maximum Count | RFC 5357 §6: "SHOULD have a configuration control to limit the maximum Count value". It is fixed at 32768, the default the RFC recommends; a key would meet the requirement | Open |
| 38 | Stability of the JSON output | docs/ops/output.md describes the output and promises only what the CHANGELOG does (breaking changes are allowed in v0.x and listed). Proposed for v0.1.0: fields are added, not renamed or removed, between minor versions | Open before v0.1.0 |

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
