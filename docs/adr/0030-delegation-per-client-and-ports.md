# 0030. Delegated measurements: limits per client, and ports

- Status: Accepted
- Date: 2026-12-27
- Related: ADR 0026, SPEC §9.2, §9.5, §9.6, §9.8, §10.8, §12.3, RFC 5357 §3.5, RFC 8545

## Context

ADR 0026 holds the tests of delegated clients within bounds, for all of them together. It accepted two gaps:

- One client can use all of `budget_packets` and hold every place of `max_concurrent`. The others are refused, and neither the refusal nor
  the metrics say who used it up.
- `destinations` bounds addresses, not ports. A client can have gotwampd open a TCP connection to any port of an allowed address, and send
  UDP packets to any port. That is a port scanner with the address of gotwampd, which firewalls may let through.

Going through every field of `TestSpec` for this found two more:

- The caller chooses the source port. gotwampd usually has CAP_NET_BIND_SERVICE for port 862, so a delegated client could have it occupy any
  free port below 1024 of its host for the time of a test, and answer nothing there.
- `max_padding` bounds the padding, not the packet. With 1400 octets of padding, the header of authenticated STAMP (112 octets) and its TLVs
  make a packet of two fragments: twice the packets that the budget counts, which is what `max_padding` is there to prevent.

## Decision

**A client is the name that its access comes from.** Its use counts for the entry of `delegated_names` that its certificate matches. So a
renewed certificate does not start with a new budget, and the operator finds the name in their own configuration. A client with full access
that asks for less goes by its entry of `allowed_names` (or the name of its certificate, without lists), and over the socket by its user ID.
All agents of one user are one client there; to tell them apart, give each a certificate.

**Two limits per client beside the totals**: `max_concurrent_per_client` and `budget_packets_per_client`. The totals stay what they were, the
ceiling of all clients. The default is 0, no limit of its own, as for `max_connections_per_source`: a configuration that exists keeps its
meaning. With two or more `delegated_names` and a 0, `gotwamp config validate` and the start warn. Setting the key to the total says that it is
meant, and ends the warning.

**They are limits, not reservations.** Whoever wants that no client can shut out another sets them so that the limits of all clients together
fit into the totals. Larger limits let a client use what others leave.

**One step.** A test takes its place, and later its packets, from its client and from the total under one lock, or from neither. It gives
back to the same two. The client's own limit is checked first, so a client that is over it hears of that.

**Refusals tell whose limit it is.** The message names `..._per_client` and "this client", or the total and "all clients together", and the
time until both have room. Asking for more than a whole limit says that waiting does not help. The status stays ResourceExhausted. The names
of other clients are not told to a client; the audit record of a refusal by a total lists those that use the most.

**A client sees its own use and that of all**, in `GetStatus`, `GetCapabilities`, `gotwamp status` and the tools of `gotwamp mcp`.

**Bounded state.** gotwampd keeps the entries of `delegated_names` apart, and up to 1024 other clients, of which it forgets those with nothing
in use. Others beyond that share one more entry with the limits of one client; the totals count them exactly. The label `client` of the metrics has the entries of `delegated_names` and `(other)`.
As before, a restart begins with nothing used.

**Three lists of ports**, of ports and ranges:

- `control_ports`, default 862: where a Full test may connect to.
- `light_ports`, default 862: where a Light or STAMP test may send to.
- `sender_ports`, default 1024–65535: from where a test may send. Without a `sender_port`, all of its `sender_port_range` has to be in it.

An empty `control_ports` or `light_ports` delegates no test of that mode. The defaults of `sender.defaults` get no exemption: what may be
reached is in one place. A default outside the lists is a warning.

**The test port of a Full session stays with the server.** The packets go to the address of the control connection, whatever the server
answers, and to the port of its Accept-Session. A server that names another service of its own host could as well send to it itself.
`receiver_port` in Full only asks for a port. A list for it would refuse servers for a port that they chose from their dynamic range.

**The defaults are the restrictive ones, although `destinations` allowed every port before.** An operator who writes `destinations` names
reflectors, and 862 is where RFC 5357 and RFC 8545 put them. Other ports are open only if nobody thinks of them, which is what a default is
for. A delegation to reflectors on other ports is refused until the list has them, with a message that names the key. `[1-65535]` sets back
the old meaning, with a warning. gotwamp has no release yet, so there is no better time.

**The packet is bounded with its padding.** The UDP payload of a test packet has at most 1452 octets, one Ethernet frame over IPv4 and IPv6, or
`max_padding` + 52 if that is more. 52 keeps it at 1452 for the default `max_padding` of 1400, and leaves room for every header of TWAMP
without extensions. An operator who raises `max_padding` allows fragments, as before.

### The fields of `TestSpec`

| Field | Bound |
|-------|-------|
| `target`, `ipv` | `destinations`, on the address that is used |
| `source_address`, `interface` | Refused, or only that of `sender.defaults` |
| `mode`, `control_port`, `receiver_port` | `control_ports`, `light_ports`; in Full the server chooses `receiver_port` |
| `sender_port`, `compat.sender_port_range` | `sender_ports` |
| `count`, `interval`, `interval_distribution` | `max_packets`, `max_rate_pps`, `max_duration`, the budgets. The rate of an exponential distribution is a mean |
| `timeout`, `compat.end_delay` | Count towards `max_duration` |
| `control_timeout` | The test is stopped at `max_duration` |
| `padding`, `extensions`, `require_extensions`, `stamp_tlvs`, `stamp_hmac_tlv`, `stamp_authenticated` | `max_padding` and the size of the packet |
| `octets_to_reflect`, `padding_to_reflect` | None: they say what the reflector copies from a packet of the same size |
| `compare` | All bounds hold for the comparison as one test, with the largest padding of its rows |
| `profile` | None: the bounds hold for the parameters that result |
| `security`, `key_id` | None: only keys of `sender.keys_file`, which the server must know. Neither sends more |
| `max_pbkdf2_count` | None: at most 4,194,304 iterations, once per connection, and only if an allowed server asks for them. `max_concurrent` limits how many at once |
| `dscp`, `ttl`, `dont_fragment`, `padding_fill`, `compat.control_dscp`, `stamp_reply_dscp` | None: no more, no larger and no other packets. A DSCP can use a better class of the network, within the rate |
| `dscp_ecn_monitoring`, `timestamp_format`, `ssid`, `stamp`, `stamp_zero_ssid` and the rest of `compat` | None: they change what is in a packet or how a reply is read |
| `thresholds`, `min_samples`, `accuracy_budget` | None: they only judge the result |

STAMP has no Return Path TLV here (RFC 9503), which has replies sent elsewhere. It would need a bound.

## Options considered

| Option | Pros | Cons |
|--------|------|------|
| Limits per client, 0 by default, with a warning (chosen) | Existing configurations keep their meaning | An operator who ignores the warning has the gap |
| A default share, such as total / number of names | No gap by default | An existing configuration refuses tests that it allowed; with a `max_concurrent` of 2 and three names there is nothing to divide |
| Fair queueing, or reservations | Nobody is shut out | Tests would wait, or the budget would lie unused; hard to explain in a refusal |
| A map of limits per name | Different clients, different limits | More to configure; can be added, with these keys as its default |
| Identity by certificate fingerprint | Already in the audit records | A renewal, or a second certificate, gives a new budget |
| Lists of ports beside `destinations` (chosen) | Existing entries keep their form; TCP and UDP apart | Every destination has the same ports |
| Ports within an entry, `192.0.2.0/24:862` | Per destination | Awkward with IPv6 prefixes; does not say whether TCP or UDP. A list of rules can be added |
| One list for TCP and UDP | One key less | Opening UDP for a Light reflector on 20000 opens TCP 20000 too |
| All ports by default, with a warning | Nothing changes | The gap stays where nobody reads warnings |
| A list for the test ports of Full sessions | Bounds the server too | The server is trusted for its own address already, and its dynamic range is not known to the operator |

## Consequences

- Delegations to other ports than 862 need the new keys.
- With `max_concurrent_per_client` and `budget_packets_per_client` set, a client cannot starve the others.
- What the bounds cannot tell apart: several agents with one certificate or one user.
- An allowed host that runs a hostile TWAMP server can have gotwampd send the packets of a test to any UDP port of its own address.
- A new parameter of `TestSpec` needs a row in the table above, and a check in `delegation.go` if it sends more, larger or other packets.
- To revisit when: clients need different limits, or destinations different ports.
