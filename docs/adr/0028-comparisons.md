# 0028. Comparisons over DSCP values and packet sizes

- Status: Accepted
- Date: 2026-12-27
- Related: PLAN P3 item 1, SPEC §4.4, §7.7, §7.7.1, §9.5, §9.8, §10.3, §10.4, §10.8, ADR 0019, ADR 0022, ADR 0023, ADR 0026

## Context

An operator wants to know whether a path treats traffic classes differently (EF against best effort), or drops large packets (MTU, policers).
Two `gotwamp ping` one after the other do not answer that: the path changes between them, and nothing compares the two results. Two at the
same time do not start together, send twice the traffic, and need a script for the difference and the exit status.

## Decision

The maintainer decided the frame:

1. **A comparison is an ad hoc measurement**, through gotwampd and with `--direct` alike. Monitoring sessions do not get it: a session per
   class exists already, and Prometheus compares their metrics (docs/ops/metrics.md has the queries).
2. **One dimension per comparison**, DSCP or padding. The rows are its values, and all else is the same.
3. **The rows share the schedule and the traffic of one test**: they run at the same time, interleaved, and together send what one test with
   that count and interval sends. Bounds hold for the comparison as a whole, which is refused as a whole before anything is sent. A delegated
   client gets no more out of it than out of a single test.
4. **Rows have sockets of their own, and in Full control connections of their own.** Sharing one is a matter of the monitoring sessions.
   (Superseded by [ADR 0031](0031-comparison-on-one-control-connection.md): the rows share one control connection where the server allows it.)
5. **Each row has the quality of ADR 0023.** One that lacks samples says so and is not compared as if it had them.
6. **Conditions apply to each row, and can compare a row with the first one**, the baseline. A difference with a row that lacks samples is not
   evaluated, never passed. The exit statuses are those of ADR 0023.
7. **The JSON output is additive** (ADR 0022).

What follows from it:

**A field of `TestSpec`, not an RPC.** `compare` has the dimension and the values. `ResolveTest`, `--dry-run`, `StopTest`, the access level of
`RunTest`, the bounds of delegated clients and the arguments of the MCP tools hold for it without a second path beside the first, which could be
bounded less. The price is that an older gotwampd ignores the field and measures one value. `gotwamp` therefore asks `ResolveTest` first and
refuses when the resolved test lacks `compare`, as it does for thresholds. A monitoring session with `compare` is refused.

**Round-robin on a fixed schedule.** Packet k leaves at `t0 + k × interval` and belongs to row `k mod N`. This is exactly the traffic of one
test, and no row ever sends in the shadow of another. On an exponential schedule each row is a Poisson process with N times the mean interval;
their superposition is one with the mean of the whole, which a random schedule is chosen for.

**A common start.** Every row is set up first, and waits. When the last one is ready, all get the same `t0`, 10 ms later. A row that cannot be
set up ends the test before any packet: a comparison without one of its rows is not what was asked for. A row that fails later is reported as
failed, and the others go on, since their results are good.

**The bounds see one test**: the count and the interval of the whole, the largest padding of any row, the longest time a row can take, one place
and one charge to the budget. One lookup of the target serves all rows, so that they measure one address.

**`METRIC>baseline+LIMIT`** adds a word where a number stands today, so no existing condition changes its meaning, and a condition without a
baseline (a test that is no comparison) is refused rather than ignored. The value is the row less the baseline. The baseline is not compared with
itself: a condition that always passes would only look like evidence.

**The outcome of the whole** is that of the worst row: breached, else not evaluated, else passed. Beside the verdicts of the rows, the event
`comparison` has it once, and the exit status follows it.

## Options considered

| Option | Rejected because |
|--------|------------------|
| An RPC `RunComparison` | A second way to send packets, to classify, bound, audit and stop. `ResolveTest` and the MCP tools would need a counterpart as well |
| The client starts N tests | Nothing ties their starts together, gotwampd counts N tests against its limits, and `--direct`, `gotwamp mcp` and other clients would each need the logic |
| Each row sends the count and the interval given | N times the traffic of what was asked for, and of what a bound allows |
| One after the other, or in blocks | The path at one time compared with the path at another |
| One socket that alternates the DSCP | One stream with N classes: one sequence, one loss count, one Sender Port. A change to the sender for results that would have to be taken apart again |
| Several dimensions at once (each DSCP with each size) | A table of up to 64 rows that no one reads at a glance, and too few packets for each |
| Every condition also against the baseline by a flag | It cannot say that EF may be 5 ms slower and must lose less than 1% |
| A ratio to the baseline (`rtt.p95>baseline*2`) | A difference says what the operator tolerates, also near zero, where every ratio is large. It can be added |
| `compare` in monitoring sessions | Sessions per class have each their metrics, thresholds and alerts already |

## Consequences

- One command answers the question, with a status for scripts.
- A row has the N-th part of the packets. For percentiles the count has to grow with the number of values; `--min-samples` catches the case.
- In Full, a comparison opens up to 8 control connections, which the server may limit. That is more than a single test of a delegated client,
  which the bounds do not count: they are about test packets. (Since ADR 0031 only where the server does not take the rows on one connection.)
- A fixed Sender Port cannot be used, so peers that define a session by it cannot be compared against. A fixed Receiver Port in Full is asked for
  by every row: the server may take it once and offer others or refuse.
- Test packets may be fragmented, so a comparison of sizes shows an MTU problem only where fragments are lost.
- `TestEvent` gains `row`. A reader of the events of a comparison that does not know it would mix the rows; no existing command produces them.
