# 0018. Export run and window summaries as OTLP metrics, with the protocol's own Go package

- Status: Accepted
- Date: 2026-12-26
- Related: ADR 0008 (reload scope), ADR 0009 (ad hoc measurements not exported), ADR 0010 (which deferred OTLP), SPEC §9.11, PLAN.md N4

## Context

gotwampd exports results by being scraped (Prometheus) and to a file (JSON Lines). Neither suits a host that nothing can scrape, or a site whose telemetry goes through an OpenTelemetry Collector. OTLP pushes to a Collector, and many backends take it directly.

Four things have to be decided: which OTLP signal a summary becomes, what the metrics are called, which Go packages send them, and what happens when the receiver is slow or away. The constraints:

- `CGO_ENABLED=0` static binaries, and a dependency set that `govulncheck` covers in CI. Every linked module is one more that can need an urgent update.
- A receiver must never hold up a measurement (SPEC §4.4), as for the other sinks.
- Dashboards and alerts exist for the `/metrics` names (docs/ops/metrics.md).
- OTLP metrics carry the time of the measurement; a scrape carries the time of the scrape. A run or window is an interval with a start and an end, which is what an OTLP data point describes.

## Decision

**Signal.** A run or window summary becomes OTLP **metrics**. No log records are sent. Run IDs, window numbers and error texts are not attributes, because each value would make a new time series; they stay in JSON Lines, which the Collector's `filelog` receiver can read.

**Mapping.**

- Counts are monotonic sums (`gotwamp.sender.packets.sent`, `gotwamp.sender.runs`, ...); the statistics of the latest run or window are gauges (`gotwamp.sender.last_run.rtt` with the attribute `stat`, ...). Failed and skipped runs are exported as counts.
- The names and attributes are such that the standard OpenTelemetry-to-Prometheus translation gives exactly the names and labels of `/metrics`. A test compares the two. The Collector translates `gotwamp.sender.last_run.rtt` in `s` to `gotwamp_sender_last_run_rtt_seconds`.
- A data point covers the run or window: its start and end are the point's start time and time. A sum is **cumulative** by default, so its start time is that of the exporter; `temporality: delta` sends the counts of each run or window for the backends that want that. A delta result has points only for the counters it advanced, so that the time ranges of a series do not overlap when a run fails or is skipped during another one.
- The totals count a result when it is published, before the queue. A dropped result therefore costs its gauges, but with cumulative temporality the next result delivered brings the counters up to date: every result carries all the counters of the session, the failures of every stage seen included. Only a skipped run carries less: `gotwamp.sender.runs` with `result=skipped` and nothing else. It falls into a run still in progress, whose summary may carry an earlier time, and a receiver may refuse points that go back in time.
- The delay histograms are not exported. They are per packet and fed as the packets arrive, while this export is per summary; the summaries carry the percentiles.
- The resource is `service.name=gotwampd`, `service.version`, `host.name` and `service.instance.id` (the host name), which `resource_attributes` extends or overrides.
- Ad hoc measurements are not exported (ADR 0009).

**Dependency.** `go.opentelemetry.io/proto/otlp`, the generated Go code of the protocol, over the grpc-go and `net/http` that gotwampd has already. Not the OpenTelemetry SDK. Batching, retries and the queue are our own (`internal/export/otlp`).

**Transport.** OTLP/gRPC (default) and OTLP/HTTP with protobuf bodies. TLS 1.2 or later is on unless `tls.insecure` is set; a CA and a client certificate can be given. Headers with secrets come from a file. The key and that file must be 0600, as in ADR 0010. HTTP redirects are not followed, so that the headers go to the configured host only.

**Overload.** Publishing updates counters and puts the result in a bounded queue, nothing else. A single goroutine batches, sends, and retries what the OTLP specification calls retryable, with exponential backoff, for up to 5 minutes per batch. When the queue is full, the newest result is dropped and counted. The final flush at shutdown is bounded by 2 seconds and runs beside the other steps, so it takes nothing from their share.

**Reload.** `export.otlp` takes effect on restart, like the rest of `export` (ADR 0008).

## Options considered

| Option | Pros | Cons |
|--------|------|------|
| **Metrics** (chosen) | What backends graph and alert on; the names match `/metrics` | No run ID, no error text |
| Logs, one record per summary | Everything in the JSON Lines record | Every backend needs its own rules to turn records into series; duplicates JSON Lines |
| Both | Both uses | Twice the volume and configuration for a use nobody has asked for; can still be added |

| Option | Pros | Cons |
|--------|------|------|
| **`go.opentelemetry.io/proto/otlp`** (chosen) | Small; the point times, the queue and the drop counts are ours to define | We maintain batching and retries (about 1,100 lines with the mapping) |
| OpenTelemetry Go SDK with its OTLP exporters | Maintained retries and environment variables | Its instruments are read at the collection time, so run boundaries are lost. Building `metricdata` by hand keeps them, but then only the exporter of the SDK is used, and its queue and drops would still be ours. More modules to keep free of vulnerabilities |
| Own generated copy of the protocol | No new module | Two copies of one protobuf package in a binary conflict at registration as soon as a dependency brings the official one |

Measured on 2026-12-26, linux/amd64, `CGO_ENABLED=0`, stripped, on a program with grpc-go and client_golang as in gotwampd:

| Program | Size | Modules linked | Packages |
|---------|------|----------------|----------|
| Baseline | 13.19 MB | 14 | 342 |
| + `proto/otlp` with its gRPC client (chosen) | 13.53 MB (+0.34) | 17 | 356 |
| + SDK `metricdata` and `otlpmetricgrpc` | 15.30 MB (+2.11) | 29 | 420 |

The two further modules of the chosen option, grpc-gateway and `genproto/googleapis/api`, come from the HTTP gateway code that is generated into the same package as the gRPC client. gotwampd does not call it.

## Consequences

- One set of dashboards and alerts serves the scraped and the pushed metrics.
- The metric names are an interface: renaming one on `/metrics` renames it here, and the parity test fails until both agree.
- Series are not marked stale when a session is deleted; the receiver expires them. OTLP has a "no recorded value" flag for this; add it if it proves necessary.
- gotwampd now contains an HTTP client, so vulnerabilities of `net/http` clients and `golang.org/x/net` can concern it. GO-2026-7051 did at once, and `x/net` was raised to v0.64.0 with this change.
- The results in the queue are lost when gotwampd stops while the receiver is away. SQLite and JSON Lines are the durable outputs.
- `gotwamp status` and `GetStatus` show the exporter: its counters, the queue length and the last error. Header values that a receiver repeats in an error, escaped or not, are blanked there and in the log, because the readers of the status need not be those who may read `headers_file`. The search costs the length of the text times that of the values, so only the first 8KiB of a text are searched, cut at a space (no word of a header value holds one, so no value is cut in two); a longer text without a space is not shown.
- Revisit the signal if someone needs the summaries as records in a log backend, and the dependency if we need more of the SDK (traces, metrics of gotwampd itself).
