# 0025. STAMP: the authenticated mode, the HMAC TLV and their keys

- Status: Accepted
- Date: 2026-12-27
- Related: RFC 8762 §4.2.2, §4.3.2, §4.4, §4.6, RFC 8972 §3, §4.8, §6, SPEC §6.7, §9.2, §9.5, §10.3, [ADR 0011](0011-auth-layer-and-keystore.md), [ADR 0012](0012-stamp-compatibility-scope.md) and [ADR 0024](0024-stamp-tlvs-and-ssid-sessions.md) (superseded where they leave these two out)

## Context

STAMP has an integrity protection of its own. In the authenticated mode the base packet has 112 octets and ends in an HMAC. RFC 8972 adds the HMAC TLV, which protects the TLVs in either mode, and says that "an implementation of STAMP extensions MUST provide controls to enable the integrity protection of STAMP extensions in the STAMP unauthenticated mode". gotwamp had neither: ADR 0012 and ADR 0024 left them out because they need keys. So a STAMP test that crosses a network one does not trust could not tell a forged reply from a real one, and the peers stamp-suite and teaparty lost every packet to gotwampd in their authenticated modes.

It is not the authentication of TWAMP:

| | TWAMP (ADR 0011) | STAMP |
|--|--|--|
| Algorithm | HMAC-SHA-1, and AES | HMAC-SHA-256 truncated to 128 bits, no encryption |
| Key | Derived from a shared secret, with a Salt, a Count and the SID | Used as it is |
| Which key | The KeyID in the Set-Up-Response | Nothing in the packet names it |
| Which mode | Negotiated in the greeting | Configured on both sides |

RFC 8762 §4.6 draws the conclusion: "interoperability is only considered for unauthenticated mode". The RFC leaves "key management and the mechanisms to distribute the HMAC key" out of its scope.

## Decision

The maintainer decided that the keys come from the key files that gotwamp already has. The rest follows from it.

- **Sender**: the key of the test's `key_id` in `sender.keys_file` (`ping --direct`: `--keys-file`), as for `security`. `stamp_authenticated` chooses the mode, and `stamp_hmac_tlv` adds the HMAC TLV in the unauthenticated one. In the authenticated mode a test with TLVs always has it (RFC 8972 §4.8).
- **Reflector**: `reflector.light.stamp_keys_file`, a file of its own in the same format. Its identities are SSIDs in decimal, or `default` for every session without a key of its own. `reflector.light.stamp_authenticated` makes the authenticated mode the only one of the Light listeners.
- **One key by session, not by listener or source.** RFC 8762 §4.4 has a key that "may be unique for each STAMP-Test session", and RFC 8972 §3 tells sessions apart by the SSID, the only name for a session in the packet. It can be read before the HMAC is verified; a wrong one leads to another key, and the packet is dropped. stamp-suite does the same with a directory of keys by SSID, and teaparty keeps a key for each session, which is the SSID with the addresses. Who wants a single key writes one `default` line.
- **Names apart from `security`.** `security` stays `unauthenticated` in Light. A value of it that means HMAC-SHA-256 in one mode and HMAC-SHA-1 in the other would suggest that the two work together.
- **A packet that fails is dropped**, before it can start a flow, and counted under `auth`, the reason that TWAMP uses (ADR 0016). So is one whose session has no key. The RFC leaves open what a reflector does with it, and an answer would help only the forger. The sender counts such replies under `auth` in `replies_discarded`.
- **TLVs that fail are returned**, all with the I flag, as RFC 8972 §4.8 requires. The base packet of the reply counts as ever.
- **No mixed listener.** An authenticated packet has the length and the shape of an unauthenticated one with 68 octets behind it. A guess by the zeros in its MBZ fields, as teaparty makes, would let an attacker choose the unauthenticated mode.
- **Keys are never shown.** Logs, results, `config resolve` and MCP output have the KeyID and the path of the file. An error about a bad identity in the keys file does not quote it: with the columns swapped it is the key.

## Options considered

| Option | Pros | Cons |
|--------|------|------|
| A key per SSID with a default, in the existing file format (chosen) | Follows the session of RFC 8972; one format and one set of permission checks; a sender's key can be withdrawn without the others | The operator has to assign SSIDs to have several keys |
| One key per listener | Less to configure | Every sender has the key of the others, and can forge their replies. A second key needs a second port. It is a file with only a `default` line |
| A key by source address or prefix | Needs no SSID | Fails behind a NAT and with a changing address, and is a second address list beside the ACL. Nothing in the RFC or the peers does it |
| Try every key | Needs no SSID | The cost of a forged packet grows with the number of keys |
| Reuse `security: authenticated` for Light | No new parameter | Suggests that it works with a TWAMP peer in that mode, which it cannot |
| Derive the key with PBKDF2 as TWAMP does | Weak passphrases last longer | Neither RFC nor any peer does it, so nothing would interoperate |
| Answer both modes on one listener | One port for all | See "No mixed listener" |

## Consequences

- STAMP works in both directions with stamp-suite and teaparty in the authenticated mode, and the HMAC TLV in both modes (evidence records `stampsuite-*-authenticated` and `teaparty-*-authenticated`). gotwampd without the mode still answers an authenticated packet in the unauthenticated format, which the peers refuse.
- With `stamp_authenticated`, TWAMP Light senders get no answer from the Light listeners: TWAMP Light and authenticated STAMP side by side need two gotwampd, since `stamp` belongs to the role and not to a listener.
- The key is used without stretching, so a passphrase can be guessed from one captured packet. The documentation asks for 32 random octets. The files accept shorter keys, since a peer may have one (teaparty's default is a single zero octet).
- There is no protection against replays, by design of STAMP. A replayed test packet is reflected again; a replayed reply counts as a duplicate, or as `late` or `stray`.
- The keys file is read at startup, like the others: a new key needs a restart of gotwampd.
- To revisit: a setting per listener, if someone needs both modes in one gotwampd; and a reload of keys, for all keys files together.
