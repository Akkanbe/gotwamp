# 0029. Test packets that are not fragmented

- Status: Accepted
- Date: 2026-12-27
- Related: SPEC §6.1, §6.1.2, §6.4, §6.5, §7.2, §7.7.1, §9.5, §9.6, §10.3, ADR 0022, ADR 0026, ADR 0028

## Context

gotwamp clears the DF bit on every test packet, and the sending host fragments what exceeds its MTU. This is the right default: a padding above
the MTU still gives a measurement. But a comparison of packet sizes (ADR 0028) then shows an MTU problem only where fragments are dropped. A path
whose tunnel takes 1400 octets passes every size, while TCP or a tunnel protocol that sets DF fails on it.

## Decision

The maintainer decided the frame:

1. **A parameter of a test**, `dont_fragment`, off by default: in `sender.defaults`, in a monitoring session, in `TestSpec` and as
   `gotwamp ping --dont-fragment`; in Full and Light, with and without gotwampd, in ad hoc tests, comparisons and sessions, over IPv4 and IPv6.
2. **Every test packet leaves whole**, in IPv4 with DF, or not at all. The TWAMP-Control connection is not concerned.
3. **The result does not depend on whether an ICMP error comes back**, as far as the kernel allows.
4. **A packet that the host itself refuses for its size is a result**: the run goes on, the packet is lost, and the output says how many were not
   sent and the MTU, in fields and not only in a message.
5. **The reflector has a setting of its own**, off by default, for its replies.
6. **Delegated clients may use it** without a bound, and it is in the audit record. No peer profile sets it.

What follows from it:

**`PROBE`, not `DO`.** Linux has two modes of `IP_MTU_DISCOVER` that set DF. Both refuse a packet that does not fit, with `EMSGSIZE`; they differ
in what they compare it with. Observed on Linux 6.18 with a Linux router whose next link takes 1400 octets. The host's interface has 1500, and
five packets were sent from an unconnected socket, as IP packets of 1328, 1428, 1428, 1500 and 1501 octets:

| Mode | ICMP errors arrive | ICMP errors are filtered |
|------|------|------|
| `DONT` (the default of gotwamp) | All five leave with DF clear, the last in two fragments | The same |
| `DO` | 1328 and the first 1428 leave with DF. The second 1428, 1500 and 1501 are refused by the host | All leave with DF but 1501, which is refused |
| `PROBE` | All leave with DF but 1501, which is refused | The same |

With `DO` the first packet of a size is lost on the path and the next ones are refused by the host, once an ICMP error taught it the MTU of the
path. The same path gives two pictures, and one test changes what the next one sees, for the 10 minutes that the route cache remembers. `PROBE`
looks at the MTU of the outgoing interface only. It ignores what ICMP errors told and the `mtu` of a route, so a size is sent, or refused, from the first
packet to the last. What it gives up is that the host tells the MTU of the path. A comparison of sizes finds that without the help of routers.

**The same mode for IPv6.** `IPV6_PMTUDISC_PROBE` compares with the MTU of the interface and does not fragment. There is no DF bit in IPv6: only
the source fragments (RFC 8200 §4.5), so that not fragmenting at the source is all there is to ask for. Observed on Linux 5.4, 5.15, 6.5, 6.8
and 7.0, on loopback with an MTU of 1500: an IPv6 packet of 1500 octets leaves without a Fragment header and one of 1501 is refused, while
`IPV6_PMTUDISC_DONT` sends the latter in two fragments. The component test `TestDontFragment` passes on the same kernels between two network
namespaces, over IPv4 and IPv6 (`test/kernels`).

**A refused packet counts as sent and becomes lost after the timeout.** It is a test packet that got no reply, and whoever looks at the loss, a
threshold or the exit status, must see it as such, wherever on the path the size fails. `not_sent_too_large` says how many of the lost ones never
left, `not_sent_mtu` why. An older reader that knows neither still sees the loss. `send_error` remains what it was, a failure that says nothing
of the path, and is not in `sent`.

**The MTU comes from the error queue of a socket of its own.** `getsockopt(IP_MTU)` returns the MTU of the path as the host believes it, 1400 in
the example while the packets are compared with 1500. The kernel tells the value it compared with only to a socket with `IP_RECVERR`, and that
option on the test socket would make its reads fail with every ICMP error on the way. So when a run or window sees its first refusal, a
second socket sends one packet of that size, from the same address and with the same TOS, since policy routing may choose the route by
either, is refused as well and reads the MTU.

**The reflector drops a reply that is refused**, with the reason `reply_too_large` in its counters, and logs the first at once and later ones at
most once a minute. One key, `reflector.dont_fragment`, holds for Full and Light, as `ttl` and `max_packet_size` do: it describes the host's
packets and not a protocol.

**An older gotwampd ignores the field and would fragment**, which looks like a path without a limit. `gotwamp` asks `ResolveTest` first and refuses
with exit status 4, as for comparisons and thresholds.

## Options considered

| Option | Rejected because |
|--------|------------------|
| On by default | A padding above the MTU would turn from a measurement with a warning into 100% loss |
| `IP_PMTUDISC_DO` | The result depends on ICMP and on earlier tests, as shown above |
| `IP_PMTUDISC_INTERFACE` / `OMIT` | Both take the MTU of the interface, but clear DF, and `OMIT` fragments |
| Reporting the MTU that an ICMP error tells | It needs `IP_RECVERR` on the test sockets, and routers that send the errors. A tool that shows a number only on some paths invites wrong conclusions from its absence. It can be added |
| Finding the path MTU by a search | `--compare` with sizes around the candidates answers it in one or two calls, with loss and delay per size |
| A refused packet as `send_error`, outside `sent` | A row whose every packet is refused would have 0 sent and no loss: no threshold on loss would see it |
| A refused packet in neither `sent` nor `lost`, with counts of its own | Every reader of a loss ratio would have to know the new count to see that a size does not pass |
| An error of the run, or a refusal of the test before it starts | One value of a comparison would end the others. Which MTU holds is known only once the route is |
| Lost at once instead of after the timeout | A second way for a packet to become lost, to spare one timeout at the end of a run |
| A reason on each `lost` event | The count per run says the same, since in one test all packets have one size |
| A key each for `reflector.control` and `reflector.light` | No case where one should fragment and the other not |

## Consequences

- `gotwamp ping --compare padding=... --dont-fragment` finds the path MTU in the forward direction, also where ICMP is filtered.
- A reply is as large as its test packet with gotwampd, with Symmetrical Size (RFC 6038) and with STAMP. When the replies are not fragmented
  either, a size that fails may fail on the way back. When every packet of a size is lost, the sender cannot tell; the counters of the reflector can.
- With another vendor's reflector only the forward direction is tested, unless it has such a setting.
- A route with an `mtu` below that of the interface is not respected by these packets: they are sent, and it is up to the path to drop them.
- The test packets of a run with refused ones still take their time: the run ends after the timeout.
- Kernel transmit timestamps are paired with their packets by a counter of the kernel (`SOF_TIMESTAMPING_OPT_ID`). Before Linux 6.8
  the kernel counts a packet before it compares its size with the MTU, since then after. Observed with packets 0 and 1, a refused
  one and another: Linux 5.4, 5.15 and 6.5 number the last one 3; 6.8, 6.18 and 7.0 number it 2 (`TestKernelNumbersRefusedPacket`
  logs what the running kernel does). A socket therefore sets `OPT_ID` anew
  after a refused packet, which starts the counter at 0 on every kernel, and keeps the timestamps that were in the queue for the
  packets before. Without this, a monitoring session on an older kernel would lose every transmit timestamp after its first
  refused packet and fall back to user-space send times. A timestamp of an earlier packet that arrives only after a refused
  send has been made would be taken for a later packet; with software and hardware timestamps that arrive within the interval
  of the packets this does not occur.
- What ADR 0028 says of fragments holds for a comparison without the option.
