# 0031. A comparison in Full on one control connection

- Status: Accepted
- Date: 2026-12-27
- Related: PLAN P3 item 1, SPEC §4.4, §5.6, §5.6.2, §7.7.1, §9.5, §10.3, ADR 0022, ADR 0027, ADR 0028, RFC 5357 §3.7, §3.8, RFC 5938

## Context

A comparison (ADR 0028) in Full opened a control connection for each row, up to 8 at a time. Reflectors limit the connections of a client,
some to one, and there a comparison failed although each of its rows would have worked. With a key, each connection also costs both ends a
PBKDF2 derivation.

The rows of a comparison start together, and they end together but for a row that fails. That is the case for which RFC 5357 has several
sessions on one connection: one Start-Sessions starts all of them, one Stop-Sessions stops them.

## Decision

**The rows share one connection, with the commands of RFC 5357 alone**: a Request-TW-Session for each row, one Start-Sessions, one Stop-Sessions
with the number of rows. RFC 5938, on which the monitoring sessions depend (ADR 0027), solves what a comparison does not have: sessions that come
and go by themselves. Asking for it would leave out the servers that lack it, for no gain. When the user asks for it, its commands are used, since
RFC 5938 §3.1 forbids the others then, still once for all rows.

**A meeting point, not another client.** `client.Joint` lets the rows, which run on goroutines of their own, use one `client.Client`: requests take
turns, the last row to come to the start sends it, and the last one to leave sends the stop. `client.Client` could already carry several sessions.
A row runs through `sender.RunFull` as before, which does not know whether the connection behind it is its own, shared or joint. `client.Shared` of
ADR 0027 does not fit: it needs RFC 5938, and it exists to keep the sessions independent.

**A row that ends early keeps its session until the end.** RFC 5357 cannot stop one session. The row stops sending and closes its socket; the
Reflector keeps the session until the Stop-Sessions, or until its REFWAIT. Ending all rows instead would throw away good results (ADR 0028).

**Stop-Sessions has Accept 0 unless every row failed.** RFC 5357 §3.8 makes any other value a statement about all sessions of the connection. That one
row failed is a matter of this host, which its results tell.

**Separate connections when the Server took one session and not the next.** A refused session is the only way in which a Server tells of a limit
of sessions per connection. perfSONAR's twampd answers Accept 1 to a client over its limits, gotwampd 4, others 5, so the value says little.
Only Accept 3 is left out: it is about the request. A Server that closes the connection instead counts too. The rows are then set up once more as
before this decision, so a comparison works wherever it did. When the *first* session is refused, the number of sessions is not the reason, and
nothing is tried again.

For the second set-up the rows connect only after the Server has closed the first connection, for which the client waits a second at most (added
2026-12-28). Limits per client that equal the number of rows refused them now and then, because the Server still counted that connection and its
accepted session.

**The result says how it was measured** (`control_connections`, `control_separate`), and `gotwamp ping` prints a line in the second case only. Both
fields are additions in the sense of ADR 0022.

**The control connection has `control_dscp`**, never the DSCP of a row. RFC 5357 §3.1 lets the client choose one for the whole connection, and
the DSCP of the tests is in the Type-P Descriptor of each request (§3.5).

## Options considered

| Option | Rejected because |
|--------|------------------|
| Individual Session Control, with `client.Shared` | Only servers with RFC 5938 would gain. The rows do not need independent ends |
| One connection only, no second attempt | A server that takes one session per connection could no longer be compared against, which worked until now |
| Separate connections first, one if they are refused | A refused connection has Modes 0 or is closed, which has many reasons, and the attempt loads a server that has just said that it is full |
| Stop all rows when one fails | The results of the others are good, and RFC 5357 allows to keep the session |
| Send the requests without waiting for the answers | It saves N − 1 round trips once per test, and RFC 5357 describes one answer to each request in turn. A server that reads one message at a time from a buffer may be all right with it, but nothing says so |
| A flag that forces separate connections | No server is known that needs it. It can be added |

## Consequences

- A comparison in Full needs one connection at the server, and one key derivation, as any other test.
- The rows share fate: the loss of the connection invalidates all of them, where it was one. A comparison without one of its rows is worth little
  anyway.
- Setting up takes a round trip per row, one after the other, where the rows used to do it at the same time: with N rows and a round trip of R it is
  about (N + 3) × R instead of 4 × R (the TCP handshake, the Greeting and Server-Start, the requests, the start). For 8 rows over 200 ms that is 2.2 s
  instead of 0.8 s, once per test.
- The control setup of a row runs from its request to the common Start-Ack, so it is about the same for all rows. Ad hoc tests do not report it.
- `started` events come together once all rows have a session, not one by one, and there are none when the comparison cannot be set up.
- An error of the connection itself, such as `connect_failed`, no longer has a `row`.
- A server that accepts several sessions on a connection but reflects only one would show the others as lost. The same happens to a client that
  shares one for monitoring sessions. No such server is known.
