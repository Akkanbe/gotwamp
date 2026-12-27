# 0026. Delegated measurements, and the active tools of `gotwamp mcp`

- Status: Accepted
- Date: 2026-12-27
- Related: PLAN P3 item 2, PLAN §11 #31, SPEC §9.2, §9.5, §9.6, §9.8, §10.8, §12.3, ADR 0010, ADR 0020, ADR 0030 (adds limits per client and
  bounds on ports and on the size of a packet)

## Context

ADR 0020 left out every tool that starts a measurement. Such a tool makes a host send packets to an address that a model chose, perhaps
because of a text it read. An agent that looks into a problem still needs to measure a path now and then. Until now a client of gotwampd could
do nothing but read, or everything: `ping` came with the right to delete sessions and to reload the configuration.

## Decision

The maintainer decided the frame:

1. **Off by default on both sides.** gotwampd delegates nothing unless its configuration says so, and `gotwamp mcp` offers no active tool
   unless it is started with a flag that says so.
2. **A third level of access** between read-only and full: everything a read-only client may do, bounded ad hoc measurements (`RunTest`,
   `ResolveTest`) and stopping one's own, and nothing else.
3. **gotwampd enforces the bounds**, over all clients together and whatever a client asks for: destinations, checked on the address the test
   really uses; rate, packets and duration of a test; tests at once; packets per time. A test beyond a bound is refused before anything is
   sent, with a reason the caller can act on.
4. **An audit record of every delegated test**, refused ones included.
5. **The Unix domain socket keeps full access**, unless `gotwamp mcp` needs a level there to be safe by default.

The rest follows from it.

**The level comes from the certificate**: `daemon.api.tcp.delegated_names`, in the pattern of `read_only_names`. A certificate that matches
several lists gets the lowest level.

**The switch is the list of destinations.** `daemon.delegation.destinations` is empty by default, and then every test is refused. There is no
separate `enabled`: a list that is needed anyway cannot be forgotten.

**Over the socket a client asks for less.** The request metadata `gotwamp-access: delegated` (or `read-only`) has gotwampd treat a call as one
of that level; it can lower the access, never raise it. `gotwamp mcp` sends it with every call. So the bounds, the budget and the audit
records hold for an agent over the socket, the default, and the socket needs no configuration. This binds the tools, not an agent with a
shell: whoever may open the socket can run `gotwamp ping`. Against that, only an account without access to the socket and a certificate help,
and the documentation says so. An older gotwampd ignores the metadata, so `run_test` first asks which level is in effect and refuses unless it
is the delegated one.

**One gate.** `RunTest` and `ResolveTest` plan and check a test in one function, and `RunTest` then passes the only place that looks up the
target. The address found there is checked and is the one the test connects and sends to; nothing looks the name up again, so a name cannot
change in between. IPv4-mapped addresses are compared as IPv4. In TWAMP Full the test packets go to the address of the control connection,
not to one that the server names.

**Two bounds more than the frame has.** `max_padding`, since a packet with 9000 octets of padding is sent as several fragments, which would
get around the bounds on packets. And a delegated test cannot choose a source address or another interface than `sender.defaults`: from another
VRF, an allowed address can be another host.

**The budget is a sliding window, charged at the start** with all packets of the test, until `budget_period` after its end. No moment has more
than `budget_packets` in the period before it. Nothing is given back for a test that is stopped or fails: otherwise a client could open one
control connection after the other without using any. Tests refused before their start cost nothing.

**A test that overstays is stopped.** What a test can take is computed from its parameters and refused if it is too long. A slow control
connection can add to it, so gotwampd also stops the test at `max_duration`.

**Refusals tell apart what waiting changes.** `ResourceExhausted` for the budget and the tests at once, with the time until there is room;
`PermissionDenied` for the others. Each names the key and its value.

**`run_test` and no `stop_test`.** `run_test` answers with the summary when the test is over, and reports progress to clients that ask. A test
ends with its call: when the client cancels it or goes away, the RPC ends, and with it the test. No test outlives its call, so there is
nothing for `stop_test` to stop. A test that can take more than 5 minutes is refused, whatever gotwampd allows.

**The read-only tools stay read-only by construction.** They get the same interface as before; only `run_test` gets one with `RunTest`.
`test/mcp` checks both kinds against what gotwampd refuses at each level.

## Options considered

| Option | Pros | Cons |
|--------|------|------|
| Bounds in gotwampd (chosen) | Hold for every client and for several agents together | gotwampd has more to configure |
| Bounds in `gotwamp mcp` | gotwampd does not change | An agent with the certificate goes around them; each process has a budget of its own |
| Metadata to ask for less over the socket (chosen) | `gotwamp mcp` is safe on the default connection without configuration | Binds only clients that send it |
| Levels by user ID on the socket | Would hold for a shell too | A user in the group of the socket has it for `gotwamp`; two levels for one socket need a second list to maintain. Can be added |
| A second socket for delegated clients | File permissions decide | Another listener, path and group to set up. Can be added |
| `run_test` returns a run ID at once, with tools to poll and stop | No long calls | Tests outlive the agent that asked; the model has to come back; gotwampd would have to keep results of ad hoc tests |
| Bounds per client | One client cannot use up the budget of the others | What the network sees is the sum. The names in the audit records tell who used it |
| Budget with refunds for unsent packets | More tests for clients that stop early | Connections without a limit |
| Rate limiter on the packets instead of a budget | Smooth | Distorts the send schedule of a measurement |

## Consequences

- An operator who wants an agent to measure sets the destinations, and gives `gotwamp mcp` its flag. Either alone changes nothing.
- Any port of an allowed address can be reached: a TCP connection to `control_port`, and UDP packets. The destinations should be reflectors.
  Changed by ADR 0030: only the ports of `control_ports` and `light_ports`.
- gotwampd looks up a name before it refuses it, so a client can have it send DNS queries for names of its choice. It takes one of the places
  of `max_concurrent` for that, and the refusal is in the log.
- One client can use the budget and the places of all. The audit records show which. Changed by ADR 0030: unless there is a limit per client.
- The budget starts anew with gotwampd.
- An authenticated client can fill the log with refusals; each is one line.
- A new parameter of `TestSpec` that sends packets elsewhere, or more of them, needs a check in `delegation.go`.
- To revisit when: agents need a budget of their own, sessions are to be delegated, or the socket needs levels of its own.
