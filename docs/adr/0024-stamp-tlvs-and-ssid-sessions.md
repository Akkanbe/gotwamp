# 0024. STAMP: the TLVs of RFC 8972 and sessions by SSID, without authentication

- Status: Accepted. Superseded in part by [ADR 0025](0025-stamp-authentication.md): the authenticated mode and the HMAC TLV are in scope there, and the sender can stop on a zero SSID
- Date: 2026-12-26
- Related: RFC 8762 §4, RFC 8972 §3–§4, SPEC §6.7, §9.5, §11.2 (CMP-15, CMP-27, CMP-28), PLAN §11 #28, [ADR 0003](0003-light-reflector-per-flow-sequence.md), [ADR 0011](0011-auth-layer-and-keystore.md), [ADR 0012](0012-stamp-compatibility-scope.md) (superseded in the parts below), [ADR 0022](0022-json-output-stability.md)

## Context

ADR 0012 limited STAMP to the base packet and the Extra Padding TLV. One reason was that nothing could verify more: the only peer in view was SR Linux hardware. Since then two independent implementations, stamp-suite and teaparty, run in `make interop-stamp`, and both have TLVs.

The TLVs give what TWAMP cannot: the address a packet arrives from behind a NAT, how the reflector takes its timestamps, the DSCP in both directions, counters of both ends, and the time the previous reply left. A sender behind a NAT or with many tests on one port also needs its sessions told apart by more than the addresses. RFC 8972 §3 requires it: the Session-Reflector "MUST identify a STAMP Session using the SSID in combination with elements of the usual 4-tuple for the session".

## Decision

The maintainer decided the scope (PLAN §11 #28). It replaces, in ADR 0012, "TLVs: parse them, set flags only, and return them" and, of its "Out of scope", TLV processing and session identification by SSID. The rest of ADR 0012 stays.

- **In scope**: the reflector processes Extra Padding, Location, Timestamp Information, Class of Service, Direct Measurement and Follow-Up Telemetry. The sender can ask with all of them (`stamp_tlvs`; Extra Padding by `padding`) and reports the answers. The reflector identifies sessions by the addresses, the ports and the SSID.
- **Out of scope**: the authenticated mode and the HMAC TLV. They get an ADR of their own, since they need keys. The codec carries an HMAC TLV already, the reflector returns it as not understood, and the sender obeys the I flag. The Access Report TLV is out as well: with it a sender tells the reflector of changes in its 3GPP or non-3GPP access, which gotwamp knows nothing of.
- **Deviation kept**: the octets after the base packet are TLVs only when the first one is `100xxxxx`. A TLV sent without the U flag comes back unchanged, as TWAMP padding, where RFC 8972 §4 would have the U flag set. The maintainer confirmed this on 2026-12-26: only a sender that breaks its own MUST is affected, and TWAMP Light senders with padding keep working on the same port. SR Linux has the same rule.

A user-space reflector cannot know everything the TLVs ask for. The rule is to report what is known, and zero, "not available" in the terms of the RFC, for the rest:

- **Location**: no source MAC address, which a UDP socket does not see. `light.stamp_location: false` answers with zeros. RFC 8972 §4.2.2 requires such a control.
- **Timestamp Information**: `SW Local`, or `HW Assist` for T2 from a network card. The synchronization source is `Local free-running` or not known, never NTP or PTP: the kernel says whether the clock is synchronized, not with what.
- **Class of Service**: the local policy that RFC 8972 §4.4 asks for is `light.dscp_policy`. With `copy` the sender already chooses the DSCP of its replies, so DSCP1 gives it nothing new. With `fixed` any other DSCP1 is refused (RP=1), and the reply keeps the fixed DSCP. The RFC would have it use the received one, which would undo the policy.
- **Direct Measurement**: "in-profile" are the test packets of the session and nothing else. All counters include the present packet, also the one for replies. Without a flow entry there is nothing to count, and the TLV is returned with the U flag.
- **Follow-Up Telemetry**: T3 as written into the previous reply, taken in user space.
- **An HMAC TLV** makes the reflector leave all TLVs of the packet unprocessed, since RFC 8972 §4.8 has the HMAC verified before any of their data is used.

The SSID identifies a session only if the MBZ octets after it (16–43) are zero. At its offset a TWAMP Light sender has padding, and with random padding every packet would otherwise open a flow.

The sender reports what the TLVs say and computes nothing from it. Loss, delay and the validity of a run come from the base packet as before, so a reflector that answers no TLV, or answers wrongly, changes no result.

## Options considered

| Option | Pros | Cons |
|--------|------|------|
| Process the TLVs that a user-space reflector can answer, and identify sessions by SSID (chosen) | Covers what stamp-suite and teaparty have, so each TLV is verified with other software. TWAMP Light senders see no change | More fields to document. Some values are only partly known |
| All of RFC 8972 with the authenticated mode | Complete | Needs keys, their distribution and a second authentication scheme beside that of TWAMP. Delays the rest |
| Keep returning the TLVs unprocessed | No work | Reflectors of other makers do more, and gotwamp cannot use what they offer |
| Take every octet after the base packet for TLVs when `light.stamp` is on | Conforms to RFC 8972 §4 for a sender without the U flag | Corrupts the padding of TWAMP Light senders on the same port, or needs a second port |
| Take the transmit time of the previous reply from the kernel, for Follow-Up Telemetry | Closer to the wire than T3 | Needs the error queue read for every reply in the reflector's receive loop, for a gain of a few microseconds |
| Use the counters and follow-ups for the loss split and the reverse delay | Better figures with stateless reflectors | The RFC leaves open what is counted, and the peers differ (stamp-suite does not count the present reply). ADR 0022 also asks for a new field when a meaning changes |

## Consequences

- `gotwamp ping --light --stamp --stamp-tlv …` and monitoring sessions show the location, the timestamp method, DSCP remarking in both directions, counters and follow-ups. The new fields of the API, of the JSON output and of JSON Lines are additions.
- STAMP sessions with different SSIDs on one address and port are now separate flows, each numbered from 0. Before, they shared a sequence. The flow table fills faster with a sender that uses many SSIDs; `max_flows` bounds it as before.
- A Class of Service TLV can now change the DSCP of a reply under `dscp_policy: copy`.
- Two requirements of RFC 8972 §3 are not met. There is no list of provisioned sessions: the ACL takes its place. And the sender has no setting to stop when the reflector returns a zero SSID: it goes on and counts these replies.
- The kernel transmit time for Follow-Up Telemetry and the synchronization source from a time daemon can be added without a change of the interface.
- To revisit: with the ADR on authentication, which also decides on the HMAC TLV; and when SR Linux or a device has run against the TLVs.
