# Connecting an AI Agent (MCP)

`gotwamp mcp` lets an AI agent read what gotwampd measures: its state, the monitoring sessions, their results, and who measures against its reflector. It is a server of the [Model Context Protocol](https://modelcontextprotocol.io/) (MCP) over stdio: the agent's MCP client starts the command and talks to it on stdin and stdout. The specification is [SPEC §10.8](../SPEC.md#108-gotwamp-mcp), the reasons are in [ADR 0020](../adr/0020-mcp-server.md) and [ADR 0026](../adr/0026-delegated-measurements.md).

**The tools only read** unless you say otherwise. None makes gotwampd send a packet, and none changes a session or a setting. [Letting the agent run tests](#letting-the-agent-run-tests) takes a flag here and a list of destinations in gotwampd's configuration.

## Setting It Up

The client needs a command, its arguments and nothing else. Many clients take a JSON file of this form; its place and its outer keys depend on the client. Use the absolute path of `gotwamp` if the client does not have your `PATH`.

### On the Host of gotwampd

```json
{
  "mcpServers": {
    "gotwamp": {
      "command": "gotwamp",
      "args": ["mcp", "--socket", "/run/gotwamp/gotwampd.sock"]
    }
  }
}
```

The user that runs the client must be allowed to open the socket (`daemon.api.socket_group`). Such a user has full access to gotwampd: the tools do not use it, and ask gotwampd not to grant it, but an agent that can also run commands could run `gotwamp ping`. To rule that out, use a certificate as below, and a user without access to the socket.

### From Another Host, With a Read-Only Certificate

1. Expose the API with `daemon.api.tcp`, and make a client certificate as described in [config.md](config.md#remote-management-daemonapitcp), here with the CN `ai-agent`
2. Put that name in `read_only_names`, not in `allowed_names`:

   ```yaml
   daemon:
     api:
       tcp:
         listen: "192.0.2.10:9443"
         ca: /etc/gotwamp/tls/clients-ca.pem
         cert: /etc/gotwamp/tls/gotwampd.pem
         key: /etc/gotwamp/tls/gotwampd-key.pem
         allowed_names: [noc-admin]
         read_only_names: [ai-agent]
   ```

3. Configure the client. Use absolute paths:

   ```json
   {
     "mcpServers": {
       "gotwamp": {
         "command": "gotwamp",
         "args": [
           "mcp",
           "--server", "192.0.2.10:9443",
           "--tls-ca", "/home/agent/gotwamp/ca.pem",
           "--tls-cert", "/home/agent/gotwamp/ai-agent.pem",
           "--tls-key", "/home/agent/gotwamp/ai-agent-key.pem"
         ]
       }
     }
   }
   ```

gotwampd then refuses everything else to this certificate, whatever program uses it. To read from several gotwampd, add an entry with a name of its own for each.

The environment variables of the CLI (`GOTWAMP_SOCKET`, `GOTWAMP_SERVER`, `GOTWAMP_TLS_*`) work too, but some clients do not pass their environment on. A `--socket` or `--server` among the arguments goes before them.

<a id="letting-the-agent-run-tests"></a>
### Letting the Agent Run Tests

With `--allow-tests` the agent also gets `run_test`, with which gotwampd sends test packets to a target that the agent chooses. gotwampd bounds these tests, and refuses all of them until you list the destinations:

1. In gotwampd's configuration, set the destinations and, if the defaults do not suit, the other bounds ([config.md](config.md#delegated-tests)). For an agent on another host, put its name in `delegated_names` instead of `read_only_names`. Then restart gotwampd:

   ```yaml
   daemon:
     api:
       tcp:
         # listen, ca, cert, key as above
         allowed_names: [noc-admin]
         delegated_names: [ai-agent]
     delegation:
       destinations: [192.0.2.0/24]   # the reflectors that may be measured, on port 862
   ```

2. Add `--allow-tests` to the arguments: `"args": ["mcp", "--allow-tests", ...]`

- For reflectors on other ports than 862, add `control_ports` (TWAMP Full) or `light_ports` (Light and STAMP)
- With several agents, set `max_concurrent_per_client` and `budget_packets_per_client`, so that none uses up what the others need, and give each a certificate of its own. Agents that share a name, or a user over the socket, count as one
- The bounds hold over the socket too: with every call, `gotwamp mcp` asks gotwampd to treat it as a delegated client. That binds `gotwamp mcp`, not an agent that can run other commands as that user. With a certificate in `delegated_names`, gotwampd holds every program that uses it to the bounds
- `run_test` answers when the test is over, at most 5 minutes and the setup later. It reports progress to clients that ask for it. Canceling the call, or closing the client, stops the test
- Clients show that `run_test` is not a read-only tool, and most ask you before they call it
- Every test, and every refusal, is in gotwampd's log with `component=audit`

### Checking It Without a Client

This prints one line of JSON with the state of gotwampd, or with the reason why it cannot be reached:

```sh
echo '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_status","_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}' |
  gotwamp mcp --socket /run/gotwamp/gotwampd.sock
```

## Tools

| Tool | What it returns | Arguments |
|------|------|------|
| `get_status` | Version, roles, clock and timestamping, result store, exporters | |
| `get_capabilities` | What this gotwampd supports and has enabled | |
| `list_sessions` | The monitoring sessions with their latest result, by name, in pages | `limit` (5), `page_token` |
| `get_session` | One monitoring session, with its latest result and error | `name` |
| `get_session_stats` | The stored results of a session, oldest first, at most 100 | `name`, `last` (5), `since`, `page_size`, `page_token` |
| `watch_results` | The next results, as they come | `sessions` (all), `max_events` (5), `max_seconds` (30) |
| `resolve_test` | What a test would run with, all defaults filled in. Nothing is sent | `target` and any other parameter of a test |
| `get_reflector_status` | Listeners, connections and packet counters of the reflector | |
| `list_reflector_sessions` | Who measures against the reflector, in pages | `kind`, `limit` (50), `page_token` |
| `run_test` (only with `--allow-tests`) | The summary of a test that gotwampd runs now, or the bound that it exceeds. With `compare`, a summary for each value | `target` and any other parameter of a test |

- The results have the shapes of [output.md](output.md). The client gets them as structured content and as text. Characters that a terminal can act on are escaped in both, and in the texts of errors ([Conventions](output.md#conventions))
- `warnings` in the results of `resolve_test` and `run_test` names the arguments that have no effect, such as a `key_id` without `security` ([config.md](config.md#settings-without-effect)). The test runs all the same. `run_test` leaves it out when there are none
- When a page is not the last one, `next_page_token` is there and not empty, and a second text says how to go on
- The defaults keep a result short, since a model reads all of it: a session with its latest result takes about 6 KB, and more with thresholds. The model can ask for more, up to the limits of [SPEC §10.8](../SPEC.md#108-gotwamp-mcp)
- `compare` in `resolve_test` and `run_test` measures 2 to 8 DSCPs or packet sizes in one test, as [`gotwamp ping --compare`](troubleshooting.md#comparing-traffic-classes-and-packet-sizes) does. The bounds of `daemon.delegation` hold for all values together, so a comparison needs a `max_packets` that leaves enough for each. Its result has a summary per value, about 5 KB each
- `dont_fragment` keeps the test packets whole, so that a comparison over `padding` [finds the path MTU](troubleshooting.md#finding-the-path-mtu). `not_sent_too_large` and `not_sent_mtu` in a summary tell what the host of gotwampd itself did not send. `daemon.delegation.max_padding` is 1400 by default: larger sizes need a higher bound
- `watch_results` can take up to `max_seconds`. Clients have time limits of their own for a call: raise the client's, or ask for a shorter watch

## What to Know Before You Connect an Agent

- **The agent sees what a read-only client sees**: targets, addresses, session names and labels, key IDs, the paths of files, and results. All of it goes to the provider of the model that the agent uses. Keys, passphrases and the values of `export.otlp.headers` are not part of the API
- **Results contain text written by others**, such as labels and the error messages of peers. A model can take such text for instructions. The server tells it not to, which is no guarantee: mind what else the agent is allowed to do
- **Load**: a server has at most 8 calls in progress. Each `watch_results` counts towards `daemon.limits.max_watchers` (32), as `gotwamp watch` does
- **MCP revisions**: 2026-07-28, 2025-11-25 and 2025-06-18. Older clients are answered with 2025-11-25 and may leave

## When It Does Not Work

The log of the server is on stderr, which most clients keep in a log file. It has a line for each call that fails and each message it refuses.

| What you see | Reason |
|------|------|
| The client says that the server ended at once | The arguments, or a TLS file that cannot be read. Run the command in a terminal: it prints the reason and exits with status 2. If it waits for input, it is fine |
| `cannot connect to gotwampd at ...` | gotwampd is not running, the path or address is wrong, or the user may not open the socket. The server goes on: once gotwampd is there, the next call works |
| `cannot connect to gotwampd at ...: ... tls: bad certificate` | gotwampd refused the certificate: another CA signed it, or its name is in no list of `daemon.api.tcp`. gotwampd logs `API client refused` with the reason |
| `Unknown tool` | The agent asked for something that there is no tool for, such as starting a session, or a test without `--allow-tests` |
| `this gotwampd delegates no tests` | `daemon.delegation.destinations` is empty, or gotwampd was not restarted since it was set |
| `this client may only read` | The certificate is in `read_only_names`. Move its name to `delegated_names` |
| `... (daemon.delegation.max_packets)` or another key of `daemon.delegation` but those below | The test exceeds that bound. The agent can ask for a smaller one; `get_status` shows it the bounds |
| `... (daemon.delegation.max_concurrent_per_client)` or `budget_packets_per_client` | This agent has used up its own share. The message says when there is room again |
| `... (daemon.delegation.max_concurrent)` or `budget_packets` | All delegated clients together have used up what there is. The message says when there is room, and gotwampd's log which clients used it (`used_by`) |
| `... (daemon.delegation.control_ports: ...)`, `light_ports` or `sender_ports` | The port is not in the list. Add it if a reflector is there |
| `this gotwampd is too old for run_test` | It does not know delegated tests. Upgrade it |
| `this gotwampd is too old for compare` | It would measure one value only. Upgrade it |
| `this gotwampd is too old for dont_fragment` | It would fragment the test packets. Upgrade it |
| `too many calls` | More than 8 calls at once. The agent can try again |
