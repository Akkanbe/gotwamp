// Package fixtures holds datagrams captured in interoperability runs
// (PLAN §7). Its test decodes them without the peer, on every plain
// "go test", so that a change of the codec that would no longer read what a
// peer sent is noticed at once. README.md describes the files.
package fixtures
