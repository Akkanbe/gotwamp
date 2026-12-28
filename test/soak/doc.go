// Package soak holds the long-running test of the monitoring path (PLAN §6
// M5, SPEC §12.1, §12.2): the scheduler, the sender, the result store and
// both exporters run N sessions at R packets per second against a TWAMP
// Light reflector on loopback, all in one process, while goroutines, heap,
// RSS, file descriptors and CPU are sampled. The test fails when goroutines,
// file descriptors, the live heap or RSS keep growing once the result store
// is full, when a session does not deliver the results and packets that were
// due, or when anything is left behind after shutdown. On request it also
// measures the send-interval error of NFR-02.
//
// It is behind the "soak" build tag:
//
//	make soak                                    # 20 sessions × 10 pps × 60 s
//	make soak SOAK_SESSIONS=100 SOAK_DURATION=24h
//
// SOAK_ARGS takes further flags: -soak.store=sqlite keeps the results in
// SQLite instead of memory, -soak.interval-stats measures the send
// intervals, -soak.csv=/path/samples.csv records every sample. The method
// and the reading of the output are in docs/ops/performance.md.
package soak
