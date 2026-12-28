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

```sh
make test                                   # every test, with the race detector
go test -race ./internal/reflector/         # one package
make cover                                  # the same tests; fails below the coverage limits
make fuzz FUZZTIME=30s                      # every fuzz target in turn
```

These need more than a Go toolchain; CI runs the first on every pull request and the second every night:

```sh
make test-component   # network namespaces and netem; needs sudo
make interop          # perfSONAR; needs Docker (docs/ops/interop.md)
```

CI fails when the race detector does not start on its runner. On a platform without it, use `make test RACE=`.

A test that needs IPv6 skips on a host without it. `GOTWAMP_REQUIRE_IPV6=1` makes it fail instead, as in the `test` job
of CI, whose log and summary list every test that was skipped. For the component tests `-component.strict` does the
same (`make test-component-ci`), since `sudo` drops the variable. After a change of a socket option or of the
timestamps, `make test-kernels` runs the tests on kernels from Linux 5.4 on, with IPv6, in QEMU
([test/kernels/README.md](test/kernels/README.md)).

What is expected of the tests:

- `go test -race ./...` passes. Coverage is 90% or more in `internal/twamp` and `internal/stats`, and 70% or more
  overall; `make cover` and CI check it.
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
- `make build`, `make test` and `make lint` without findings; say in the description what you ran, and what you could
  not run
- SPEC and the documents in `docs/ops/` updated when behavior changes
- an entry under "Unreleased" in [CHANGELOG.md](CHANGELOG.md) when a user would notice the change. Breaking changes are
  allowed during v0.x, but must be stated there. The JSON output is the exception: it only gains fields, and a rename
  or removal is announced under "Deprecated" one minor version earlier ([ADR 0022](docs/adr/0022-json-output-stability.md))
- green CI

Contributions are made under the [Apache License 2.0](LICENSE) (its section 5).
