// Package twampy holds the interoperability tests between gotwamp and
// nokia/twampy, an independent TWAMP implementation in Python (PLAN §8.1,
// case I-14): TWAMP Light in both directions, and the TWAMP-Control client of
// twampy against gotwampd's server.
//
// The tests need the peer, so they are behind the "interop" build tag. With
// Docker, which puts it into an image:
//
//	make interop-twampy
//
// and without it, on a host that has git and Python 3.11 or later, with a DIR
// outside this repository:
//
//	test/interop/twampy/fetch.sh DIR
//	make interop-twampy TWAMPY_DIR=DIR
//
// twampy connects to port 862 and has no option for another one. The tests of
// TWAMP-Control are skipped where the user cannot bind it.
package twampy
