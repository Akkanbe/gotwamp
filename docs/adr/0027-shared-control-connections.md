# 0027. Monitoring sessions that share a control connection

- Status: Accepted
- Date: 2026-12-27
- Related: PLAN §6 P4 "Reuse a Full control connection", PLAN §11 #32, SPEC §5.6, §5.6.1, §9.2, §9.3, §9.5, RFC 5938, RFC 5357 §3

## Context

A Full run opens a control connection, requests one session, measures, and closes. A site that measures one path in eight DSCP values has eight
connections to one reflector, and each periodic session makes a new one for every run, with the TCP handshake, the Greeting and, with a key, the
PBKDF2 derivation at both ends. Reflectors in routers often allow only a few connections. TWAMP-Control can carry several sessions on one
connection, and gotwamp's server has always accepted that.

What stands against it is fate: sessions on one connection are lost together. RFC 5357 without extensions also starts and stops all sessions of a
connection at once, so that a session could not end alone.

## Decision

The maintainer decided the frame:

1. **Opt-in, per session definition**, and off by default. An existing configuration behaves as before. Monitoring sessions of gotwampd only;
   ad hoc tests keep their own connection.
2. **Only when everything that belongs to the connection is the same.** A difference is a configuration error where the file shows it, otherwise
   the session gets a connection of its own, and the log says why.
3. **Only with Individual Session Control** (RFC 5938). Without it: separate connections, and the status says so.
4. **The end of one session does not touch the others**, whatever ends it.
5. **The loss of the connection invalidates every run on it at that moment**, with the cause in the run error of each, and releases all test
   sockets. No test packet is sent for a session whose control connection is gone. Each session reconnects by its own schedule.
6. **The connection opens with the first run that needs it** and closes after a bounded idle time.

The rest follows from it.

**The key is a name, `control_group`.** Sessions with the same name share. The name states the intent, so a difference within a group can be
reported as a mistake instead of quietly giving two connections. It exists for a session only, not in `sender.defaults` nor in `TestSpec`: a
default would make every session of a configuration fail together, and an ad hoc test has nobody to share with.

**The group asks for Individual Session Control by itself.** Nobody should have to know the extension to use the key. Whoever wants to fail
without it has `require_extensions`.

**One owner per connection.** `client.Shared` runs one goroutine that carries out the control commands one after another. Stops go before starts,
and starts before requests, because a late stop keeps a finished session open at the reflector, and a late start delays a measurement that has its
socket. Commands of one kind that wait together become one Start-N-Sessions or Stop-N-Sessions. The client does not send a command before the
acknowledgement of the last. RFC 5938 §3.2 permits that ("multiple Start-N-Sessions commands MAY be sent without waiting for acknowledgement"),
but the saving is one round trip, and matching acknowledgements out of order is where implementations would differ.

**A run that gives up does not cut an exchange short.** The bytes of the answer would stay on the connection and break it for the others. The
exchange goes on, and a session that was accepted for a run that is gone is stopped.

**An exchange without an answer loses the connection for all.** After a control timeout nothing says where the next message starts, so the
connection cannot be used further.

**The pool belongs to the monitoring sessions** (`testrun.ControlPool`), next to the code that carries out a run, and not to the scheduler, which
knows nothing of Full. The scheduler only says when a session has left (`schedule.Config.Ended`).

**The idle bound is 10 minutes, fixed.** It is below 900 seconds, the default of SERVWAIT in RFC 5357 §3.1, so that the client normally ends
the connection, and it covers the usual frequencies. A key for it would be one more thing to get wrong against a Server's SERVWAIT.
When no session of the connection is left, it closes at once.

**A Server that refuses one more session (Accept 4) does not fail the run.** The run opens a connection of its own, as without the key. Accept 4 is
the "permanent resource limitation" of RFC 4656 §3.3, and a limit per connection is its likely reason here. If the limit is another one, the run
fails on its own connection with the same answer, as it would have without the group.

**A run that finds the connection lost while it joins connects once more.** Between two periodic runs a Server may close the idle connection at any
moment. Without the second attempt, a session that shares would fail where one with its own connection does not. After a control timeout there is
no second attempt: it would double the time that a silent Server can hold a run.

**A continuous run without a reply for 10 minutes ends, and the next one asks for a new session** (added 2026-12-28). REFWAIT ends a session at the
Server without a word. A connection of its own then closes after SERVWAIT, by which the session recovers; a shared one stays open for the others, and
the session lost every packet for good. The Server cannot tell the client, so the client has to act on what it sees. A run that ends is what happens
on a connection of its own too, and needs nothing new in the scheduler, the store or the API. The windows are the clock, because they are there
already: nothing is added to the path of a packet. The bound is that of an idle connection, for the same reason: it is below the default REFWAIT
of 900 seconds, so that the session usually has not ended when the path comes back. It counts the whole windows that fit in 10 minutes, at least
one, and does not round up: the last reply may be almost a window older than they tell. Windows of more than 7 minutes can still take longer
than 900 seconds. It costs a run error every 10 minutes while a path is down, and more often with some windows: every 6 minutes with one of 6.

## Options considered

| Option | Pros | Cons |
|--------|------|------|
| A. A named group (chosen) | The intent is in the file; mistakes can be reported; two groups to one peer are possible | A name to invent |
| B. A switch `share_control: true`, sharing with whatever matches | One word | A difference silently makes two connections; no way to split the fate of sessions to one peer |
| C. Share always when the settings are the same | No key | Changes existing configurations, and sessions fail together without anyone having asked for it |
| D. A list of tests inside one session | One schedule, one connection | Another kind of session in the configuration, the API, the metrics and the store |
| E. Share without RFC 5938, with Start-Sessions and Stop-Sessions for all | Works with every Server | Sessions cannot start or end alone, so their schedules would have to be one |

## Consequences

- Eight sessions to one reflector need one connection, and periodic sessions save the set-up of every run.
- Sessions of a group fail together when the connection does. The documentation says so next to the key.
- The commands of a group wait for each other. A Server that answers slowly delays the starts of the other sessions, not their packets. A run whose
  request or start waits longer than `control_timeout` for its turn fails, and the connection stays for the others.
  A run that ends while the Server takes more than 2 seconds over the command of another session cannot tell in time that it
  was stopped, and its results are marked invalid, which a connection of its own would have spared it. The stop is still sent.
  Waiting longer would hold up the results of the run and the shutdown of gotwampd, which has 5 seconds.
- `session show` and `GetSession` tell with whom a session shares, or why it does not. There is no new metric: `gotwamp_sender_control_setup_seconds`
  is the time to Start-Ack of the run, which is shorter when the connection was open.
- The sharing has been tested against gotwamp's server only: no other implementation of RFC 5938 was at hand. The fallback has automated tests
  against a gotwampd that does not offer the extension, and was tried by hand against perfSONAR's twampd (owamp 5.2.6), which does not have it.
  twampy, the peer of `make interop-twampy`, has no TWAMP-Control server. A Server whose Individual Session Control is wrong would show in a group
  first; taking `control_group` away goes back to one connection per run.
- Update of 2026-12-27: a search of the open-source implementations found none that has the commands of RFC 5938
  (docs/research/oss-implementations.md §9). The sessions of a group also run against a server written in a test from the RFC alone, without
  gotwamp's server code (`TestControlGroupRFC5938Server`), which is not independent verification.
- Revisit when another implementation of RFC 5938 is at hand, when a peer needs an idle bound other than 10 minutes, or when the serial commands
  limit a group.
