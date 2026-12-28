# Compatibility tests

These tests run the binaries of this tree, the **head**, together with those of another commit, the **base**: an old `gotwamp` with a new `gotwampd` and the reverse, an old sender against a new reflector and the reverse. They also check that what scripts, dashboards and agents use of the base is still there.

They need Go, git and a Linux host. They use loopback only, on ports that the kernel chooses, and no privileges, and take about 10 seconds.

## How to run them

```sh
test/compat/build-base.sh DIR [REF]
go test -tags compat -count=1 -v ./test/compat/ -args -compat.base=DIR
```

- `build-base.sh` builds the binaries of the commit `REF` into `DIR`, and puts its example configurations into `DIR/examples` and its `accepted-differences.txt` into `DIR`. Without `REF` it takes the commit where the branch left `origin/main`. It checks the commit out in a temporary directory outside of the repository, which it removes at the end
- `-compat.base` is an absolute path, or one relative to `test/compat`. Without it the test fails, as it would compare nothing
- The head is built from the tree as it is, with changes that are not committed. `-compat.head=DIR` takes the binaries in `DIR` instead
- `-run 'TestCompat/Cases/Wire'` runs a part of the cases

## What the cases protect

Each case first runs with the base alone. That run is the reference: the others have to do the same.

| Cases | What runs | What has to hold |
|------|------|------|
| `API/cli=…/daemon=…` | The commands that talk to `gotwampd`, from `status` and `ping` to `session add` and `stats`, with the table output and with JSON, for the four pairs of `gotwamp` and `gotwampd` | The same exit status. The JSON output has every field of the reference, of the same type, and none that the reference fills in is always zero or empty. No packet is lost |
| `API/…/metrics` | `/metrics` after the same commands | Every `gotwamp_` metric with its type, every label name, and every value of the labels whose values gotwamp defines, such as `reason` |
| `API/…/records` | The JSON Lines file (`export.jsonl`) after the same commands | As for the JSON output, separately for each session and record type |
| `Wire/…/sender=…/reflector=…` | `gotwamp ping --direct` of one version against `gotwampd` of the other: TWAMP Light, TWAMP Full in the four security modes and with every extension, STAMP with and without TLVs and authenticated | Every packet comes back once, the exit status is 0, no delay is negative and no hop is counted. The JSON output as above. It shows a field of a packet that one version writes where the other does not look for it |
| `Config/…` | `gotwamp config validate` of the head on the configurations in `deploy/`, those of the base too, and on what `gotwamp config resolve` of the base prints for them and for its defaults, which has every key | What the base accepts, the head accepts |
| `MCP` | `tools/list` of `gotwamp mcp --allow-tests` | Every tool of the base with its arguments, including nested fields and array elements. No newly required arguments or narrower numeric ranges or enums |

`--direct` is the sender in the wire cases because it leaves the API out: a failure there is one of the packets or of TWAMP-Control. The sender of `gotwampd` is the same code.

**An older base** can lack a command, a flag or a configuration key that a case uses. It then answers with exit status 2, and the case is skipped with that answer. Between a branch and `main` nothing should be skipped, unless the branch adds the case together with what it tests.

Not covered: `gotwamp watch`, the API over TCP, the SQLite store of an older version, OTLP, `selftest`, `doctor`, `profile`, the JSON output of `config validate`, and the table output beyond the exit status.

## Accepted differences

A change that breaks compatibility on purpose adds a line to [accepted-differences.txt](accepted-differences.txt), so that reviewers see it in the diff:

```
DIFFERENCE -- REASON
```

The failed test prints the line to add. `DIFFERENCE` is one of:

| Form | Example |
|------|------|
| `case NAME`: the case may fail as a whole | `case API/cli=base/daemon=head/json/session_add` |
| `json COMMAND: PATH`: a field of an output, with all that is in it | `json ping: events[].summary.loss_ratio` |
| `metric NAME`, `metric NAME{LABEL}`, `metric NAME{LABEL="VALUE"}` | `metric gotwamp_sender_rtt_seconds_bucket{le}` |
| `config FILE`, `config FILE resolved`: the file, or what the base resolves from it | `config deploy/docker/gotwampd.yaml` |
| `mcp TOOL`, `mcp TOOL.ARGUMENT` | `mcp list_sessions.limit` |

- `*` stands for any text: `json *.loss_ratio` accepts that the field is gone from every output. Keep it as narrow as the change
- The reason is required. Say what replaces the thing that is gone, or why nobody needs it. For the JSON output it is also where the CHANGELOG announced it ([ADR 0022](../../docs/adr/0022-json-output-stability.md))
- **An entry is active only while the `accepted-differences.txt` of the base does not have the same line.** Against its base, the line that a pull request adds is active. After the merge the base has the change and the line, so for later pull requests there is nothing left to accept: the line is inactive, and a new difference of the same name is reported again. A comparison with an older base, such as the last release, has every line added since then active, as those changes are all new to it
- An active entry that matches no difference fails the test: it would excuse what nobody has seen. An inactive one never does. The test logs the inactive lines: they can be removed, unless a comparison with an older base still needs them. A change to a line, its reason included, makes it a new one
- `build-base.sh` copies the file of the base beside its binaries. Without that copy, as with binaries built by hand or a base older than the file, every entry is active

## Adding a case

A command goes into the table in `api_test.go`, a kind of test into the one in `wire_test.go`. A case has to give the same answer in every run: what depends on the load of the host, such as whether a run is in progress just now, is in `shapeVolatile` (`shape_test.go`).
