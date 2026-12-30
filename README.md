# gotwamp

[![CI](https://github.com/Akkanbe/gotwamp/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/Akkanbe/gotwamp/actions/workflows/ci.yml)
[![Interop](https://github.com/Akkanbe/gotwamp/actions/workflows/interop.yml/badge.svg?event=schedule)](https://github.com/Akkanbe/gotwamp/actions/workflows/interop.yml)
[![License](https://img.shields.io/badge/license-Apache--2.0-blue)](LICENSE)

**Measure delay, jitter and packet loss between Linux hosts.** Compare traffic classes, find the packet sizes
a path drops, or fail a CI job when latency exceeds a threshold. Use `gotwamp` for a single test and `gotwampd`
for continuous monitoring with Prometheus, JSON Lines or OpenTelemetry.

gotwamp implements both sender and reflector in Go for **TWAMP Full and Light**
([RFC 5357](https://www.rfc-editor.org/rfc/rfc5357)) and **STAMP** ([RFC 8762](https://www.rfc-editor.org/rfc/rfc8762)).
It runs on Linux amd64 and arm64.

[Install](#installation) · [Two hosts](#between-two-hosts) · [Compatibility](docs/ops/interop.md#compatibility) ·
[Grafana and alerts](docs/ops/metrics.md) · [Documentation](docs/README.md) · [Contribute](CONTRIBUTING.md)

## Try it on one host

With Linux, Go 1.27+, GNU Make, Bash and jq, run a real sender and reflector on loopback. No root, system
service or second machine is needed.

```sh
git clone https://github.com/Akkanbe/gotwamp.git
cd gotwamp
make demo
```

The demo alternates between three DSCP values. Here is one run, with best effort (`be`) as the baseline.

```text
15 sent, 0 lost (0.000%), 3 rows of dscp, compared with be
DSCP  SENT  LOST        MEDIAN  P95     P99     P95 VS BASE  DSCP AT REFLECTOR/SENDER  NOTE
be *  5     0 (0.000%)  0.03ms  0.05ms  0.06ms  -            be/be                     -
af41  5     0 (0.000%)  0.02ms  0.02ms  0.02ms  -0.03ms      af41/af41                 -
ef    5     0 (0.000%)  0.02ms  0.02ms  0.02ms  -0.03ms      ef/ef                     -
```

`ef/ef` means the reflector received EF and the sender saw EF on the reply. The small sample illustrates the
output. To test how a network treats these classes, [measure between hosts](#between-two-hosts).

Already have the CLI? `gotwamp selftest` checks TWAMP Full, Light and kernel timestamps on loopback in one
process. [Run it with Docker](#docker) or [use the release archive](#release-archive).

> [!NOTE]
> gotwamp is under development (v0.x). Configuration keys and the gRPC API may still change between minor versions;
> breaking changes are listed in [CHANGELOG.md](CHANGELOG.md). From v0.9.0 on the JSON output only gains fields, and a
> removal is announced a minor version ahead ([ADR 0022](docs/adr/0022-json-output-stability.md)).
> Interoperability with perfSONAR (twampd / twping 5.2.6) is checked in both directions every night. The
> [compatibility table](docs/ops/interop.md#compatibility) says what has and has not been shown with each peer; it is
> generated from the evidence records of the [RFC conformance inventory](docs/conformance/README.md).

## Features

- **Both roles, both flavors**: Session-Sender and Session-Reflector, for TWAMP Full (negotiated over
  TWAMP-Control) and TWAMP Light.
- **Daemon and CLI**: the daemon `gotwampd` runs the reflector and the monitoring sessions; the CLI `gotwamp`
  talks to it over gRPC on a Unix domain socket, or from another host over TCP with mutual TLS (`--server`).
  `gotwamp ping --direct` measures without a daemon.
- **Monitoring**: periodic or continuous sessions, with results exported as Prometheus metrics, JSON Lines and
  OTLP metrics (OpenTelemetry Collector), and kept in memory or in SQLite. Sessions to one reflector can share
  a TWAMP-Control connection (`control_group`).
- **Security modes**: Unauthenticated, and for TWAMP Full Authenticated / Encrypted / Mixed
  (RFC 4656 / 5357 / 5618). Keys files are compatible with perfSONAR's pfs format.
- **Extensions**: Individual Session Control (RFC 5938), Reflect Octets / Symmetrical Size (RFC 6038),
  DSCP / ECN monitoring (RFC 7750), PTPv2 timestamps (RFC 8186), and STAMP with the SSID and the TLVs
  of RFC 8972 (RFC 8762, unauthenticated and authenticated; Light).
- **Accurate timestamps**: kernel timestamps (SO_TIMESTAMPING, the transmit time T1' included) by default, and
  hardware timestamps on NICs that support them (with the PHC synchronized to CLOCK_REALTIME; not yet verified on
  such a NIC).
- **Interfaces and VRFs**: senders and reflector listeners can be bound to an interface or a VRF
  (`--interface`, `interface` keys).
- **For scripts and agents**: JSON on every command ([docs/ops/output.md](docs/ops/output.md)), reason codes on
  errors, `gotwamp capabilities`, `gotwamp ping --dry-run`, a JSON Schema of the configuration, gRPC reflection,
  and output in twping's `-M` / `-R` formats. `gotwamp mcp` serves the status, the sessions and the results of a
  gotwampd to MCP clients, read-only; with `--allow-tests` an agent can also run measurements within the bounds
  that gotwampd sets ([docs/ops/mcp.md](docs/ops/mcp.md)).
- **Diagnostics**: `gotwamp selftest` and `gotwamp doctor` tell whether a host can measure and how far a test
  to a target gets; results name the negotiated features and the replies that arrived but could not be used.
- **Interoperability knobs** for the quirks of vendor implementations (Cisco, Juniper, Nokia, perfSONAR);
  see [docs/SPEC.md](docs/SPEC.md) §11. Peer profiles bundle them: `gotwamp profile list`, `gotwamp ping --profile NAME`.
- **Platforms**: Linux on amd64 and arm64. Static binaries (`CGO_ENABLED=0`).

## Installation

Each release has [deb / rpm packages](#deb--rpm-packages-systemd), a tar.gz and a [container image](#docker) for
Linux on amd64 and arm64; [`go install`](#go-install) and a build [from source](#from-source) work too. The first
release is v0.9.0. To try gotwamp on one host without installing anything, go to the [Quick start](#quick-start).

### Release archive

Download the tar.gz for your CPU from [GitHub Releases](https://github.com/Akkanbe/gotwamp/releases) and
[verify the signed checksums](docs/ops/release.md#verifying-a-release) before extracting it.
For v0.9.0 on Linux amd64, in an empty directory containing the verified archive, run

```sh
tar -xzf gotwamp_0.9.0_linux_amd64.tar.gz
./gotwamp selftest
./deploy/demo.sh   # optional, needs Bash and jq
```

### go install

Go 1.27 or later:

```sh
go install github.com/Akkanbe/gotwamp/cmd/gotwampd@latest
go install github.com/Akkanbe/gotwamp/cmd/gotwamp@latest
sudo setcap cap_net_bind_service=+ep "$(go env GOPATH)/bin/gotwampd"   # to bind port 862
```

### From source

```sh
make build   # bin/gotwampd and bin/gotwamp, static binaries
sudo setcap cap_net_bind_service=+ep bin/gotwampd   # to bind port 862
```

### deb / rpm packages (systemd)

The deb and rpm packages (linux amd64 / arm64) on the [releases page](https://github.com/Akkanbe/gotwamp/releases)
contain `gotwampd`, `gotwamp`, a systemd unit and an example configuration; `checksums.txt` has their SHA-256 sums
and is signed, as is the container image ([how to verify](docs/ops/release.md#verifying-a-release)).
Installing them creates the user `gotwamp`, but does not enable the service. The tar.gz has the same files, to
install by hand.

```sh
# v0.9.0 on amd64, after verifying the download
sudo apt-get install ./gotwamp_0.9.0_amd64.deb   # or sudo dnf install ./gotwamp-0.9.0-1.x86_64.rpm
sudoedit /etc/gotwamp/gotwampd.yaml              # restrict the reflector ("Before you expose a reflector" below)
sudo systemctl enable --now gotwampd
sudo usermod -aG gotwamp "$USER"                 # users of the CLI need the API socket (log in again)
gotwamp status
```

The unit (`deploy/systemd/gotwampd.service`) runs as the user `gotwamp` with `CAP_NET_BIND_SERVICE` only, for
port 862, and is hardened with `ProtectSystem=strict` and more. `systemctl reload gotwampd` reloads the
configuration.

### Docker

Releases publish a distroless (nonroot) image with both binaries, for linux amd64 and arm64:
`ghcr.io/akkanbe/gotwamp:<version>` (without the `v` of the tag), and `latest` for the newest release that is not a
pre-release.

Try the CLI with just the container's loopback interface. This publishes no ports and removes the container
when the check finishes.

```sh
docker run --rm --network none --entrypoint /usr/bin/gotwamp ghcr.io/akkanbe/gotwamp:0.9.0 selftest
```

To try the daemon in isolation, start it and use its local API.

```sh
id=$(docker run -d --rm --network none ghcr.io/akkanbe/gotwamp:0.9.0)
docker exec "$id" gotwamp status
docker exec "$id" gotwamp ping --light -c 5 127.0.0.1
docker stop "$id"
```

The default image answers every client. Before connecting it to a network, [restrict access](#before-you-expose-a-reflector).
Port 862/udp serves TWAMP Light. [TWAMP Full](#twamp-full-behind-published-ports) also needs a control
connection and negotiated UDP ports. Keep the metrics listener on 9862/tcp private.

Mount a file over `/etc/gotwamp/gotwampd.yaml` (`-v "$PWD/gotwampd.yaml:/etc/gotwamp/gotwampd.yaml:ro"`, readable
by uid 65532) to change the configuration; the image's own is `deploy/docker/gotwampd.yaml`. To build the image from
source: `make docker IMAGE=gotwamp:dev`.
The image's HEALTHCHECK checks that the API answers with `gotwamp status`
(`docker inspect -f '{{.State.Health.Status}}' "$id"` while the container is running).

#### TWAMP Full behind published ports

Port 862/tcp carries only the control connection of TWAMP Full. The test packets of each session go to a UDP port
of its own, the Receiver Port, which client and server agree on over that connection. With only 862/tcp and 862/udp
published, a Full measurement fails for two reasons:

- **The address in the request is the host's, not the container's.** A client normally names the address it
  connected to as the Receiver Address. Inside the container that address is not local, so gotwampd refuses the
  session with `accept=3 (not supported)`. The client has to send zero addresses instead: `gotwamp ping -Z`,
  `zero_addresses: true` for a monitoring session, `twping -Z`.
- **The negotiated port is not published.** gotwampd takes the port the client asks for if it is free
  (`honor_requested_port`). gotwamp asks for the number of its own source port, by default one of 49152–57343;
  other clients have other ranges. Only when that port cannot be used does gotwampd pick one from
  `test_port_range`, by default 20000–29999. Either way the session is accepted, and then every test packet is lost.

What works:

- **TWAMP Light** on 862/udp. Publish only that UDP port for a Light reflector.
- **TWAMP Full with a published port range.** Make gotwampd choose every test port from a small range, and publish
  the same range with the same numbers. Each session takes one port, so the range limits how many run at once.
  Copy `deploy/docker/gotwampd.yaml` to `gotwampd.yaml`, replace its `reflector` section with the following and
  change the example client subnet to your own.

  ```yaml
  reflector:
    enabled: true
    control:
      listen: ["0.0.0.0:862", "[::]:862"]
      acl: [198.51.100.0/24]
      honor_requested_port: false        # take every test port from test_port_range
      test_port_range: "20000-20099"
  ```

  ```sh
  docker run -d --name gotwampd -p 862:862/tcp -p 20000-20099:20000-20099/udp \
    -v "$PWD/gotwampd.yaml:/etc/gotwamp/gotwampd.yaml:ro" ghcr.io/akkanbe/gotwamp:latest
  gotwamp ping --direct -Z 192.0.2.10    # on the sender host; the client must accept another port than it asked for
  ```

- **Host networking** (`--network host`): no address or port is translated, so neither problem arises. The image's
  user cannot bind port 862 then; [docs/ops/troubleshooting.md](docs/ops/troubleshooting.md#2-privileges) says
  what to change.

An ACL matches the source address that gotwampd sees inside the container, which address translation may have changed;
`gotwamp reflector sessions` shows it. TWAMP Full measured from inside the container
(`docker exec gotwampd gotwamp ping ...`) needs `-Z` as well, because its own address is not the one the peer sees.

## Quick start

### On one host, without root

[`make demo`](#try-it-on-one-host) builds both binaries and runs [deploy/demo.sh](deploy/demo.sh).
The script starts a private reflector on free loopback ports, reads the addresses from
`gotwamp reflector status --json`, then stops the daemon and removes its temporary directory on exit.

The first measurement uses TWAMP Full. It negotiates a UDP port over TCP and requests DSCP feedback
([RFC 7750](https://www.rfc-editor.org/rfc/rfc7750)). The second uses TWAMP Light and checks a loss threshold.
These are the two commands inside the script, with `full` and `light` set to the assigned ports.

```sh
gotwamp ping --direct -p "$full" -q -c 15 --dscp-ecn --compare dscp=be,af41,ef 127.0.0.1
gotwamp ping --direct --light -r "$light" -q -c 5 --fail-on 'loss>0%' 127.0.0.1
```

- `--direct` sends packets from the CLI. The daemon acts only as the reflector.
- `-c 15` sends 15 packets in total, five per class. `P95 VS BASE` shows the difference from the first class.
- `rtt` excludes the time spent in the reflector. If `forward` and `reverse` say `unsync`, the clocks may
  differ, so use RTT for the delay.
- `threshold loss>0%: passed (0%)` means every Light packet came back. A breached threshold gives exit status 5.

### Between two hosts

Without a configuration file (by default `/etc/gotwamp/gotwampd.yaml`), `gotwampd` starts with the reflector role
only: TWAMP-Control on 862/tcp and TWAMP Light on 862/udp, on every address and for every client. Outside a test
network, first read [Before you expose a reflector](#before-you-expose-a-reflector).

On the reflector host:

```sh
sudo gotwampd
```

If the kernel has no IPv6 (`address family not supported by protocol`), list only IPv4 addresses in
`reflector.control.listen` and `reflector.light.listeners`.

On the sender host, replace `192.0.2.10` with the reflector address. These commands need no privileges.

```sh
gotwamp ping --direct 192.0.2.10                      # TWAMP Full (TWAMP-Control on 862/tcp)
gotwamp ping --direct -q -c 300 --dscp-ecn --compare dscp=be,af41,ef 192.0.2.10
gotwamp ping --direct -q --fail-on 'loss>1%,rtt.p95>20ms' 192.0.2.10
gotwamp ping --direct --light -c 10 -D ef 192.0.2.10  # TWAMP Light (862/udp), 10 packets with DSCP EF
```

Between hosts with synchronized clocks, the summary has valid one-way delays, for example:

```
--- 192.0.2.10 TWAMP statistics ---
100 sent, 1 lost (1.000%), 0 dup (fwd 0 / rev 0), 0 reordered
rtt      min/median/mean/max = 8.12/8.29/8.31/9.12 ms, p95 8.61 ms, stddev 0.10 ms
forward  min/median/max = 4.01/4.05/4.52 ms   (clocks synchronized, max error 0.21 ms)
reverse  min/median/max = 4.10/4.22/4.61 ms
...
```

Ctrl-C during `ping` stops the measurement and prints the summary so far (exit status 130); a second Ctrl-C
exits at once.

### Through a daemon on the sender

Monitoring sessions, stored results and exporters need a `gotwampd` with the sender role. `gotwamp ping` without
`--direct` measures through it. The commands run as root for brevity; the packages run `gotwampd` under systemd as
the user `gotwamp` instead. The CLI reaches the daemon through `/run/gotwamp/gotwampd.sock` (`--socket` to change it).

```sh
cat > gotwampd.yaml <<'EOF'
sender:
  enabled: true
reflector:
  enabled: false                                  # on by default
EOF
gotwamp config validate -f gotwampd.yaml          # checks a configuration without a daemon
sudo gotwampd --config gotwampd.yaml &

sudo gotwamp ping 192.0.2.10
sudo gotwamp ping --light -c 10 -D ef 192.0.2.10
```

### Before you expose a reflector

A reflector answers whoever may reach it, and by default that is everyone. A TWAMP Light reflector cannot verify
where a packet comes from, so without an ACL it can be used to send traffic to third parties. Before the reflector is
reachable from a network you do not control, limit where it listens, whom it answers and how fast:

```yaml
reflector:
  control:                              # TWAMP Full
    listen: ["192.0.2.10:862"]          # one address, not all of them
    acl: [198.51.100.0/24]              # who may open a control connection
    sender_address: peer                # a client can name only itself as the sender
  light:                                # TWAMP Light
    listeners:
      - listen: "192.0.2.10:862"
    acl: [198.51.100.0/24]              # whose packets are answered
    rate_limit_pps: 500                 # per source address
```

- [Recommended settings](docs/ops/troubleshooting.md#recommended-settings), with the reason for each and the ports for
  a firewall; [amplification](docs/ops/troubleshooting.md#amplification-factor),
  [loops between reflectors](docs/ops/troubleshooting.md#loops-between-reflectors) and the
  [resource limits](docs/ops/troubleshooting.md#resource-limits-defaults)
- Every key: [`reflector.control`](docs/ops/config.md#reflectorcontrol-twamp-full-server-and-session-reflector)
  and [`reflector.light`](docs/ops/config.md#reflectorlight-twamp-light-reflector). `sender_address: peer` breaks some
  clients behind NAT; the key's description says which

### A test bench on one host: the staging environment

`deploy/staging/` runs a sender and three reflectors, each `gotwampd` in its own container, with docker compose.
Impair the links with tc / netem (delay, jitter, loss) and watch the statistics follow; optional profiles add
Prometheus with Grafana, and a perfSONAR twampd. See [docs/ops/staging.md](docs/ops/staging.md).

```sh
make staging-up                                   # sender + reflector1..3
make staging-netem ARGS="reflector2 delay 10ms 2ms"
make staging-status
make staging-down
```

### More commands

```sh
gotwamp ping --security encrypted --key-id alice 192.0.2.10   # security mode (key in gotwampd's sender.keys_file)
gotwamp ping --direct --security encrypted --key-id alice --keys-file keys.pfs 192.0.2.10   # the same without gotwampd
gotwamp ping --symmetrical --reflect-octets 0xbeef --padding-to-reflect 8 -s 64 192.0.2.10   # RFC 6038, when offered
gotwamp ping --symmetrical --require-extension symmetrical_size -s 64 192.0.2.10   # fail, not fall back, when it is not
gotwamp ping --light --stamp --ssid 7 192.0.2.10               # as a STAMP (RFC 8762) sender
gotwamp ping --light --stamp --stamp-tlv location,class_of_service 192.0.2.10   # with TLVs of RFC 8972
gotwamp ping --light --stamp --stamp-authenticated --key-id lab 192.0.2.10      # STAMP authenticated mode
gotwamp ping --fail-on 'loss>1%,rtt.p95>20ms' 192.0.2.10       # exit status 5 when a threshold is breached
gotwamp ping --compare dscp=be,af41,ef 192.0.2.10              # are the classes treated alike? One row per value
gotwamp ping --compare padding=0,500,1400 192.0.2.10           # are large packets lost?
gotwamp ping --dont-fragment --compare padding=0,1358,1430,1458 192.0.2.10   # find the path MTU: DF set, never fragmented
gotwamp ping --timestamp-format ptpv2 192.0.2.10               # PTPv2 timestamps (RFC 8186), NTP when not offered
gotwamp ping -B vrf-blue 192.0.2.10                            # through an interface or a VRF
gotwamp ping -i 0.1e -c 100 192.0.2.10                         # exponential send schedule (RFC 4656 §5), mean 0.1 s
gotwamp ping -M 192.0.2.10                                     # output in the format of twping -M (-R: raw)
gotwamp ping --dry-run -c 50 192.0.2.10                        # the resolved parameters; nothing is sent
gotwamp capabilities                              # what this gotwamp and gotwampd support
gotwamp status                                    # state of the daemon
gotwamp selftest                                  # does gotwamp measure on this host? loopback only, no daemon, no root
gotwamp doctor [TARGET]                           # checks clock, timestamps, ports and buffers; with a target, how far a test gets

gotwamp session list | show NAME | add | update | remove | start | stop
gotwamp stats NAME --last 10                      # summaries of the latest runs or windows
gotwamp watch [NAME ...] [--packets]              # stream of results
gotwamp reflector status | sessions [--limit N]
gotwamp config reload                             # the same as SIGHUP
gotwamp config schema > gotwampd.schema.json      # JSON Schema of the configuration, for editors and tools
gotwamp config resolve -f gotwampd.yaml           # the configuration with every default, secrets redacted

gotwamp --server 192.0.2.20:9443 --tls-ca ca.pem --tls-cert me.pem --tls-key me-key.pem status   # remote daemon
```

Every command takes `--json` (`--output json`) and `--output jsonl`. Exit statuses: 0 success, 1 all packets lost
or a general error, 2 bad arguments or configuration, 3 cannot reach the daemon, 4 protocol or control error,
130 interrupted. With thresholds (`gotwamp ping --fail-on 'loss>1%,rtt.p95>20ms'`), 5 a threshold was breached and
6 a threshold could not be evaluated; without them nothing changes.

## Configuration

`gotwampd` reads one YAML file. Monitoring sessions inherit what they leave out from `sender.defaults`:

```yaml
sender:
  enabled: true
  defaults:
    mode: full
    count: 100
    interval: 100ms
  sessions:
    - name: tokyo-osaka
      target: 192.0.2.10
      dscp: ef
      schedule: {frequency: 1m}
      labels: {site: tokyo}
    - name: osaka-light
      target: 198.51.100.7
      mode: light
      schedule: {type: continuous, window: 10s}

daemon:
  metrics:
    listen: 127.0.0.1:9862            # Prometheus /metrics and /healthz

export:
  jsonl:
    enabled: true
    path: /var/lib/gotwamp/results.jsonl
```

`SIGHUP` (or `gotwamp config reload`) applies changed sessions without restarting the others. Every key, its
default and its validation are in [docs/ops/config.md](docs/ops/config.md).

## Documentation

- [docs/README.md](docs/README.md): index of all documents and the glossary of terms
- [docs/ops/config.md](docs/ops/config.md): configuration reference (every key and its default)
- [docs/ops/metrics.md](docs/ops/metrics.md): Prometheus metrics and example alerts; an example Grafana dashboard
  is [docs/ops/grafana-dashboard.json](docs/ops/grafana-dashboard.json)
- [docs/ops/troubleshooting.md](docs/ops/troubleshooting.md): the exposure of a reflector (amplification, limits,
  ACLs), privileges, timestamping, and how to isolate common failures
- [docs/ops/staging.md](docs/ops/staging.md): the docker compose staging environment (a sender, three reflectors,
  delay / jitter / loss experiments with tc / netem)
- [docs/ops/output.md](docs/ops/output.md): the JSON output of every command
- [docs/ops/mcp.md](docs/ops/mcp.md): `gotwamp mcp`, the MCP server for AI agents: read-only, and with `--allow-tests` bounded measurements
- [docs/ops/interop.md](docs/ops/interop.md): the compatibility table and the interoperability tests (perfSONAR,
  getCUJO/twamp-light, nokia/twampy, emirica/twamp-protocol, stamp-suite and teaparty automated; SR Linux and
  vJunos-router in a containerlab lab)
- [docs/conformance/README.md](docs/conformance/README.md): the RFC requirements, with what is implemented, tested
  and verified against other implementations
- [docs/ops/release.md](docs/ops/release.md): cutting and verifying a release
- [docs/SPEC.md](docs/SPEC.md): the implementation specification; [docs/PLAN.md](docs/PLAN.md): the
  implementation plan; [docs/research/](docs/research/): research on the RFCs, other implementations and vendors
- [docs/adr/](docs/adr/): Architecture Decision Records. New ADRs start from `docs/adr/0000-template.md`
- [CHANGELOG.md](CHANGELOG.md): notable changes
- [CONTRIBUTING.md](CONTRIBUTING.md): how to build, test and propose a change; [AGENTS.md](AGENTS.md): the same for
  coding agents, with a map from kinds of change to the code
- [SECURITY.md](SECURITY.md): how to report a vulnerability

## Development

Requirements: Go 1.27 or later and GNU make. Tests with `-race` need a C compiler (cgo).
[CONTRIBUTING.md](CONTRIBUTING.md) describes how to propose a change.

```sh
make tools   # install the development tools into GOBIN (once)
make build   # bin/gotwampd, bin/gotwamp (static, CGO_ENABLED=0)
make test-quick  # go test -race -short ./...: without the slow tests, under a minute
make test    # go test -race ./...
make test-compat     # the binaries of the base commit with and against those of the tree (test/compat/README.md)
make bench-compare   # the benchmarks against those of the base commit
make test-component  # netns + veth + tc netem component tests (needs sudo, -tags integration)
make test-kernels    # the socket tests on Linux 5.4 to 7.0 in QEMU, with IPv6 (test/kernels/README.md)
make lint    # gofumpt, go vet, golangci-lint, declscope, buf lint, pinned Actions
make proto   # regenerate the Go code from api/proto
make vuln    # govulncheck
make docker  # container image (deploy/docker/Dockerfile)
make release-snapshot  # tar.gz / deb / rpm into dist/ with goreleaser (skipped without goreleaser)
make interop # interoperability tests with perfSONAR (needs Docker, docs/ops/interop.md)
make interop-twamplight # the same with getCUJO/twamp-light (Docker, or TWAMPLIGHT_BIN=DIR with its binaries)
make interop-twampy     # with nokia/twampy (Docker, or TWAMPY_DIR=DIR with its source)
make interop-emirica    # RFC 6038 and RFC 7750 with emirica/twamp-protocol (Docker, or EMIRICA_BIN=DIR with its binaries)
make interop-stamp      # STAMP with stamp-suite and teaparty (Docker, or STAMP_BIN=DIR with their binaries)
make soak    # soak test: sessions, exporters and a loopback reflector, checked for leaks
make load    # load test of the reflector: 10,000 pps for 60 seconds; LOAD_RUN=TestLoadFull for TWAMP Full (docs/ops/performance.md)
make staging-up      # docker compose staging environment (docs/ops/staging.md)
```

`make help` lists the targets. The version string comes from `git describe` through `-ldflags`
(`./bin/gotwamp version`, `./bin/gotwampd --version`).

### Testing a change

A contribution needs Go, GNU make and a C compiler, and nothing else: no Docker, no root, no second host.

1. **While you work**, run the tests of the package you change, with its slow tests:

   ```sh
   go test -race ./internal/reflector/
   ```

2. **Before you push**, run these three. Together they take a few minutes; `make test-quick` takes under a minute.

   ```sh
   make build
   make test-quick   # every package, without the slow tests (go test -race -short ./...)
   make lint         # once: make tools
   ```

   A test that `-short` skips says so, with the command that runs it. On a platform without the race detector, add
   `RACE=` to the test targets.

3. **Open the pull request.** CI runs everything else, in parallel, and the summary of each run says what failed:

   | Job | What it runs | When |
   |-----|--------------|------|
   | `test` | Every test with the race detector; the coverage limits | Every pull request |
   | `component` | Network namespaces with netem: delay, loss, reordering | Every pull request |
   | `compat` | The binaries of `main` with and against yours: an older `gotwamp` with your `gotwampd` and the reverse, an older sender against your reflector and the reverse, the example configurations, the JSON output, the metrics | Every pull request |
   | `interop` | perfSONAR, twamp-light, twampy, emirica/twamp-protocol, stamp-suite and teaparty | Every pull request, and every night |
   | `bench` | The benchmarks of `main` and yours in turns; fails when one allocates more often per operation, shows the times | Every pull request |
   | `kernels` | The tests that open sockets, on Linux 5.4 to 7.0 in QEMU | A pull request that changes the sockets, the timestamps or the protocol, and every night |
   | `soak`, `lint`, `proto`, `vulncheck`, `build`, `package` | A short soak and load, the linters, the generated code and `buf breaking`, govulncheck, both architectures, the deb and the rpm under systemd | Every pull request |

You can run any of these jobs yourself to know its answer before you push, or to find the cause of a failure:

| Your change | Run |
|-------------|-----|
| The JSON output, a metric, a configuration key, the API or a packet | `make test-compat`: a few seconds. If you break compatibility on purpose, the failed test prints the line to add to `test/compat/accepted-differences.txt`, with your reason ([test/compat/README.md](test/compat/README.md)) |
| The path of a packet or of a result: sender, reflector, store, exporters | `make bench-compare` (once: `make tools-bench`): about six minutes |
| A socket option, the timestamps or `dont_fragment` | `make test-kernels`, which needs QEMU ([test/kernels/README.md](test/kernels/README.md)) |
| Anything, when you want what the `test` job runs | `make test`, or `make cover` for the same tests with the coverage limits: one to two minutes |

A new test passes on a busy machine, beside other tests, and is skipped with `-short` when it takes more than about
two seconds. [CONTRIBUTING.md](CONTRIBUTING.md#test) has what is expected of tests, and the rest of what a pull
request needs.

### Development tools

`make tools` installs these with `go install`, at the versions pinned at the top of the `Makefile`.

| Tool | Purpose |
|------|---------|
| `buf`, `protoc-gen-go`, `protoc-gen-go-grpc` | gRPC / protobuf code generation, lint and breaking-change detection |
| `gofumpt` | formatting |
| `golangci-lint` | static analysis |
| `govulncheck` | vulnerability checks |
| `declscope` | declaration scope checks (see below) |

### Repository layout

```
gotwamp/
├── cmd/
│   ├── gotwampd/            # daemon entry point
│   └── gotwamp/             # CLI entry point (cobra)
├── api/proto/gotwamp/v1/    # gRPC / protobuf definitions (package gotwamp.v1, managed with buf)
├── internal/
│   ├── api/gen/gotwamp/v1/  # code generated by buf generate (Go package gotwampv1, committed)
│   ├── twamp/               # protocol core: wire, ntptime, ptptime, errest, deviate (standard library only, no I/O)
│   ├── stats/               # measurement statistics (standard library only)
│   ├── control/             # TWAMP-Control Control-Client / Server state machines
│   ├── sender/              # Session-Sender
│   ├── reflector/           # Session-Reflector (Full) and Light reflector
│   ├── tstamp/, clock/      # timestamping and the clock synchronization state (Linux)
│   ├── schedule/, store/    # scheduler of the monitoring sessions, result store (memory, SQLite)
│   ├── export/              # Prometheus / JSON Lines / OTLP
│   ├── config/, profile/    # configuration file, peer profiles
│   ├── testrun/             # one test run, from the request to its events (for gotwampd and ping --direct)
│   ├── daemon/              # wiring of gotwampd, gRPC server
│   ├── cli/                 # gotwamp subcommands
│   └── mcp/                 # protocol layer of gotwamp mcp (standard library only)
├── test/
│   ├── golden/              # fixed byte sequences taken from the RFC figures
│   ├── component/           # loopback, netns + netem component tests (netns ones behind the integration tag)
│   ├── soak/                # long-running leak test (build tag soak)
│   ├── load/                # load test of the reflector, Light and Full (build tag load)
│   ├── kernels/             # runs the socket tests on other kernels in QEMU
│   ├── conformance/         # checks and generates the RFC inventory of docs/conformance
│   ├── mcp/                 # gotwamp mcp against a daemon, with read-only access
│   ├── compat/              # the binaries of a base commit with and against those of the tree (build tag compat)
│   └── interop/             # interoperability tests (build tag interop): perfsonar, twamplight, twampy, emirica, stamp; fixtures
├── deploy/
│   ├── systemd/             # gotwampd.service
│   ├── docker/              # Dockerfile and the container configuration
│   ├── config/              # example configuration installed by deb / rpm
│   ├── nfpm/                # deb / rpm install scripts
│   ├── staging/             # docker compose staging: a sender, three reflectors, netem scenarios
│   ├── demo.sh              # loopback demo in the release archive and make demo
│   └── containerlab/        # interoperability lab (perfSONAR / SR Linux / vJunos-router)
├── docs/
│   ├── SPEC.md, PLAN.md     # specification and plan (PLAN-history.md: the finished milestones)
│   ├── research/            # research notes
│   ├── conformance/         # RFC requirements and evidence records
│   ├── adr/                 # Architecture Decision Records
│   └── ops/                 # operations guide (configuration, metrics, troubleshooting, interop)
└── .github/workflows/       # CI, the interop tests, the benchmarks, other kernels, nightly fuzzing, the release
```

Dependencies point one way, from the outside in:

```
cmd → internal/{daemon,cli} → internal/testrun → internal/{schedule,store,export,config,api/gen}
    → internal/{control,sender,reflector} → internal/{tstamp,clock,stats}
    → internal/twamp/{wire,ntptime,ptptime,errest,deviate}
```

`internal/twamp` and `internal/stats` depend on the standard library only, and not on `net`, `time.Now` or
randomness (randomness is injected as an `io.Reader`).

### gRPC API

The definitions are in `api/proto/gotwamp/v1/`.

| File | Contents |
|------|----------|
| `daemon.proto` | `DaemonService` (GetStatus, ReloadConfig) |
| `sender.proto` | `SenderService` (RunTest, StopTest, CRUD / Start / Stop of monitoring sessions, GetSessionStats, WatchResults) |
| `reflector.proto` | `ReflectorService` (GetReflectorStatus, ListReflectorSessions) |
| `types.proto` | shared types such as `TestSpec`, `PacketResult`, `RunSummary`, `TestEvent` |

- The managed mode of `buf.gen.yaml` (`go_package_prefix`) writes the generated code to
  `internal/api/gen/gotwamp/v1` (Go package `gotwampv1`), which is committed. After changing a proto, run
  `make proto` and commit the generated code with it; CI checks that it is up to date.
- Unset fields inherit the daemon's defaults (`sender.defaults`). Scalars for which 0 means something (padding,
  dscp, count, ...) are `optional`, so that "unset" and "0" differ ([ADR 0005](docs/adr/0005-grpc-api-field-presence.md)).
- Fields of `gotwamp.v1` are reserved, never removed. CI runs `buf breaking` on pull requests.

### Lint policy

`make lint` runs the following, in order; CI runs the same.

1. `gofumpt` formatting check (`make fmt` formats)
2. `go vet`
3. `golangci-lint` (the standard set + `errcheck`, `gosec`, `revive`; configured in `.golangci.yml`)
4. `declscope shrink ./...`, then `declscope ./...`
5. `buf lint` and the `buf format` check
6. `.github/scripts/actions-pinned.sh` and `checkout-credentials.sh`: the workflows pin every action by the SHA of a commit, and no checkout leaves the token of the workflow in the working tree

The generated code (`internal/api/gen`) is excluded from every Go linter.

#### declscope

[declscope](https://github.com/mpyw/declscope) is a linter that gives Go declarations the pseudo-scopes "private
to the file" and "shared within the package", and checks them. gotwamp requires it ([ADR 0004](docs/adr/0004-declscope.md)).

- The principle is **one file = one namespace**. A package-level declaration is private to its file by default;
  only the declarations other files use are marked with `//declscope:shared // <reason>`.
- Diagnostics are resolved by structure, splitting or merging files, not by a flood of directives.
- `declscope shrink ./...` runs first. It reports exported identifiers under `internal/` that no other package
  uses; unexporting them can reveal new boundary violations, so it is settled before the analyzer
  (`declscope ./...`).
- The configuration keeps the defaults (boundary on, surplus strict, unused strict, naming rule off);
  `.declscope.yaml` only omits the generated code with `filter.omit`.

### Conventions

- Everything is in English: code, identifiers, comments, commit messages, test names and documents.
- Commits follow [Conventional Commits](https://www.conventionalcommits.org/).
- The code builds with `CGO_ENABLED=0`. Linux-only code carries `//go:build linux`.
- Exported identifiers have doc comments, and errors are wrapped with `fmt.Errorf("...: %w", err)`.
- Time-dependent logic is tested with `testing/synctest`, and decoders have fuzz tests.

## Status

gotwamp is at v0.x. TWAMP Full / Light measurement, the reflector, monitoring sessions, the Prometheus / JSON
Lines / OTLP / SQLite outputs, the Authenticated / Encrypted / Mixed modes (TWAMP Full), the RFC 5938 / RFC 6038
extensions, the STAMP compatible mode and remote management over TCP + mTLS work and are tested, most of them against
other implementations as well ([docs/ops/interop.md](docs/ops/interop.md)). Hardware timestamping is implemented, but
not yet verified on a NIC with a PTP hardware clock. The same holds for measurements with routers of vendors: the peer
profiles come from their documents. Reports are welcome. What is planned is in [docs/PLAN.md](docs/PLAN.md) §11.

## License

[Apache License 2.0](LICENSE). The binaries contain the Go library and other modules, whose licenses and notices are in
[THIRD_PARTY_LICENSES](THIRD_PARTY_LICENSES).
