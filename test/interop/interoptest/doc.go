// Package interoptest holds what the interoperability suites in
// test/interop/emirica, test/interop/stamp, test/interop/twamplight and
// test/interop/twampy have in common: the gotwamp end of a run, and the
// capture of what passed its socket. What concerns one peer only, such as
// starting and stopping its programs, is in its suite.
//
// Like the suites it is behind the "interop" build tag. What builds and starts
// the binaries is there with the tag "compat" too, for test/compat.
package interoptest
