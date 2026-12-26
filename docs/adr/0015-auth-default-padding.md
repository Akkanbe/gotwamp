# 0015. The default padding is 64 octets in the authenticated and encrypted modes

- Status: Accepted
- Date: 2026-12-26
- Related: SPEC §5.9, §6.4, Appendix A, Appendix B, ADR 0005, ADR 0011, RFC 5357 §4.1.2 and §4.2.1

## Context

The reflector's header is longer than the sender's: 41 octets against 14 in the unauthenticated test packets, 112 against 48 in the
authenticated and encrypted ones. RFC 5357 §4.2.1 asks the reflector to shorten the padding so that both packets are equally long, which
works only when the sender pads by at least the difference: 27 octets, or 64.

The default was 27 octets in every mode. In the authenticated and encrypted modes the sender then sent 75 octets and the reflector 112.
The results were correct, but the two directions carried packets of different sizes, and the reflector sent more than it received.
SPEC left open whether the default should follow the mode.

## Decision

- A test for which neither the test nor `sender.defaults` sets `padding` gets
  - 64 octets with `security: authenticated` or `encrypted` in Full (112 octets in both directions)
  - 27 octets otherwise: unauthenticated, mixed, and Light (41 octets in both directions). In mixed mode only the control connection is
    protected; its test packets are unauthenticated ones
- A value that is set, in the test or in `sender.defaults`, is used as it is in every mode, 0 and 27 included.
- The security mode that counts is the one the test resolves to, so a test that inherits `security` from `sender.defaults` gets 64 too. Light
  ignores the mode it inherits, and gets 27.
- `sender.defaults` keeps "not set" apart from every number (`paddingUnset` in `internal/config`). `config.TestParams.Resolve` replaces it once
  the mode of the test is known. It is the only place that knows the two defaults: the sessions of the file, those created through the API
  and ad-hoc tests all go through it, and the CLI sends no padding unless `-s` is given (ADR 0005).
- `RunStarted`, the summaries and the session definitions report the resolved value.
- The `sender` package does not change: `sender.Config.Padding` is taken as given, and `sender.DefaultConfig` keeps 27.

## Options considered

| Option | Pros | Cons |
|--------|------|------|
| 64 in authenticated and encrypted, 27 elsewhere (chosen) | Both directions carry packets of one size in every mode, and the reflector never sends more than it receives | The default depends on another key. The sender's packets grow by 37 octets on an upgrade |
| 27 everywhere, as before | One number. The default of twping | Asymmetric in the protected modes |
| 64 everywhere | One number, symmetric in every mode | Changes the packets of every existing unauthenticated test, and departs from twping's default |
| Request Symmetrical Size (RFC 6038) by default | Symmetric with any padding | Only where the server offers it, which perfSONAR does not |

## Consequences

- After the upgrade, authenticated and encrypted tests that set no padding send 112 octets instead of 75. The replies stay at 112. To keep the
  old packets, set `padding: 27`.
- A configuration that copied `padding: 27` into `sender.defaults` keeps 27 in every mode, since a written value always wins.
- With Symmetrical Size the packets are symmetric whatever the padding, and the default makes them 176 octets (112 + 64) instead of 139. The
  default does not look at the extensions: whether the server offers Symmetrical Size is known only after the Server Greeting.
- A test that sets `padding_to_reflect` in these modes without Symmetrical Size still has to set `padding` to 64 octets more than that.
