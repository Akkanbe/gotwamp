# gotwamp development guidelines

gotwamp is a TWAMP (RFC 5357) implementation written in Go: Session-Sender and Session-Reflector, TWAMP Full
and Light, built as two binaries, the daemon `gotwampd` and the CLI `gotwamp`. Module path
`github.com/Akkanbe/gotwamp`, Apache-2.0.

## Required reading

- `docs/SPEC.md`: the implementation specification. **Read the chapters of your area before you start.** Do not
  implement anything that contradicts it. The defaults are in Appendix A.
- `docs/PLAN.md`: the implementation plan. §5 repository layout, §6 milestones, §9 quality criteria.
- `docs/research/`: research on the RFCs, other implementations and vendors. Consult it when in doubt.

## Language

- Everything is in **English**: code, identifiers, comments, commit messages, test names, and every document
  (`docs/`, README, ADRs, CHANGELOG).

## Dependency direction (SPEC §4.3)

```
cmd → internal/{daemon,cli} → internal/testrun → internal/{schedule,store,export,config}
    → internal/{control,sender,reflector} → internal/{tstamp,clock,stats} → internal/twamp/{wire,ntptime,ptptime,errest,deviate}
```

- `internal/daemon` and `internal/cli` do not import each other. What both need to run a measurement is in
  `internal/testrun` (ADR 0019).
- `internal/config` imports `internal/profile` (peer profiles, embedded data), which imports nothing of gotwamp.
  `internal/mcp` (the protocol of `gotwamp mcp`) uses the standard library only, and only `internal/cli` imports it.

- `internal/twamp/*` and `internal/stats` use the **standard library only**. They do not depend on `net`,
  `time.Now` or randomness (randomness is injected as an `io.Reader`).
- The usual libraries (cobra, grpc, protobuf, prometheus/client_golang, x/sys, yaml.v3) are used in the outer
  layers only.

## Quality criteria

- Go 1.27. `CGO_ENABLED=0`. Linux-only code carries `//go:build linux`.
- Formatting: `gofumpt`. Linting: `golangci-lint` + `go vet` + **`declscope`**.
- `declscope` is a required lint. Run `declscope shrink ./...` and then `declscope ./...`, and keep both clean.
  Follow the skills in this repository for its use and for fixing its diagnostics: `declscope-authoring`
  (`.claude/skills/declscope-authoring/SKILL.md`) for everyday work, and `declscope-adoption`
  (`.claude/skills/declscope-adoption/SKILL.md`) for configuration and baselines. They are the copies that the
  pinned declscope version embeds; a copy under `~/.claude/skills` may be older and name directives that no
  longer exist.
  The principle: one file = one namespace. Declarations are private to their file by default. Mark only the
  declarations other files use with `//declscope:shared // <reason>`. Fix diagnostics with structure
  (splitting or merging files), not with a flood of directives.
- Tests: `go test -race ./...` is required. Coverage of `internal/twamp` and `internal/stats` is 90% or more,
  70% or more overall. Time-dependent logic uses `testing/synctest`. Decoders have fuzz tests. Golden byte
  sequences taken from the RFC figures go in `test/golden/`.
- Exported identifiers have doc comments. Errors are wrapped with `fmt.Errorf("...: %w", err)`.
- Commits: Conventional Commits, in English.

## Verification

- Before a pull request, run `make build`, `make lint` and `make test-quick` (`go test -race -short ./...`, under a
  minute), and the full tests of the packages you changed (`go test -race ./internal/NAME/`). A test of more than about
  two seconds is skipped with `-short`.
- CI runs the rest for every pull request, in parallel: every test with the race detector and the coverage limits, the
  component tests, the short soak and load, the binaries of the base with and against those of the change
  (`make test-compat`), the benchmarks against the base (`make bench-compare`), the interoperability suites, and the
  tests on other kernels where the change calls for them. Do not repeat these by hand: read the results of CI, and run
  one locally only to find the cause of a failure or to know its answer before you push. CONTRIBUTING.md ("Test") says
  what each change calls for.
- A change that breaks compatibility on purpose adds a line with its reason to
  `test/compat/accepted-differences.txt`.

## Working with multiple agents

- Do not change files outside the directories assigned to you. Only the owner (the infrastructure owner) changes
  `go.mod`/`go.sum`. An area that uses the standard library only has no reason to touch `go.mod`.
- Keep your area compilable and testable even when other areas are unfinished (`go build ./... && go test -race
  ./...` passes).
- When done, report briefly: the files created, the test results, the declscope results and the open issues.
