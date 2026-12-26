# 0019. `gotwamp ping --direct` measures without gotwampd

- Status: Accepted
- Date: 2026-12-26
- Related: PLAN N5, SPEC §4.1, §4.3, §10.3, §10.4, ADR 0001, ADR 0005, ADR 0009, ADR 0011, ADR 0014

## Context

`gotwamp ping` asks gotwampd to measure (RunTest) and prints the events it streams. Without a gotwampd whose sender role is on there is no
measurement at all. That is a lot to set up for one look at a path: from a container, on a host under investigation, or where twping or
twampy would do with a single command.

PLAN N5 asks to weigh this:

- **Convenience**: one static binary, no configuration, no daemon, no group membership for the API socket.
- **Duplicated wiring**: the daemon turns a TestSpec into the parameters of `sender`, `control/client`, `tstamp` and `clock`, and their
  results into events. A second copy in the CLI would drift: a new default or field would reach one of them only.
- **Privileges**: a sender needs none. SO_TIMESTAMPING software timestamps, TTL and TOS, and reading the clock (adjtimex) are open to every
  user, and the sender ports are above 1023. Only enabling a network card's timestamping takes CAP_NET_ADMIN.
- **A thin client**: the CLI would no longer be only a gRPC client, and its binary grows by the measuring packages.

## Decision

`gotwamp ping --direct` carries out the measurement in the process of the CLI. It prints what `ping` prints through the daemon, and exits
with the same statuses.

**One implementation of a run.** The code that carried out a run moves from `internal/daemon` to a package of its own, `internal/testrun`:
applying and checking a TestSpec, planning it, running it in Light or Full, and converting its results into TestEvents. gotwampd (RunTest and
the monitoring sessions) and the CLI both use it. It sits between them and `schedule` / `store` / `config` (SPEC §4.3). The daemon keeps what
surrounds a run: the scheduler, the result store and the exporters, the limits, the RPCs, hardware timestamping.

**One printer.** `ping` reads its events from an `eventSource`, which is the RunTest stream or the run in the process. Both deliver the same
`TestEvent` messages, so the printer, the JSON outputs and the exit statuses do not know the difference.

**What differs from a run through gotwampd:**

- Flags left unset take the built-in sender defaults (SPEC appendix A). No configuration file is read, so `sender.defaults` does not apply.
- `--socket`, `--server`, `--tls-*` and `--rpc-timeout` are refused together with `--direct` (exit status 2). The environment variables behind
  them are not: they describe the user's daemon and are ignored.
- The keys of the security modes come from `--keys-file` (or `GOTWAMP_KEYS_FILE`): the same pfs format, and the same refusal of a file that
  others may read.
- `--timestamping auto|kernel|userspace` stands for `daemon.timestamping`. `hardware` is refused: it needs an interface setting, a PHC kept in
  step by phc2sys and often CAP_NET_ADMIN, which is the configuration of a daemon.
- There is no limit of concurrent tests, no log and no exit status 3. As through the daemon, nothing is stored or exported (ADR 0009), and a
  test has at most 100,000 packets.

**`--direct` is only ever explicit.** `ping` does not fall back to it when no daemon answers, and no environment variable turns it on. The
variables of the CLI say where gotwampd and the key files are. Which process measures also changes the defaults, the keys and the source of
the packets, and should be visible in the command.

## Options considered

| Option | Pros | Cons |
|--------|------|------|
| `--direct` on a shared run package (chosen) | One implementation and one output. Usable without any setup | The CLI contains the sender: about 0.8 MB (4%) more binary. One more package between the CLI and the sender |
| No direct mode | The CLI stays a pure gRPC client | Ad hoc use needs a configured daemon |
| `internal/cli` imports `internal/daemon` | Nothing to move | Brings the database, Prometheus and OTLP into the CLI, and couples the CLI to the daemon's internals |
| The CLI starts a daemon in its process and talks gRPC to it | The CLI's code does not change | The same dependencies, plus a socket and a configuration for one run |
| A copy of the wiring in the CLI | No change to the daemon | Two places for every new parameter; the outputs drift apart |
| Fall back to direct when the daemon does not answer | No flag to know | A stopped daemon goes unnoticed, and the same command measures with other defaults |

## Consequences

- An ad hoc measurement needs the `gotwamp` binary only. A static binary in a container or under a normal user gets kernel timestamps.
- A new test parameter is implemented once, in `testrun`, and works in both modes. `TestDirectMatchesDaemon` compares the output and the exit
  status of the two for each kind of outcome.
- Only `ping` has a direct mode. Monitoring sessions, statistics and the reflector stay the daemon's.
- Two direct measurements on a host do not know of each other, nor of the daemon's. They pick free ports from the same range.
- To revisit when: hardware timestamping is wanted for ad hoc use, or a reflector without a daemon is asked for.
