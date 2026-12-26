// Package load holds the load test of the TWAMP Light reflector (SPEC NFR-03,
// §12.1): a paced generator in a process of its own sends test packets over
// loopback IPv4, and the test accounts for every packet that did not come
// back, naming the side that lost it. The reflector runs alone in the test
// process, so its CPU time and allocations are not mixed with the
// generator's.
//
// It is behind the "load" build tag:
//
//	make load                                  # 10,000 pps for 60 s, 10 flows
//	make load LOAD_DURATION=10s LOAD_ARGS=-load.procs=1
//
// The method and the reading of the output are in docs/ops/performance.md.
package load
