// Package stamp holds the interoperability tests between gotwamp's STAMP base
// packet (SPEC §6.7) and two independent STAMP implementations in Rust,
// asmie/stamp-suite and cerfcast/teaparty (PLAN §8.3, cases I-12 and I-13), in
// both directions.
//
// The tests need the binaries of the peers, so they are behind the "interop"
// build tag. With Docker, which builds one image for each peer:
//
//	make interop-stamp
//
// and without it, on a host that has git and Rust:
//
//	test/interop/stamp/stampsuite/build.sh DIR
//	test/interop/stamp/teaparty/build.sh DIR
//	make interop-stamp STAMP_BIN=DIR
package stamp
