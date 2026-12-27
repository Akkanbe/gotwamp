# 0010. Also expose the gRPC API over TCP + mTLS (remote management)

- Status: Accepted
- Date: 2026-10-04
- Related: ADR 0001 (gRPC over UDS), SPEC §9.5 / §9.10 / §13, PLAN §6 M7-5

## Context

ADR 0001 decided to expose the gotwampd gRPC API only on a Unix domain socket and to authorize via file permissions.
As the number of measurement points grows, users want to check status and manage monitoring sessions without logging in to each host.
On the other hand, the API can start measurements and create or delete sessions, so exposing it on the network must satisfy three points.

- The peer can be authenticated.
- The channel can be protected.
- A misconfiguration does not expose it unprotected.

## Decision

- **Exposure**: Expose the same gRPC server over TCP only when `daemon.api.tcp.listen` is set. The UDS always remains. The default is UDS only.
- **mTLS is mandatory**: Over TCP, accept nothing but TLS 1.3 with mutual authentication.
  - A config missing any of `ca` / `cert` / `key` fails config validation.
  - If a certificate or key cannot be read, startup fails (exit code 2).
  - Plaintext TCP cannot be configured at all.
- **Authorization**: Decided in two stages.
  1. The client certificate is signed by the CA in `ca`.
  2. If `allowed_names` is set, the Common Name or one of the SANs (DNS, IP, URI, email address) is in the list. DNS names are case-insensitive.

  If `allowed_names` is empty, a CA signature alone is enough, and config validation emits a warning. A peer authorized by `allowed_names` has the same privileges as a member of the UDS group. A read-only level was added later (see "Amendment: read-only names and certificate reload"), and a level between the two in ADR 0026.
- **Handshake**: Runs in a goroutine separate from Accept, with a 10-second deadline. Slow or malicious peers cannot block acceptance of other connections.
  - Refused connections are logged at Warn (`API client refused`) with the peer address and reason.
  - Accepted connections are logged at Info with the peer name.
- **Private key permissions**: `config.Load` checks that `daemon.api.tcp.key` is readable only by its owner (0600 or stricter); otherwise the daemon does not start. The same rule applies to the key files for M7-1 (`sender.keys_file`, `reflector.control.keys_file`).
- **CLI**: `--server host:port` and `--tls-ca` / `--tls-cert` / `--tls-key` (environment variables `GOTWAMP_SERVER` / `GOTWAMP_TLS_*`) switch the target.
  - `--server` requires all three files.
  - TLS flags without `--server` are an argument error.
  - The server certificate is verified against the host name in `--server`, which `--tls-server-name` can override.
- **Certificate renewal**: The keys of `daemon.api` are not subject to reload (ADR 0008). At first the certificate files were not either; since the amendment below a reload re-reads them.
- **OTLP export**: Deferred at the time; decided in ADR 0018. It can be added later as an exporter implementing `store.ResultSink` and does not affect this decision.

## Options considered

| Option | Pros | Cons |
|--------|------|------|
| Expose the same gRPC server on both UDS and TCP with mTLS (chosen) | One implementation and one service definition. UDS operation is unchanged. Only the listener is swapped, as ADR 0001's extension point intended | Cannot have fine-grained permissions, such as making only TCP read-only |
| Run a separate gRPC server for TCP (`grpc.Creds`) | Certificates are available through gRPC peer info | Service registration and shutdown are duplicated. Refusal logs go to grpclog instead of slog |
| TLS only (no client certificate) + token auth | Simple key distribution | Token storage and revocation need a separate design. Tends to become weak when misconfigured |
| Forward the UDS over SSH port forwarding (no change to gotwampd) | No implementation needed | High operational cost. Unsuitable for always-on connections from monitoring systems |

## Consequences

- From outside the measurement point, status, session, watch, and so on work with the CLI as is.
- Plaintext TCP exposure cannot be configured. Configs with loose key permissions do not start.
- Per-RPC permissions, automatic certificate reload, and OTLP export will be revisited later. (OTLP export: ADR 0018. The other two: the amendment below.)

## Amendment: read-only names and certificate reload (2026-12-26)

### Read-only names

- `daemon.api.tcp.read_only_names` lists client identities, matched exactly as in `allowed_names` (Common Name, or a DNS, IP, URI or email SAN), that may call only the RPCs that change nothing and send no test packet. Any other RPC gets `PermissionDenied` and a Warn line `API call refused`.
- Existing configurations keep their meaning. Who gets in:

  | `allowed_names` | `read_only_names` | Access of a certificate the CA signed |
  |---|---|---|
  | empty | empty | Full, for every certificate (with a warning, as before) |
  | set | empty | Full if listed, otherwise refused |
  | set | set | Full or read-only by list, otherwise refused |
  | empty | set | Read-only if listed, otherwise refused. No one has full access over TCP |

- The same name in both lists (compared without case) is a configuration error. A certificate that matches both by different names gets the lower level, read-only.
- Each RPC is classified in one table (`internal/daemon/access.go`):

  | Read-only clients may call | Full access only |
  |---|---|
  | `GetStatus`, `GetCapabilities`, `ResolveTest`, `ListSessions`, `GetSession`, `GetSessionStats`, `WatchResults`, `GetReflectorStatus`, `ListReflectorSessions`, `ServerReflectionInfo` (gRPC reflection, v1 and v1alpha) | `ReloadConfig`, `RunTest`, `StopTest`, `CreateSession`, `UpdateSession`, `DeleteSession`, `StartSession`, `StopSession` |

- Reflection (added with PLAN P3) is always on, over the UDS and over TCP. It reveals the shape of the API, which the proto files of the public repository give to anyone, and nothing of the running daemon. A key to turn it off would protect nothing and would leave tools with an API they cannot explore. Over TCP it is behind the same handshake and the same table as every RPC.

  `RunTest` returns a stream of results only, but it makes gotwampd send test packets to a target of the caller's choice, so `gotwamp ping --server` needs full access.
- It fails closed. An RPC missing from the table needs full access, and a test fails until every RPC of the proto files is in it. A connection whose level is not known may call nothing.
- The level belongs to the connection and is decided at its handshake. The listener passes it to gRPC as the connection's auth info, and one unary and one stream interceptor check it. Connections over the UDS have full access: the file mode is their authorization, as before.
- Read-only is not harmless. Such a client sees targets, addresses, key IDs and results, and its `WatchResults` streams count against `daemon.limits.max_watchers`, which all clients share.

Options considered: roles with lists of RPCs per name (more to configure and to get wrong, with no need for it so far); a separate read-only listener (a second port, with its own certificates); a custom option on each RPC in the proto files (puts the policy of one deployment form into the API definition).

### Certificate reload

- A configuration reload (SIGHUP, `gotwamp config reload`) re-reads the files of `ca`, `cert` and `key`. If their contents changed, new handshakes use them. Open connections go on with the access they have.
- The reload stays all or nothing (ADR 0008). If a file cannot be read or parsed, if the key does not match the certificate, or if a new server certificate is outside its validity, the whole reload fails, nothing changes, and the error is logged and returned. The listener keeps the material it has. This also covers a reload that falls between the replacement of the certificate and that of the key.
- A server certificate that expires while in use, with no new one in the files, does not fail a reload.
- The keys of `daemon.api` still take a restart: the listen address, the paths and the two name lists. When the file names other paths, the reload warns of the restart and leaves the certificates alone. Applying a part of `daemon.api` would blur ADR 0008's rule that a changed key is either applied or reported, and would not disconnect a client removed from a list anyway.
- TLS session resumption is off, so that every connection is checked against the CA in effect.
- No file watcher: renewal tools can run `systemctl reload gotwampd` in their deploy hook, and the moment of the change stays the operator's.
