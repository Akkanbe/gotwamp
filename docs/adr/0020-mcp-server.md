# 0020. `gotwamp mcp` serves read-only tools to AI agents

- Status: Accepted
- Date: 2026-12-26
- Related: PLAN P3 item 2, PLAN §11 #31, SPEC §4.3, §9.5, §10.8, ADR 0001, ADR 0010, ADR 0026 (the active tools)

## Context

AI agents reach other programs through the Model Context Protocol (MCP): JSON-RPC messages between an agent (the client) and a server that
offers tools. An agent can already run `gotwamp ... --json`, but only where it has a shell, and a shell gives it `ping` and
`session remove` as well. PLAN P3 asks for a server with a read-only part first: a client lists sessions across pages, reads statistics, and
cannot send packets.

There are four questions: whose implementation of the protocol, which revisions of it, what the server offers, and what to do with results
that arrive over time.

## Decision

**A command of the CLI.** `gotwamp mcp` speaks MCP over stdio and is a client of gotwampd's gRPC API, over the socket or over TCP with mTLS.
gotwampd does not change and gets no new listener.

**The protocol is written by hand**, in `internal/mcp`, with the standard library. A server with tools needs five methods and one
notification. The package knows neither gRPC nor the tools, which are in `internal/cli`.

**Revisions 2026-07-28, 2025-11-25 and 2025-06-18.** The first has no handshake: each request carries its revision. Clients of the other two
open with `initialize`; the Python SDK 1.30 is one. The two kinds share the tools and differ in a few fields of the results. Older revisions
are left out: they have no structured results, and 2025-03-26 requires a server to accept batches.

**Tools only.** No resources, no prompts, no `subscriptions/listen`: the list of tools changes with the binary only.

**The tools are the read-only RPCs**, one each, under the same names. The arguments are the request and the results the response, in the JSON
that [output.md](../ops/output.md) describes. The input schemas are derived from the proto messages, and a test fails when a field has no
description. There are no output schemas, which MCP leaves to the server: they would be a second definition of the output.

**Read-only by construction.** The tools get `mcpAPI`, an interface that has the read-only RPCs and no other. This also holds over the
socket, where the connection has full access. `test/mcp` calls every tool over a connection whose certificate is in `read_only_names`, asks
gotwampd which RPCs it refuses to that client, and fails if a tool uses one of them. It fails as well for a tool that it does not know.

**Active tools wait for PLAN §11 #31.** A tool that starts a measurement makes a host send packets to an address that a model chose, perhaps
because of a text it read. Who may allow that, to which targets and how much is a decision of its own. There is no flag or hook for it here. (Decided in ADR 0026.)

**Results over time: one bounded tool.** A tool call has one result, so `WatchResults` cannot be passed on as a stream. `watch_results`
returns after a number of events or a time, both limited, and tells how many events gotwampd dropped. It asks for `GetStatus` first, so that a
gotwampd that hangs does not look like one without results.

## Options considered

| Option | Pros | Cons |
|--------|------|------|
| Own protocol layer (chosen) | No dependency. The input limits, the errors and the fuzz tests are ours | New revisions are ours to follow |
| The official Go SDK | Follows the revisions; also has HTTP and OAuth | A dependency, with its own, in the binary that operators install, of which one transport and one feature would be used |
| Only revision 2026-07-28 | One kind of request | Excludes the clients that open with a handshake |
| Only the handshake revisions | One kind of request | Newer clients need the fallback, which they may drop |
| Streaming left out, `get_session_stats` polled | One tool less; no watcher is held | An agent that waits for the next result polls blindly, and does not see runs that fail in between |
| `watch_results` with progress notifications | Events show as they come | Clients show them to people, if at all; the model gets the result |
| An MCP listener in gotwampd over HTTP | No local command | A second remote API to authenticate, beside mTLS (ADR 0010) |
| Read-only by the certificate alone | Nothing to build | Does not hold over the socket, the default |

## Consequences

- An agent on another host needs the `gotwamp` binary and a certificate, and no shell.
- A new read-only RPC does not become a tool by itself. A new field of `TestSpec` becomes an argument and needs a description.
- An agent sees what a read-only client sees: targets, addresses, key IDs and results. They go to the provider of its model.
- Results contain text that others wrote, such as the error messages of peers. The server tells the model to treat it as data. That is
  advice, not protection.
- Each `watch_results` in progress takes one of `daemon.limits.max_watchers`. One server holds at most 8.
- To revisit when: §11 #31 is decided, a client needs HTTP, or a revision changes the framing or the tools.
