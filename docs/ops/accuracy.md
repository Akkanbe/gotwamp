# Measurement accuracy

How far the RTT that gotwamp reports is from the true one, how it is measured, and how to repeat the
measurement. The guideline (SPEC NFR-01, §12.1): with kernel timestamps, the error that gotwamp adds is below
50 µs at the median and below 200 µs at p99, against a known delay on a veth pair.

## Method

`TestAccuracyVethNetem` (`test/component`, build tag `integration`) joins two network namespaces, A and B, with
a veth pair, runs the sender in A and the reflector in B, and measures over IPv4:

| Path | What it is | Expected RTT |
|------|------------|--------------|
| `veth` | the bare veth pair | 0: the whole RTT counts as error |
| `veth+netem` | `tc netem delay 10ms`, no jitter, on B's egress | 10 ms |

Each path is measured in four combinations: TWAMP Light and TWAMP Full, each with `kernel` and with `userspace`
timestamping, set on both ends. Each run sends 1000 packets, 5 ms apart. The test fails if the socket fell back to
another timestamping mode.

- **Error** = RTT − 10 ms on `veth+netem`, and RTT itself on `veth`, where RTT is (T4 − T1) − (T3 − T2).
- **One traversal, not two.** Only the replies are delayed, so the expected RTT is 10 ms. A delay on A's egress
  would not show with kernel timestamps: the kernel takes T1' when the packet leaves the qdisc, after netem has
  held it.
- **Median over veth** = the median error on `veth+netem` minus the median error of the same combination on
  `veth`. It removes the cost of the path that has nothing to do with the delay.

Both ends run in one process and share one clock and the same CPUs, so clock synchronization plays no part, but
sender and reflector compete for CPU time. The race detector is off, because it slows user-space timestamps.

The test asserts only that every median error is below 1 ms, and that the runs work at all. The 50 µs guideline
is evaluated here, not asserted: shared runners are too noisy for it.

## Running it

It needs Linux, root (through `sudo`), `ip` and `tc`, and the kernel module `sch_netem`.

```sh
make accuracy                              # about 45 s; report in bin/accuracy.json and bin/accuracy.md
make accuracy ACCURACY_COUNT=5000 ACCURACY_OUT=/tmp/run1
```

| Make variable | Test flag | Default | Meaning |
|---------------|-----------|---------|---------|
| `ACCURACY_OUT` | `-component.accuracy-out` | `bin/accuracy` (flag: none) | where to write the report, plus `.json` and `.md` |
| `ACCURACY_COUNT` | `-component.accuracy-count` | 1000 | packets per run |

These are flags and not environment variables because `sudo` clears the environment.

`make test-component` runs the measurement too, together with the other component tests. It then runs with the race
detector and writes no report.

On a kernel without `sch_netem` the test fails (with `make test-component` it is skipped), but only after the bare
veth runs, and the report has their figures.

## Results in CI

The `component` job of `.github/workflows/ci.yml` runs `make accuracy` on every push, pull request and night. The
table is in the summary of the run, and the artifact `accuracy` holds `accuracy.json` and `accuracy.md`.

## Results

### veth and veth + netem, GitHub runner

Measured on 2026-12-26 by the `component` job of the first CI run with this test
([run 51905574610](https://github.com/Akkanbe/gotwamp/actions/runs/51905574610), a GitHub-hosted `ubuntu-latest` runner, kernel 7.0.0-1024-azure), 1000 packets
per run, no packet lost, T1' used for every packet. Later runs publish their own table in the job summary and the artifact `accuracy`.

Error in µs:

| Path | Mode | Timestamps | Median | p99 | Min | Max | Median over veth |
|------|------|------------|-------:|----:|----:|----:|-----------------:|
| veth | light | kernel | 7.7 | 13.2 | 3.3 | 882.9 | – |
| veth | light | userspace | 34.0 | 55.0 | 19.9 | 109.3 | – |
| veth | full | kernel | 7.4 | 13.8 | 3.0 | 24.5 | – |
| veth | full | userspace | 32.8 | 53.1 | 18.8 | 71.1 | – |
| veth+netem | light | kernel | 15.3 | 77.4 | 9.1 | 275.5 | 7.5 |
| veth+netem | light | userspace | 45.6 | 71.2 | 29.7 | 171.1 | 11.6 |
| veth+netem | full | kernel | 15.1 | 27.7 | 9.3 | 117.9 | 7.7 |
| veth+netem | full | userspace | 45.3 | 68.3 | 29.1 | 82.6 | 12.5 |

Against NFR-01 (kernel timestamps over veth + netem: median below 50µs, p99 below 200µs): met in this run, with a median of
15.1–15.3µs and a p99 of 27.7–77.4µs. About half of the median is there on the bare veth already; the rest is netem's own delay
error. User-space timestamps add about 25–30µs at the median.

### Bare veth, development container

Measured on 2026-12-26 in a VM with 4 vCPUs, kernel 6.18.44, go1.27.5, 1000 packets per run, no packet lost.
Other builds were running on the machine at the time, and its kernel has no netem. Error in µs:

| Path | Mode | Timestamps | Median | p99 | Min | Max |
|------|------|------------|-------:|----:|----:|----:|
| veth | light | kernel | 3.7 | 14.1 | 2.3 | 37.3 |
| veth | light | userspace | 32.3 | 74.2 | 20.2 | 744.9 |
| veth | full | kernel | 3.3 | 5.6 | 0.9 | 24.2 |
| veth | full | userspace | 33.2 | 71.9 | 16.2 | 2672.1 |

### Loopback, development host

Measured on 2026-10-04 in a QEMU VM with 4 vCPUs (PLAN M4): what user-space timestamps add over kernel timestamps.

| Figure | Value |
|--------|-------|
| RTT with user-space timestamps, compared with kernel timestamps | 12–20 µs longer |
| Added on receive, medians of 5 runs | 7.3–17.5 µs |
| Added on transmit, medians of 5 runs | 4.0–5.5 µs |
| Worst case on receive | 4.3 ms |
| Worst case on transmit | 0.57 ms |

The worst cases came from garbage collection and scheduling.

## Reading the figures

What makes up the error, with kernel timestamps:

- The cost of the path: the veth pair and the kernel's network stack.
- On the reply, the time from T3 to netem. T3 travels in the packet, so the reflector takes it in user space just
  before it sends, whatever the timestamping mode. The system call that follows counts as network time.
- The lateness of netem. It releases a packet from a kernel timer, which fires at or after the deadline, never
  before. In a virtual machine the timer interrupt itself can be late. This is an error of the reference, not of
  gotwamp, and `veth` alone does not show it.

With user-space timestamps, T1 also includes the send path, and T2 and T4 the time until the process runs again.
T2 being late makes the RTT shorter, T1 being early and T4 being late make it longer.

Against the guideline, look at the `kernel` rows of `veth+netem`:

1. **Median below 50 µs**: the guideline is met.
2. **Median of 50 µs or more, `veth` well below it**: the difference (*Median over veth*) appears only with
   netem, so suspect netem's timer first. Compare the `kernel` and `userspace` rows: a late netem adds about the
   same to both. Record the explanation here, or revise the guideline in SPEC NFR-01 and §12.1.
3. **Median of 50 µs or more on `veth` as well**: gotwamp or the machine is slow. Check *T1' unused* in the report:
   replies measured without the kernel transmit timestamp. It should be 0.

p99 and the maximum depend on what else the machine runs. Compare them over several nights rather than from
one run.

For the timestamping modes and how to choose one, see [troubleshooting.md](troubleshooting.md).
