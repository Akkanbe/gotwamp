# 0021. Peer profiles are embedded data, applied on request

- Status: Accepted
- Date: 2026-12-26
- Related: PLAN §6 P2, §8.5, SPEC §4.3, §9.2, §9.5, §10.3, §11, ADR 0005, ADR 0019

## Context

SPEC §11 collects what TWAMP implementations need from their peer: the port ranges they accept, the security modes they have, how they number
replies. Whoever measures against SR Linux or Junos has to find the row, translate it into keys, and repeat it for every session. PLAN P2 asks
for versioned profiles that carry these settings, with their constraints and evidence, applied only on request.

What makes this delicate:

- **Trust.** Most of §11 is taken from documentation. Two peers have been tested, each in one release. A profile must not make the one look
  like the other.
- **Silent changes.** A profile sets values the user did not write. If it also replaced those they did write, or measured without the
  authentication that is configured, it would do harm.
- **Several entrances.** A test starts from a session of the file, a session of the API, RunTest, or `ping --direct`, each with its own way to
  say "not set" (ADR 0005).
- **Two directions.** A peer has needs as a reflector and as a sender.

## Decision

**A profile is a YAML file, embedded in the binary.** `internal/profile` reads `data/*.yaml`; it imports nothing of gotwamp, so that `config`
can use it. A profile has a name, a version, the peer (implementation, platform, releases), a mode, defaults, constraints, advice for the
reflector, evidence records, notes, and what is not verified. Each default and constraint carries its reason and its source: a CMP row or
section of the SPEC, a research note, or an evidence record. There are no rules in code for a single peer. A profile uses the keys of
`sender.defaults`, and needs no setting that did not exist.

**One profile, one mode.** The Full server and the Light or STAMP reflector of a vendor differ in ports, security and extensions, and an evidence
record is about one of them. `srlinux` and `srlinux-stamp` are two profiles. The mode is a default and a constraint at once.

**Precedence is explicit value, profile, `sender.defaults`, built-in default.** All entrances build a test in the same steps: `sender.defaults`,
`TestParams.WithProfile`, the values of the test itself, `TestParams.Resolve`. A profile that `sender.defaults` names comes before the
other keys there, too: the order has no exception, and a key that loses its effect that way gives a warning. `profile: ""` clears an inherited
profile, for which the field of the API is `optional`.

**Constraints are checked on the resolved test, and only ever refuse.** They count for a value whoever set it, because an inherited port is as
wrong for the peer as a written one. The check is part of the validation of the configuration, so it runs before anything is sent, with the
paths and exit statuses of any other wrong value.

**A profile never lowers what is asked for.** It cannot set `security`, `key_id` or `require_extensions`; a test enforces that. TWAMP Light has
neither, and a Light test ignores what it inherits of them (SPEC §9.2). That holds when the test itself says `mode: light`. When only the profile
does, the test is refused: naming a peer is not a decision to measure without authentication. To tell the two apart, `WithProfile` leaves the
mode empty and `Resolve` fills it in.

**Sender only.** The settings of the reflector belong to a listener. It serves every sender, and cannot depend on who sends. A profile that
changed a listener would change it for all peers. `profile show` prints these settings as advice, next to the evidence of that direction.

**Evidence is copied and compared.** `embed` cannot reach `docs/conformance/evidence.yaml`, so a profile repeats the id, peer, version, direction,
date and outcome of its records, and a test compares them. "Verified" is never written: `profile list` and `show` derive it from the passed
records, by release and direction. A profile without one is "from documentation".

**Origin.** `ResolveTest` reports `PARAMETER_ORIGIN_PROFILE`, the dry run prints `profile NAME`, `config resolve` adds comments. A resolved
`TestSpec` always has `profile`. An older gotwampd ignores the field in a request, so the CLI asks it to resolve the test first, and refuses to go
on (exit status 4) when the field does not come back.

## Options considered

| Option | Pros | Cons |
|--------|------|------|
| Embedded data, applied by `config` (chosen) | One implementation for all entrances. Reviewable as text, checked by tests | A new profile needs a release |
| Profiles as files on disk | Users add their own | A second configuration format to validate and secure. `sender.defaults` and YAML anchors already serve for own settings |
| Go code per peer | Can express any rule | Not reviewable by who knows the device. Invites workarounds in the send path |
| The CLI expands a profile into flags | gotwampd needs no change | The sessions of the file cannot use it, results do not name it, and each client has to do it |
| Detect the peer and choose the profile | Nothing to type | The Server Greeting does not identify the implementation. Settings would change without anyone asking |
| Constraints as warnings | Never in the way when the documentation is wrong | The test fails anyway, later and with a less clear reason. Leaving the profile out, and setting its values by hand, is always possible |
| Profiles for the reflector too | Covers both directions | A listener serves every peer |

## Consequences

- A constraint taken from documentation can be wrong for a release. The error names the profile and the reason, and the test runs without the
  profile.
- `gotwamp` and gotwampd of different releases can have different versions of a profile. `profile show` prints those of the CLI; a dry run
  through gotwampd shows what gotwampd applies.
- With a profile named on the command line, a `ping` through gotwampd costs one more RPC.
- A profile in `sender.defaults` decides the mode of a plain `gotwamp ping` too. For that the CLI must not fill in a mode: it leaves the field
  unset unless `--light` or `--full` is given, as it does with every other parameter (ADR 0005). It then cannot know which flags the test will
  ignore, so the resolution of the test refuses a parameter of the other mode when the request leaves the mode open (SPEC §9.5).
- A new evidence record changes `verified` only once it is added to the profile. The tests find a record that differs, and one that is missing.
- The names are part of the configuration format. Renaming a profile is a breaking change.
