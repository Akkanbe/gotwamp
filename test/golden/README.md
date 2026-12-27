# Golden byte sequences

Fixed byte sequences of TWAMP messages and packets, transcribed field by field by hand from the RFC figures
(RFC 4656 §3.1, §3.5, §3.7, §4.1.2; RFC 5357 §3.5, §3.8, §4.2.1; RFC 6038 §4.2/§4.3; RFC 7750 §2.2).
They were written independently of the encoder code, and the golden tests in `internal/twamp/wire` check that
"decoding yields the expected values" and "encoding the expected values yields exactly these bytes".

## Format (`*.hex`)

- Two hexadecimal digits per octet. Whitespace and newlines are ignored.
- `#` starts a comment that runs to the end of the line. The leading comment on each line gives the offset
  in the RFC figure and the field name.
- Values are typical ones seen in interoperability testing (padding 27, Timeout 2s, DSCP EF, and so on), using
  a different pattern for every octet so that swapped fields are detected.

## Authenticated-mode cryptography (`auth-vectors.txt`)

Expected values for the Authenticated / Encrypted / Mixed modes: key derivation (PBKDF2-HMAC-SHA1, 16 octets),
Token (AES-128-CBC, IV 0), test session keys (AES-ECB / CBC from the SID), test packet HMAC and encryption, and the
control stream (CBC chaining from Client-IV / Server-IV and the HMAC coverage). `auth-vectors.py` computes them
independently of gotwamp with Python's hashlib / hmac and the openssl command. One value per line as
`name hex`; lines starting with `#` are comments.

```sh
python3 test/golden/auth-vectors.py > test/golden/auth-vectors.txt   # regenerate (inputs are fixed)
```

## Exponential deviates (`exp-deviates.txt`)

The test vectors of RFC 4656 Appendix B for the pseudo-random generator of its §5: a seed and the sum of the first
1,000,000 deviates per line. `internal/twamp/deviate` is tested against them.

## Output of twping (`twping-machine.txt`, `twping-raw.txt`)

One run as perfSONAR's twping reports it with `-M` and with `-R`. owamp has no sample of either in its documentation
and **these files are not captured output**: `twping.py` writes them from the format strings and definitions of
owamp's source (https://github.com/perfsonar/owamp, commit 2ec76087c5bfd112cd259ab0626a66ad1dd7f4df,
`owamp/stats.c` and `owping/owping.c`), without using gotwamp. `internal/cli/twping_test.go` compares gotwamp's output
for the same run. The comparison with a real twping is `TestMachineKeys` of `test/interop/perfsonar`.

```sh
python3 test/golden/twping.py   # rewrites both files (the inputs are fixed)
```

## M7 extensions (RFC 6038 / RFC 5938 / STAMP)

The following files, transcribed by hand from the RFC figures, are checked by `internal/twamp/wire/golden_ext_test.go`,
unless another test is named.

- `start-n-sessions.hex` / `start-n-ack.hex` / `stop-n-sessions.hex` / `stop-n-ack.hex`: the Individual Session Control
  messages of RFC 5938 §3.2 to §3.5
- `sender-packet-symmetrical.hex` / `reflector-packet-symmetrical.hex`: Symmetrical Size per RFC 6038 §5.1.4 / §5.2.2
  (the sender's 27-octet MBZ and the padding returned unchanged)
- `reflector-packet-auth-dscpecn.hex`: the authenticated / encrypted reply with the S-DSCP-ECN octet, RFC 7750 §2.2.1
  Figure 3, in plaintext (`reflector-packet-dscpecn.hex` is the unauthenticated one, Figure 2; the sealed packets are
  `reflector_dscpecn_auth` / `reflector_dscpecn_enc` in `auth-vectors.txt`); both in `golden_test.go`
- `sender-packet-symmetrical-dscpecn.hex` / `reflector-packet-symmetrical-dscpecn.hex`: Symmetrical Size combined with
  DSCP and ECN Monitoring, RFC 7750 §2.2.2 Figure 4 (28 MBZ octets) and the reply
- `sender-packet-reflect-octets.hex` / `reflector-packet-reflect-octets.hex` /
  `reflector-packet-reflect-octets-dscpecn.hex`: Reflect Octets with the least padding RFC 6038 §4.2 allows, the reply
  of the same length (§5.2.1), and the reply with DSCP and ECN Monitoring, 3 octets longer so that no octet to be
  reflected is lost
- `stamp-sender.hex` / `stamp-reflector.hex`: the STAMP base packets of RFC 8762 §4.2.1 / §4.3.1 and the SSID / TLV of RFC 8972
- `stamp-tlvs-sender.hex` / `stamp-tlvs-reflector.hex`: the STAMP TLVs of RFC 8972 §4.1–§4.7 (Figures 7–15) as a
  Session-Sender asks with them, and the answer of a stateful Session-Reflector
- `stamp-auth-sender.hex` / `stamp-auth-reflector.hex`: the packets of STAMP's authenticated mode, RFC 8762 §4.2.2 /
  §4.3.2 with the SSID and the HMAC TLV of RFC 8972 §3 / §4.8. `stamp-auth.py` writes both files: the fields are
  transcribed by hand, and the HMACs come from Python's hmac and hashlib (`internal/twamp/wire/stampauth_test.go`)

## PTPv2 timestamps (RFC 8186)

`sender-packet-ptpv2.hex` / `reflector-packet-ptpv2.hex`, checked by `internal/twamp/wire/golden_ptpv2_test.go`: the
unauthenticated packets with truncated PTPv2 timestamps (seconds and nanoseconds since 1970 in TAI, here with
TAI − UTC = 37 s) and the Z bit of the Error Estimate set.
