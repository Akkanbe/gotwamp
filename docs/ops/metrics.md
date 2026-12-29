# Metrics reference (Prometheus)

Metrics that gotwampd exposes on `daemon.metrics.listen` (default `127.0.0.1:9862`). This list is derived from the implementation in `internal/export/prom`. For the specification, see SPEC §9.6.

## Endpoints

| Path | Content |
|------|------|
| `/metrics` | The gotwamp metrics below, plus the standard Go runtime and process metrics (`go_*`, `process_*`) |
| `/healthz` | `200` if the daemon is running and the API responds, otherwise `503` |

Example scrape configuration:

```yaml
scrape_configs:
  - job_name: gotwamp
    scrape_interval: 15s
    static_configs:
      - targets: ["probe-1.example.net:9862", "probe-2.example.net:9862"]
```

The server closes the connection of a client that is too slow. The limits are fixed: 5 s for the header of a request, 10 s for the whole request, 5 minutes for the answer to reach the client, and 2 minutes between two requests on one connection. See [below](#cost-of-a-scrape) for how long a scrape of many sessions takes.

If you open `metrics.listen` on an external interface, use a firewall to restrict access to the scrapers (there is no authentication).

### Cost of a scrape

The size and the time of a scrape grow with the number of monitoring sessions, and with the number of different names in their `labels`: every series has all of them, the empty ones too. Per 1,000 sessions, on an otherwise idle host of 4 CPUs (2.1 GHz):

| Label names | Size | With gzip | Time |
|------|------|------|------|
| 2 | 19 to 26 MB | 0.7 MB | 0.3 s |
| 8 | 39 to 53 MB | 1.4 MB | 0.5 s |

- 10,000 sessions with 8 labels, the most that the default of `daemon.limits.max_sessions` allows, have up to 534 MB (14 MB with gzip). A scrape of them takes about 5 s, and took 7 to 13 s while other programs used all CPUs.
- Prometheus gives up after `scrape_timeout`, 10 s by default, and then has no data of that scrape (`up` is 0). With thousands of sessions, set it to several times what `scrape_duration_seconds` shows, or the table gives. It cannot be longer than `scrape_interval`, so raise that too. gotwampd itself allows 5 minutes for the answer.
- Prometheus asks for gzip. That saves the network, not time: gotwampd writes the same text and compresses it. An answer without compression, as `curl` asks for, is not slower: on loopback 10,000 sessions with 8 labels take 3.4 s without and 4.3 s with gzip.
- About half of the lines are histogram buckets. Fewer `daemon.metrics.rtt_buckets` and fewer or shorter labels make a scrape smaller: 4 instead of 14 buckets take a third off it.

## Labels

- Sender metrics (`gotwamp_sender_*`) are per monitoring session. Their labels are `session` (session name), `target`, `mode` (`full` / `light`), and each session's `labels` (up to 8). A user label that a session does not define is set to the empty string (all sessions share one label set, the union of all sessions' label names).
- A session whose target, mode or labels change begins anew with its next result: the counters and histograms start at zero, and the `last_run_*` values of the old definition go.
- **Ad-hoc measurements (`gotwamp ping`) are not included in the metrics.**
- Cardinality control: per-packet values go only into histograms, and labeled gauges are updated once per run or window.

## sender (monitoring sessions)

### Packet counts

| Name | Type | Extra labels | Description |
|------|----|-----------|------|
| `gotwamp_sender_packets_sent_total` | counter | | Test packets sent |
| `gotwamp_sender_packets_received_total` | counter | | Reflected packets accepted (unique by Sender Sequence Number) |
| `gotwamp_sender_packets_lost_total` | counter | | Packets with no response before the timeout |
| `gotwamp_sender_packets_not_sent_too_large_total` | counter | | With `dont_fragment`: packets that this host refused to send because they exceed the MTU of its interface. They are among the sent and the lost ones |
| `gotwamp_sender_packets_send_errors_total` | counter | | Packets that were due and that this host could not send, for example for want of a route or because its own packet filter refused them. They are neither among the sent nor among the lost ones, so the loss ratio does not show them. The log has the cause (`packets could not be sent`) |
| `gotwamp_sender_packets_duplicate_total` | counter | `direction` = `forward` / `reverse` | Duplicate responses. If the Reflector Sequence Number is the same, the duplicate occurred on the reverse path (`reverse`); if it differs, on the forward path (`forward`) |
| `gotwamp_sender_packets_reordered_total` | counter | | Reordering (RFC 4737) |
| `gotwamp_sender_replies_discarded_total` | counter | `reason` | Datagrams received on the test socket but not used for measurement. See the table below for `reason` |

Values of `reason` (every one is always exported, at 0 too; SPEC §6.5, ADR 0016). `replies_discarded` in the summaries of the API and of JSON Lines has the same counts for one run or window:

| Value | Meaning |
|----|------|
| `malformed` | From the reflector but not decodable: shorter than 41 octets (44 with RFC 7750 monitoring, 112 in authenticated modes). With `tolerate_zero_multiplier: false`, also an Error Estimate Multiplier of 0 |
| `auth` | Authenticated / Encrypted sessions, and those with `stamp_authenticated`: a valid length but an HMAC mismatch (a different key, or changed on the way; for STAMP also a reflector that is not in the authenticated mode) |
| `late` | Arrived after `timeout`; the packet stays counted as lost. JSON Lines `late` |
| `stray` | The Sender Sequence Number matches no packet in flight. JSON Lines `stray` |
| `foreign_source` | From an address or port other than the target's, or a STAMP reply with another session's SSID |

### Anomaly counts

These indicate clock or path anomalies. They should stay at `0`.

| Name | Type | Description |
|------|----|------|
| `gotwamp_sender_invalid_rtt_total` | counter | Responses with a negative RTT. Excluded from statistics. Indicates a clock step (time adjustment) during the run (SPEC §8.1) |
| `gotwamp_sender_negative_owd_total` | counter | Responses with a negative one-way delay. Indicates that the clocks at the two ends disagree |
| `gotwamp_sender_tx_timestamp_missing_total` | counter | Responses for which the kernel transmit timestamp (T1') did not arrive within `tx_timestamp_wait`, so the user-space T1 was used (SPEC §8.2). If it begins to rise with every reply, look for [packets that could not be sent](troubleshooting.md#packets-could-not-be-sent) |
| `gotwamp_sender_tx_timestamp_invalid_total` | counter | Responses whose kernel transmit timestamp was discarded as inconsistent: more than 100µs earlier than the user-space T1, later than T4, or, with `daemon.timestamping: hardware`, of a response whose NIC receive timestamp was not used |
| `gotwamp_sender_reflected_mismatch_total` | counter | Responses where, with Reflect Octets (RFC 6038, `padding_to_reflect`), the padding requested for reflection did not come back. Still used for measurement |
| `gotwamp_store_results_written_total` / `gotwamp_store_results_dropped_total` / `gotwamp_store_results_failed_total` | counter | With `store.backend: sqlite`: results written to the DB, results dropped because the writer could not keep up, and results rejected by the DB |
| `gotwamp_sender_unsupported_timestamp_format_total` | counter | Responses whose timestamps could not be converted because the format indicator (Z bit) is inconsistent with them (SPEC §7.6). Excluded from delay statistics. Valid PTPv2 timestamps are converted and not counted |

### DSCP / ECN (RFC 7750)

Only sessions with `dscp_ecn_monitoring`, or with `class_of_service` in `stamp_tlvs`, have values. Of TWAMP Full sessions, only those whose server offers the mode do.

| Name | Type | Description |
|------|----|------|
| `gotwamp_sender_dscp_remarked_total` | counter | Packets that reached the reflector with a DSCP different from the one sent (remarked on the forward path) |
| `gotwamp_sender_ecn_ce_total` | counter | Packets marked ECN CE (Congestion Experienced) on the forward path |
| `gotwamp_sender_last_run_dscp_reflected` | gauge | The most frequent DSCP received by the reflector in the latest run or window. Present only when there is data |

### Delay distribution (histograms)

Bucket boundaries are set by `daemon.metrics.rtt_buckets`.

| Name | Description |
|------|------|
| `gotwamp_sender_rtt_seconds` | RTT = (T4 − T1) − (T3 − T2). Excludes reflector processing time |
| `gotwamp_sender_forward_delay_seconds` | Forward one-way delay T2 − T1. Observed only for valid packets when the clocks at both ends are synchronized |
| `gotwamp_sender_reverse_delay_seconds` | Reverse one-way delay T4 − T3. Same conditions as above |
| `gotwamp_sender_reflector_delay_seconds` | Reflector processing time T3 − T2 |
| `gotwamp_sender_control_setup_seconds` | Time from the TWAMP-Control connection to Start-Ack (`mode="full"` only). A run that finds the shared connection of its [`control_group`](config.md#sharing-a-control-connection) open has no connection set-up in it |

### Latest run / window (gauges)

| Name | Extra labels | Description |
|------|-----------|------|
| `gotwamp_sender_last_run_rtt_seconds` | `stat` = `min` / `mean` / `median` / `max` / `p95` / `p99` / `stddev` | RTT statistics of the latest run |
| `gotwamp_sender_last_run_forward_delay_seconds` | `stat` | Forward delay statistics of the latest run. Present only when one-way delay is valid |
| `gotwamp_sender_last_run_reverse_delay_seconds` | `stat` | Reverse delay statistics of the latest run. Same conditions as above |
| `gotwamp_sender_last_run_jitter_seconds` | `kind` = `ipdv_mean` / `ipdv_max` / `pdv_p95` / `pdv_p99` / `rfc3550` / `p95_p50` | Delay variation. IPDV is the RTT difference between two consecutive packets (RFC 3393), PDV is the difference from the minimum RTT (RFC 5481), `rfc3550` is the smoothed jitter, and `p95_p50` has the same definition as twping's PDV |
| `gotwamp_sender_last_run_loss_ratio` | | Loss ratio (0–1) |
| `gotwamp_sender_last_run_owd_valid` | | 1 if one-way delay is valid (S bit set at both ends and Error Estimate valid) |
| `gotwamp_sender_last_run_thresholds` | `result` | Number of thresholds of the latest run or window that were `passed`, `breached` or `not_evaluated` ([SPEC §7.7](../SPEC.md#77-result-quality-and-thresholds)). Only for sessions with `thresholds` |
| `gotwamp_sender_last_run_success` | | 1 if control and send/receive completed, 0 on failure. A run or window of which no packet could be sent is a failure |
| `gotwamp_sender_last_run_timestamp_seconds` | | End time of the latest run or window (Unix time) |
| `gotwamp_sender_path_hops` | `direction` = `forward` / `reverse` | Most frequent hop count in the latest run. Forward is sent TTL − Sender TTL; reverse is 255 − received TTL |

### Run counts

| Name | Type | Extra labels | Description |
|------|----|-----------|------|
| `gotwamp_sender_runs_total` | counter | `result` = `success` / `error` / `skipped` | Number of runs or windows. `skipped` counts runs not started because the previous run had not finished |
| `gotwamp_sender_run_errors_total` | counter | `stage` | The stage at which a failed run failed (`connect` / `greeting` / `setup` / `request` / `start` / `test` / `stop` / `internal`) |
| `gotwamp_sender_threshold_results_total` | counter | `result` | Runs and windows by the outcome of their thresholds: `breached` if one was, else `not_evaluated` if one could not be evaluated, else `passed`. Only for sessions with `thresholds`. Aborted and invalid runs do not count |

## reflector

No session labels.

| Name | Type | Labels | Description |
|------|----|-------|------|
| `gotwamp_reflector_packets_received_total` | counter | `kind` = `full` / `light`, `listener` | Test packets received (including dropped ones). A listener bound to an interface has it in the label: `0.0.0.0%vrf-a:862` |
| `gotwamp_reflector_packets_reflected_total` | counter | `kind`, `listener` | Packets reflected |
| `gotwamp_reflector_packets_dropped_total` | counter | `kind`, `reason` | Packets dropped. See the table below for `reason` |
| `gotwamp_reflector_control_connections_active` | gauge | | Open TWAMP-Control connections |
| `gotwamp_reflector_control_connections_total` | counter | `result` = `accepted` / `rejected` | Control connections accepted, and control connections rejected (Modes=0) by the ACL or the connection limit |
| `gotwamp_reflector_sessions_active` | gauge | `kind` | Stateful Full sessions / Light flows |
| `gotwamp_reflector_light_flows_overflow_total` | counter | | Packets of new flows handled statelessly because `max_flows`, or `max_flows_per_source` for their source, was reached |

Values of `reason`:

| Value | Applies to | Meaning |
|----|------|------|
| `acl` | Light | The source is not in `reflector.light.acl` |
| `malformed` | Both | Shorter than 14 octets, or larger than `max_packet_size`. For Full Authenticated / Encrypted sessions, also includes packets shorter than 48 octets. For Symmetrical Size (RFC 6038) sessions, also includes packets shorter than 41 octets (42 with DSCP / ECN monitoring, 112 in authenticated modes). With `reflector.light.stamp_authenticated`, also includes packets shorter than 112 octets |
| `unknown_session` | Full | The source does not match the session's Sender (`verify_sender`) |
| `rate_limit` | Both | Exceeded a rate limit: `reflector.light.rate_limit_pps`, per source (`kind="light"`), or `reflector.control.rate_limit_pps`, per test session (`kind="full"`) |
| `not_started` | Full | Arrived before Start-Sessions (or, when Start Time is enforced, before Start Time) |
| `drained` | Full | Arrived after Stop-Sessions + Timeout |
| `auth` | Full / Light | Authenticated / Encrypted sessions: a valid length but an HMAC mismatch (a packet sealed with a different key, or tampered with). Light with `stamp_authenticated`: the same, or a packet whose SSID has no key, or one of a sender that is not in the authenticated mode |
| `reply_too_large` | Both | With `reflector.dont_fragment`: the packet was accepted, but the reply exceeds the MTU of the outgoing interface |
| `send_failed` | Both | The packet was accepted, but the reply could not be sent: a firewall rule for the output, a missing route or a full send buffer. The log has the error |
| `loop` | Both | The source is an address and port of the reflector itself, so that the reply would be the next packet to answer |

The security mode of Full sessions (authenticated / encrypted / mixed) and the RFC 6038 / RFC 5938 extensions are not metric labels. The `negotiation` of each result tells what the sender used and what the server did not offer (gRPC, JSON Lines, `gotwamp session show`). On the reflector, check each session's mode in the SECURITY column of `gotwamp reflector sessions`. The reasons for authentication failures on control connections (unknown KeyID, wrong passphrase, reused Client-IV) and HMAC mismatches are logged (troubleshooting.md §4, §5).

## daemon

| Name | Type | Labels | Description |
|------|----|-------|------|
| `gotwamp_clock_synchronized` | gauge | | 1 if the clock is synchronized (reflects the `daemon.clock.sync` override) |
| `gotwamp_clock_max_error_seconds` | gauge | | Maximum clock error |
| `gotwamp_timestamping_mode` | gauge | `mode` = `hardware` / `kernel` / `userspace` | Timestamping method actually in use (value is always 1) |
| `gotwamp_timestamping_hardware_rejected_total` | counter | | Only with `daemon.timestamping: hardware`. NIC receive timestamps, over all test sockets, not used because they differed from the kernel's by more than 1ms: the PHC is not synchronized to CLOCK_REALTIME. The transmit timestamps of the same responses are not used either and are counted in `gotwamp_sender_tx_timestamp_invalid_total` |
| `gotwamp_delegated_tests_total` | counter | `result` = `completed` / `stopped` / `time_limit` / `failed` | Only with `daemon.delegation.destinations`, like those below. Ad hoc measurements of delegated clients that ended ([config.md](config.md#delegated-tests)). `time_limit` was stopped at `max_duration` |
| `gotwamp_delegated_tests_refused_total` | counter | `reason` = `invalid` / `disabled` / `destination` / `port` / `path` / `rate` / `packets` / `duration` / `padding` / `client_concurrency` / `concurrency` / `client_budget` / `budget` | Those refused before anything was sent, by the bound they exceed; `client_concurrency` and `client_budget` are the limits of one client, `concurrency` and `budget` those of all. A growing `destination` or `port` can mean that a client is misled or misused: the audit records in the log have its name and the targets |
| `gotwamp_delegated_tests_running` | gauge | | Those running now |
| `gotwamp_delegated_packets_sent_total` | counter | | Test packets sent by those that ended |
| `gotwamp_delegated_budget_remaining_packets` | gauge | | What is left of `daemon.delegation.budget_packets` now |
| `gotwamp_delegated_client_tests_refused_total` | counter | `client` | Tests refused to one client, whatever the reason. `client` is an entry of `daemon.api.tcp.delegated_names`, or `(other)` for all other clients together: those over the UDS, and those with full access that ask for less |
| `gotwamp_delegated_client_tests_running` | gauge | `client` | Tests of one client running now |
| `gotwamp_delegated_client_packets_sent_total` | counter | `client` | Test packets sent by the tests of one client that ended |
| `gotwamp_delegated_client_budget_used_packets` | gauge | `client` | What one client takes of `daemon.delegation.budget_packets` now: this tells who used it up |
| `gotwamp_jsonl_dropped_total` | counter | | Records dropped because they could not be written to JSON Lines (when `export.jsonl.enabled`). Includes cases where writing cannot keep up and where writing fails (such as a full disk; the file is reopened every second to resume, and failure and recovery are logged) |
| `gotwamp_otlp_results_sent_total` | counter | | With `export.otlp.enabled`: results (runs, windows, failures) the OTLP receiver took |
| `gotwamp_otlp_results_dropped_total` | counter | | With `export.otlp.enabled`: results not exported because the queue was full (the receiver is slow or away) or gotwampd stopped |
| `gotwamp_otlp_results_failed_total` | counter | | With `export.otlp.enabled`: results the receiver refused, or that were retried for 5 minutes in vain. The log says why |
| `gotwamp_otlp_points_rejected_total` | counter | | With `export.otlp.enabled`: data points the receiver refused out of requests it otherwise took |
| `gotwamp_build_info` | gauge | `version`, `commit`, `go_version` | Build information (value is always 1) |

<a id="otlp"></a>

## OTLP metrics (`export.otlp`)

With `export.otlp.enabled` ([config.md](config.md)), gotwampd pushes the results of the monitoring sessions to an OTLP
receiver ([ADR 0018](../adr/0018-otlp-export.md)). Each run or window gives a data point per series, whose time
is the end of that run or window and whose start time is its start (for a cumulative counter, the start of counting). The metrics are the sender metrics above under OpenTelemetry names.
A Collector that exports them to Prometheus makes the names above out of them again, so the same dashboards and alerts
work.

| OTLP name | Unit | Extra attributes | Prometheus name |
|-----------|------|------------------|-----------------|
| `gotwamp.sender.packets.sent` / `.received` / `.lost` / `.reordered` | `{packet}` | | `gotwamp_sender_packets_sent_total` etc. |
| `gotwamp.sender.packets.not_sent_too_large` | `{packet}` | | `gotwamp_sender_packets_not_sent_too_large_total` |
| `gotwamp.sender.packets.send_errors` | `{packet}` | | `gotwamp_sender_packets_send_errors_total` |
| `gotwamp.sender.packets.duplicate` | `{packet}` | `direction` | `gotwamp_sender_packets_duplicate_total` |
| `gotwamp.sender.replies.discarded` | `{packet}` | `reason` | `gotwamp_sender_replies_discarded_total` |
| `gotwamp.sender.invalid_rtt`, `.negative_owd`, `.tx_timestamp_missing`, `.tx_timestamp_invalid`, `.unsupported_timestamp_format`, `.reflected_mismatch`, `.dscp_remarked`, `.ecn_ce` | `{packet}` | | `gotwamp_sender_invalid_rtt_total` etc. |
| `gotwamp.sender.runs` | `{run}` | `result` | `gotwamp_sender_runs_total` |
| `gotwamp.sender.run_errors` | `{run}` | `stage` | `gotwamp_sender_run_errors_total` |
| `gotwamp.sender.threshold_results` | `{run}` | `result` | `gotwamp_sender_threshold_results_total` |
| `gotwamp.sender.last_run.rtt` / `.forward_delay` / `.reverse_delay` | `s` | `stat` | `gotwamp_sender_last_run_rtt_seconds` etc. |
| `gotwamp.sender.last_run.jitter` | `s` | `kind` | `gotwamp_sender_last_run_jitter_seconds` |
| `gotwamp.sender.last_run.loss` | `1` | | `gotwamp_sender_last_run_loss_ratio` |
| `gotwamp.sender.last_run.thresholds` | `{condition}` | `result` | `gotwamp_sender_last_run_thresholds` |
| `gotwamp.sender.last_run.timestamp` | `s` | | `gotwamp_sender_last_run_timestamp_seconds` |
| `gotwamp.sender.last_run.success` / `.owd_valid` / `.dscp_reflected` | | | `gotwamp_sender_last_run_success` etc. |
| `gotwamp.sender.path.hops` | `{hop}` | `direction` | `gotwamp_sender_path_hops` |

- Every data point has the attributes `session`, `target` and `mode`, and the session's `labels`. A label the session does
  not have is left out, not empty.
- The first eight rows are monotonic sums, the others gauges. With `temporality: cumulative` (default) a sum is the total since
  gotwampd started, or since the clock was set back to before then: the sums of a session then start anew. A result that was
  dropped is still in the totals of the next one. A run or window that ended before the
  last skipped run comes without `result="skipped"`, whose point would go back in time. With `delta` it is the count of that
  run or window alone, only the counters that it advanced are sent, and dropped results are missing from it.
- Resource attributes: `service.name` = `gotwampd`, `service.version`, `host.name`, and `service.instance.id` = the host name.
  In Prometheus the first and last become `job` and `instance`. `export.otlp.resource_attributes` changes or adds to them.
- Not exported: the delay histograms, `gotwamp_sender_control_setup_seconds`, and the reflector and daemon metrics (scrape
  `/metrics` for those), nor run IDs and error texts (JSON Lines and the log have them).

## Comparing traffic classes or packet sizes

`gotwamp ping --compare` compares classes once ([SPEC §7.7.1](../SPEC.md#771-comparisons)). To compare them all the time, define a session for each, equal but for the class, with labels that say which belong together:

```yaml
sender:
  enabled: true
  sessions:
    - { name: tokyo-be, target: 192.0.2.10, dscp: be, labels: { path: tokyo, class: be }, schedule: { type: periodic, frequency: 60s } }
    - { name: tokyo-ef, target: 192.0.2.10, dscp: ef, labels: { path: tokyo, class: ef }, schedule: { type: periodic, frequency: 60s } }
```

```promql
# How much slower the p95 of each class is than that of best effort, in seconds
gotwamp_sender_last_run_rtt_seconds{stat="p95", class!="be"}
  - on (path) group_left () gotwamp_sender_last_run_rtt_seconds{stat="p95", class="be"}

# How much more each class lost over the last hour (0.01 is one percentage point)
(
    sum by (path, class) (increase(gotwamp_sender_packets_lost_total{class!="be"}[1h]))
  / sum by (path, class) (increase(gotwamp_sender_packets_sent_total{class!="be"}[1h]))
)
- on (path) group_left ()
(
    sum by (path) (increase(gotwamp_sender_packets_lost_total{class="be"}[1h]))
  / sum by (path) (increase(gotwamp_sender_packets_sent_total{class="be"}[1h]))
)
```

A class without a reply has no p95 and is missing from the first result, so alert on its loss as well. The same works for packet sizes, with a label for the padding; with `dont_fragment` they watch the path MTU.

## Example alerts

```yaml
groups:
  - name: gotwamp
    rules:
      - alert: TwampLossHigh
        expr: gotwamp_sender_last_run_loss_ratio > 0.01
        for: 5m
        labels: { severity: warning }
        annotations:
          summary: "{{ $labels.session }}: loss {{ $value | humanizePercentage }}"
      - alert: TwampSendErrors
        # Packets that this host could not send are not in the loss ratio
        expr: increase(gotwamp_sender_packets_send_errors_total[10m]) > 0
        labels: { severity: warning }
        annotations:
          summary: "{{ $labels.session }}: packets could not be sent (see the log of gotwampd)"
      - alert: TwampRunFailing
        expr: gotwamp_sender_last_run_success == 0
        for: 10m
        labels: { severity: critical }
        annotations:
          summary: "{{ $labels.session }} ({{ $labels.target }}): runs are failing"
      - alert: TwampRttHigh
        expr: gotwamp_sender_last_run_rtt_seconds{stat="p95"} > 0.05
        for: 10m
        labels: { severity: warning }
      - alert: TwampThresholdBreached
        # The thresholds of the session itself (sender.sessions[].thresholds)
        expr: gotwamp_sender_last_run_thresholds{result="breached"} > 0
        for: 5m
        labels: { severity: warning }
        annotations:
          summary: "{{ $labels.session }}: {{ $value }} threshold(s) breached"
      - alert: TwampThresholdNotEvaluated
        # Nobody knows whether the session keeps its thresholds: too few samples, or clocks that are not synchronized
        expr: gotwamp_sender_last_run_thresholds{result="not_evaluated"} > 0
        for: 30m
        labels: { severity: info }
      - alert: TwampClockUnsynchronized
        expr: gotwamp_clock_synchronized == 0
        for: 15m
        labels: { severity: info }
        annotations:
          summary: "one-way delays are invalid while the clock is unsynchronized"
      - alert: TwampReflectorDropping
        expr: sum by (instance, reason) (rate(gotwamp_reflector_packets_dropped_total[5m])) > 10
        for: 10m
        labels: { severity: warning }
      - alert: TwampAuthFailures
        # Test packets that fail their HMAC: a key mismatch or tampering
        expr: sum by (instance) (increase(gotwamp_reflector_packets_dropped_total{reason="auth"}[10m])) > 0 or sum by (instance) (increase(gotwamp_sender_replies_discarded_total{reason="auth"}[10m])) > 0
        labels: { severity: warning }
      - alert: TwampHardwareTimestampsRejected
        # The NIC's receive timestamps are not used: the PHC is not synchronized to CLOCK_REALTIME
        expr: rate(gotwamp_timestamping_hardware_rejected_total[10m]) > 0
        for: 10m
        labels: { severity: warning }
      - alert: TwampTxTimestampInvalid
        # Hardware / kernel transmit timestamps keep being inconsistent: a sign that the PHC is not synchronized to CLOCK_REALTIME
        expr: rate(gotwamp_sender_tx_timestamp_invalid_total[10m]) > 0
        for: 30m
        labels: { severity: warning }
        annotations:
          summary: "{{ $labels.session }}: transmit timestamps disagree with the system clock (check phc2sys)"
      - alert: TwampReflectedOctetsMismatch
        # Reflect Octets (RFC 6038) was requested, but the peer is not returning the padding
        expr: increase(gotwamp_sender_reflected_mismatch_total[1h]) > 0
        labels: { severity: info }
```

`gotwamp_sender_last_run_thresholds` keeps the outcome of the latest run that completed. A session whose runs fail has no new one, which is what `TwampRunFailing` is for.

Alert on the metrics and not on the log: these count every run and window, while the log has a record (`thresholds breached`, `thresholds not evaluated`, `thresholds passed`) only when the outcome of a session changes, and then one per hour until it passes ([SPEC §9.8](../SPEC.md#98-logging)).

For an example dashboard, see [`grafana-dashboard.json`](grafana-dashboard.json) (import it into Grafana and select a Prometheus data source).
