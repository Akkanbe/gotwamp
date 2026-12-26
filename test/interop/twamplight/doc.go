// Package twamplight holds the interoperability tests between gotwamp and
// getCUJO/twamp-light, an independent TWAMP Light implementation in C++
// (PLAN §8.3, case I-16), in both directions.
//
// The tests need the binaries of the peer, so they are behind the "interop"
// build tag. With Docker, which builds them into an image:
//
//	make interop-twamplight
//
// and without it, on a host that has git, cmake and a C++20 compiler:
//
//	test/interop/twamplight/build.sh DIR
//	make interop-twamplight TWAMPLIGHT_BIN=DIR
package twamplight
