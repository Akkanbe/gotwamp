# Contributing to gotwamp

Bug reports, interoperability reports and pull requests are welcome. Please open an issue before a larger change, so
that its behavior can be settled first. Report a vulnerability as [SECURITY.md](SECURITY.md) describes, not in a
public issue.

A run against equipment that gotwamp has not been tested with is worth a report even when everything works: use the
"Interoperability report" issue template.

## Set up

You need Linux, Go 1.27 or later, GNU make, and a C compiler for the race detector.

```sh
make tools   # installs the pinned development tools into GOBIN (once)
make build   # bin/gotwampd and bin/gotwamp
make help    # lists every target
```

The [README](README.md#development) lists the tools, the repository layout and the direction of the dependencies
between packages. Its [Quick start](README.md#on-one-host-without-root) runs a reflector and a measurement on one
host without root.

## Test

While you work:

```sh
make test-quick                             # the tests without the slow ones: under a minute
go test -race ./internal/reflector/         # one package, with its slow tests
make lint
```

`make test-quick` is `go test -race -short ./...`. It leaves out the tests whose cost is the size of their data, such
as a table of 65,536 flows, or a wait in real time; each says so when it is skipped, with the command that runs it.

CI runs everything else for every pull request, in parallel, so you do not have to. Run one of these yourself when
you want its answer before you push, or to find the cause of a failure:

| What | Locally | In CI |
|------|---------|-------|
| Every test, with the race detector and the coverage limits | `make test`, `make cover` (the same tests) | `test`, every pull request |
| Network namespaces and netem | `make test-component` (needs sudo) | `component`, every pull request |
| The binaries of the base with and against yours: the API, the wire, the configuration, the JSON output, the metrics | `make test-compat` ([test/compat/README.md](test/compat/README.md)) | `compat`, every pull request |
| Five other implementations | `make interop`, `make interop-stamp` and the others (Docker, [docs/ops/interop.md](docs/ops/interop.md)) | `interop`, every pull request and every night |
| The benchmarks against those of the base | `make bench-compare` (needs `make tools-bench`) | `bench`, every pull request |
| Kernels from Linux 5.4 on, in QEMU | `make test-kernels` ([test/kernels/README.md](test/kernels/README.md)) | `kernels`, for a pull request that changes the sockets, the timestamps or the protocol, and every night |
| A short soak and load | `make soak`, `make load` | `soak`, every pull request |
| Fuzzing | `make fuzz FUZZTIME=30s` | `fuzz`, every night; the seeds run with the tests |

What a change calls for, beyond `make test-quick`:

- **The JSON output, a metric, a configuration key, the API or a packet**: `make test-compat`. When you break
  compatibility on purpose, the failed test prints the line to add to `test/compat/accepted-differences.txt`, with
  your reason.
- **A socket option, the timestamps or `dont_fragment`**: `make test-kernels`.
- **The path of a packet or of a result** (sender, reflector, store, exporters): `make bench-compare`. The job fails
  when a benchmark allocates more often per operation, which does not depend on the machine; it shows the times and
  fails nothing for them. If the allocation is the price of the change, say so in the pull request: a maintainer sets
  the label `allocs-accepted` and runs the job again.
- **A script in `.github/scripts/`**: `make test-scripts`, which needs `jq`.

CI fails when the race detector does not start on its runner. On a platform without it, use `make test RACE=`.

A test that needs IPv6 skips on a host without it. `GOTWAMP_REQUIRE_IPV6=1` makes it fail instead, as in the `test` job
of CI, whose log and summary list every test that was skipped. For the component tests `-component.strict` does the
same (`make test-component-ci`), since `sudo` drops the variable. The guests of `make test-kernels` have IPv6.

What is expected of the tests:

- `go test -race ./...` passes. Coverage is 90% or more in `internal/twamp` and `internal/stats`, and 70% or more
  overall; `make cover` and CI check it.
- A test that takes more than about two seconds is skipped with `-short` (`testing.Short()`; `internal/daemon` and
  `internal/cli` have the helper `slow`), unless it is the only test of what it covers.
- A test passes on a busy machine, beside other tests: it waits for the event and not for a time, and it keeps the
  port that the kernel gave it instead of closing it and binding it again. Where a configuration has to name a port
  beforehand, take one below the ports that the kernel and the senders choose from (`fixedPort` in `internal/daemon`).
- Logic that depends on time is tested with `testing/synctest`, not with sleeps.
- Decoders of anything that comes from outside, files and the command line included, have a fuzz test. `make fuzz` and
  the nightly workflow find every `Fuzz*` function by themselves (`.github/scripts/fuzz.sh list`).
- A packet format has a byte sequence in `test/golden/`, transcribed from the figure of the RFC and not produced by
  the encoder ([test/golden/README.md](test/golden/README.md)).

## Lint

```sh
make fmt     # gofumpt and buf format
make lint    # gofumpt, go vet, golangci-lint, declscope, buf lint, pinned Actions: what CI runs
make vuln    # govulncheck
```

A workflow names an action by the full SHA of a commit, with the version in a comment
(`uses: OWNER/REPO@<SHA> # v1.2.3`), because a tag can be moved to other code. `make lint` checks it, and Dependabot
updates both. A step that uses `actions/checkout` sets `persist-credentials: false`, so that the token of the workflow
is not left in `.git/config` for the steps that follow; a step that needs a token gets it in its environment.
`make lint` checks that too. After a change in `.github/scripts/`, run `make test-scripts`, which needs `jq`.

[declscope](https://github.com/mpyw/declscope) may be new to you. It treats one file as one namespace: a package-level
declaration is private to its file unless it is marked `//declscope:shared // <reason>`. Run `declscope shrink ./...`,
then `declscope ./...` (`make lint-declscope` does both), and resolve what they report by splitting or merging files
rather than by adding directives. The guides are in the repository, and are readable by people as well as by agents:

- [declscope-authoring](.claude/skills/declscope-authoring/SKILL.md): everyday work, and how to fix a diagnostic
- [declscope-adoption](.claude/skills/declscope-adoption/SKILL.md): configuration and baselines

## Conventions

- **English** everywhere: code, comments, commit messages, test names and documents.
- **SPEC first.** [docs/SPEC.md](docs/SPEC.md) is the reference for how gotwamp behaves. Read the chapters of the area
  you change. A change of behavior, a flag, a configuration key or an API field changes SPEC in the same pull request;
  code that contradicts SPEC is a bug in one of the two.
- **ADRs.** A decision with real alternatives (a protocol choice, a new dependency, a compatibility promise) gets a
  record in [docs/adr/](docs/adr/), started from [0000-template.md](docs/adr/0000-template.md) and added to the index in
  [docs/README.md](docs/README.md).
- **Dependencies.** `internal/twamp` and `internal/stats` use the standard library only, without `net`, `time.Now` or
  randomness. Discuss a new module before you add it.
- **Code.** It builds with `CGO_ENABLED=0`; Linux-only files carry `//go:build linux`. Exported identifiers have doc
  comments. Errors are wrapped with `fmt.Errorf("...: %w", err)`.
- **Commits** follow [Conventional Commits](https://www.conventionalcommits.org/): `feat:`, `fix:`, `docs:`, `test:`,
  `build:`, `ci:`, with a scope where it helps (`fix(store): ...`).

## Change the gRPC API

1. Describe the change in SPEC §9.5.
2. Edit the files in `api/proto/gotwamp/v1/`. Within `gotwamp.v1`, fields are reserved and never removed or renumbered.
   A scalar for which 0 means something is `optional`, so that "unset" differs from 0
   ([ADR 0005](docs/adr/0005-grpc-api-field-presence.md)).
3. Run `make proto` and commit the generated code in `internal/api/gen` with the proto. CI fails when it is not up to
   date.
4. Run `make lint-proto` and `make proto-breaking`. The latter runs `buf breaking` against your local branch `main`
   (another base: `make proto-breaking AGAINST='.git#branch=origin/main'`); CI runs it against the base of the pull
   request.

## Change the configuration

1. Describe the key in SPEC §9.2, and its default in Appendix A.
2. Add it to `internal/config`: the type, the default, the validation, and in `diff.go` whether a reload applies it or a
   restart is needed ([ADR 0008](docs/adr/0008-reload-scope.md)). Give a new key a default that keeps the present
   behavior.
3. Document it in [docs/ops/config.md](docs/ops/config.md) with its default and validation.
4. Check your example with `gotwamp config validate -f FILE`.

## Pull requests

Work on a branch and open the pull request against `main`. It needs:

- one subject, and a title in the form of a Conventional Commit
- tests that fail without the change
- `make build`, `make test-quick` and `make lint` without findings; say in the description what you ran, and what you
  could not run
- SPEC and the documents in `docs/ops/` updated when behavior changes
- an entry under "Unreleased" in [CHANGELOG.md](CHANGELOG.md) when a user would notice the change. Breaking changes are
  allowed during v0.x, but must be stated there. The JSON output is the exception: it only gains fields, and a rename
  or removal is announced under "Deprecated" one minor version earlier ([ADR 0022](docs/adr/0022-json-output-stability.md))
- green CI

Contributions are made under the [Apache License 2.0](LICENSE) (its section 5).
