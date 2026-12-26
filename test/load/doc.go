// Package load holds the load tests of the reflector, TWAMP Light and TWAMP
// Full (SPEC NFR-03, §12.1): a paced generator in a process of its own sends
// test packets over loopback IPv4, and the test accounts for every packet that
// did not come back, naming the side that lost it. The reflector runs alone in
// the test process, so its CPU time and allocations are not mixed with the
// generator's. For TWAMP Full the test process also runs the TWAMP-Control
// server, and the generator is the Control-Client: every flow is a session on
// a control connection of its own, set up before the measurement starts.
//
// It is behind the "load" build tag:
//
//	make load                                  # 10,000 pps for 60 s, 10 flows
//	make load LOAD_DURATION=10s LOAD_ARGS=-load.procs=1
//	make load LOAD_RUN=TestLoadFull            # TWAMP Full, unauthenticated
//	make load LOAD_RUN=TestLoadFull LOAD_SECURITY=encrypted
//
// The method and the reading of the output are in docs/ops/performance.md.
package load
