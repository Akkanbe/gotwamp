// Package emirica holds the interoperability tests between gotwamp and
// emirica/twamp-protocol, an independent TWAMP Full implementation in C with
// the extensions of RFC 6038 and RFC 7750 (PLAN §8.3, case I-15), in both
// directions.
//
// The tests need the binaries of the peer, so they are behind the "interop"
// build tag, and Linux only. With Docker, which builds them into an image:
//
//	make interop-emirica
//
// and without it, on a host that has git, make, gcc and a static libc:
//
//	test/interop/emirica/build.sh DIR
//	make interop-emirica EMIRICA_BIN=DIR
//
// The peer knows no other control port than 862, which it and gotwamp must be
// able to bind without root, and it refuses to run as root. For root, the tests
// run it as nobody, who must be able to read DIR.
package emirica
