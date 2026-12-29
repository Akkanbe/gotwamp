# 0022. The JSON output is additive between releases of v0.x

- Status: Accepted
- Date: 2026-12-26
- Related: PLAN §11 #38, SPEC §9.5, §9.7, §10.2, ADR 0005, ADR 0016, [docs/ops/output.md](../ops/output.md), [CHANGELOG](../../CHANGELOG.md)

## Context

Scripts, exporters' consumers and AI agents read what `gotwamp` prints with `--output json` and `jsonl`, and the JSON Lines files of `export.jsonl`. `docs/ops/output.md` documents the output of every command, and CI compares its examples with real runs. What a reader could rely on from one release to the next was only the general rule of v0.x: breaking changes are allowed and are listed in the CHANGELOG. A reader who learns of a rename from the release that made it finds out when the script fails.

Most changes of the output so far have added something: `negotiation`, `reason`, `replies_discarded`, `timestamps`. Renames are rare, and most of the documents are messages of `gotwamp.v1`, whose fields are reserved rather than deleted (SPEC §9.5). So a stronger promise costs little, but it has to be made before v0.9.0, the first release that others build on.

## Decision

From v0.9.0 on, between releases of v0.x, the JSON and JSON Lines output is **additive**.

- **Additions come at any time**: new fields, new enum values, new record types (the `type` of a JSON Lines record, a new kind of event of `ping` and `watch`). A consumer must ignore what it does not know.
- **A rename or a removal is announced first**: under "Deprecated" in the CHANGELOG, at least one minor version before it happens. What v0.N announces is gone in v0.N+1 at the earliest, and never in a patch release. Until then the old name keeps working, beside the new one where there is one. The change itself is listed under "Changed" or "Removed" as before.
- **A change of the type, the unit or the meaning of a field counts as its removal**: the field with the new meaning gets a new name.

It covers the documents and events of every command with `--output json` and `jsonl`, and the records of `export.jsonl`. It does not cover:

- the table output, the text on stderr and the wording of messages inside the JSON (`message`, `detail`, `suggestion`)
- white space and the order of fields
- `gotwamp config resolve` and `gotwamp config schema`, which print the configuration file and its schema. Their keys follow the rules of the configuration, where v0.x allows breaking changes that the CHANGELOG lists
- the formats of `ping -M` and `-R`, which are twping's (SPEC §10.3)

`docs/ops/output.md` ("Stability") states the promise to readers, and SPEC §10.2 defines it.

## Options considered

| Option | Pros | Cons |
|--------|------|------|
| Additive, with an announcement one minor version ahead (chosen) | A script that ignores unknown fields survives every update to the next minor version, and its author learns of a change from the CHANGELOG before it happens | A misnamed field stays for at least one more minor version, and both names have to be printed meanwhile |
| The rule of v0.x: breaking changes at any minor version, listed in the CHANGELOG | Nothing to maintain | Every update can break every reader without a warning |
| No renames or removals before v1.0 | The strongest promise | Freezes names that no user has tried yet; the reason for a v0.x is to find out which are wrong |
| A version number in the output, with several versions side by side | Old readers keep working through incompatible changes | Several formats to print, test and document, for a project without a release |

## Consequences

- Removing a field of the output takes two minor releases. Whoever reviews a change of `docs/ops/output.md` has to check that it only adds, or that an earlier release announced it: CI shows that the shape changed, not that the change was announced.
- For the messages of `gotwamp.v1`, `buf breaking` in CI refuses a renamed or removed field already. The documents that are not messages (`selftest`, `doctor`, `capabilities`, `config validate`, `version`) and the records of `export.jsonl` have no such check.
- Consumers with a closed schema (one that refuses unknown fields) are not served by this promise.
- To be revisited for v1.0, when Semantic Versioning makes a removal a matter of the major version.
