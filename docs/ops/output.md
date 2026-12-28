# Output for Scripts and AI Agents

What the commands of `gotwamp` print with `--json` (`--output json`) and `--output jsonl`, how errors look, and which exit status goes with them. The examples were recorded on loopback with a real gotwampd. CI runs the same commands again and fails when the output no longer has the shape shown here.

- To learn what an installation supports, run [`gotwamp capabilities --json`](#what-an-installation-supports)
- To check a test or a configuration without sending anything, use [`ping --dry-run`](#a-test-before-it-runs) and [`config resolve`](#the-resolved-configuration)
- The JSON Lines *files* that gotwampd writes (`export.jsonl`) have another format, with times as numbers of seconds: [SPEC §9.7](../SPEC.md#97-json-lines)

## Contents

- [Formats](#formats)
- [Conventions](#conventions)
- [Errors and exit statuses](#errors-and-exit-statuses)
- [Stability](#stability)
- [Commands](#commands)
- [ping](#ping)
- [Monitoring sessions](#monitoring-sessions)
- [gotwampd and its reflector](#gotwampd-and-its-reflector)
- [Configuration](#configuration)
- [Peer profiles](#peer-profiles)
- [What an installation supports](#what-an-installation-supports)
- [Fields that can be absent](#fields-that-can-be-absent)

## Formats

| `--output` | What stdout holds |
|------|------|
| `table` (default) | Text for people. Its layout can change at any time: do not parse it |
| `json`, short `--json` | One indented JSON document, printed when the command ends |
| `jsonl` | One JSON document per line, without indentation |

For `ping` the two differ in more than white space. `--json` prints one document, `{"events": [...]}`, after the test has ended. `--output jsonl` prints each event on its own line as it happens, so a long test can be followed. `watch` ends only when it is interrupted or gotwampd stops, and prints one event per line in both formats. Every other command prints one document.

Warnings and error messages go to stderr as text in every format. Read stdout and stderr separately.

## Conventions

Most documents are messages of the gRPC API in the JSON form of Protocol Buffers. The [proto files](../../api/proto/gotwamp/v1/) describe every field. In that form:

- Field names are in snake case, as in the proto files
- 64-bit integers are strings (`"runs_ok": "12"`), because JSON readers often keep only 53 bits. 32-bit integers and floating-point values are numbers
- Durations are strings of decimal seconds with the suffix `s`, and 0, 3, 6 or 9 digits after the point: `"2s"`, `"0.100s"`, `"0.000024375s"`. They can be negative
- Times are strings in RFC 3339 format, in UTC
- Enum values are strings with the name of the value, such as `"MODE_FULL"`. The value that ends in `_UNSPECIFIED` means "not set" or "does not apply"
- Bytes are in Base64. The only such fields are `sid` and `source_mac`, which the text output shows in hexadecimal
- Zeros, `false`, empty strings and empty lists are printed. **An absent field is therefore not a zero**: it means that there is no value or that it is not known. [Fields that can be absent](#fields-that-can-be-absent) lists them
- Strings hold text as gotwampd has it. The characters that a terminal can act on are written as `\uXXXX`: the control characters U+0000–U+001F and U+007F–U+009F, the bidirectional controls U+061C, U+200E, U+200F, U+202A–U+202E and U+2066–U+2069, and U+2028 and U+2029, which end a line for some readers. A JSON reader turns them back, so escape them again before you print a value to a terminal (`jq -r` does not). The table output escapes the same characters. gotwampd refuses them in the labels and names it is given, so they come from older versions, peers and files
- White space, and the order of the fields, mean nothing. The white space differs between builds on purpose

When `gotwamp` and gotwampd have different versions, a field that `gotwamp` does not know is left out, and an enum value that it does not know is printed as its number.

`config validate`, `config resolve`, `config schema`, `profile list`, `profile show`, `capabilities` and `version` have documents of their own, described below. In them the same rules hold for names, but optional fields are left out when they are empty.

## Errors and exit statuses

| Exit status | Meaning | stdout with `--json` |
|------|------|------|
| 0 | Success. For `ping`: at least one reply arrived, and every threshold (`--fail-on`) passed | The document |
| 1 | `ping`: no reply arrived, or the test failed on the sending host. Otherwise an error without a status of its own | `ping`: the document, with a `summary` or an `error` event. Otherwise empty |
| 2 | Wrong arguments, or an invalid configuration | Empty, but for `config validate` |
| 3 | gotwampd cannot be reached, or stopped during a `watch`. Not with `--direct` | Empty. `watch`: the events up to then |
| 4 | The control connection or the peer failed: refused, timed out, no common security mode, a required extension not offered, or no SSID in a reply with `--stamp-zero-ssid stop`. Also a call that an older gotwampd does not know | `ping`: the document, with an `error` event. Otherwise empty |
| 5 | `ping`: a threshold (`--fail-on`) was breached, also when no reply arrived. With `--compare`, that of any value | The document |
| 6 | `ping`: no threshold was breached, but at least one could not be evaluated: it did not pass either | The document |
| 130 | Interrupted (SIGINT or SIGTERM) | `ping`: the document, with the summary up to then and `"aborted": true`, and an `error` with the cause when no packet could be sent |

- Except for a `ping` that lost every packet, a command that fails writes one line to stderr that starts with `gotwamp: `. The text is for people and can change. Decide by the exit status and, for a failed run, by `reason`
- Output that cannot be written, such as to a pipe whose reader has gone away (`gotwamp watch | head -1`), is status 1
- The first SIGINT or SIGTERM stops a `ping`, which still prints its summary, and cancels any other command. The second ends the process within a second, whatever it waits for
- There is no JSON document for errors other than those of a run. When stdout is empty, the exit status tells what happened
- When the connection to gotwampd breaks during a `ping --json`, nothing is on stdout. `--output jsonl` has the events up to then
- The values of `reason` are listed in [SPEC §9.5](../SPEC.md#95-grpc-api), and `gotwamp capabilities --json` prints them

## Stability

From v0.9.0 on, the JSON output is additive between releases of v0.x ([ADR 0022](../adr/0022-json-output-stability.md)). This holds for what the commands print with `--output json` and `jsonl`, and for the JSON Lines files of `export.jsonl`. What a reader can rely on:

- **Things are added.** New fields, new enum values and new kinds of events and records can come in any version. Ignore what you do not know: do not fail on it, and do not use a schema that refuses it
- **Nothing is renamed or removed without a warning.** It is announced under "Deprecated" in the [CHANGELOG](../../CHANGELOG.md) at least one minor version before it happens: what v0.N announces goes in v0.N+1 at the earliest, never in a patch release. A change of the type, the unit or the meaning of a field counts as its removal
- Fields of the gRPC API are not renumbered or reused (`gotwamp.v1`, checked in CI)
- A change to the shapes shown here is visible in the history of this file, because CI compares the two

Not covered: the text on stderr, the table output and the wording of `message`, `detail` and `suggestion` can change in any version. `config resolve` and `config schema` print the configuration file and its schema, whose keys change as the configuration does: such changes are listed in the CHANGELOG. The formats of `ping -M` and `-R` are twping's.

## Commands

What each command prints with `--json`. Names such as `gotwamp.v1.Session` are messages of the API.

| Command | Document |
|------|------|
| `gotwamp ping` | `{"events": [gotwamp.v1.TestEvent, ...]}`. With `--output jsonl` a gotwamp.v1.TestEvent per line. With `--dry-run` a gotwamp.v1.ResolveTestResponse |
| `gotwamp session list` | gotwamp.v1.ListSessionsResponse with all sessions |
| `gotwamp session show` | gotwamp.v1.Session |
| `gotwamp session add` | gotwamp.v1.Session, as added |
| `gotwamp session update` | gotwamp.v1.Session, as updated |
| `gotwamp session remove` | `{}` |
| `gotwamp session start` | gotwamp.v1.Session |
| `gotwamp session stop` | gotwamp.v1.Session |
| `gotwamp stats` | gotwamp.v1.GetSessionStatsResponse, oldest summary first |
| `gotwamp watch` | A gotwamp.v1.TestEvent per line, until interrupted |
| `gotwamp mcp` | None of these: messages of the Model Context Protocol, one per line, whatever `--output` says. The results in them have the shapes described here ([mcp.md](mcp.md)) |
| `gotwamp status` | gotwamp.v1.GetStatusResponse |
| `gotwamp reflector status` | gotwamp.v1.GetReflectorStatusResponse |
| `gotwamp reflector sessions` | gotwamp.v1.ListReflectorSessionsResponse. When `--limit` leaves entries out, `next_page_token` is not empty |
| `gotwamp capabilities` | [Its own](#what-an-installation-supports) |
| `gotwamp selftest` | Its own (SPEC §10.6): `passed`, `checks` (each with `id`, `result`, `detail` and, when there is one, `suggestion`) and `probes`, the two measurements in the form `doctor` uses |
| `gotwamp doctor` | Its own (SPEC §10.7): `ok`, `checks` as for `selftest`, `target`, and `probes`, which is empty without a target. A probe has `mode`, `last_stage`, `local`, `remote`, `summary` (a gotwamp.v1.RunSummary, or null), `error`, `failure` when the run failed, `timed_out` and `suggestions` |
| `gotwamp config validate` | [Its own](#configuration) |
| `gotwamp config resolve` | [The configuration](#the-resolved-configuration), with the keys of the file |
| `gotwamp config schema` | The JSON Schema of the configuration file, in every format |
| `gotwamp config reload` | gotwamp.v1.ReloadConfigResponse |
| `gotwamp profile list` | [Its own](#peer-profiles) |
| `gotwamp profile show` | [Its own](#peer-profiles) |
| `gotwamp version` | [Its own](#gotwampd-and-its-reflector) |

## ping

A test is a sequence of events. Each event has exactly one of `started`, `packet`, `lost`, `summary`, `comparison`, `error` and `dropped`, beside `session` (empty for a `ping`) and `run_id`:

1. `started`, once the test is set up: the parameters with every default filled in, the addresses, and what the peer negotiated
2. `packet` for each reply and `lost` for each packet without one. `-q` leaves both out
3. `summary` at the end, or `error` when the run failed. A run that fails before it is set up has no `started`

`dropped` tells that `count` events are missing, because the reader was too slow for them. In `ping` these are `packet` and `lost` events only, and the `summary` counts their packets all the same; in `watch` they can be of any kind. `comparison` occurs only with [`--compare`](#comparisons).

The output is the same with and without `--direct`.

### A successful test

The `packet` event of the second reply is left out.

<!-- example: ping -->
`gotwamp ping --json -c 2 -i 10ms 192.0.2.10` has exit status 0:

```json
{
  "events": [
    {
      "started": {
        "spec": {
          "target": "127.0.0.1",
          "mode": "MODE_FULL",
          "profile": "",
          "ipv": "ADDRESS_FAMILY_AUTO",
          "source_address": "",
          "interface": "",
          "control_port": 37389,
          "receiver_port": 0,
          "sender_port": 0,
          "count": 2,
          "interval": "0.010s",
          "interval_distribution": "INTERVAL_DISTRIBUTION_FIXED",
          "timeout": "1s",
          "padding": 27,
          "padding_fill": "PADDING_FILL_AUTO",
          "dscp": 0,
          "ttl": 255,
          "dont_fragment": false,
          "security": "SECURITY_MODE_UNAUTHENTICATED",
          "control_timeout": "15s",
          "max_pbkdf2_count": 32768,
          "compat": {
            "zero_addresses": false,
            "start_time": "START_TIME_ZERO",
            "accept_alternate_port": true,
            "tolerate_zero_multiplier": true,
            "control_dscp": 0,
            "end_delay": "0s",
            "sender_port_range": {
              "first": 49152,
              "last": 57343
            },
            "reflector_sequence": "REFLECTOR_SEQUENCE_STATEFUL"
          },
          "dscp_ecn_monitoring": false,
          "key_id": "",
          "extensions": [],
          "octets_to_reflect": 0,
          "padding_to_reflect": 0,
          "stamp": false,
          "ssid": 0,
          "stamp_tlvs": [],
          "stamp_authenticated": false,
          "stamp_hmac_tlv": false,
          "stamp_zero_ssid": "STAMP_ZERO_SSID_CONTINUE",
          "require_extensions": [],
          "timestamp_format": "TIMESTAMP_FORMAT_NTP",
          "thresholds": "",
          "min_samples": 1,
          "accuracy_budget": "0s"
        },
        "local": {
          "address": "127.0.0.1",
          "port": 54223,
          "control_port": 0
        },
        "remote": {
          "address": "127.0.0.1",
          "port": 26665,
          "control_port": 37389
        },
        "sid": "fwAAAe7bMUCB5HEZu9Vg0w==",
        "started_at": "2026-12-27T06:40:00.507473167Z",
        "negotiation": {
          "state": "NEGOTIATION_STATE_NEGOTIATED",
          "offered_modes": 895,
          "offered_security_modes": [
            "SECURITY_MODE_UNAUTHENTICATED",
            "SECURITY_MODE_AUTHENTICATED",
            "SECURITY_MODE_ENCRYPTED",
            "SECURITY_MODE_MIXED"
          ],
          "offered_extensions": [
            "EXTENSION_INDIVIDUAL_SESSION_CONTROL",
            "EXTENSION_REFLECT_OCTETS",
            "EXTENSION_SYMMETRICAL_SIZE",
            "EXTENSION_DSCP_ECN_MONITORING",
            "EXTENSION_PTPV2_TIMESTAMP"
          ],
          "security": "SECURITY_MODE_UNAUTHENTICATED",
          "extensions": [],
          "skipped": [],
          "assumed": []
        }
      },
      "session": "",
      "run_id": "01MAV3MFZVRAGTY77WJSDSNE6E"
    },
    {
      "packet": {
        "seq": 0,
        "reflector_seq": 0,
        "t1": "2026-12-27T06:40:00.507589841Z",
        "t2": "2026-12-27T06:40:00.507590489Z",
        "t3": "2026-12-27T06:40:00.507606841Z",
        "t4": "2026-12-27T06:40:00.507620527Z",
        "rtt": "0.000014334s",
        "rtt_raw": "0.000030686s",
        "fwd_delay": "0.000000648s",
        "rev_delay": "0.000013686s",
        "reflector_delay": "0.000016352s",
        "owd_valid": true,
        "sender_ttl_at_reflector": 255,
        "reflector_ttl_received": 255,
        "dscp_received": 0,
        "ecn_received": 0,
        "duplicate": false,
        "duplicate_kind": "DUPLICATE_KIND_UNSPECIFIED",
        "reordered": false,
        "sender_errest": {
          "synchronized": true,
          "ptp_format": false,
          "scale": 11,
          "multiplier": 221,
          "error": "0.000105382s"
        },
        "reflector_errest": {
          "synchronized": true,
          "ptp_format": false,
          "scale": 12,
          "multiplier": 158,
          "error": "0.000150681s"
        },
        "t1_from_kernel": true,
        "clock_offset_hint": "-0.000006519s"
      },
      "session": "",
      "run_id": "01MAV3MFZVRAGTY77WJSDSNE6E"
    },
    {
      "summary": {
        "session": "",
        "run_id": "01MAV3MFZVRAGTY77WJSDSNE6E",
        "spec": {
          "target": "127.0.0.1",
          "mode": "MODE_FULL",
          "profile": "",
          "ipv": "ADDRESS_FAMILY_AUTO",
          "source_address": "",
          "interface": "",
          "control_port": 37389,
          "receiver_port": 0,
          "sender_port": 0,
          "count": 2,
          "interval": "0.010s",
          "interval_distribution": "INTERVAL_DISTRIBUTION_FIXED",
          "timeout": "1s",
          "padding": 27,
          "padding_fill": "PADDING_FILL_AUTO",
          "dscp": 0,
          "ttl": 255,
          "dont_fragment": false,
          "security": "SECURITY_MODE_UNAUTHENTICATED",
          "control_timeout": "15s",
          "max_pbkdf2_count": 32768,
          "compat": {
            "zero_addresses": false,
            "start_time": "START_TIME_ZERO",
            "accept_alternate_port": true,
            "tolerate_zero_multiplier": true,
            "control_dscp": 0,
            "end_delay": "0s",
            "sender_port_range": {
              "first": 49152,
              "last": 57343
            },
            "reflector_sequence": "REFLECTOR_SEQUENCE_STATEFUL"
          },
          "dscp_ecn_monitoring": false,
          "key_id": "",
          "extensions": [],
          "octets_to_reflect": 0,
          "padding_to_reflect": 0,
          "stamp": false,
          "ssid": 0,
          "stamp_tlvs": [],
          "stamp_authenticated": false,
          "stamp_hmac_tlv": false,
          "stamp_zero_ssid": "STAMP_ZERO_SSID_CONTINUE",
          "require_extensions": [],
          "timestamp_format": "TIMESTAMP_FORMAT_NTP",
          "thresholds": "",
          "min_samples": 1,
          "accuracy_budget": "0s"
        },
        "local": {
          "address": "127.0.0.1",
          "port": 54223,
          "control_port": 0
        },
        "remote": {
          "address": "127.0.0.1",
          "port": 26665,
          "control_port": 37389
        },
        "sid": "fwAAAe7bMUCB5HEZu9Vg0w==",
        "started_at": "2026-12-27T06:40:00.507562399Z",
        "ended_at": "2026-12-27T06:40:00.517701589Z",
        "sent": 2,
        "send_errors": 0,
        "received": 2,
        "lost": 0,
        "loss_ratio": 0,
        "not_sent_too_large": 0,
        "not_sent_mtu": 0,
        "replies_discarded": {
          "malformed": "0",
          "auth": "0",
          "late": "0",
          "stray": "0",
          "foreign_source": "0"
        },
        "dup_forward": 0,
        "dup_reverse": 0,
        "reordered": 0,
        "reordered_reverse": 0,
        "lost_forward_est": "0",
        "lost_reverse_est": "0",
        "loss_split_valid": true,
        "rtt": {
          "min": "0.000014334s",
          "mean": "0.000022719s",
          "median": "0.000022719s",
          "max": "0.000031103s",
          "p95": "0.000030265s",
          "p99": "0.000030935s",
          "stddev": "0.000011857s",
          "samples": 2
        },
        "fwd_delay": {
          "min": "0.000000648s",
          "mean": "0.000007609s",
          "median": "0.000007609s",
          "max": "0.000014570s",
          "p95": "0.000013874s",
          "p99": "0.000014431s",
          "stddev": "0.000009844s",
          "samples": 2
        },
        "rev_delay": {
          "min": "0.000013686s",
          "mean": "0.000015110s",
          "median": "0.000015110s",
          "max": "0.000016533s",
          "p95": "0.000016391s",
          "p99": "0.000016505s",
          "stddev": "0.000002013s",
          "samples": 2
        },
        "reflector_delay": {
          "min": "0.000016352s",
          "mean": "0.000036204s",
          "median": "0.000036204s",
          "max": "0.000056056s",
          "p95": "0.000054071s",
          "p99": "0.000055659s",
          "stddev": "0.000028075s",
          "samples": 2
        },
        "owd_valid": true,
        "jitter": {
          "ipdv_rtt_mean": "0.000016769s",
          "ipdv_rtt_max": "0.000016769s",
          "ipdv_rtt_p95": "0.000016769s",
          "ipdv_fwd_mean": "0.000013922s",
          "ipdv_rev_mean": "0.000002847s",
          "pdv_rtt_p95": "0.000015931s",
          "pdv_rtt_p99": "0.000016601s",
          "pdv_rtt_p999": "0.000016752s",
          "jitter_rfc3550": "0.000001048s",
          "rtt_stddev": "0.000011857s",
          "jitter_p95_p50": "0.000007546s",
          "ipdv_fwd_max": "0.000013922s",
          "ipdv_fwd_p95": "0.000013922s",
          "ipdv_rev_max": "0.000002847s",
          "ipdv_rev_p95": "0.000002847s"
        },
        "hops": {
          "fwd_min": 0,
          "fwd_max": 0,
          "rev_min": 0,
          "rev_max": 0,
          "fwd": 0,
          "rev": 0
        },
        "clock": {
          "sender_synced": true,
          "reflector_synced": true,
          "max_clock_error": "0.000256063s",
          "timestamping_mode": "TIMESTAMPING_MODE_KERNEL",
          "max_clock_error_unknown": false,
          "tx_timestamps": true
        },
        "aborted": false,
        "invalid": false,
        "kind": "SUMMARY_KIND_RUN",
        "negative_owd": "0",
        "invalid_rtt": "0",
        "tx_timestamp_missing": "0",
        "tx_timestamp_invalid": "0",
        "unsupported_timestamp_format": "0",
        "reflected_mismatch": "0",
        "negotiation": {
          "state": "NEGOTIATION_STATE_NEGOTIATED",
          "offered_modes": 895,
          "offered_security_modes": [
            "SECURITY_MODE_UNAUTHENTICATED",
            "SECURITY_MODE_AUTHENTICATED",
            "SECURITY_MODE_ENCRYPTED",
            "SECURITY_MODE_MIXED"
          ],
          "offered_extensions": [
            "EXTENSION_INDIVIDUAL_SESSION_CONTROL",
            "EXTENSION_REFLECT_OCTETS",
            "EXTENSION_SYMMETRICAL_SIZE",
            "EXTENSION_DSCP_ECN_MONITORING",
            "EXTENSION_PTPV2_TIMESTAMP"
          ],
          "security": "SECURITY_MODE_UNAUTHENTICATED",
          "extensions": [],
          "skipped": [],
          "assumed": []
        },
        "timestamps": {
          "sender": "TIMESTAMP_FORMAT_NTP",
          "reflector": "TIMESTAMP_FORMAT_NTP"
        },
        "quality": {
          "loss": {
            "usable": true,
            "reasons": [],
            "samples": 2
          },
          "loss_split": {
            "usable": true,
            "reasons": [],
            "samples": 2
          },
          "dup": {
            "usable": true,
            "reasons": [],
            "samples": 2
          },
          "reordered": {
            "usable": true,
            "reasons": [],
            "samples": 2
          },
          "rtt": {
            "usable": true,
            "reasons": [],
            "samples": 2
          },
          "fwd_delay": {
            "usable": true,
            "reasons": [],
            "samples": 2
          },
          "rev_delay": {
            "usable": true,
            "reasons": [],
            "samples": 2
          },
          "reflector_delay": {
            "usable": true,
            "reasons": [],
            "samples": 2
          },
          "ipdv_rtt": {
            "usable": true,
            "reasons": [],
            "samples": 1
          },
          "ipdv_fwd": {
            "usable": true,
            "reasons": [],
            "samples": 1
          },
          "ipdv_rev": {
            "usable": true,
            "reasons": [],
            "samples": 1
          },
          "rtt_variation": {
            "usable": true,
            "reasons": [],
            "samples": 2
          },
          "one_way": {
            "sender_synced": true,
            "reflector_synced": true,
            "error_bound": "0.000256063s"
          }
        }
      },
      "session": "",
      "run_id": "01MAV3MFZVRAGTY77WJSDSNE6E"
    }
  ]
}
```

- `rtt` is without the processing time of the reflector, `rtt_raw` with it
- `fwd_delay` and `rev_delay` mean something only when `owd_valid` is true, which needs synchronized clocks on both sides. `clock.max_clock_error` is their error bound
- `spec` is what was asked for. `negotiation` is what the peer agreed to
- `send_errors` counts the packets that this host could not send, for example for want of a route or because its own packet filter refused them. They are not in `sent` or `lost`. With any of them the loss is not `usable` (`QUALITY_REASON_SEND_ERRORS`), and a threshold on it is not evaluated, unless it is breached whatever had become of them. When none could be sent, an `error` with the cause follows the summary. An older gotwampd does not count them, and has 0
- `not_sent_too_large` counts the packets that this host refused to send because they exceed the MTU of its interface, which only happens with `--dont-fragment`, and `not_sent_mtu` is that MTU in octets of the IP packet (0 when nothing was refused, or it is not known). They are in `sent` and in `lost`: `lost` less `not_sent_too_large` were lost on the way. An older gotwampd refuses nothing, and has 0 in both
- `quality` says of each metric whether it is `usable`, with the `reasons` when it is not ([SPEC §7.7](../SPEC.md#77-result-quality-and-thresholds)). A metric with fewer samples than `--min-samples` is not usable, and neither are one-way delays without synchronized clocks. `one_way` has the clock error that both ends told (`error_bound`)

### Thresholds

With `--fail-on`, the summary has `thresholds`: the `outcome` of the test, and that of each condition. The statuses 5 and 6 of a `ping` say the same.

<!-- example: ping-thresholds -->
`gotwamp ping --json -c 2 -i 10ms --fail-on 'loss>1%,rtt.max>1ns,fwd_delay.p95>5ms' --accuracy-budget 1ns 192.0.2.10` has exit status 5. The `thresholds` of its summary:

```json
{
  "outcome": "THRESHOLD_OUTCOME_BREACHED",
  "conditions": [
    {
      "condition": "loss\u003e1%",
      "metric": "loss",
      "outcome": "THRESHOLD_OUTCOME_PASSED",
      "value": 0,
      "limit": 0.01,
      "unit": "THRESHOLD_UNIT_RATIO",
      "reasons": []
    },
    {
      "condition": "rtt.max\u003e1ns",
      "metric": "rtt.max",
      "outcome": "THRESHOLD_OUTCOME_BREACHED",
      "value": 0.000027536,
      "limit": 1e-9,
      "unit": "THRESHOLD_UNIT_SECONDS",
      "reasons": []
    },
    {
      "condition": "fwd_delay.p95\u003e5ms",
      "metric": "fwd_delay.p95",
      "outcome": "THRESHOLD_OUTCOME_NOT_EVALUATED",
      "limit": 0.005,
      "unit": "THRESHOLD_UNIT_SECONDS",
      "reasons": [
        "QUALITY_REASON_ACCURACY_BUDGET_EXCEEDED"
      ]
    }
  ]
}
```

- `outcome` is `THRESHOLD_OUTCOME_BREACHED` if any condition is met, else `THRESHOLD_OUTCOME_NOT_EVALUATED` if any could not be evaluated, else `THRESHOLD_OUTCOME_PASSED`
- `\u003e` is how `--json` writes `>`: a JSON reader turns it back
- `value` and `limit` are in the `unit`: a loss of 1% is `0.01`, 5ms are `0.005`. `value` is absent when the condition was not evaluated, and `reasons` then says why
- The summaries of the monitoring sessions have the same fields (`thresholds` of [the configuration](config.md#thresholds)); their commands do not change their exit status for them

### Comparisons

`--compare` measures 2 to 8 values of the DSCP or of the padding in one test ([SPEC §7.7.1](../SPEC.md#771-comparisons)). Its events differ in this:

- There is a `started` for each value, whose `spec` has the value and its share of the packets. `started`, `packet`, `lost` and `error` have the `row` that they belong to, counted from 0 in the order of the values
- `comparison` comes at the end in place of `summary`. In Full, its `control_connections` is 1 when the server took all values on one control connection. Otherwise each value had one, and `control_separate` has what the server answered; it is empty in the first case. In Light they are 0 and empty. A value that cannot be set up ends the test with an `error` instead, before any packet is sent. One that fails later has its `error` in the `rows`, and an `error` event follows
- Each of the `rows` has a complete `summary` with `quality` and `thresholds`, and `dscp_received`: the DSCP that the replies arrived with. The DSCP that the reflector received is `dscp_reflected` of the summary (`--dscp-ecn`, or the STAMP TLV)

With `--dont-fragment`, a value of the padding that this host's interface does not take has its packets in `not_sent_too_large` and `not_sent_mtu` of its `summary`; one that the path drops has them in `lost` only ([Finding the path MTU](troubleshooting.md#finding-the-path-mtu)).

Below, the path drops large packets. The first value is the baseline, here no padding, and a condition such as `rtt.p95>baseline+5ms` compares the others with it.

<!-- example: ping-comparison -->
`gotwamp ping --output jsonl -q --light -c 6 --compare padding=0,1400 --fail-on 'loss>1%,rtt.p95>baseline+5ms' 192.0.2.10` has exit status 5. Its last line, without the `spec` and with a part of each `summary`:

```json
{
  "comparison": {
    "rows": [
      {
        "value": 0,
        "summary": {
          "sent": 3,
          "received": 3,
          "lost": 0,
          "loss_ratio": 0,
          "rtt": {
            "min": "0.000075243s",
            "mean": "0.000088847s",
            "median": "0.000082153s",
            "max": "0.000109145s",
            "p95": "0.000106446s",
            "p99": "0.000108605s",
            "stddev": "0.000017915s",
            "samples": 3
          },
          "thresholds": {
            "outcome": "THRESHOLD_OUTCOME_PASSED",
            "conditions": [
              {
                "condition": "loss\u003e1%",
                "metric": "loss",
                "outcome": "THRESHOLD_OUTCOME_PASSED",
                "value": 0,
                "limit": 0.01,
                "unit": "THRESHOLD_UNIT_RATIO",
                "reasons": []
              }
            ]
          }
        },
        "dscp_received": {
          "count": "3",
          "mode": 0,
          "other": "0"
        }
      },
      {
        "value": 1400,
        "summary": {
          "sent": 3,
          "received": 0,
          "lost": 3,
          "loss_ratio": 1,
          "rtt": {
            "samples": 0
          },
          "thresholds": {
            "outcome": "THRESHOLD_OUTCOME_BREACHED",
            "conditions": [
              {
                "condition": "loss\u003e1%",
                "metric": "loss",
                "outcome": "THRESHOLD_OUTCOME_BREACHED",
                "value": 1,
                "limit": 0.01,
                "unit": "THRESHOLD_UNIT_RATIO",
                "reasons": []
              },
              {
                "condition": "rtt.p95\u003ebaseline+5ms",
                "metric": "rtt.p95",
                "outcome": "THRESHOLD_OUTCOME_NOT_EVALUATED",
                "limit": 0.005,
                "unit": "THRESHOLD_UNIT_SECONDS",
                "reasons": [
                  "QUALITY_REASON_NO_REPLIES"
                ],
                "baseline": 0.000106446
              }
            ]
          }
        }
      }
    ],
    "sent": 6,
    "received": 3,
    "lost": 3,
    "aborted": false,
    "outcome": "THRESHOLD_OUTCOME_BREACHED",
    "control_connections": 0,
    "control_separate": ""
  },
  "session": "",
  "run_id": "01MAVH4HPRA9VG68D8CBMCYTZP"
}
```

- `outcome` is breached if a condition of any row is, else not evaluated if any was not or a row has no results, else passed. The exit statuses 5 and 6 say the same. Status 1 means that no row got a reply, or that a row failed on the sending host, and 4 that one failed at the peer
- `value` of a relative condition is the row less the `baseline`: a negative one is better than the baseline. The baseline itself has only the other conditions
- A row without enough samples is not evaluated, with the reason, and never passes. When the baseline is that row, the reason is `QUALITY_REASON_BASELINE_UNUSABLE`

### Lost packets

<!-- example: ping-lost -->
`gotwamp ping --output jsonl --light -c 2 192.0.2.10`, when only the first packet is answered, has exit status 0. The line of the lost packet:

```json
{
  "lost": {
    "seq": 1,
    "t1": "2026-12-26T15:59:54.899989267Z"
  },
  "session": "",
  "run_id": "01MASH9009KV4PN3SQCY848RYS"
}
```

When no reply arrives, the statistics of the summary have no values, only `"samples": 0`.

<!-- example: ping-no-reply -->
`gotwamp ping --json --light -c 2 192.0.2.10` then has exit status 1. The `rtt` of its summary:

```json
{
  "samples": 0
}
```

### Extensions that the server does not offer

An extension that was asked for and is not offered does not fail the test: it runs without it. `skipped` names it, and a warning is on stderr.

<!-- example: ping-fallback -->
`gotwamp ping --json --isc --symmetrical 192.0.2.10`, with a server that has no extensions, has exit status 0. The `negotiation` of `started` and `summary`:

```json
{
  "state": "NEGOTIATION_STATE_NEGOTIATED",
  "offered_modes": 15,
  "offered_security_modes": [
    "SECURITY_MODE_UNAUTHENTICATED",
    "SECURITY_MODE_AUTHENTICATED",
    "SECURITY_MODE_ENCRYPTED",
    "SECURITY_MODE_MIXED"
  ],
  "offered_extensions": [],
  "security": "SECURITY_MODE_UNAUTHENTICATED",
  "extensions": [],
  "skipped": [
    "EXTENSION_INDIVIDUAL_SESSION_CONTROL",
    "EXTENSION_SYMMETRICAL_SIZE"
  ],
  "assumed": []
}
```

With `--require-extension` the same server makes the run fail before any test packet is sent.

<!-- example: ping-required -->
`gotwamp ping --json --require-extension symmetrical_size 192.0.2.10` has exit status 4:

```json
{
  "events": [
    {
      "error": {
        "stage": "RUN_STAGE_GREETING",
        "message": "extension not offered: test requires symmetrical-size, server offers unauthenticated|authenticated|encrypted|mixed",
        "accept": 0,
        "reason": "RUN_ERROR_REASON_EXTENSION_NOT_OFFERED"
      },
      "session": "",
      "run_id": "01MASH9146ARVVM3JNJ7GGDMK5"
    }
  ]
}
```

In TWAMP Light nothing is negotiated. `assumed` lists what the options say of the reflector, and nobody confirmed it.

<!-- example: ping-light -->
`gotwamp ping --json --light --dscp-ecn 192.0.2.10` has exit status 0. The `negotiation` of `started` and `summary`:

```json
{
  "state": "NEGOTIATION_STATE_CONFIGURED",
  "offered_security_modes": [],
  "offered_extensions": [],
  "security": "SECURITY_MODE_UNSPECIFIED",
  "extensions": [],
  "skipped": [],
  "assumed": [
    "ASSUMPTION_DSCP_ECN_MONITORING"
  ]
}
```

### A STAMP test with TLVs

`stamp` of the `summary` tells what the replies said about STAMP. `authenticated` tells whether the run used the authenticated mode of STAMP (`--stamp-authenticated`). `tlvs` counts the replies by what became of each TLV of the test packets: those that the test asked with (`--stamp-tlv`), the HMAC TLV and the padding. The other fields are what the last reply with that TLV held. The `packet` events have a `stamp` object too when the test packets have a TLV, and the padding is one. The DSCP and ECN of the Class of Service TLV are in `dscp_reflected`, as with `--dscp-ecn`. [SPEC §6.7](../SPEC.md#67-stamp-rfc-8762--rfc-8972) describes the TLVs.

<!-- example: ping-stamp -->
`gotwamp ping --json -q --light --stamp --ssid 7 --stamp-tlv location,timestamp_information,class_of_service,direct_measurement,follow_up_telemetry 192.0.2.10` has exit status 0. The `stamp` of the `summary`:

```json
{
  "authenticated": false,
  "tlvs": [
    {
      "tlv": "STAMP_TLV_LOCATION",
      "answered": "2",
      "not_understood": "0",
      "malformed": "0",
      "not_verified": "0",
      "missing": "0"
    },
    {
      "tlv": "STAMP_TLV_TIMESTAMP_INFORMATION",
      "answered": "2",
      "not_understood": "0",
      "malformed": "0",
      "not_verified": "0",
      "missing": "0"
    },
    {
      "tlv": "STAMP_TLV_CLASS_OF_SERVICE",
      "answered": "2",
      "not_understood": "0",
      "malformed": "0",
      "not_verified": "0",
      "missing": "0"
    },
    {
      "tlv": "STAMP_TLV_DIRECT_MEASUREMENT",
      "answered": "2",
      "not_understood": "0",
      "malformed": "0",
      "not_verified": "0",
      "missing": "0"
    },
    {
      "tlv": "STAMP_TLV_FOLLOW_UP_TELEMETRY",
      "answered": "2",
      "not_understood": "0",
      "malformed": "0",
      "not_verified": "0",
      "missing": "0"
    },
    {
      "tlv": "STAMP_TLV_EXTRA_PADDING",
      "answered": "2",
      "not_understood": "0",
      "malformed": "0",
      "not_verified": "0",
      "missing": "0"
    }
  ],
  "ssid_not_returned": "0",
  "location": {
    "destination": {
      "address": "127.0.0.1",
      "port": 35007,
      "control_port": 0
    },
    "source": {
      "address": "127.0.0.1",
      "port": 52994,
      "control_port": 0
    },
    "source_mac": ""
  },
  "location_changes": "0",
  "timestamp_information": {
    "sync_source_in": "STAMP_SYNC_SOURCE_UNSPECIFIED",
    "timestamp_in": "STAMP_TIMESTAMP_METHOD_SW_LOCAL",
    "sync_source_out": "STAMP_SYNC_SOURCE_UNSPECIFIED",
    "timestamp_out": "STAMP_TIMESTAMP_METHOD_SW_LOCAL"
  },
  "reply_dscp_refused": "0",
  "reply_dscp_remarked": "0",
  "reply_ce": "0",
  "direct_measurement": {
    "sender_tx": 2,
    "reflector_rx": 2,
    "reflector_tx": 2
  },
  "follow_up_telemetry": {
    "reflector_seq": 0,
    "sent_at": "2026-12-27T01:13:12.769588079Z",
    "method": "STAMP_TIMESTAMP_METHOD_SW_LOCAL"
  }
}
```

### A refused connection

<!-- example: ping-refused -->
`gotwamp ping --json 192.0.2.10`, with nothing on the control port, has exit status 4:

```json
{
  "events": [
    {
      "error": {
        "stage": "RUN_STAGE_CONNECT",
        "message": "dial tcp 127.0.0.1:41045: connect: connection refused",
        "accept": 0,
        "reason": "RUN_ERROR_REASON_CONNECT_FAILED"
      },
      "session": "",
      "run_id": "01MASH9243ET86N3QS81T509CM"
    }
  ]
}
```

`accept` is the Accept value of the server when `reason` is `RUN_ERROR_REASON_REJECTED`, and 0 otherwise.

### A test before it runs

`--dry-run` resolves the parameters as the run would and prints them. It opens no connection to the target, sends no packet and looks up no name. Without `--direct` it asks gotwampd, whose `sender.defaults` apply; an older gotwampd that cannot tell makes it fail with exit status 4 and does not run the test either.

`warnings` names the settings of the request that have no effect ([config.md](config.md#settings-without-effect)), one sentence each, for people. stderr has them as well. Without `--dry-run` they are on stderr only. The list is empty when an older gotwampd answers, which does not know them.

`sources` says where each value that is not the built-in default comes from: `PARAMETER_ORIGIN_REQUEST` (the command line), `PARAMETER_ORIGIN_DERIVED` (it follows from another parameter), `PARAMETER_ORIGIN_PROFILE` (the [peer profile](#peer-profiles) that `spec.profile` names) or `PARAMETER_ORIGIN_SENDER_DEFAULTS` (the configuration of gotwampd). `spec` is a complete `spec` as in the `started` event of the first example, and is left out here.

<!-- example: ping-dry-run -->
`gotwamp ping --json --dry-run --require-extension symmetrical_size -c 5 192.0.2.10`, with a `ttl` in `sender.defaults`, has exit status 0:

```json
{
  "sources": [
    {
      "parameter": "target",
      "origin": "PARAMETER_ORIGIN_REQUEST"
    },
    {
      "parameter": "count",
      "origin": "PARAMETER_ORIGIN_REQUEST"
    },
    {
      "parameter": "ttl",
      "origin": "PARAMETER_ORIGIN_SENDER_DEFAULTS"
    },
    {
      "parameter": "extensions",
      "origin": "PARAMETER_ORIGIN_DERIVED"
    },
    {
      "parameter": "require_extensions",
      "origin": "PARAMETER_ORIGIN_REQUEST"
    }
  ]
}
```

What the peer supports cannot be known without asking it, so there is no `negotiation`.

## Monitoring sessions

`last_summary` is the last `summary` in the shape shown for `ping`, and stays when a later run fails. `last_error` is there while the last run is a failed one.

<!-- example: session-show -->
`gotwamp session show --json osaka`, whose target refuses the connection, has exit status 0:

```json
{
  "spec": {
    "name": "osaka",
    "spec": {
      "target": "127.0.0.1",
      "mode": "MODE_FULL",
      "profile": "",
      "ipv": "ADDRESS_FAMILY_AUTO",
      "source_address": "",
      "interface": "",
      "control_port": 45073,
      "receiver_port": 0,
      "sender_port": 0,
      "count": 2,
      "interval": "0.010s",
      "interval_distribution": "INTERVAL_DISTRIBUTION_FIXED",
      "timeout": "0.100s",
      "padding": 27,
      "padding_fill": "PADDING_FILL_AUTO",
      "dscp": 0,
      "ttl": 255,
      "dont_fragment": false,
      "security": "SECURITY_MODE_UNAUTHENTICATED",
      "control_timeout": "15s",
      "max_pbkdf2_count": 32768,
      "compat": {
        "zero_addresses": false,
        "start_time": "START_TIME_ZERO",
        "accept_alternate_port": true,
        "tolerate_zero_multiplier": true,
        "control_dscp": 0,
        "end_delay": "0s",
        "sender_port_range": {
          "first": 49152,
          "last": 57343
        },
        "reflector_sequence": "REFLECTOR_SEQUENCE_STATEFUL"
      },
      "dscp_ecn_monitoring": false,
      "key_id": "",
      "extensions": [],
      "octets_to_reflect": 0,
      "padding_to_reflect": 0,
      "stamp": false,
      "ssid": 0,
      "stamp_tlvs": [],
      "stamp_authenticated": false,
      "stamp_hmac_tlv": false,
      "stamp_zero_ssid": "STAMP_ZERO_SSID_CONTINUE",
      "require_extensions": [],
      "timestamp_format": "TIMESTAMP_FORMAT_NTP",
      "thresholds": "",
      "min_samples": 1,
      "accuracy_budget": "0s"
    },
    "schedule": {
      "type": "SCHEDULE_TYPE_PERIODIC",
      "frequency": "2s",
      "jitter": "0s"
    },
    "labels": {},
    "control_group": ""
  },
  "state": "SESSION_STATE_RUNNING",
  "source": "SESSION_SOURCE_API",
  "last_error": {
    "stage": "RUN_STAGE_CONNECT",
    "message": "connect: dial tcp 127.0.0.1:45073: connect: connection refused",
    "accept": 0,
    "reason": "RUN_ERROR_REASON_CONNECT_FAILED"
  },
  "running": false,
  "runs_ok": "0",
  "runs_failed": "1",
  "runs_skipped": "0",
  "last_run_at": "2026-12-27T06:40:02.095529410Z"
}
```

`session list` has the same objects in `sessions`. This one has no result yet: it has neither `last_summary`, `last_error` nor `last_run_at`. Of its `spec`, only the target is shown here.

<!-- example: session-list -->
`gotwamp session list --json` has exit status 0:

```json
{
  "sessions": [
    {
      "spec": {
        "name": "tokyo",
        "spec": {
          "target": "127.0.0.1"
        },
        "schedule": {
          "type": "SCHEDULE_TYPE_CONTINUOUS",
          "window": "3600s"
        },
        "labels": {},
        "control_group": ""
      },
      "state": "SESSION_STATE_RUNNING",
      "source": "SESSION_SOURCE_API",
      "running": true,
      "runs_ok": "0",
      "runs_failed": "0",
      "runs_skipped": "0"
    }
  ],
  "sessions_total": 1,
  "next_page_token": ""
}
```

`session remove` prints an empty object.

<!-- example: session-remove -->
`gotwamp session remove --json osaka` has exit status 0:

```json
{}
```

`stats` prints the kept summaries, oldest first. Failed runs are not among them. Each summary has all fields of the `summary` event; most are left out here.

<!-- example: stats -->
`gotwamp stats --json tokyo` has exit status 0:

```json
{
  "summaries": [
    {
      "session": "tokyo",
      "run_id": "01MASH92478VENNFX1B3NGK6YZ",
      "started_at": "2026-12-26T15:59:57.064273549Z",
      "ended_at": "2026-12-26T15:59:57.074726247Z",
      "sent": 2,
      "received": 2,
      "lost": 0,
      "loss_ratio": 0,
      "kind": "SUMMARY_KIND_RUN"
    }
  ]
}
```

`watch` prints the events of the sessions, with their names. `packet` and `lost` events come only with `--packets`, and `started` events not at all.

<!-- example: watch -->
`gotwamp watch --json osaka`, interrupted after the first line, has exit status 130:

```json
{
  "error": {
    "stage": "RUN_STAGE_CONNECT",
    "message": "connect: dial tcp 127.0.0.1:32887: connect: connection refused",
    "accept": 0,
    "reason": "RUN_ERROR_REASON_CONNECT_FAILED"
  },
  "session": "osaka",
  "run_id": "01MASH942WKQFPG2RFWYQ5MNYV"
}
```

## gotwampd and its reflector

<!-- example: status -->
`gotwamp status --json` has exit status 0:

```json
{
  "version": "v0.9.0",
  "commit": "5d15731",
  "go_version": "go1.27.5",
  "started_at": "2026-12-27T01:11:54.584086710Z",
  "uptime": "3.268697765s",
  "sender_enabled": true,
  "reflector_enabled": true,
  "timestamping_mode": "TIMESTAMPING_MODE_KERNEL",
  "clock": {
    "synchronized": true,
    "max_error": "0.000100s",
    "source": "CLOCK_SYNC_SOURCE_CONFIG"
  },
  "session_count": 1,
  "config_path": "",
  "store": {
    "backend": "memory",
    "path": "",
    "results_written": "0",
    "results_dropped": "0",
    "results_failed": "0"
  },
  "hardware_timestamps_rejected": "0",
  "access": {
    "level": "ACCESS_LEVEL_FULL"
  }
}
```

`otlp` and `jsonl` are absent when the exporter is off.

The lists in the next two examples are shortened to one entry each.

<!-- example: reflector-status -->
`gotwamp reflector status --json` has exit status 0:

```json
{
  "enabled": true,
  "listeners": [
    {
      "kind": "REFLECTOR_KIND_LIGHT",
      "address": "127.0.0.1:43796",
      "packets_received": "3",
      "packets_reflected": "3",
      "interface": ""
    }
  ],
  "control_connections_active": 1,
  "control_connections_accepted": "3",
  "control_connections_rejected": "0",
  "full_sessions_active": 1,
  "light_flows_active": 2,
  "light_flows_overflow": "0",
  "counters": [
    {
      "kind": "REFLECTOR_KIND_LIGHT",
      "packets_received": "3",
      "packets_reflected": "3",
      "dropped": [
        {
          "reason": "DROP_REASON_ACL",
          "count": "0"
        }
      ]
    }
  ]
}
```

<!-- example: reflector-sessions -->
`gotwamp reflector sessions --json` has exit status 0:

```json
{
  "full_sessions": [
    {
      "sid": "fwAAAe7axZOdpaeAiBs5zg==",
      "control_peer": {
        "address": "127.0.0.1",
        "port": 47510,
        "control_port": 0
      },
      "sender": {
        "address": "127.0.0.1",
        "port": 55285,
        "control_port": 0
      },
      "reflector": {
        "address": "127.0.0.1",
        "port": 23744,
        "control_port": 0
      },
      "state": "FULL_SESSION_STATE_ACTIVE",
      "padding": 27,
      "dscp": 0,
      "timeout": "0.100s",
      "accepted_at": "2026-12-26T23:00:35.615808934Z",
      "packets_received": "1",
      "packets_reflected": "1",
      "last_received_at": "2026-12-26T23:00:35.616141352Z",
      "security": "SECURITY_MODE_UNAUTHENTICATED"
    }
  ],
  "light_flows": [
    {
      "source": {
        "address": "127.0.0.1",
        "port": 53201,
        "control_port": 0
      },
      "destination": {
        "address": "127.0.0.1",
        "port": 43238,
        "control_port": 0
      },
      "next_seq": 1,
      "packets_received": "1",
      "packets_reflected": "1",
      "first_received_at": "2026-12-26T23:00:32.426640450Z",
      "last_received_at": "2026-12-26T23:00:32.426640450Z",
      "interface": "",
      "ssid": 0
    }
  ],
  "full_sessions_total": 1,
  "light_flows_total": 2,
  "next_page_token": ""
}
```

`version` prints the version of `gotwamp` itself and needs no gotwampd. That of gotwampd is in `status`.

<!-- example: version -->
`gotwamp version --json` has exit status 0:

```json
{
  "commit": "5d15731",
  "go_version": "go1.27.5",
  "version": "v0.9.0"
}
```

## Configuration

`problems` and `warnings` are left out when there are none.

<!-- example: config-valid -->
`gotwamp config validate --json -f gotwampd.yaml` has exit status 0:

```json
{
  "file": "/tmp/example/gotwampd.yaml",
  "valid": true
}
```

<!-- example: config-invalid -->
`gotwamp config validate --json -f gotwampd.yaml`, with a wrong value in the file, has exit status 2:

```json
{
  "file": "/tmp/example/gotwampd.yaml",
  "valid": false,
  "problems": [
    "reflector.ttl: 0 is out of range 1-255"
  ]
}
```

<!-- example: config-reload -->
`gotwamp config reload --json` has exit status 0:

```json
{
  "sessions_added": [
    "osaka"
  ],
  "sessions_removed": [],
  "sessions_updated": [],
  "sessions_unchanged": 1,
  "warnings": []
}
```

### The resolved configuration

`config resolve` prints the configuration as gotwampd uses it, with every default and with the parameters that each session inherits. Its keys are those of the [configuration file](config.md), so gotwampd accepts the output as a file, but for the redacted values below. It differs from the API messages: durations are in the syntax of the file (`100ms`), and an enum value is the word that the file uses. Header values of `export.otlp.headers` read `(redacted)`. Keys files are named and not read. Warnings are on stderr; an invalid file leaves stdout empty, with the problems on stderr and exit status 2.

<!-- example: config-resolve -->
`gotwamp config resolve --json -f gotwampd.yaml` has exit status 0. The first session of `sender.sessions`, for which the file has only a name, a target and a schedule:

```json
{
  "name": "tokyo",
  "target": "192.0.2.10",
  "ipv": "auto",
  "source": "",
  "control_group": "",
  "schedule": {
    "type": "periodic",
    "frequency": "1m0s",
    "jitter": "30s",
    "window": "0s"
  },
  "labels": {},
  "profile": "",
  "mode": "full",
  "control_port": 862,
  "receiver_port": 0,
  "sender_port": 0,
  "sender_port_range": "49152-57343",
  "interface": "",
  "count": 100,
  "interval": "100ms",
  "interval_distribution": "fixed",
  "timeout": "2s",
  "padding": 27,
  "padding_fill": "auto",
  "dscp": 0,
  "ttl": 255,
  "dont_fragment": false,
  "control_timeout": "15s",
  "max_pbkdf2_count": 32768,
  "control_dscp": 0,
  "end_delay": "0s",
  "zero_addresses": false,
  "start_time": "zero",
  "accept_alternate_port": true,
  "tolerate_zero_multiplier": true,
  "tx_timestamp_wait": "1ms",
  "reflector_sequence": "stateful",
  "dscp_ecn_monitoring": false,
  "security": "unauthenticated",
  "key_id": "",
  "extensions": [],
  "require_extensions": [],
  "octets_to_reflect": 0,
  "padding_to_reflect": 0,
  "stamp": false,
  "ssid": 0,
  "stamp_tlvs": [],
  "stamp_reply_dscp": "",
  "stamp_authenticated": false,
  "stamp_hmac_tlv": false,
  "stamp_zero_ssid": "continue",
  "timestamp_format": "ntp",
  "thresholds": "",
  "min_samples": 1,
  "accuracy_budget": "0s"
}
```

## Peer profiles

`profile list` and `profile show NAME` print the [peer profiles](../SPEC.md#114-peer-profiles) that are in this `gotwamp`. They need no gotwampd. An unknown name is exit status 2.

- `verified` has the releases of the peer that passed a recorded test, by the role of gotwamp in that test. Two empty lists mean that the profile comes from documentation
- `mode` and `defaults` are what the profile sets. `mode` and `constraints` are what it insists on: `allow` has values and ranges of numbers, and for a key that is a list the entries it may have
- `reflector` is advice for the configuration of gotwampd, for tests that the peer sends. No profile applies it
- `evidence` names records of [evidence.yaml](../conformance/evidence.yaml). An `outcome` of `fail` is a limit of the peer that a test showed
- `value` has the type of its key: a string, a number or a boolean

Every list is shortened to one entry in the examples.

<!-- example: profile-list -->
`gotwamp profile list --json` has exit status 0:

```json
{
  "profiles": [
    {
      "name": "twamp-light",
      "version": 1,
      "summary": "getCUJO/twamp-light server, TWAMP Light",
      "mode": "light",
      "verified": {
        "sender": [
          "1.4.4"
        ],
        "reflector": [
          "1.4.4"
        ]
      }
    }
  ]
}
```

<!-- example: profile-show -->
`gotwamp profile show --json twamp-light` has exit status 0:

```json
{
  "name": "twamp-light",
  "version": 1,
  "summary": "getCUJO/twamp-light server, TWAMP Light",
  "peer": {
    "implementation": "getCUJO/twamp-light (twamp-light-server)",
    "platform": "Linux",
    "releases": "1.4.4 is tested"
  },
  "mode": "light",
  "defaults": [
    {
      "key": "reflector_sequence",
      "value": "copy_sender",
      "reason": "the server copies the Sender Sequence Number, so the loss cannot be split by direction",
      "source": [
        "SPEC §11.1"
      ]
    }
  ],
  "constraints": [
    {
      "key": "padding",
      "allow": [
        "27-1458"
      ],
      "reason": "the server cuts its reply to the length of the request, and one below 41 octets is not valid; it ignores payloads above 1472 octets",
      "source": [
        "SPEC §11.1"
      ]
    }
  ],
  "reflector": [
    {
      "key": "reflector.light.sequence",
      "value": "copy_sender",
      "reason": "in its raw and clockcorrected formats the client pairs replies by the Reflector Sequence Number, which goes on counting when a run reuses the source port within flow_timeout",
      "source": [
        "CMP-10"
      ]
    }
  ],
  "evidence": [
    {
      "id": "twamplight-sender",
      "peer": "getCUJO twamp-light-server",
      "version": "1.4.4",
      "direction": "gotwamp-to-peer",
      "date": "2026-12-26",
      "outcome": "pass"
    }
  ],
  "notes": [
    "The server listens on UDP port 443 unless its -P says otherwise: give that port with receiver_port (--port)"
  ],
  "not_verified": [
    "Any release other than 1.4.4"
  ],
  "verified": {
    "sender": [
      "1.4.4"
    ],
    "reflector": [
      "1.4.4"
    ]
  }
}
```

`config resolve` marks the values that a profile sets with comments in its YAML form; its JSON form has the values only.

## What an installation supports

`capabilities` sends nothing to any peer. Its parts:

- `local`: what this `gotwamp` supports without gotwampd, that is, with `ping --direct`
- `commands`, `profiles` (the [peer profiles](#peer-profiles)), `output_formats`, `exit_statuses`: how to use it
- `daemon`: `state` is `known`, with the `capabilities` of gotwampd, or `not_known`, with the reason in `error`. That gotwampd cannot be reached is not an error of this command
- `peers`: always `not_known`. What a peer supports is in the `negotiation` of a run against it

In `daemon.capabilities`, `enabled` and `offered` say what the configuration turns on; `offered` is absent in `local`, which has no server. `access` is what this client may do, and the bounds of delegated tests ([Delegated tests](config.md#delegated-tests)). In `timestamping`, `AVAILABILITY_UNKNOWN` means that gotwampd did not try, and `detail` says why.

Every list is shortened to one entry in the examples.

<!-- example: capabilities -->
`gotwamp capabilities --json` has exit status 0:

```json
{
  "local": {
    "version": "v0.9.0",
    "commit": "5d15731",
    "go_version": "go1.27.5",
    "platform": "linux/amd64",
    "api_version": "gotwamp.v1",
    "roles": [
      {
        "role": "TWAMP_ROLE_CONTROL_CLIENT",
        "modes": [
          "MODE_FULL"
        ],
        "enabled": true
      }
    ],
    "security_modes": [
      {
        "mode": "SECURITY_MODE_UNAUTHENTICATED",
        "name": "unauthenticated",
        "modes_bit": 0,
        "rfc": 4656
      }
    ],
    "extensions": [
      {
        "extension": "EXTENSION_INDIVIDUAL_SESSION_CONTROL",
        "name": "individual_session_control",
        "modes_bit": 4,
        "rfc": 5938
      }
    ],
    "stamp": {
      "base": true,
      "ssid": true,
      "authenticated": true,
      "tlvs": true,
      "sender_tlvs": [
        "STAMP_TLV_EXTRA_PADDING"
      ],
      "reflector_tlvs": []
    },
    "timestamping": [
      {
        "mode": "TIMESTAMPING_MODE_USERSPACE",
        "availability": "AVAILABILITY_AVAILABLE",
        "detail": ""
      }
    ],
    "stores": [],
    "exporters": [],
    "run_error_reasons": [
      "RUN_ERROR_REASON_UNSPECIFIED"
    ]
  },
  "commands": [
    {
      "command": "gotwamp capabilities",
      "summary": "Show what this gotwamp and gotwampd support"
    }
  ],
  "profiles": [
    "cisco-ios-xe"
  ],
  "output_formats": [
    "table"
  ],
  "exit_statuses": [
    {
      "code": 0,
      "name": "ok",
      "meaning": "success; for ping, at least one reply arrived"
    }
  ],
  "daemon": {
    "state": "known",
    "capabilities": {
      "version": "v0.9.0",
      "commit": "5d15731",
      "go_version": "go1.27.5",
      "platform": "linux/amd64",
      "api_version": "gotwamp.v1",
      "roles": [
        {
          "role": "TWAMP_ROLE_CONTROL_CLIENT",
          "modes": [
            "MODE_FULL"
          ],
          "enabled": true
        }
      ],
      "security_modes": [
        {
          "mode": "SECURITY_MODE_UNAUTHENTICATED",
          "name": "unauthenticated",
          "modes_bit": 0,
          "rfc": 4656,
          "offered": true
        }
      ],
      "extensions": [
        {
          "extension": "EXTENSION_INDIVIDUAL_SESSION_CONTROL",
          "name": "individual_session_control",
          "modes_bit": 4,
          "rfc": 5938,
          "offered": true
        }
      ],
      "stamp": {
        "base": true,
        "ssid": true,
        "authenticated": true,
        "tlvs": true,
        "sender_tlvs": [
          "STAMP_TLV_EXTRA_PADDING"
        ],
        "reflector_tlvs": [
          "STAMP_TLV_EXTRA_PADDING"
        ]
      },
      "timestamping": [
        {
          "mode": "TIMESTAMPING_MODE_USERSPACE",
          "availability": "AVAILABILITY_AVAILABLE",
          "detail": ""
        }
      ],
      "stores": [
        {
          "name": "memory",
          "enabled": true
        }
      ],
      "exporters": [
        {
          "name": "prometheus",
          "enabled": false
        }
      ],
      "run_error_reasons": [
        "RUN_ERROR_REASON_UNSPECIFIED"
      ],
      "access": {
        "level": "ACCESS_LEVEL_FULL"
      }
    }
  },
  "peers": {
    "state": "not_known",
    "detail": "what a peer supports is known only once a run negotiates it: see negotiation in the results"
  }
}
```

<!-- example: capabilities-daemon-unknown -->
`gotwamp capabilities --json`, without a gotwampd, has exit status 0 too. Its `daemon`:

```json
{
  "state": "not_known",
  "error": "cannot connect to gotwampd at /tmp/example/gotwampd.sock: connection error: desc = \"transport: Error while dialing: dial unix /tmp/example/gotwampd.sock: connect: no such file or directory\""
}
```

## Fields that can be absent

In the messages of the API that the commands print. Fields that are not in the table are always there, except that an event has only one of its kinds.

| Message | Fields | Absent when |
|------|------|------|
| `TestEvent` | `row` | The test is no comparison, and in the event `comparison` |
| `ComparisonSummary` | `outcome` | The test has no thresholds |
| `ComparisonRow` | `summary` | The row failed before it had results |
| `ComparisonRow` | `error` | The row did not fail |
| `ComparisonRow` | `dscp_received` | No reply arrived, or the kernel did not tell the TOS octet of any |
| `PacketResult` | `rtt`, `rtt_raw`, `fwd_delay`, `rev_delay`, `reflector_delay`, `clock_offset_hint` | The timestamps are in a format that gotwamp cannot convert |
| `PacketResult` | `dscp_reflected`, `ecn_reflected` | The reply did not carry them (RFC 7750, or the STAMP Class of Service TLV) |
| `PacketResult` | `ecn_received` | The kernel did not tell the TOS octet of the reply. `dscp_received` is then 0 |
| `PacketResult` | `stamp` | The test sent no STAMP packets, or packets without a TLV: `padding` 0 and no `stamp_tlvs` |
| `StampReply` | `location`, `timestamp_information`, `reply_dscp_refused`, `direct_measurement`, `follow_up_telemetry` | The reflector did not answer the TLV (`tlvs` has the status), or had nothing to report in the Follow-Up Telemetry TLV |
| `StampLocation` | `destination`, `source` | The reflector did not report that end |
| `StampFollowUp` | `sent_at` | gotwamp cannot convert the timestamp |
| `ErrorEstimate` | `error` | The Multiplier is 0, so the error is unknown |
| `DelayStats` | `min`, `mean`, `median`, `max`, `p95`, `p99`, `stddev` | There are no samples |
| `JitterStats` | `pdv_rtt_p95`, `pdv_rtt_p99`, `pdv_rtt_p999`, `rtt_stddev`, `jitter_p95_p50` | No reply could be used |
| `JitterStats` | `jitter_rfc3550` | Fewer than two replies could be used, as in `ping -c 1`: one has no variation |
| `JitterStats` | `ipdv_rtt_mean`, `ipdv_rtt_max`, `ipdv_rtt_p95`, `ipdv_fwd_mean`, `ipdv_fwd_max`, `ipdv_fwd_p95`, `ipdv_rev_mean`, `ipdv_rev_max`, `ipdv_rev_p95` | No two packets in a row were answered |
| `HopStats` | `fwd_min`, `fwd_max`, `fwd` | No reply arrived, or the reflector reported a TTL larger than the one sent, such as 255 for one that it cannot read; also 0 hops from an older gotwampd |
| `HopStats` | `rev_min`, `rev_max`, `rev` | No reply arrived, or the kernel did not tell the TTL of any; also 0 hops from an older gotwampd |
| `RunSummary` | `dscp_reflected` | No reply carried DSCP and ECN (RFC 7750, or the STAMP Class of Service TLV) |
| `RunSummary` | `stamp` | The test sent no STAMP packets, or not known: the result was stored by a version that did not record it, or comes from an older gotwampd |
| `StampSummary` | `location`, `timestamp_information`, `direct_measurement`, `follow_up_telemetry` | No reply had it |
| `RunSummary` | `replies_discarded` | Not known: it comes from an older gotwampd |
| `RunSummary` | `timestamps` | Not known: the result was stored by a version that did not record the timestamp formats, or comes from an older gotwampd |
| `TimestampInfo` | `tai_offset` | No PTPv2 timestamp was written or read, or the TAI offset was not known (the one-way delays are then not valid) |
| `RunSummary` | `quality` | Not known: it comes from an older gotwampd |
| `RunSummary` | `thresholds` | The test has no thresholds, or it comes from an older gotwampd |
| `ThresholdResult` | `value` | The condition was not evaluated |
| `ThresholdResult` | `baseline` | The condition does not compare with a baseline, or the baseline has no usable value |
| `OneWayAccuracy` | `error_bound` | Not known: no reply arrived, or an end did not tell its error |
| `OneWayAccuracy` | `budget`, `within_budget` | The test has no accuracy budget |
| `RunSummary` | `negotiation` | Not known: the result was stored by a version that did not record it, or comes from an older gotwampd |
| `RunStarted` | `negotiation` | Not known: it comes from an older gotwampd |
| `Negotiation` | `offered_modes` | TWAMP Light, which has no Server Greeting |
| `Session` | `last_summary` | No run or window has completed |
| `Session` | `last_error` | The last run did not fail |
| `Session` | `last_run_at` | No run has ended yet |
| `Session` | `control` | The session has no `control_group` |
| `ControlConnection` | `local` | The session does not share a control connection at the moment (`sharing`) |
| `GetSessionStatsResponse` | `next_page_token` | Always in `gotwamp stats`, which prints the summaries of all pages |
| `Schedule` | `frequency`, `jitter` | The session is continuous |
| `Schedule` | `window` | The session is periodic |
| `GetStatusResponse` | `otlp`, `jsonl` | The exporter is off |
| `GetStatusResponse` | `access` | Not known: it comes from an older gotwampd |
| `ClientAccess` | `delegation` | This client may only read, or gotwampd delegates no tests |
| `DelegationStatus` | `client` | Not known: it comes from an older gotwampd, which has no limits per client |
| `OTLPStatus` | `last_error_at` | There was no error |
| `FullReflectorSession` | `last_received_at` | No test packet has arrived yet |
| `Capabilities` | `access` | In `local` of `capabilities`, or it comes from an older gotwampd |
| `SecurityModeCapability` | `offered` | In `local` of `capabilities` |
| `ExtensionCapability` | `offered` | In `local` of `capabilities` |

A `spec` has every parameter but `stamp_reply_dscp`, which is absent unless `stamp_tlvs` has `STAMP_TLV_CLASS_OF_SERVICE`, and `compare`, which only the `spec` of a whole comparison has: in `comparison` and with `--dry-run`. That one lacks the parameter that is compared, `dscp` or `padding`.
