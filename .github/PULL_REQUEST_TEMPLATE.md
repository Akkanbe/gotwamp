## Summary

<!-- What changes, and why. Link the issue, if there is one. -->

## Verification

<!-- The commands you ran and their results. Say what you could not run, and why. CI runs the slow tests, the
component tests, the interoperability suites and the comparisons with the base (CONTRIBUTING.md, "Test"). -->

- [ ] `make build`
- [ ] `make test-quick`
- [ ] `make lint`
- [ ] Other (`make test`, `make test-compat`, `make bench-compare`, `make test-kernels`, a manual run):

## Documents

- [ ] `docs/SPEC.md` describes the new behavior, or the behavior does not change
- [ ] `docs/ops/` is updated, or no key, metric or operation changes
- [ ] `CHANGELOG.md` has an entry under "Unreleased", or a user would not notice the change
- [ ] The generated code is up to date (`make proto`), or no proto changes
