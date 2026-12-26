# Performance and endurance measurements

How gotwamp's performance requirements ([SPEC §2.2 and §12](../SPEC.md)) are measured, how to repeat each measurement, how to read the
output, and the results so far.

| Requirement | Target | Measured by |
|-------------|--------|-------------|
| NFR-02 | p99 deviation of the send times from the configured interval below 1ms (interval ≥ 10ms, no other load) | `make soak` with `-soak.interval-stats` |
| NFR-03, sender | 100 sessions × 10pps below 50% of one core | `make soak SOAK_SESSIONS=100` |
| NFR-03, reflector | 10,000 pps with no loss on one core | `make load` |
| NFR-04 | Memory, goroutines and file descriptors do not keep growing over 24 hours | the 24-hour soak |

Both harnesses are Go tests behind build tags (`test/soak`, tag `soak`; `test/load`, tag `load`). They run on Linux over loopback IPv4 and
need neither root nor a daemon. They exit non-zero when a criterion is not met.

## Preparing the host

- **No other load.** Every figure here is about scheduling, so a shared or busy host makes all of them worse. Check `uptime` first. On a
  virtual machine, the CPU taken by other guests shows as `st` in `top`.
- **Receive buffer.** `sysctl net.core.rmem_max` caps the socket buffer that gotwampd asks for (1MiB). Raise it for the reflector test:
  `sysctl -w net.core.rmem_max=8388608`.
- **No clock steps.** The send times are wall-clock times, so a step of the system clock during a run shows up as one large interval error.

## Send-interval accuracy (NFR-02)

```bash
make soak SOAK_SESSIONS=20 SOAK_DURATION=10m \
  SOAK_ARGS="-soak.store=sqlite -soak.max-interval-p99=1ms -soak.csv=$PWD/interval.csv"
```

`-soak.interval-stats` measures and reports. `-soak.max-interval-p99=1ms` does the same and also fails the test when the p99 reaches 1ms;
leave it out on shared machines such as CI runners. It is refused above 100 pps per session, because NFR-02 covers intervals of 10ms and
more.

**Method.** The sender transmits packet *i* at the absolute time *t0 + i × interval*. The harness takes the send time T1 of each answered
packet: the kernel transmit timestamp when there is one, the time written into the packet otherwise. For two packets of a run with
consecutive sequence numbers, the error is |T1(n+1) − T1(n) − interval|. A packet sent late therefore counts twice, once in the interval
before it and once in the one after it. Around a lost packet no interval is measured; the report counts those. Errors go into a histogram
of constant size, so that p50 and p99 are at most 3.2% too high; mean and maximum are exact.

**Output.** The final report gives mean, p50, p99 and maximum over all sessions, then the ten sessions with the largest p99:

```
send-interval error against 100ms, all sessions: mean …, p50 …, p99 …, max … over … intervals; … not measured (missing replies); T1 from the kernel for … packets, …
  soak-004: mean …, p50 …, p99 …, max … over … intervals
```

- The limit applies to all sessions together, and to each session with at least 1,000 intervals.
- A high maximum with a low p99 is a single stall of the host. A high p99 means that the sender is regularly woken late:
  see [Scheduling priority](troubleshooting.md#scheduling-priority-nice--sched_fifo).
- With `-soak.csv=FILE.csv`, each row of the file has the errors **since the previous row** (`interval_error_*_us`, in microseconds), which
  shows when a disturbance happened. `FILE-sessions.csv` has the totals of every session.

## Reflector load (NFR-03)

```bash
sysctl -w net.core.rmem_max=8388608
make load                                             # 10,000 pps for 60 seconds over 10 flows
make load LOAD_ARGS=-load.procs=1                     # the reflector limited to one core at a time
make load LOAD_READ_BUFFER=8388608                    # a larger socket buffer than gotwampd asks for
```

| Make variable | Default | Meaning |
|---------------|---------|---------|
| `LOAD_PPS` | `10000` | Packets per second, all flows together |
| `LOAD_DURATION` | `60s` | How long to send |
| `LOAD_FLOWS` | `10` | Source ports the packets are spread over |
| `LOAD_READ_BUFFER` | `0` | SO_RCVBUF of the reflector in octets. 0 is what gotwampd uses, 1MiB; gotwampd has no setting for it |
| `LOAD_ARGS` | | More flags: `-load.procs`, `-load.padding`, `-load.timestamping`, `-load.max-loss`, `-load.min-rate` |

**Method.** The test process runs only the Light reflector, so its CPU time and allocations are the reflector's. A child process generates
the packets on an absolute schedule in slots of 1ms and counts the replies per sequence number. After a stall of its own it catches up at
no more than twice the rate, so that the stall does not become a burst that the reflector has to absorb.

**Output.** Every packet is accounted for:

| Line | How to read it |
|------|----------------|
| `… SO_RCVBUF in effect N octets` | Twice the size that was granted (the kernel doubles it). 425,984 means that `rmem_max` still is 212,992 |
| `generator: … send errors, latest … behind schedule` | Send errors, or a rate below 99% of the target, make the run invalid: the reflector was not tested |
| `reflector: received, reflected, receive-buffer drops` | Receive-buffer drops are packets the kernel discarded because the reflector did not read in time (`drops` in `/proc/net/udp`). `other drops` are by reason (ACL, malformed, rate limit, …) |
| `reflector: CPU …, allocations per packet, threads waited …` | A long wait for a CPU together with drops means that the host was busy, not that the reflector is too slow |
| `replies: …, generator receive-buffer drops` | Replies lost in the generator. They are not the reflector's loss and do not fail the test |
| `reflector lost N of M` | Sent minus reflected. The test fails above `-load.max-loss` (default 0) |

The test also fails when packets are missing that no counter explains.

## 24-hour soak (NFR-04)

```bash
make soak SOAK_SESSIONS=100 SOAK_DURATION=24h \
  SOAK_ARGS="-soak.store=sqlite -soak.sample=10m -soak.csv=$PWD/soak24h.csv -soak.interval-stats -soak.max-loss=0" \
  > soak24h.log 2>&1
```

The command needs no attention while it runs, but it must survive the end of the login session: start it in `tmux`, or with `nohup … &`.

- **Path of the CSV**: give an absolute path. A relative one starts at `test/soak`, where `go test` runs.
- **Disk**: the database and the JSON Lines files go to a temporary directory under `$TMPDIR` that is removed at the end. At 100 sessions
  with a 10-second window, the database grows to about 0.5GB in 24 hours (0.6KB per result). Set `TMPDIR` when `/tmp` is small or in
  memory. The size of the database is reported but not judged, since results are kept for 30 days.
- **Interrupted runs**: each sample is in the CSV as soon as it is taken. Ctrl-C or SIGTERM to the test process ends the run early; the
  report then covers the time so far, and the test counts as failed.

**Criteria.** The test judges these itself at the end:

| Criterion | Limit (flag) |
|-----------|--------------|
| Trend over the second half of the run: goroutines | +10 (`-soak.max-goroutine-growth`) |
| … file descriptors | +10 (`-soak.max-fd-growth`) |
| … live heap | +10% and 8MiB (`-soak.max-heap-growth`, `-soak.heap-slack`) |
| … RSS | +10% and 32MiB (`-soak.max-heap-growth`, `-soak.rss-slack`) |
| Largest RSS in any sample | 200MiB (`-soak.max-rss`) |
| Average CPU | 50% of one core (`-soak.max-cpu`) |
| Loss | 1% (`-soak.max-loss`); 0 in the command above |
| Runs that failed, results that SQLite or JSON Lines dropped | none |
| Goroutines and file descriptors after the shutdown | back to where they started |

The trend is the median slope between all pairs of samples, multiplied by the length of the second half. A single peak, such as RSS during a
garbage collection, does not count as growth. The run must last at least four sampling periods. The report also gives the slope per hour.

The second half starts after the result history is full. The harness keeps up to 120 results per session in memory, which 10-second windows
fill in 20 minutes; `-soak.history` changes that. gotwampd's own default is 1,440 (`daemon.limits.result_history`): at about 2KiB
each, 100 sessions with a full history take 250MiB of heap or more, which is above the 200MiB of SPEC §12.1.

## Results

Rows marked **not measured yet** have no figures on purpose.

| Date | Measurement | Host | Result |
|------|-------------|------|--------|
| 2026-10-04 | Soak, 100 sessions × 10pps, 10 minutes, memory store | shared | No loss, no leaks: 502,930 packets, goroutines 222–227, RSS 56–64MiB, 23% of a core |
| 2026-10-05 | Soak, 100 sessions × 10pps, 2 × 30 minutes, memory store and SQLite | shared | No loss, no leaks: RSS at most 84MiB, 26–27% of a core, memory flat once the history was full |
| 2026-10-04 | Reflector, 10,000 pps, 17 runs (16 × 10 seconds, 1 × 60 seconds), `rmem_max` 212,992 | shared, CPU busy | 11 runs lost nothing, the others 0.37–10.2%, all receive-buffer overflows. About 20% of a core, no allocations per packet |
| 2026-12-26 | Reflector, 10,000 pps for 60 seconds, `rmem_max` 8MiB (NFR-03); `make load` | container, 4 vCPUs, load 1.6 | **Met.** 600,000 of 600,000 reflected, no drops. Reflector 11.7% of a core (11.7µs per packet), 0.0011 allocations per packet. `SO_RCVBUF` in effect 2MiB |
| 2026-12-26 | Send-interval error (NFR-02); soak, 100 sessions × 10pps, 10 minutes, SQLite, `-soak.max-interval-p99=1ms` | same container, no other load | **Not met, host-limited.** Mean 330µs, p50 262µs, p99 1.016ms, max 5.9ms over 505,807 intervals (T1 from the kernel for all). A bare Go timer on an absolute 100ms deadline wakes 0.5–0.65ms late at the median and 1.19ms at p99 on this VM, so the bound cannot be judged here. No loss (508,852 packets), goroutines 232–236, RSS 73–76MiB, 23% of a core, no growth trend |
| | Send-interval error, p99 (NFR-02), on a host with timers better than 1ms | | **not measured yet** |
| | Soak, 100 sessions × 10pps, 24 hours, SQLite (NFR-04) | | **not measured yet** |

The earlier figures are from [PLAN §6, M5](../PLAN.md); the reflector runs used an older harness (`internal/reflector/load_linux_test.go`).
