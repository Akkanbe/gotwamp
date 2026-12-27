# 0023. Thresholds have exit statuses of their own, and what cannot be evaluated does not pass

- Status: Accepted
- Date: 2026-12-26
- Related: PLAN §6 "Value phase" (P3 item 1), PLAN §11 #30, SPEC §7.7, §9.5, §10.3, §10.4, ADR 0005, ADR 0019, ADR 0022

## Context

A deployment pipeline or a monitoring script wants to know whether a path is good enough, not only what was measured. Until now `gotwamp ping` had exit status 0 as soon as one reply arrived, and everything else was left to a script that read the JSON output. The monitoring sessions left it to alert rules on single metrics.

Such a script easily goes wrong in one way: it compares numbers that mean nothing. A one-way delay between clocks that are not synchronized, a p99 of three samples, or a value that is missing because every packet was lost all compare as "below the limit".

## Decision

**Without thresholds, nothing changes.** The exit statuses of SPEC §10.4 and the text output stay as they are. The JSON output gains `quality`, which is an addition (ADR 0022).

**A breach and a threshold that cannot be evaluated have an exit status each**, different from all others and the same through gotwampd and with `--direct`:

- 5: at least one threshold was breached
- 6: none was breached, but at least one could not be evaluated: too few samples, a metric that is not usable (such as a one-way delay without synchronized clocks or without a known error bound), a missing value. This is never a pass

The JSON output has the outcome of each condition, `PASSED`, `BREACHED` or `NOT_EVALUATED`, with the reasons for the last.

**A run that fails for another reason keeps its status**: 2, 3, 4 and 130. When all packets were lost, a condition that is definitely met (`loss>1%`) gives 5, and otherwise the status stays 1. A run that somebody else stopped through the API evaluates nothing and has status 6, where it has 0 without thresholds.

**The quality of each metric is part of every summary** (`quality`), whether there are thresholds or not, and the thresholds use nothing else to decide whether a value counts. `owd_valid` and `loss_split_valid` keep their meaning. `--accuracy-budget` lets the caller say which clock error is acceptable; an error that is not known is within no budget. RTT does not depend on the clocks and stays usable.

**The evaluation is a pure function of the summary** in `internal/stats`, which gotwampd, `ping --direct` and every exporter call. Only the definition of the test is stored: the outcome of a stored result is computed when it is read.

**`gotwamp ping` does not take thresholds from `sender.defaults`**, although unset parameters otherwise do (ADR 0005). A `thresholds` in the configuration, meant for the monitoring sessions, would change the exit status of every `ping` on that host. `min_samples` and `accuracy_budget` are inherited: without thresholds they change no status.

**A gotwampd that does not know thresholds is refused.** It would leave the field out and every result would pass. The CLI asks with `ResolveTest` first and fails with status 4 before anything is sent.

**Metrics that a summary cannot vouch for are not offered**: `reordered_reverse`, `dup_forward` and `dup_reverse` need a reflector that numbers its replies. The summary does not tell whether it did, and with one that copies the sender's numbers the value would pass wrongly.

## Options considered

| Option | Pros | Cons |
|--------|------|------|
| One status for a breach, one for "not evaluated" (chosen) | A script can treat "bad" and "unknown" differently, and neither passes by accident | Two more statuses |
| Status 1 for a breach | No new status | Cannot be told from "all packets lost" and from general errors |
| One status for both | One new status | A clock that lost its synchronization looks like a slow path. The JSON output would have to be read to tell |
| Unusable metrics are skipped, with a warning | A check goes on working without synchronized clocks | A check that checks nothing looks like a success: the failure this feature is to prevent |
| An expression language (`and`, `or`, arithmetic) | More conditions can be written | A language to specify and maintain. Scripts can combine the JSON output |
| The outcome is stored with the result | The history shows what was decided then | A second copy of what the stored definition and summary already determine, and a schema change in SQLite |

## Consequences

- A condition names what must not be, as in `--fail-on 'loss>1%'`. Lower bounds ("at least") are not offered; `min_samples` covers the common one.
- `>` has to be quoted in a shell. Forgetting it creates a file and passes an incomplete condition, which is a usage error (status 2), not a pass.
- Adding a metric to the list is an addition. Changing what makes a metric usable changes outcomes, also those of stored results, and has to be listed in the CHANGELOG.
- Percentiles have no minimum of their own: a p99 of 10 samples is the maximum. `min_samples` is for the caller to set.
- Comparing runs with each other, such as different DSCP values or packet sizes, is not covered.
