# Instructions for coding agents

gotwamp is a TWAMP (RFC 5357) implementation in Go: the daemon `gotwampd` (reflector, monitoring sessions, exporters)
and the CLI `gotwamp`.

**[CLAUDE.md](CLAUDE.md) holds the rules of this repository, for every agent and not only for Claude. Read it first.**
This file does not repeat it; where the two differ, CLAUDE.md wins. In short:

- [docs/SPEC.md](docs/SPEC.md) decides how gotwamp behaves. Read the sections in the map below before you write code, and
  change SPEC together with the behavior.
- Everything is in English. Dependencies between packages point one way (SPEC §4.3).
- `declscope` is a required lint: one file is one namespace. Before you write Go code, read
  [.claude/skills/declscope-authoring/SKILL.md](.claude/skills/declscope-authoring/SKILL.md). It is plain Markdown and
  needs no particular agent.
- Do not change `go.mod` without the owner's agreement.

[CONTRIBUTING.md](CONTRIBUTING.md) has the steps for a change of the gRPC API or the configuration, and what a pull
request needs.

## Commands

```sh
make tools                               # once: installs the pinned tools into GOBIN
make build                               # bin/gotwampd, bin/gotwamp
go test -race ./internal/<package>/...   # while you work, and for every package you changed before you finish
make test-quick                          # before you finish: every package without the slow tests, under a minute
make lint                                # before you finish: gofumpt, vet, golangci-lint, declscope, buf, pinned actions
```

CI runs the rest for every pull request: every test, the component tests, the binaries of the base with and against
those of the change (`make test-compat`), the benchmarks against the base (`make bench-compare`), the interoperability
suites and, where the change calls for them, other kernels. Read its results instead of repeating them; the table in
the [README](README.md#testing-a-change) says what to run yourself for which change.

The Makefile finds the tools in GOBIN by itself. To call them directly:
`export PATH="$(go env GOPATH)/bin:$PATH"`.

To see a change work without root, a second host or a configured daemon, run the one-host example of the
[README](README.md#on-one-host-without-root). `make demo` needs jq and stops its own `gotwampd` on exit.

These do not run everywhere; say so in your report when you had to skip them: `make test-component` and
`make accuracy` (sudo, network namespaces, netem), `make interop`, `make docker` and `make staging-up` (Docker),
`make release-snapshot` (goreleaser).

## Where a change goes

SPEC sections are given by number. "Tests" is the narrow command for the work in progress; `make test-quick` and
`make lint` come after it.

| Change | SPEC | Code | Documents | Tests |
|--------|------|------|-----------|-------|
| A flag of `gotwamp ping` | §10.3, §10.5 | `internal/cli/ping.go` (flags to `TestSpec`; `session add` shares them), `daemonrun.go` and `directrun.go` for what differs with `--direct` | README | `go test -race ./internal/cli/` |
| Another command or its output | §10.1, §10.2, §10.4, §10.6 to §10.8 | `internal/cli/` (one file per command; shared rendering in `format.go`, ping in `pingprint.go`) | README | `go test -race ./internal/cli/` |
| A configuration key | §9.2, §9.3 (reload), Appendix A | `internal/config/` (`config.go` type and default, `validate.go`, `diff.go` for reload or restart), then its use in `internal/daemon/` | `docs/ops/config.md` | `go test -race ./internal/config/ ./internal/daemon/` |
| A test parameter or a compatibility knob of the sender (`CMP-xx`) | §5.9 or §6.5, §9.2, §9.5, §10.3, §11.2, Appendix A | `TestParams` in `internal/config/config.go`; `TestSpec` or `CompatOptions` in `api/proto/gotwamp/v1/types.proto`; `internal/testrun/spec.go` and `plan.go`; `internal/sender/` or `internal/control/client/`; `internal/cli/ping.go` and `sessionfile.go` | `docs/ops/config.md` | `go test -race ./internal/config/ ./internal/testrun/ ./internal/sender/ ./internal/control/client/ ./internal/cli/` |
| A compatibility knob of the reflector | §6.4 or §5.8, §9.2, §11.2, Appendix A | `internal/config/`, `internal/daemon/reflectors.go`, `internal/reflector/` or `internal/control/server/` | `docs/ops/config.md` | `go test -race ./internal/config/ ./internal/daemon/ ./internal/reflector/ ./internal/control/server/` |
| A gRPC field or RPC | §9.5 | `api/proto/gotwamp/v1/`, `make proto`, then `internal/daemon/` (`requests.go` checks requests, `access.go` classifies every RPC as read-only, delegated or full) and `internal/cli/`; test parameters go through `internal/testrun/` | ADR 0005 for unset fields | `make lint-proto proto-breaking`, `go test -race ./internal/daemon/ ./internal/testrun/ ./internal/cli/` |
| A peer profile | §11.4 | `internal/profile/data/*.yaml` (raise `version` when settings change) | `docs/ops/interop.md`; a profile says "verified" only through evidence records | `go test ./internal/profile ./internal/config` |
| A tool of `gotwamp mcp` | §10.8, §9.5 (read-only RPCs; active tools: RPCs of the delegated level) | `internal/cli/mcptools.go`, `mcprun.go`, `mcpschema.go` (a new field of `TestSpec` needs a description there); the protocol is `internal/mcp` | `docs/ops/mcp.md` | `go test ./internal/mcp ./internal/cli ./test/mcp` (`arguments()` in `test/mcp/readonly_test.go` names every tool; `test/mcp/delegated_test.go` for active tools) |
| A parameter of `TestSpec` that sends packets elsewhere, or more or larger ones | §9.5 (delegated tests), ADR 0026 | a check in `check` of `internal/daemon/delegation.go` | `docs/ops/config.md` (`daemon.delegation`) | `go test ./internal/daemon -run Delegat` |
| A packet or message format | §5.3, §5.4, §6.2, §6.3, §6.7, Appendix B | `internal/twamp/wire/` (standard library only, no I/O) | `test/golden/` and its README; the RFC notes are in `docs/research/rfc-twamp-protocol.md` | `go test -race ./internal/twamp/...`, `.github/scripts/fuzz.sh run internal/twamp/wire FuzzDecodeReflectorPacket 1m` (or another target of `fuzz.sh list`) |
| TWAMP-Control behavior | §5.5 to §5.10 | `internal/control/client/`, `internal/control/server/`; keys files in `internal/control/keystore/` | `docs/ops/troubleshooting.md` for errors a user sees | `go test -race ./internal/control/...` |
| Reflector behavior or limits | §5.8, §6.4, §6.6, §9.9, §12.3 | `internal/reflector/` | `docs/ops/troubleshooting.md` §1 and §5 | `go test -race ./internal/reflector/ ./internal/daemon/`, `make load` |
| Sending, timeouts, matching of replies | §6.5, §8.6 | `internal/sender/` | | `go test -race ./internal/sender/ ./internal/testrun/` |
| A statistic in the results | §7 | `internal/stats/`, `internal/sender/`, `RunSummary` in `types.proto`, `internal/testrun/event.go`, then the outputs: `internal/cli/`, `internal/export/`, `internal/store/sqlite/codec.go` | `docs/ops/metrics.md` | `go test -race ./internal/stats/ ./internal/sender/ ./internal/testrun/ ./internal/export/... ./internal/store/...` |
| A Prometheus or OTLP metric | §9.6, §9.11 | `internal/export/prom/collector.go` (`sources.go` for the state of the daemon), `internal/export/otlp/`: a test keeps the metrics of sessions equal in both | `docs/ops/metrics.md` | `go test -race ./internal/export/...` |
| A JSON Lines field | §9.7 | `internal/export/jsonl/record.go` | | `go test -race ./internal/export/jsonl/` |
| Timestamps and clock state | §8 | `internal/tstamp/`, `internal/clock/` (Linux files and stubs for other systems) | `docs/ops/accuracy.md` | `go test -race ./internal/tstamp/ ./internal/clock/` |
| Monitoring sessions, stored results | §9.3, §9.4 | `internal/schedule/`, `internal/store/` | `docs/ops/config.md` | `go test -race ./internal/schedule/ ./internal/store/...` |
| Anything that changes generated or checked documents | | A configuration key: `go test ./internal/config -run TestSchemaIsCurrent -update` (`docs/ops/gotwampd.schema.json`). A field or command in the JSON output: `go test ./internal/cli -run TestOutputDocument -update`, then the tables of `docs/ops/output.md` that the test names. A requirement, its status or an evidence record: `go test ./test/conformance -update` (`docs/conformance/README.md`, the compatibility table of `docs/ops/interop.md`) | `docs/ops/config.md` needs a row for each key | `go test ./internal/config ./internal/cli ./test/conformance` |

A change that a user notices also gets an entry under "Unreleased" in [CHANGELOG.md](CHANGELOG.md). A decision between
real alternatives gets an ADR ([docs/adr/0000-template.md](docs/adr/0000-template.md)), listed in
[docs/README.md](docs/README.md).

## Where to look things up

- [docs/README.md](docs/README.md): the index of the documents, and the glossary with the spelling of terms
- [docs/PLAN.md](docs/PLAN.md): "Value phase" has the open work; §11 has the open questions
- [docs/research/](docs/research/): what the RFCs, other implementations and vendors do
- [docs/ops/troubleshooting.md](docs/ops/troubleshooting.md): what an error or a drop reason means
