# Configuration Reference (`gotwampd.yaml`)

Every key and default value of the gotwampd configuration file, derived from the `internal/config` implementation (types, `Default()`, `Validate()`). For how it fits into the specification, see SPEC §9.2 / Appendix A.

- Default location: `/etc/gotwamp/gotwampd.yaml` (change it with `gotwampd --config`)
- If the file is missing or empty, every key takes its default and **only the reflector role** runs. If the file is missing, a file placed there later is loaded on reload (both for the default location and for a location given with `--config`)
- Keys you omit keep their defaults. **Unknown keys are an error** (reported with the line number)
- The file is one YAML document. What follows a `---` after it is not read; gotwampd and `gotwamp config validate` warn about it
- Validation errors are reported all at once (up to 1,000), each with the key path (example: `sender.sessions[2].interval: 500us is shorter than 1ms`). Problems that do not prevent startup are reported as warnings, such as [settings without effect](#settings-without-effect)
- Checking changes: `gotwamp config validate -f /etc/gotwamp/gotwampd.yaml`. An editor can check while you type, with the [JSON Schema](#json-schema-for-editors-and-tools)
- Reload: `systemctl reload gotwampd` (SIGHUP). While gotwampd still starts, it reloads once it has started. Adding, changing, and removing monitoring sessions, `daemon.log.level`, `sender.defaults`, and `sender.read_buffer` (for the sockets opened from then on) take effect immediately, and so do renewed certificate files of `daemon.api.tcp` ([below](#renewing-certificates)). Changes to keys that open sockets or files (`daemon.api` / `metrics` / `log.format` / `timestamping` / `clock` / `realtime` / `limits` / `delegation`, `hardware_interface`, `sender.enabled`, `sender.keys_file`, all of `reflector`, `export`, `store`) do not take effect until restart. If the new configuration fails validation, the running configuration is kept and the error is logged (a failure through `gotwamp config reload` is logged as well)

## Value Formats

| Kind | Format | Example |
|------|--------|-----|
| Duration | Go duration syntax. A unit is required, also for zero: `0s`, not `0` | `100ms`, `2s`, `15m`, `50us` |
| DSCP | A number 0–63, or a name: `ef` (46), `va` (44), `csN` (N=0–7), `afXY` (X=1–4, Y=1–3), `be` / `default` (0) | `46`, `ef`, `af41`, `cs5` |
| Size | Number + unit (`B`; `KiB`/`MiB`/`GiB` are powers of 1024, `KB`/`MB`/`GB` are powers of 1000) | `100MiB` |
| Port range | `first-last` (a single port is also allowed; 1 ≤ first ≤ last ≤ 65535) | `49152-57343` |
| Listen address | `IP:port`. IPv6 in square brackets. IPv4-mapped addresses are treated as IPv4 | `0.0.0.0:862`, `[::]:862` |
| ACL | A CIDR prefix or a single host address. An empty list allows everything. A link-local address is written without a zone and matches on every interface | `192.0.2.0/24`, `2001:db8::/32`, `198.51.100.7` |
| Integer | Without a fraction or an exponent: `99.9`, `10.0` and `1e3` are errors | `100` |
| Text | Names, labels and paths have no control characters (U+0000–U+001F, U+007F–U+009F), such as a tab, a newline or an escape sequence, no bidirectional controls (U+061C, U+200E, U+200F, U+202A–U+202E, U+2066–U+2069) and no U+2028 or U+2029 | `tokyo` |

A `0` means a default only where the tables say so: `sender.read_buffer`, `reflector.read_buffer`, `export.jsonl.rotate.max_size` and `daemon.clock.userspace_error`, `kernel_error` and `hardware_error`.

### Secret Files

Private keys (`daemon.api.tcp.key`, `export.otlp.tls.key`), keys files (`sender.keys_file`, `reflector.control.keys_file`, `reflector.light.stamp_keys_file`, and `--keys-file` of `gotwamp ping --direct`) and `export.otlp.headers_file` have to pass these checks, else gotwampd does not start and `gotwamp config validate` reports the key. The private key that `gotwamp` itself uses for `--server` (`--tls-key`, `GOTWAMP_TLS_KEY`) has to pass them too, else the command that connects exits with 2:

- The file exists and is a regular file. Symbolic links are followed, so secrets that Kubernetes mounts work: what counts is the file at the end. A directory or a FIFO is refused. Only `--keys-file` of `gotwamp ping --direct` and `--tls-key` of `gotwamp` take a pipe, so that `--keys-file <(command)` works without a file on the disk
- Nobody but its owner has any access to it: mode 0600 or stricter
- It has at most 1MiB

A file that belongs to neither root nor the user gotwampd runs as gives a warning with the owner's user ID, as that user can change it. `gotwamp config validate` takes the user who runs it and the user `gotwamp` of the packages for the user of gotwampd.

## JSON Schema for Editors and Tools

[gotwampd.schema.json](gotwampd.schema.json) describes the file as a JSON Schema (draft-07): the keys, their types, defaults, allowed values and ranges. Editors use it for completion and checks, and a script or an AI agent can check a file with it without running anything. `gotwamp config schema` prints the schema of the installed version and needs no gotwampd.

For an editor with yaml-language-server (VS Code with the YAML extension, Neovim, Emacs and others), save the schema and name it in the first line of the file. A relative path starts at the directory of the file:

```sh
gotwamp config schema > gotwampd.schema.json
```

```yaml
# yaml-language-server: $schema=./gotwampd.schema.json
version: 1
```

A file that fits the schema can still be invalid. The schema does not cover:

- Rules between keys, such as `frequency` against `count` and `interval`, or `key_id` with `security`
- The ranges of durations, and formats such as addresses and port ranges: the descriptions give them in words
- Files that must exist or must not be readable by others
- Control characters in text, and warnings

So check with `gotwamp config validate` before a reload. To see what a file means, `gotwamp config resolve -f FILE` prints it with every default and every inherited value, as YAML or JSON. [output.md](output.md#configuration) describes the JSON output of these commands. The schema is also stricter in small things: it checks the keys of a role or an exporter that is off, and it takes only `true` and `false` for a boolean and no key without its value.

## Minimal Configuration

```yaml
version: 1
reflector:
  enabled: true      # true by default. This alone makes the Full / Light reflector listen on 862
```

Example using the sender role and monitoring sessions:

```yaml
version: 1
sender:
  enabled: true
  defaults:
    mode: full
    dscp: ef
  sessions:
    - name: tokyo-osaka
      target: 192.0.2.10
      schedule: { type: periodic, frequency: 1m }
      labels: { region: kanto }
    - name: core-light
      target: 198.51.100.20
      mode: light
      schedule: { type: continuous, window: 1m }
reflector:
  enabled: false
```

## Top Level

| Key | Default | Description |
|------|------|------|
| `version` | `1` | Schema version. Only 1 |
| `daemon` | — | Process-wide settings |
| `sender` | — | Sender role |
| `reflector` | — | Reflector role |
| `export` | — | Result export (JSON Lines, OTLP) |
| `store` | — | Result store (memory or SQLite) |

At least one of `sender.enabled` and `reflector.enabled` must be `true`.

## `daemon`

| Key | Default | Validation | Description |
|------|------|------|------|
| `api.socket` | `/run/gotwamp/gotwampd.sock` | Absolute path, at most 107 bytes | Unix domain socket of the gRPC API. The `gotwamp` CLI connects here (`--socket` / `GOTWAMP_SOCKET`) |
| `api.socket_mode` | `"0660"` | Octal permissions | Socket permissions |
| `api.socket_group` | `gotwamp` | — | Group of the socket, and of its directory if gotwampd creates that. Add users of the CLI to this group. A directory that exists is left as it is: the group must be able to pass it. If empty, the process group is used. If the default `gotwamp` does not exist (or cannot be applied), a warning is logged and startup continues with the process group; if an explicitly set group does not exist, startup fails |
| `api.tcp.listen` | (empty) | IP address and port | Also expose the gRPC API over TCP (remote management, ADR 0010). Empty disables it. **Never exposed without mTLS** (the three keys below are required). The UDS keeps working as before |
| `api.tcp.ca` | (empty) | Absolute path. Required when `listen` is set | Certificate(s) of the CA that signed the client certificates (PEM, multiple allowed) |
| `api.tcp.cert` | (empty) | Absolute path. Required when `listen` is set | gotwampd server certificate (PEM, may include intermediate certificates) |
| `api.tcp.key` | (empty) | Absolute path. Required when `listen` is set. **Permissions 0600 or stricter** ([Secret Files](#secret-files)) | Private key of the server certificate (PEM). Startup fails if it is readable by group or others |
| `api.tcp.allowed_names` | `[]` | Empty strings not allowed | Names of client certificates allowed to connect. A match on the Common Name, or on any SAN DNS name (case-insensitive), IP, URI, or email address is enough. They may call every RPC. If this, `delegated_names` and `read_only_names` are empty, every certificate signed by the CA is allowed (a warning is logged) |
| `api.tcp.delegated_names` | `[]` | Empty strings not allowed. A name must not be in `allowed_names` too (compared without case) | Names of client certificates that may read, and run ad hoc measurements within `delegation` (see [Delegated Tests](#delegated-tests)). Matched as in `allowed_names`. A certificate that matches several lists, by different names, gets the lowest level |
| `api.tcp.read_only_names` | `[]` | Empty strings not allowed. A name must not be in `allowed_names` or `delegated_names` too (compared without case) | Names of client certificates that may only read (see [Read-Only Clients](#read-only-clients)). Matched as in `allowed_names`. A certificate that matches this list and another, by different names, is read-only. If only this list is set, no other certificate is allowed |
| `metrics.listen` | `127.0.0.1:9862` | `host:port`, port 1–65535 | Prometheus `/metrics` and `/healthz`. Empty disables it. A client that takes more than 5 minutes to read an answer is disconnected ([metrics.md](metrics.md#endpoints)) |
| `metrics.rtt_buckets` | `[50us, 100us, 200us, 500us, 1ms, 2ms, 5ms, 10ms, 20ms, 50ms, 100ms, 200ms, 500ms, 1s]` | Positive and strictly increasing | Bucket boundaries of the delay histograms |
| `log.level` | `info` | `debug` / `info` / `warn` / `error` | Can be overridden with `--log-level`. When overridden, a reload does not revert to the file's value (a warning is logged) |
| `log.format` | `json` | `json` / `text` | Can be overridden with `--log-format` |
| `timestamping` | `auto` | `auto` / `hardware` / `kernel` / `userspace` | Receive timestamping mode. `auto` tries kernel timestamping and falls back to userspace if unavailable. `hardware` uses NIC hardware timestamping and falls back to kernel if the NIC does not support it (`auto` does not try hardware). Assumes the PHC is synchronized to CLOCK_REALTIME ([troubleshooting.md](troubleshooting.md) §3) (SPEC §8.1) |
| `hardware_interface` | (empty) | Interface name, at most 15 octets | With `timestamping: hardware`, the NIC used to timestamp sockets bound to a wildcard address (`0.0.0.0` / `[::]`). If empty, sockets bound to a specific address use the interface owning that address, the Light sender uses the interface on the route to the destination, and wildcard reflector listeners fall back to kernel timestamping. It binds nothing: that is `interface` of the sender and the reflector. A socket bound to an `interface` uses the card of that one instead, except in a VRF, which has no card |
| `clock.sync` | `auto` | `auto` / `synced` / `unsynced` | Clock synchronization state. `auto` follows the result of adjtimex. Override it in environments where the state of chrony or similar is not reflected in the kernel |
| `clock.max_error` | `0s` | 0 or greater | Maximum clock error. 0 uses the adjtimex maxerror |
| `clock.userspace_error` | `50us` | 0 or greater. 0: the default, 50us | Method error of userspace timestamps. Added to the Error Estimate (SPEC §8.4) |
| `clock.kernel_error` | `5us` | 0 or greater. 0: the default, 5us | Method error of kernel timestamps. Added to the Error Estimate (SPEC §8.4) |
| `clock.hardware_error` | `1us` | 0 or greater. 0: the value of `clock.kernel_error` | Method error of hardware timestamps. Added to the Error Estimate (SPEC §8.4). The reflector takes T3 in userspace, so even with `hardware` it uses the larger of this and `userspace_error` |
| `clock.tai_offset` | `auto` | `auto`, or whole seconds in `0s`–`100s` | TAI − UTC, which PTPv2 timestamps (`timestamp_format`) need. `auto` takes the kernel's, which chrony, ntpd or ptp4l / phc2sys must have set (§3 of [troubleshooting](troubleshooting.md)); 0 there means unknown. While it is unknown, PTPv2 timestamps are sent as not synchronized and their one-way delays are not valid; RTT is. A value overrides the kernel's (`37s` since 2017). `0s` suits peers that put UTC in their PTPv2 timestamps (SPEC §8.7) |
| `realtime.lock_os_thread` | `false` | — | Pin the send/receive goroutines to OS threads (SPEC §8.6) |
| `limits.max_samples_per_run` | `100000` | 1–10,000,000 | Maximum number of values kept per run / window for percentile calculation. Also the number of per-packet records kept in memory for a session: those of the run or window of its latest summary, and as many for each one under way |
| `limits.result_history` | `1440` | 1–1,000,000 | Number of run / window summaries kept in memory per monitoring session. Memory grows with it: allow about 3KiB of RSS per entry, so 100 sessions with the default need up to 500MiB once their histories are full, and 190MiB with `360` (SPEC §12.1, [performance.md](performance.md)). With `store.backend: sqlite` the older results stay readable from the database |
| `limits.max_concurrent_tests` | `16` | 1–1,024 | Number of ad hoc measurements (`RunTest`) that can run concurrently. Excess requests get `ResourceExhausted` |
| `limits.max_watchers` | `32` | 1–1,024 | Number of `WatchResults` (`gotwamp watch`) streams that can be open concurrently. Excess requests get `ResourceExhausted` |
| `limits.max_sessions` | `10000` | 1–100,000 | Number of monitoring sessions, those of `sender.sessions` and those created through the API (`gotwamp session add`) together. `CreateSession` beyond it gets `ResourceExhausted`. A configuration file with more sessions is an error. A reload is refused, and changes nothing, if its sessions and those of the API together exceed the value gotwampd started with: remove API sessions (`gotwamp session remove`), or raise the value and restart. The limit reserves nothing: the memory follows `limits.result_history`, and more than 8,192 test sockets open at once, with no `source` or with the same one, need a wider `sender_port_range`. Above the default, the answer to `gotwamp config reload` can exceed the 4MiB of a gRPC message when a reload replaces most sessions; the reload itself is applied, as the log shows |
| `delegation.destinations` | `[]` | CIDR prefixes or addresses. IPv4 prefixes in IPv4 form | Addresses that delegated clients may measure ([Delegated Tests](#delegated-tests)). Empty: they may run no test. A prefix of length 0 allows every address of the family (a warning is logged) |
| `delegation.control_ports` | `[862]` | Ports 1–65535, and ranges such as `8620-8629` | TCP ports of the destinations that a delegated TWAMP Full test may connect to. Empty: no Full test. A list with every port is allowed, with a warning |
| `delegation.light_ports` | `[862]` | As `delegation.control_ports` | UDP ports of the destinations that a delegated TWAMP Light or STAMP test may send to. Empty: no such test |
| `delegation.sender_ports` | `[1024-65535]` | As `delegation.control_ports`, but not empty | UDP ports of this host that a delegated test may send from. A test that chooses no port uses `sender_port_range`, which has to be within the list |
| `delegation.max_rate_pps` | `50` | 1–1,000 | Most packets per second of a delegated test |
| `delegation.max_packets` | `1000` | 1–100,000 | Most packets of a delegated test |
| `delegation.max_duration` | `60s` | Greater than 0, up to `1h` | Longest delegated test: packets × interval + timeout + 1s. One that takes longer all the same is stopped then |
| `delegation.max_padding` | `1400` | 0–9,000 | Most octets of padding in the packets of a delegated test. With its header, STAMP TLVs and other extras, a packet has at most 1452 octets, one Ethernet frame, or `max_padding` + 52 if that is more. A test that sets no padding has 27 octets, or 64 with authentication or encryption |
| `delegation.max_concurrent` | `2` | 1–1,024 | Delegated tests at once, of all clients together. They count toward `limits.max_concurrent_tests` too |
| `delegation.max_concurrent_per_client` | `0` | 0–1,024 | Delegated tests at once of one client. 0: only `delegation.max_concurrent` limits them |
| `delegation.budget_packets` | `10000` | 1–1,000,000,000 | Packets that the delegated tests of all clients together may send within any `delegation.budget_period` |
| `delegation.budget_packets_per_client` | `0` | 0–1,000,000,000 | Packets that the delegated tests of one client may send within any `delegation.budget_period`. 0: only `delegation.budget_packets` limits them |
| `delegation.budget_period` | `1h` | Greater than 0, up to `24h` | See `delegation.budget_packets` |

### Remote Management (`daemon.api.tcp`)

Exposing the gRPC API over TCP lets you operate gotwampd with `gotwamp` from another host (ADR 0010). TLS 1.3 mutual authentication (mTLS) is required: connections without a client certificate, certificates signed by a different CA, and names in none of `allowed_names`, `delegated_names` and `read_only_names` are rejected during the handshake, and `API client refused` is logged as a warning.
A client in `allowed_names` has the full API, the same as over the UDS, so list there only the parties you trust with management, put those that only watch in `read_only_names`, and those that also measure now and then in `delegated_names`.

```yaml
daemon:
  api:
    tcp:
      listen: "192.0.2.10:9443"
      ca: /etc/gotwamp/tls/clients-ca.pem
      cert: /etc/gotwamp/tls/gotwampd.pem
      key: /etc/gotwamp/tls/gotwampd-key.pem   # chmod 600
      allowed_names: [noc-admin, ops.example.net]
      read_only_names: [dashboard]
```

#### Read-Only Clients

A client in `read_only_names` may call the RPCs that change nothing and send no test packet:

| Allowed | Refused with `PermissionDenied` |
|------|------|
| `gotwamp status`, `capabilities`, `session list`, `session show`, `stats`, `watch`, `mcp`, `ping --dry-run`, `reflector status`, `reflector sessions` | `gotwamp ping` (it makes gotwampd send packets), `session add` / `update` / `remove` / `start` / `stop`, `config reload` |

Such a client may also use gRPC server reflection, with which tools such as `grpcurl` list and describe the API without its proto files. It tells the definition of the API only, which is public. All clients together can have 32 reflection streams open. Reflection is always on, over the UDS as well.

Refused calls are logged as a warning, `API call refused`, with the peer address and the RPC. A read-only client still sees targets, addresses, key IDs and results, and its `watch` streams count toward `limits.max_watchers`. Clients of the UDS are not affected.

<a id="delegated-tests"></a>
#### Delegated Tests

A client in `delegated_names` may do what a read-only client may, and also run ad hoc measurements (`gotwamp ping`, `run_test` of [`gotwamp mcp`](mcp.md)) within the bounds of `daemon.delegation`, and stop its own. It is meant for programs that decide by themselves what to measure, such as AI agents (ADR 0026). Nothing is delegated until `destinations` is set:

```yaml
daemon:
  api:
    tcp:
      # listen, ca, cert, key as above
      delegated_names: [ai-agent, ci-runner]
  delegation:
    destinations: [192.0.2.0/24, "2001:db8:10::/48"]
    light_ports: [862, 20000-20100]   # the Light reflectors there
    max_packets: 600
    budget_packets: 20000
    budget_packets_per_client: 10000
    max_concurrent: 2
    max_concurrent_per_client: 1
```

- **A test beyond a bound is refused** before anything is sent, whatever it asks for, with the name and the value of the bound in the error
- **`max_concurrent` and `budget_packets` hold for all delegated clients together**, and `max_concurrent_per_client` and `budget_packets_per_client` for each of them besides. Without the latter, one client can use up everything, and the others are refused; with two or more `delegated_names`, gotwampd warns of that. No client can shut out another if the limits of all clients together fit into the totals, as in the example. Higher ones let a client use what the others leave
- **A client** is the entry of `delegated_names` that its certificate matches. A renewed certificate goes on with the use of the old one, and all certificates with one name share. Give each agent a name of its own to keep them apart
- A full-access caller asking for delegated access counts by its `allowed_names` entry, certificate name or Unix user. Up to 1024 such clients have individual limits. Additional clients share one limit until their tests end and their charges expire. Once 1024 names share it, new unlisted clients also share it until then
- **Destinations** are checked on the address that the test goes to. For a name, gotwampd looks it up, checks the address and uses that address, so a name that changes between the two does no harm. Leave out NAT64 and 6to4 prefixes, whose addresses stand for IPv4 ones
- **Ports**: only 862 unless the lists say otherwise, TCP for TWAMP Full (`control_ports`) and UDP for Light and STAMP (`light_ports`). With other ports a client can find out which services the destinations run, from the address of gotwampd, so list those of the reflectors only. `[1-65535]` allows all of them. In Full, the server says to which UDP port of its own address the test packets go, and that port is not checked: list servers that you trust with that
- **The path** is that of `sender.defaults`: a delegated test cannot choose a source address or another interface
- **The budget** counts the packets a test asks for from its start until `budget_period` after its end, also if it is stopped or fails. It is not stored: a restart starts with a whole one, for every client
- `gotwamp status` with the client's certificate shows its access, the bounds, what all clients have left and what this one has. `gotwamp status` over the UDS shows them too. Who used how much is in the audit records and, by client, in the [metrics](metrics.md)

**Audit records.** Each delegated test leaves records in the log with `component=audit`: `delegated test started` and `delegated test ended` at info, or `delegated test refused` at warn. They have the name and the fingerprint of the certificate, the name that the test counts for (`share`), the address of the client, the target and its address, the parameters, and the outcome or the reason. A test refused because all clients together have used what there is has the ones that use the most in `used_by`:

```sh
journalctl -u gotwampd -o cat | jq -c 'select(.component == "audit")'
```

**Over the UDS** a client has full access, since whoever may open the socket may do everything. A client can ask gotwampd to treat it as a delegated one, as `gotwamp mcp --allow-tests` does with every call; the bounds and the audit records then hold for it, with `uid:N` as the name. All programs of one user are one client.

#### Creating Certificates (Example: openssl)

If you have an internal CA, use it. Otherwise, create a small CA for management and sign the gotwampd server certificate and the client certificates with it. Put the host name or IP address that the CLI passes to `--server` in the SAN of the server certificate.

```sh
# Management CA (keep the private key in a safe place)
openssl req -x509 -new -nodes -newkey ec -pkeyopt ec_paramgen_curve:P-256 -days 3650 \
  -subj "/CN=gotwamp admin CA" -keyout ca-key.pem -out ca.pem

# gotwampd server certificate (address and name in the SAN)
openssl req -new -nodes -newkey ec -pkeyopt ec_paramgen_curve:P-256 \
  -subj "/CN=gotwampd" -keyout gotwampd-key.pem -out gotwampd.csr
openssl x509 -req -in gotwampd.csr -CA ca.pem -CAkey ca-key.pem -CAcreateserial -days 825 \
  -extfile <(printf 'subjectAltName=IP:192.0.2.10,DNS:probe1.example.net\nextendedKeyUsage=serverAuth') -out gotwampd.pem

# Operator client certificate (put the CN in allowed_names)
openssl req -new -nodes -newkey ec -pkeyopt ec_paramgen_curve:P-256 \
  -subj "/CN=noc-admin" -keyout noc-admin-key.pem -out noc-admin.csr
openssl x509 -req -in noc-admin.csr -CA ca.pem -CAkey ca-key.pem -CAcreateserial -days 825 \
  -extfile <(printf 'extendedKeyUsage=clientAuth') -out noc-admin.pem

sudo install -o gotwamp -g gotwamp -m 600 gotwampd-key.pem /etc/gotwamp/tls/
sudo install -o root -g gotwamp -m 644 gotwampd.pem ca.pem /etc/gotwamp/tls/
```

- Set `daemon.api.tcp.ca` to **the CA that signed the client certificates** (the same `ca.pem` in the example above).
- Set the CLI's `--tls-ca` to **the CA that signed the gotwampd certificate**.
- There is no certificate revocation mechanism (CRL / OCSP). For a leaked client certificate, remove its name from `allowed_names` / `delegated_names` / `read_only_names` and restart, or replace the whole CA. A reload is enough to shut out new connections of the old CA, but connections that are already open stay until gotwampd restarts.

On the CLI side, specify `--server` and the three TLS files (the environment variables `GOTWAMP_SERVER`, `GOTWAMP_TLS_CA`, `GOTWAMP_TLS_CERT`, and `GOTWAMP_TLS_KEY` also work). With `GOTWAMP_SERVER` set, `--socket PATH` on the command line still leads to the local gotwampd. The gotwampd certificate is verified against the host name in `--server` (an IP SAN for an IP address); use `--tls-server-name` to verify against a different name. The private key of `--tls-key` has the rules of a [secret file](#secret-files): the CLI refuses one that group or others may access (`chmod 600 noc-admin-key.pem`).

```sh
gotwamp --server 192.0.2.10:9443 --tls-ca ca.pem --tls-cert noc-admin.pem --tls-key noc-admin-key.pem status
```

#### Renewing Certificates

Replace the files of `ca`, `cert` and `key` in place and reload: `systemctl reload gotwampd` or `gotwamp config reload`, for example from the deploy hook of the renewal tool. New connections use the new files, open ones go on, and `API certificates reloaded` is logged with the serial number and expiry.

- If a file cannot be used (unreadable, not PEM, a certificate in `ca` or `cert` that is damaged or cut off, a key that does not match the certificate or is readable by others, a new server certificate that has expired or is not valid yet), the **whole reload fails**: nothing changes, gotwampd keeps the certificates it has, and the error is logged and returned. Fix the files and reload again.
- Write a new file next to the old one and rename it, so that a reload never reads half of it. gotwampd refuses a file that ends in the middle of a certificate, but one that ends between two certificates looks complete.
- gotwampd does not watch the files. Without a reload it keeps serving the old certificate.
- To change the client CA without an interruption, put the old and the new CA in the `ca` file, reload, replace the client certificates, then remove the old CA and reload again.
- In a container, mount the directory of the files rather than each file: a file mounted by itself keeps its old contents when a tool replaces it by renaming.
- Changes to the keys of `daemon.api` themselves (other paths, `allowed_names`, `delegated_names`, `read_only_names`, `listen`) take effect on restart. While the configuration file names other paths than the running gotwampd, a reload does not re-read the certificates.

## `sender`

| Key | Default | Description |
|------|------|------|
| `enabled` | `false` | Enable the sender role (ad hoc measurement with `gotwamp ping` and monitoring sessions) |
| `keys_file` | (empty) | File holding the shared secret per KeyID for Authenticated / Encrypted / Mixed modes (perfSONAR pfs format: one `identity hex-passphrase` per line, `#` starts a comment). **Permissions 0600 or stricter**; startup fails if it does not exist. Read only once at startup (changes take effect on restart). Startup fails if a `key_id` in a session or in `defaults` is not in this file |
| `read_buffer` | `0` | Receive buffer (SO_RCVBUF) of the sender's test sockets: a size of 4KiB–512MiB, or `0` for the built-in 1MiB. The kernel grants at most `net.core.rmem_max`; gotwampd logs it when it grants less than requested (a warning when this key is set, information for the default). Applies to every session and ad hoc measurement; there is no per-session value. After a reload it takes effect with the next run (a continuous session keeps its socket until it is stopped and started) |
| `defaults` | See table below | Test parameters inherited by every session and by ad hoc measurements |
| `sessions` | `[]` | List of monitoring sessions |

### Keys File (`sender.keys_file` / `reflector.control.keys_file`)

Shared secrets for the Authenticated / Encrypted / Mixed modes (RFC 4656 §3.1, RFC 5618) go in a file in perfSONAR pfs format (ADR 0011). The file used for twampd's `twamp-server.pfs` or passed to twping's `-k` works as is.

```text
# identity (KeyID)  passphrase encoded in hex
noc-sender          73656372657470617373
```

- **Format**: one identity per line. An identity is UTF-8 of at most 80 octets (the KeyID of RFC 4656). The passphrase is written in hex, so it can contain any characters, but a text passphrase must not contain a newline (RFC 5357 §3.1).
- **Comments and blank lines**: everything from `#` to the end of the line, and blank lines, are ignored.
- **Load errors**: duplicate identities, non-hex passphrases, empty passphrases, and text passphrases with a newline (`0a` or `0d`, as in the output of `echo secret | xxd -p`; use `printf %s`) are errors reported with the line number. The passphrase is never included in errors.
- **Permissions**: readable only by the gotwampd user (`gotwamp`). Startup fails if permissions are broader than 0600 ([Secret Files](#secret-files) has all the checks).

Example of creating one (enter the passphrase with `read -s` so it is not left in the shell history):

```sh
read -rs PASS && printf 'noc-sender %s\n' "$(printf %s "$PASS" | od -An -tx1 | tr -d ' \n')" | sudo tee -a /etc/gotwamp/keys.pfs >/dev/null
sudo chown gotwamp:gotwamp /etc/gotwamp/keys.pfs && sudo chmod 600 /etc/gotwamp/keys.pfs
```

Files written by perfSONAR's `pfstore` use the same format.

- **Sender side** (`sender.keys_file`): the session's `key_id` selects the identity. gotwampd picks the mode given in `security` from among the modes the peer offers.
- **Reflector side** (`reflector.control.keys_file` and `modes`): selects the modes to offer. If the KeyID sent by the Control-Client is unknown, the passphrase is wrong (the Challenge in the Token does not match), or a Client-IV is reused, the server answers with Server-Start Accept 1, disconnects, and logs the reason.
- **Updating keys**: both files are read only once at startup. Restart after changing keys.

#### STAMP Keys

The integrity protection of STAMP (RFC 8762 §4.4, RFC 8972 §4.8) uses the same file format. It has no KeyID on the wire and derives nothing from the key, and it is not the authentication of TWAMP: SPEC [§6.7](../SPEC.md#67-stamp-rfc-8762--rfc-8972).

- **Sender side**: `key_id` selects the identity in `sender.keys_file`, as for `security`.
- **Reflector side** (`reflector.light.stamp_keys_file`): the identity is the SSID of the sessions that use the key, in decimal (`1`–`65535`), or `default` for all others, those without an SSID included. Any other identity is a startup error.

```console
# STAMP keys of the reflector: identity (SSID or "default")  key in hex
default 4a1f...
7       9c02...
```

Use a random key of 32 octets (`openssl rand -hex 32`): there is no key stretching, so that whoever records one packet can try passphrases against it. The key is that of RFC 8762's HMAC as it is; other implementations may take it in another form, such as the characters of an argument.

With `stamp_authenticated: true`, a packet whose SSID has no key, or whose HMAC is wrong, is dropped. Without it, packets are answered whether they are protected or not, and only the HMAC TLV is verified: TLVs with a wrong HMAC come back with the I flag and unprocessed, TLVs of a session without a key with the U flag. TLVs without an HMAC TLV are answered as before.

### Test Parameters (`sender.defaults` and Every Session)

| Key | Default | Validation | Description | Compatibility knob |
|------|------|------|------|-----------|
| `profile` | (empty) | The name of a [peer profile](#peer-profiles) | Take the settings that a known implementation needs from a profile, and refuse those it does not take. Empty means none; `profile: ""` in a session drops the one of `sender.defaults` | |
| `mode` | `full` | `full` / `light` | TWAMP Full (negotiated over TWAMP-Control) or Light. With a `profile`, the mode of the profile, and no other. In `sender.defaults`, also the mode of a `gotwamp ping` without `--light`, `--full` and `--profile` | |
| `control_port` | `862` | 1–65535 | Full control port | |
| `receiver_port` | `0` | 0–65535 | Reflector UDP port. 0 requests the same value as the Sender Port for Full, and means 862 for Light | CMP-03 |
| `sender_port` | `0` | 0–65535 | Fixed source UDP port. 0 picks one from `sender_port_range` | CMP-14 |
| `sender_port_range` | `49152-57343` | Port range | Range from which the source port is picked | CMP-21 |
| `interface` | (empty) | Interface name, at most 15 octets | Network interface or VRF (the VRF device, e.g. `vrf-blue`) that the TWAMP-Control connection and the test socket are bound to with `SO_BINDTODEVICE`. Empty binds to none; `interface: ""` in a session drops the one of `sender.defaults`. Looked up at each run: one that is missing fails the run (`connect_failed` in Full, `local_failure` in Light). A continuous session whose interface was deleted starts a new run after the first window in which it could send nothing. In a VRF, `source`, if set, must be an address of the VRF. The lookup of a host name in `target` is not bound. Not the same as `daemon.hardware_interface`. Privileges: [troubleshooting.md](troubleshooting.md#2-privileges) | |
| `count` | `100` | 1–1,000,000 (not checked for continuous) | Number of packets per run | |
| `interval` | `100ms` | 1ms–1h | Send interval; the mean interval with `interval_distribution: exponential` | |
| `interval_distribution` | `fixed` | `fixed` / `exponential` | Times between the packets. `fixed`: always `interval`. `exponential`: random with the mean `interval`, which makes the packets a Poisson stream (RFC 4656 §5, what twping does by default): it does not fall into step with periodic events on the path. Gaps of up to 22 times `interval` are possible | |
| `timeout` | `2s` | Positive, at most 1h | Loss timeout. For Full, also used as the Timeout in Request-TW-Session | |
| `padding` | `27`; `64` with `security: authenticated` / `encrypted` | 0–9000 (warning above 1458, above 1424 with `security: authenticated` / `encrypted`, above 1428 with `stamp` and 1360 with `stamp_authenticated`, less the octets of `stamp_tlvs` and of the HMAC TLV: fragmentation at IPv4 MTU 1500, or loss with `dont_fragment`) | Number of Packet Padding octets. The default makes both directions the same length (41 octets, or 112 in the authenticated and encrypted modes). It applies when neither the session nor `defaults` sets the key; a value in `defaults` applies to every security mode | |
| `padding_fill` | `auto` | `auto` / `random` / `zero` | Padding content. `auto` is random for Full and STAMP, and all zeros for TWAMP Light | CMP-07 |
| `dscp` | `0` | DSCP | DSCP of test packets. For Full, also conveyed to the reflector as Type-P | |
| `ttl` | `255` | 1–255 | Send TTL / Hop Limit | CMP-06 |
| `dont_fragment` | `false` | — | Send the test packets with the DF bit (IPv4) and never fragment them (IPv4 and IPv6). One that is too large for the path is then lost, and one above the MTU of this host's interface is not sent, which counts as lost too and is reported (`not_sent_too_large`). Not for the TWAMP-Control connection. The replies are the reflector's matter (`reflector.dont_fragment`). See [Finding the path MTU](troubleshooting.md#finding-the-path-mtu) | |
| `control_timeout` | `15s` | Positive, at most 1h | Wait time for each stage of TWAMP-Control | CMP-11 |
| `max_pbkdf2_count` | `32768` | 1024–4,194,304 | Full only (ignored for Light). Largest Count (PBKDF2 iterations) of a Server Greeting to accept (RFC 5357 §6), in every security mode. A server that sends more fails the run at the greeting (reason `greeting_count`). Raise it only for a server you trust that needs it: in the authenticated modes gotwamp computes as many iterations as the server asks for, about 1 second of CPU time at the upper bound | |
| `control_dscp` | `0` | DSCP | DSCP of the control connection | CMP-16 |
| `end_delay` | `0s` | 0–1h | Wait between the final packet being settled and Stop-Sessions (twping uses 1s) | CMP-18 |
| `zero_addresses` | `false` | — | Set the Sender/Receiver Address in Request-TW-Session to 0 (NAT traversal) | CMP-01 |
| `start_time` | `zero` | `zero` / `now` | Start Time in Request-TW-Session. `zero` means start immediately | CMP-02 |
| `accept_alternate_port` | `true` | — | Accept an alternate Receiver Port returned by the Server | CMP-04 |
| `tolerate_zero_multiplier` | `true` | — | Accept replies with Error Estimate Multiplier=0 as "error unknown" | CMP-05 |
| `tx_timestamp_wait` | `1ms` | 0–1s | Maximum time after the arrival of a reply to wait for the kernel TX timestamp of its packet (SPEC §8.2) | |
| `reflector_sequence` | `stateful` | `stateful` / `copy_sender` | How the peer reflector assigns Sequence Numbers. With `copy_sender` (a stateless reflector that copies the Sender's value), per-direction loss and reverse-path reordering are not computed (SPEC §7.2) | CMP-10 |
| `dscp_ecn_monitoring` | `false` | — | Read the DSCP / ECN received by the peer reflector from the RFC 7750 reply. Full: requested from the server; if the server does not offer it, the measurement runs without it and the results have no DSCP / ECN. Light: the reflector side must also enable it (`reflector.light.dscp_ecn_monitoring` for gotwampd). Unauthenticated replies then have a 44-octet header, so use a `padding` of 30 or more for equal lengths both ways | |
| `security` | `unauthenticated` | `unauthenticated` / `authenticated` / `encrypted` / `mixed` | TWAMP-Control mode (Full only). Anything other than unauthenticated requires `key_id` and `sender.keys_file`. Fails with `no common mode` if the peer does not offer the mode. TWAMP Light supports unauthenticated only: a value inherited from `defaults` is ignored (the session resolves to `unauthenticated`, without `key_id`, and reports that), and setting it on the session itself is an error | |
| `key_id` | (empty) | UTF-8, at most 80 octets, no control characters. Required for a `security` other than unauthenticated, and for `stamp_authenticated` and `stamp_hmac_tlv` | KeyID in `sender.keys_file`, which is then also required. A Light session uses it only with `stamp_authenticated` or `stamp_hmac_tlv`: one that sets it without them is an error, and one that only inherits it from `sender.defaults` runs without it | |
| `extensions` | `[]` | `individual_session_control` / `reflect_octets` / `symmetrical_size`, no duplicates. Full only | TWAMP extensions to use if the peer offers them. Those it does not offer are left out, and the results list them as skipped (`negotiation.skipped`). Individual Session Control (RFC 5938) starts and stops each SID individually. Symmetrical Size (RFC 6038) makes sender packets the same length as replies (27 MBZ octets, plus 64 in authenticated modes). Reflect Octets (RFC 6038) needs a `padding` of at least 27 (64 in authenticated and encrypted mode), or 1 together with Symmetrical Size (2 with `dscp_ecn_monitoring` too), where the peer offers it, also without `padding_to_reflect`; the defaults satisfy that. With a shorter one the run fails | |
| `require_extensions` | `[]` | `individual_session_control` / `reflect_octets` / `symmetrical_size` / `dscp_ecn_monitoring` / `ptpv2_timestamp`, no duplicates. Full only | TWAMP extensions the test cannot do without. They are requested as with `extensions` (or `dscp_ecn_monitoring`, or `timestamp_format: ptpv2`), and if the server does not offer one, the run fails before any test packet with the reason `extension_not_offered` | |
| `octets_to_reflect` / `padding_to_reflect` | `0` / `0` | 0–65535. Full only | Request fields of Reflect Octets (RFC 6038 §4.2). `octets_to_reflect` is a 2-octet value the server returns unchanged in Accept-Session (Octets to be reflected; if it is not returned, the request fails). `padding_to_reflect` is the length of padding the reflector returns unchanged (Length of padding to reflect; replies that do not return it are counted in `reflected_mismatch`). If either is nonzero, `reflect_octets` is requested. `padding` must be longer than `padding_to_reflect`, and without `symmetrical_size` at least 27 octets longer (64 in authenticated and encrypted mode). With `dscp_ecn_monitoring` in unauthenticated and mixed mode, use at least 30 octets more for equal lengths both ways: with 27 to 29 the replies are up to 3 octets longer than the requests. With both `symmetrical_size` and `dscp_ecn_monitoring` in those modes it must be at least 2 octets longer | |
| `stamp` | `false` | Light only. Cannot be combined with `dscp_ecn_monitoring`. Padding must be 0 or at least 4 | Send STAMP (RFC 8762) Session-Sender packets (44-octet base, padding as an Extra Padding TLV) | |
| `ssid` | `0` | 0–65535. Requires `stamp` | STAMP Session-Sender Identifier (RFC 8972). 0 means none | |
| `stamp_tlvs` | `[]` | `location` / `timestamp_information` / `class_of_service` / `direct_measurement` / `follow_up_telemetry`, no duplicates. Requires `stamp` | TLVs that ask the reflector for something (RFC 8972 §4), sent in this order before the Extra Padding TLV. They add 60, 8, 8, 16 and 20 octets to each packet. `location`: the addresses and ports the reflector sees, which shows a NAT on the way. `timestamp_information`: how it takes its timestamps. `class_of_service`: the DSCP and ECN it received, and the DSCP of its replies. `direct_measurement`: packet counters of both ends. `follow_up_telemetry`: when it sent the reply before. The results tell for each TLV how many replies answered it; a reflector that does not know one changes nothing in the measurement | |
| `stamp_reply_dscp` | (empty) | DSCP. Requires `class_of_service` in `stamp_tlvs` | DSCP that the Class of Service TLV asks the reflector to send its replies with. Empty means the `dscp` of the test packets | |
| `stamp_authenticated` | `false` | Requires `stamp`, `key_id` and `sender.keys_file` | Authenticated mode of STAMP (RFC 8762 §4.2.2): packets of 112 octets plus TLVs under an HMAC-SHA-256 of the key, both ways. Nothing is negotiated: the reflector must be configured for it with the same key ([STAMP keys](#stamp-keys)). **Not the authenticated mode of TWAMP** (`security`), and neither works with the other. Replies that the key does not verify are discarded and counted as `auth` | |
| `stamp_hmac_tlv` | `false` | Requires `stamp`, `key_id` and `sender.keys_file` | Protect the TLVs with an HMAC TLV (RFC 8972 §4.8), 20 octets more in each packet, in the unauthenticated mode too. With `stamp_authenticated` and `stamp_tlvs` the packets always have one | |
| `stamp_zero_ssid` | `continue` | `continue` / `stop`. `stop` requires `stamp` | What to do when a reply has SSID 0 although the test sends an `ssid`, which means that the reflector does not support it (RFC 8972 §3). `continue` counts such replies in `ssid_not_returned`. `stop` ends the run with the error `ssid_not_returned`; a monitoring session tries again as after every failed run | |
| `timestamp_format` | `ntp` | `ntp` / `ptpv2` | Format of the test packet timestamps (RFC 8186). Full: `ptpv2` is requested from the server for its replies too; if the server does not offer it, the measurement runs in NTP both ways and the results list `ptpv2_timestamp` as skipped. Light, with or without `stamp`: the format of the sender's own timestamps; the reflector answers as it is configured, and the reply says in which format. Needs a known `daemon.clock.tai_offset` for valid one-way delays | CMP-24 |
| `thresholds` | (empty) | Conditions `METRIC>LIMIT` or `METRIC>=LIMIT`, separated by commas; at most 16 and 256 octets | Conditions that the results must not meet, such as `loss>1%,rtt.p95>20ms` ([SPEC §7.7](../SPEC.md#77-result-quality-and-thresholds) lists the metrics). A run or window that meets one is breached: see [Thresholds](#thresholds). `thresholds: ""` in a session drops those of `sender.defaults`. **`gotwamp ping` does not take those of `sender.defaults`**: it has `--fail-on` | |
| `min_samples` | `1` | 1–1,000,000. With `thresholds`, at most the packets of a run or window | Fewest samples with which a metric counts as usable. A threshold on a metric with fewer is not evaluated, which is no pass | |
| `accuracy_budget` | `0s` (none) | 0–1h | Largest error of the two clocks together with which the one-way delays count as usable. An error that is not known exceeds every budget. RTT needs none | |

Full-only keys (`security`, `extensions`, `require_extensions`, `octets_to_reflect`, `padding_to_reflect`) and Light-only keys (`stamp`, `ssid`, `stamp_tlvs`, `stamp_reply_dscp`, `stamp_authenticated`, `stamp_hmac_tlv`, `stamp_zero_ssid`) are ignored in the other mode when inherited from `defaults`, and are an error when set on the session itself. A session that sets `stamp: false` likewise drops the other STAMP keys it inherits, the `ssid` included.

#### Thresholds

```yaml
sender:
  defaults:
    thresholds: "loss>1%,rtt.p95>50ms"
  sessions:
    - name: tokyo
      target: tokyo.example.net
      thresholds: "loss>0.1%,rtt.p95>20ms,fwd_delay.p95>10ms"
      min_samples: 50
      accuracy_budget: 1ms
      schedule: {type: periodic, frequency: 60s}
```

Every run or window that completes is compared with the thresholds of its session. The outcome is `breached` when one condition is met, else `not_evaluated` when one has no usable value (too few samples, a one-way delay without synchronized clocks), else `passed`. It shows in:

- the metrics `gotwamp_sender_last_run_thresholds` and `gotwamp_sender_threshold_results_total`, with an example alert in [metrics.md](metrics.md#example-alerts)
- the log, when the outcome changes: `thresholds breached` and `thresholds not evaluated` at Warn, `thresholds passed` at Info. While a session stays breached or not evaluated, the record comes again once per hour, and `results` in it says how many runs or windows had that outcome since the record before
- `thresholds` in the summaries of `gotwamp watch`, `gotwamp stats` and the JSON Lines files

#### Peer Profiles

`profile: NAME` takes the settings that a known TWAMP implementation needs, and refuses those it does not take. `gotwamp profile list` shows the profiles and `gotwamp profile show NAME` the settings, the limits and what backs them ([SPEC §11.4](../SPEC.md#114-peer-profiles)).

```yaml
sender:
  sessions:
    - name: pop-osaka
      target: 192.0.2.20
      profile: srlinux          # sets mode: full and start_time: zero
      padding: 100              # the session's own values come first
      schedule: {type: periodic, frequency: 60s}
```

- Order: the keys of the session, then the profile, then `sender.defaults`, then the built-in defaults. `gotwamp config resolve` marks the values of a profile with a comment
- A value that the peer does not take is an error of `gotwamp config validate`, also when the session inherits it. With `srlinux`, `security: encrypted` or `receiver_port: 5000` in `sender.defaults` is refused for this session: set the key in the session
- A profile never lowers the security mode or drops `require_extensions`. A Light profile is refused while either is inherited, unless the session sets `mode: light` itself, or `security: unauthenticated` and `require_extensions: []`
- A profile in `sender.defaults` applies to every session and to `gotwamp ping`, which takes its mode too: with a profile for Light, `gotwamp ping TARGET` is a Light test, and flags that only Full has, such as `-p`, are refused. `--full` is refused as well; `--full --profile ""` measures in Full without the profile. Keys written next to it that the profile sets as well have no effect, and give a warning
- A profile sets nothing in `reflector`. `profile show` prints what a peer that sends to gotwampd needs there


### Monitoring Sessions (`sender.sessions[]`)

In addition to the test parameters, each session has the following keys. Test parameters you omit are inherited from `sender.defaults`.

| Key | Default | Validation | Description |
|------|------|------|------|
| `name` | (required) | `^[a-z0-9][a-z0-9_-]{0,62}$`, unique | Session name. The `session` label in metrics |
| `target` | (required) | Not empty | Host name or IP address of the reflector. An IPv6 link-local address needs its interface, as a zone (`fe80::1%eth0`) or with `interface` |
| `ipv` | `auto` | `auto` / `4` / `6` | Address family |
| `source` | (empty) | IP address, without a zone | Source address. An IPv6 link-local one needs `interface` |
| `control_group` | (empty) | `^(?:[a-z0-9][a-z0-9_-]{0,62})?$`. Full only. The sessions of a group agree on the settings of the connection ([below](#sharing-a-control-connection)) | Sessions with the same name here share one TWAMP-Control connection. Empty: every run has a connection of its own. Not a key of `sender.defaults` |
| `schedule.type` | `periodic` | `periodic` / `continuous` | Run periodically, or send continuously and aggregate per window |
| `schedule.frequency` | — | Positive for periodic. At least `count × interval + timeout + 1s`, with `interval_distribution: exponential` at least `(count + 6√count + 18) × interval + timeout + 1s`. At most 24h | Interval between runs |
| `schedule.jitter` | `0s` | 0–24h | Maximum random offset of the run start time |
| `schedule.window` | — | Positive for continuous. At least 10 times `interval`, at most 24h | Aggregation boundary. The packet count is `window / interval`. With `interval_distribution: exponential` a window ends after as many packets, which takes `window` on average |
| `labels` | `{}` | Up to 8. Names match `^[a-zA-Z_][a-zA-Z0-9_]*$`. `session` / `target` / `mode` / `direction` / `stat` / `kind` / `result` / `stage` / `reason` / `le` are reserved. A name that begins with `__`, which Prometheus reserves, gives a warning, also in `gotwamp session add`: the label is missing from its metrics. Values are UTF-8 of at most 256 octets without control characters | User labels attached to metrics |

#### Settings Without Effect

A session can set a key that it does not use. It runs all the same, and `gotwamp config validate`, the log of gotwampd, `gotwamp session add` / `update` and `gotwamp ping` give a warning:

| Setting | Has no effect |
|------|------|
| `key_id` | In TWAMP Full with `security: unauthenticated` |
| `control_port`, `control_timeout`, `max_pbkdf2_count`, `control_dscp`, `end_delay`, `zero_addresses`, `start_time`, `accept_alternate_port` | In TWAMP Light, which has no control connection |
| `count`, `schedule.frequency`, `schedule.jitter` | In a continuous session, which has one run that does not end |
| `schedule.window` | In a periodic session |
| `min_samples` | Without `thresholds` it decides no outcome. It still sets which metrics the results call usable |

- A key of `sender.defaults` or of a profile gives no warning in the sessions that do not use it, nor does a key with its built-in default
- Keys that only the other mode has, such as `security` or `ssid`, and `key_id` in a Light session without STAMP protection are errors. They give a warning instead where the session repeats the value that it would inherit
- The output of `gotwamp config resolve` has every key in every session, so it can give these warnings when it is used as a file

#### Sharing a Control Connection

Several Full sessions to one reflector, for example one for each DSCP, can run on one TWAMP-Control connection. Give them the same `control_group`:

```yaml
sender:
  sessions:
    - {name: tokyo-ef, target: 192.0.2.10, control_group: tokyo, dscp: ef, schedule: {type: continuous, window: 60s}}
    - {name: tokyo-be, target: 192.0.2.10, control_group: tokyo, dscp: 0, schedule: {type: continuous, window: 60s}}
```

- The reflector must offer Individual Session Control (RFC 5938), as gotwampd does by default. The sessions ask for it by themselves. With a reflector that does not, each run has a connection of its own, as without the key; `gotwamp session show NAME` and the log say so. To fail instead, set `require_extensions: [individual_session_control]`
- These settings belong to the connection, and a difference within a group is an error: `target` (two IP addresses), `control_port`, `source`, `interface`, `security`, `key_id`, `control_timeout`, `max_pbkdf2_count`, `control_dscp`, `extensions`, `require_extensions`, `dscp_ecn_monitoring`, `timestamp_format`, and whether `octets_to_reflect` or `padding_to_reflect` is used while `reflect_octets` is not in `extensions`. All others can differ
- A difference that shows only at run time (host names with different addresses), and one of a session added with `gotwamp session add`, gives that session a connection of its own, with a warning in the log
- Each session starts, stops and reports for itself. But if the connection is lost, the runs of all its sessions end as invalid at that moment. Sessions that must not fail together should not share
- A continuous session of a group that gets no reply for 10 minutes (counted in whole windows: as many as fit, at least one) ends its run with the error `test: no reply for 10m0s ...` and asks the reflector for a new session: the reflector may have ended the old one (its `refwait`) without telling. The windows of the outage report the loss, and the other sessions go on
- The reflector's `max_sessions_per_connection` (default 16) bounds a group. It also counts the sessions of ended runs for their `timeout`. A run beyond it gets a connection of its own
- The connection stays open between runs. It closes when none of its sessions is left, or 10 minutes after the last run

## `reflector`

| Key | Default | Validation | Description |
|------|------|------|------|
| `enabled` | `true` | — | Enable the reflector role (TWAMP-Control server, Full / Light reflector) |
| `ttl` | `255` | 1–255 | TTL / Hop Limit of reflected packets |
| `max_packet_size` | `9000` | 14–65507 | UDP payloads larger than this are dropped (`malformed`) |
| `dont_fragment` | `false` | — | Send the replies of Full and Light with the DF bit (IPv4) and never fragment them (IPv4 and IPv6). A reply above the MTU of the outgoing interface is not sent: it is counted as dropped (`reply_too_large`) and logged at most once a minute. For a test of the path MTU in both directions; any sender with large packets then loses replies. Changes require a restart |
| `read_buffer` | `0` | `0` or 4KiB–512MiB | Receive buffer (SO_RCVBUF) of each Light listener and each Full test socket. `0` is the built-in 1MiB. The kernel grants at most `net.core.rmem_max`; gotwampd logs it at startup when it grants less than requested (a warning when this key is set, information for the default). See [Drops at high packet rates](troubleshooting.md#drops-at-high-packet-rates) |
| `ipv6_source_prefix` | `64` | 32–128 | Length of the prefix that the limits per source count an IPv6 address by: `control.max_connections_per_source`, `control.max_sessions_per_source`, `light.max_flows_per_source` and `light.rate_limit_pps`. One host commonly has a whole /64 and would pass a limit per address. All hosts of a /64 then share a limit, so set the limits for the whole subnet, or `128` to count each address. All link-local addresses of a link are one source, except with `128`. IPv4 addresses always count one by one. The four limits are off by default, and without one of them this key has no effect. Changes require a restart |

### `reflector.control` (TWAMP Full: Server and Session-Reflector)

| Key | Default | Validation | Description | Compatibility knob |
|------|------|------|------|-----------|
| `listen` | `["0.0.0.0:862", "[::]:862"]` | Listen addresses, no duplicates | TCP listeners for TWAMP-Control | |
| `interface` | (empty) | Interface name, at most 15 octets | Network interface or VRF that every address of `listen`, and the test sockets of the Full sessions, are bound to with `SO_BINDTODEVICE`. Empty binds to none. It must exist when gotwampd starts. There is one for all of Full: a second VRF needs a second gotwampd | |
| `acl` | `[]` (allow all) | ACL | Allowed Control-Clients. Other connections get a Server Greeting with Modes=0 and are closed | |
| `max_connections` | `64` | 1–1,000,000 | Concurrent control connections. Excess connections are rejected with Modes=0 | |
| `max_connections_per_source` | `0` (no limit) | 0–1,000,000 | Concurrent control connections per client address (IPv6: per `reflector.ipv6_source_prefix`). Excess connections are rejected with Modes=0, as for `max_connections`. Set it so that one host cannot take every slot. Clients behind one NAT address share the limit | |
| `max_sessions_per_connection` | `16` | 1–1,000,000 | Sessions per connection. Excess gets Accept=4 | |
| `max_sessions` | `1024` | 1–1,000,000 | Sessions across the whole daemon. Excess gets Accept=5 | |
| `max_sessions_per_source` | `0` (no limit) | 0–1,000,000 | Sessions per client address (IPv6: per `reflector.ipv6_source_prefix`) over all its control connections. Excess gets Accept=5, as for `max_sessions`. Sessions that still reflect after Stop-Sessions or a lost connection count until they are released (their Timeout, at most `refwait`), so leave room above the number that one client runs at once. Clients behind one NAT address share the limit | |
| `rate_limit_pps` | `0` (unlimited) | 0–100,000,000 | Most test packets per second that each Full test session reflects: a token bucket per session, with a burst of 1 second. Excess packets are dropped (`rate_limit`), and the sender sees them as lost on the forward path. Set it above the rate of the fastest measurement, at least twice for low rates or `interval_distribution: exponential` ([Limiting the packet rate](troubleshooting.md#limiting-the-packet-rate)) | |
| `setup_timeout` | `30s` | 1s–1h | Time from accepting a control connection to its complete Set-Up-Response. A shorter `servwait` still applies | |
| `servwait` | `900s` | Positive | Time before closing a control connection that is idle outside of sessions (RFC 5357 SERVWAIT) | |
| `refwait` | `900s` | Positive | Time before releasing a session that receives no test packets (REFWAIT). Also caps how long reflection continues after Stop-Sessions / disconnect (the client-specified Timeout) | |
| `partial_message_timeout` | `60s` | Positive | Time to wait for the rest of a partially received control message | |
| `test_port_range` | `20000-29999` | Port range | Range from which an alternate port is picked when the requested port is unavailable | |
| `honor_requested_port` | `true` | — | Use the requested Receiver Port if it is free (even outside the range). Ports below 1024 are honored only for 862 and ports within `test_port_range` | CMP-17 |
| `verify_sender` | `address` | `address` / `address_port` / `none` | Source validation of test packets. `none` locks to the first source (for PAT environments) | CMP-09 |
| `sender_address` | `any` | `any` / `peer` | Sender Address a Request-TW-Session may name. `peer` takes only 0 or the address of the control connection's peer; others get Accept=3. It prevents [loops between reflectors](troubleshooting.md#loops-between-reflectors) and reflection to third parties, but breaks clients whose test packets come from another address than their control connection (NAT without `zero_addresses`, control and sender on different hosts) | |
| `max_padding` | `9000` | 1–65507 | Maximum accepted Padding Length. Excess gets Accept=3 | |
| `pbkdf2_count` | `2048` | Power of 2 in 1024–32768 | Count in the Server Greeting (PBKDF2 iteration count for authenticated modes) | |
| `keys_file` | (empty) | **Permissions 0600 or stricter**, must exist | File holding the Control-Client shared secret per KeyID (compatible with perfSONAR's `twampd.pfs`). Read at startup | |
| `extensions` | All five | `individual_session_control` / `reflect_octets` / `symmetrical_size` / `dscp_ecn_monitoring` / `ptpv2_timestamp`, no duplicates | TWAMP extensions to offer (RFC 5938, RFC 6038, RFC 7750, RFC 8186). The client chooses whether to use them, so offering all of them does no harm. `[]` offers none | |
| `modes` | (empty) | A list of `unauthenticated` / `authenticated` / `encrypted` / `mixed`, no duplicates. Anything other than unauthenticated requires `keys_file` | Security modes to offer. If empty: unauthenticated only without `keys_file`, all four with it (equivalent to twampd's default AEMO). To require authentication, write e.g. `[authenticated, encrypted]` | |
| `enforce_start_time` | `false` | — | Drop test packets that arrive before the Start Time of the request, by this host's clock (counted as `not_started`), like SR Linux's `enforce-test-session-start-time`. By default everything after Start-Sessions is reflected, so that a sender whose clock runs ahead does not lose its first packets | CMP-26 |

### `reflector.light` (TWAMP Light Reflector)

| Key | Default | Validation | Description | Compatibility knob |
|------|------|------|------|-----------|
| `listeners[].listen` | `0.0.0.0:862`, `[::]:862` | Listen addresses. The same one again only with another `listeners[].interface` | UDP listeners. Ports such as 64364–64373 can be added for Nokia SR OS compatibility. **On hosts with multiple addresses, list the specific addresses** ([troubleshooting.md](troubleshooting.md)) | CMP-22 |
| `listeners[].interface` | (empty) | Interface name, at most 15 octets. An address cannot be listed both with and without one | Network interface or VRF that this listener is bound to with `SO_BINDTODEVICE`. Empty binds to none. It must exist when gotwampd starts. To serve several VRFs, list the address once for each | |
| `acl` | `[]` (allow all) | ACL | Allowed sources. Other packets are dropped (`acl`) | |
| `sequence` | `per_flow` | `per_flow` / `copy_sender` | Count the Reflector Sequence Number per flow, or copy the Sender's value (stateless) | CMP-10 |
| `flow_timeout` | `900s` | Positive | Time before discarding the state of an idle flow. Setting the clock does not change it | |
| `max_flows` | `65536` | 1–100,000,000 | Maximum number of stateful flows. New flows beyond this are stateless (copy the Sender's value) | |
| `max_flows_per_source` | `0` (no limit) | 0–100,000,000 | Maximum number of stateful flows per source address (IPv6: per `reflector.ipv6_source_prefix`), so that one host cannot fill `max_flows` with ports or SSIDs. New flows beyond this are stateless, as beyond `max_flows`. A sender that takes a new port for every run leaves a flow behind for `flow_timeout` each time: leave room for those | |
| `rate_limit_pps` | `0` (unlimited) | 0–100,000,000 | Token bucket per source address (IPv6: per `reflector.ipv6_source_prefix`; burst of 1 second). Excess packets are dropped (`rate_limit`) | |
| `dscp_policy` | `copy` | `copy` / `fixed` | DSCP of reflected packets. `copy` uses the received value (ECN set to Not-ECT), `fixed` uses `dscp_fixed` | CMP-08 |
| `dscp_fixed` | `0` | DSCP | DSCP when `dscp_policy: fixed` | |
| `dscp_ecn_monitoring` | `false` | — | Reply in the RFC 7750 format (44-octet header) and write the received DSCP / ECN at offset 41. For Light this is determined by configuration (RFC 7750 §2.2.3), so configure the Sender side the same way | |
| `stamp` | `false` | Cannot be combined with `dscp_ecn_monitoring` | Reply in the STAMP (RFC 8762) format: copy the SSID (RFC 8972), set offsets 41–43 to MBZ, and answer requests shorter than 44 octets with 44 octets. The TLVs Extra Padding, Location, Timestamp Information, Class of Service, Direct Measurement and Follow-Up Telemetry are answered ([SPEC §6.7](../SPEC.md#67-stamp-rfc-8762--rfc-8972) says with what), those not understood are returned with the U flag set and malformed ones with the M flag. Sessions with different SSIDs count as different flows, also from one address and port. With `dscp_policy: copy`, a Class of Service TLV decides the DSCP of its reply; with `fixed` it is refused and `dscp_fixed` stays. Data is treated as TLVs only when the byte right after the base is `100xxxxx`, so TWAMP Light senders are still answered as before | |
| `stamp_location` | `true` | — | Answer the STAMP Location TLV with the addresses and ports the packet arrived with. `false` answers with zeros (RFC 8972 §4.2.2), for a reflector that should not tell its address behind a NAT | |
| `stamp_keys_file` | (empty) | Path. Needs `stamp` | File with the keys of STAMP sessions ([STAMP keys](#stamp-keys)). **Permissions 0600 or stricter**; read only once at startup. With it, gotwampd verifies the HMAC TLV of a request and adds one to the reply (RFC 8972 §4.8) | |
| `stamp_authenticated` | `false` | Requires `stamp` and `stamp_keys_file` | Authenticated mode of STAMP (RFC 8762 §4.3.2) on every Light listener. Packets that the keys do not verify are dropped and counted as `auth`. Packets under 112 octets, such as those of TWAMP Light and unauthenticated STAMP senders with little padding, are too short for the mode and count as `malformed` | |
| `timestamp_format` | `match_sender` | `match_sender` / `ntp` / `ptpv2` | Timestamp format of the replies, STAMP ones too (RFC 8186). `match_sender` answers each packet in the format its Z bit names, so NTP and PTPv2 senders can share a listener. `ntp` / `ptpv2` fix it, for senders that expect one format whatever they send. For PTPv2 replies see `daemon.clock.tai_offset` | CMP-24 |

## `export.jsonl`

| Key | Default | Validation | Description |
|------|------|------|------|
| `enabled` | `false` | — | Export results to JSON Lines |
| `path` | `/var/lib/gotwamp/results.jsonl` | Required when `enabled` | Output file. A FIFO, a device, `/dev/stdout` and `/dev/stderr` work too, and are never rotated. While no process reads the FIFO, the records are dropped and counted. `/dev/stdout` and `/dev/stderr` are what gotwampd was started with: a file, a pipe or the systemd journal. The log goes to the standard error, so `/dev/stdout` keeps the records apart from it |
| `records` | `[run_summary, window_summary, run_error]` | `run_summary` / `window_summary` / `run_error` / `packet` | Record types to export. Adding `packet` also exports per-packet records. `[]` means the default, with a warning: remove the key for the default, or set `enabled: false` to write nothing |
| `rotate.max_size` | `100MiB` | Size. `0`: the default, 100MiB | Size at which the file is rotated |
| `rotate.max_files` | `10` | 0–1,000,000 | Number of rotated files to keep. `0` keeps none: a rotation removes the full file, with its records, and begins a new one. Files that an earlier, higher value left behind are not removed |
| `rotate.daily` | `false` | — | Also rotate on the first record after the date changes (combined with the size limit) |

## `export.otlp`

Sends the results of the monitoring sessions as metrics to an OpenTelemetry Collector, or to any backend that takes OTLP
([ADR 0018](../adr/0018-otlp-export.md)). [metrics.md](metrics.md#otlp) lists the metrics. Changes take effect on restart.

| Key | Default | Validation | Description |
|------|------|------|------|
| `enabled` | `false` | — | Export results over OTLP |
| `protocol` | `grpc` | `grpc` / `http` | OTLP/gRPC, or OTLP/HTTP with protobuf bodies |
| `endpoint` | (empty) | `host:port`. Required when `enabled` | The receiver, such as `otel.example.net:4317` or `[fe80::1%eth0]:4317`. By convention port 4317 for gRPC and 4318 for HTTP |
| `url_path` | `/v1/metrics` | Starts with `/` | Path of the metrics service; `http` only |
| `compression` | `gzip` | `gzip` / `none` | Compression of the requests |
| `tls.insecure` | `false` | Excludes the other `tls` keys | Plaintext, for a receiver on the same host or a trusted network |
| `tls.ca` | (empty) | Absolute path | CA certificates (PEM) to verify the receiver with. Empty means the system's |
| `tls.cert` / `tls.key` | (empty) | Absolute paths, both or neither. **Key permissions 0600 or stricter** | Client certificate for mTLS |
| `tls.server_name` | (empty) | — | Name the receiver's certificate must have, when it is not the host of `endpoint` |
| `headers` | `{}` | Printable ASCII | Headers sent with every request. A name that looks like a secret gives a warning: use `headers_file` |
| `headers_file` | (empty) | Absolute path. **Permissions 0600 or stricter** ([Secret Files](#secret-files)) | Headers with secrets, one `name: value` per line (`#` starts a comment line). They win over `headers` and appear in no log |
| `resource_attributes` | `{}` | Values of at most 256 octets. No control characters | Added to, or replacing, `service.name`, `service.version`, `host.name` and `service.instance.id` (the host name) |
| `temporality` | `cumulative` | `cumulative` / `delta` | Whether the counters are totals since the start or the counts of each run or window. Prometheus-like backends want `cumulative` |
| `timeout` | `10s` | At most 5m | Time for one attempt to send |
| `queue_size` | `2048` | 1–1,000,000 | Results (runs, windows, failures) that may wait. When full, new results are dropped and counted |
| `batch_size` | `64` | 1–1000 | Results per request at most |
| `flush_interval` | `5s` | At most 5m | How long a result waits for a batch to fill |

A receiver that is slow or away never holds up a measurement. gotwampd retries for up to 5 minutes per batch while later
results queue, and logs `OTLP export failing` once and `OTLP export recovered` once. Size `queue_size` for the outage to
bridge: with 50 sessions of 10 s windows, 2048 results last almost 7 minutes. The queue is in memory and is lost when
gotwampd stops. The `otlp` line of `gotwamp status` shows the counters, the queue and the last error.

A Collector on the same host, and a hosted backend that wants a token:

```yaml
export:
  otlp:
    enabled: true
    endpoint: 127.0.0.1:4317
    tls: {insecure: true}
```

```yaml
export:
  otlp:
    enabled: true
    protocol: http
    endpoint: otlp.example.net:443
    headers_file: /etc/gotwamp/otlp-headers      # authorization: Bearer ...
    resource_attributes: {deployment.environment.name: production}
```

## `store`

The result store (run / window summaries and run_error). The default is in memory, which is lost on restart. With `sqlite`, summaries are kept in a SQLite file and remain readable with `gotwamp stats` after a restart (per-packet records are kept in memory only).

| Key | Default | Validation | Description |
|------|------|------|------|
| `backend` | `memory` | `memory` / `sqlite` | Result store type |
| `sqlite.path` | `/var/lib/gotwamp/results.db` | Absolute path. Its directory must exist when gotwampd starts; `gotwamp config validate` does not check it, since it can run on another host | DB file (under the systemd `StateDirectory`). `-wal` / `-shm` are created in the same place. The path is the name of the file as written, `#`, `?`, `%` and a doubled `/` included |
| `sqlite.retention` | `720h` | 0 or greater. 0 means forever | How long results are kept. Old entries are deleted at startup and every hour |
| `sqlite.max_size` | `0` | Size. 0 disables the warning | A warning is logged when the DB plus WAL exceeds this (a hint to shorten `retention`) |
| `sqlite.on_corrupt` | `reset` | `reset` / `fail` | Handling of a corrupt DB. `reset` moves it aside to `<path>.corrupt-<UTC time>` and starts with an empty DB (Warn). `fail` does not start (exit code 2). A DB with a schema from a newer version does not start in either case. Nor does one that is locked by another process, that may not be opened or written, or whose disk is full: that says nothing about its content, and the file is left where it is |

- Right after a restart, the `daemon.limits.result_history` entries that each session got last are loaded from the DB into memory. For 100 sessions with a full history of 1440 that took about 10 seconds on a busy machine with 4 vCPUs.
- `gotwamp stats NAME --since 24h` (`since` in the API's `GetSessionStats`) goes back as far as `retention` in the DB with sqlite. With memory, it covers only the `result_history` entries of history. `--since` alone returns everything in the range; `--last N` narrows it to the N summaries that ended last; run errors do not count. With `--since`, results are in order of their end time, with either backend. Without `--since`, the in-memory history is used (the most recent 10 entries by default).
- `GetSessionStats` answers with at most 4 MiB in one message, about 7,000 summaries, and refuses more with `ResourceExhausted`. For more, a client asks in pages: `page_size` (at most 1,000 summaries), then `page_token` with the `next_page_token` of each answer until there is none (SPEC §9.5). `gotwamp stats` does so; one older than gotwampd does not, and needs a shorter `--since` or a `--last`.
- Writes are asynchronous; entries that overflow are counted in `gotwamp_store_results_dropped_total`. On shutdown, the queue is flushed before closing.
- The `store` line of `gotwamp status` shows the backend, the path, and the number of entries written.
- **Capacity estimate**: about **0.6KB** per summary / run_error entry (including the row, the compressed payload, and indexes; in a soak test of 100 sessions × 10pps, 3,000 entries took 1.7MiB).
  - Capacity ≈ number of sessions × (86,400 ÷ `frequency` or `window` in seconds) × days of retention × 0.6KB
  - Example: 100 sessions every 60 seconds with the default `retention: 720h` (30 days) is about 4.3M entries ≈ **2.6GB**. With continuous `window: 10s`, it is 6 times that (about 15GB). 1 session every 10 seconds for 7 days is about 36MB
  - If you carry over a DB from schema version 1 (before compression), existing rows stay as JSON (about 4KB per entry) and are deleted once they pass the retention period. Space freed by deletion is reused within the file, but the file itself does not shrink (to shrink it, run `sqlite3 results.db VACUUM` while the daemon is stopped)
  - Shorten `retention` to fit your disk, and set `max_size` to get a warning
- Result rows (`results.data`) are compressed, so their contents cannot be read directly with `sqlite3` (the format is in the `payload_formats` table). Use `gotwamp stats` or the API to read them

## Configuration Files Shipped with the Distribution

| File | Purpose |
|----------|------|
| `deploy/config/gotwampd.yaml` | Installed by deb/rpm as `/etc/gotwamp/gotwampd.yaml` (not overwritten on upgrade). Metrics on loopback only |
| `deploy/docker/gotwampd.yaml` | Default for the container image. Exposes metrics on `0.0.0.0:9862` |
| `test/interop/perfsonar/gotwampd.yaml.in` | For the interoperability scripts |
