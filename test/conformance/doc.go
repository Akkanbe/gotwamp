// Package conformance checks the RFC inventory in docs/conformance and
// generates its README.md and the compatibility table in docs/ops/interop.md
// (PLAN §8.5).
//
// The inventory says, for each normative requirement and each role it binds,
// whether gotwamp implements it, where, and which tests check it. The evidence
// records say what was seen against which peer. The package holds only tests:
//
//   - the data must be well formed, and every SPEC section, test, symbol and
//     file it names must exist;
//   - README.md and the compatibility table must be what the data produces.
//     Write them again with "go test ./test/conformance -update";
//   - a requirement counts as independently verified only through a passed run
//     against other software that exercised it.
package conformance
