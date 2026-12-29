# Operational Notes and Troubleshooting

This document covers what to watch for when running gotwampd on a public network (its exposure) and how to narrow down common symptoms. For configuration details see [config.md](config.md); for metrics see [metrics.md](metrics.md).

## 1. Reflector exposure

A reflector sends a reply to every packet it accepts. Understand the design limits and the recommended settings before exposing one.

### Amplification factor

| Mode | Received | Reply | Maximum amplification |
|--------|------|------|-----------|
| Light | UDP payload of 14 octets or more | `max(received length, 41)` octets | 41 / 14 ≈ **2.9x** (only for 14-40 octet packets; 1x at 41 or more) |
| Full | Same as above | Same as above (replies only to the source of a negotiated session) | Same as above, but replies go only to the Sender negotiated over TWAMP-Control (`verify_sender`) |
| Light (`stamp: true` or `dscp_ecn_monitoring: true`), and Full with DSCP and ECN Monitoring | 14 octets or more | `max(received length, 44)` octets | 44 / 14 ≈ **3.1x** (only for 14-43 octet packets) |
| Full (Authenticated / Encrypted) | 48 octets or more, with a valid HMAC | `max(received length, 112)` octets | 112 / 48 ≈ 2.3x. Only packets from a Sender holding the key pass the HMAC check, so it cannot be abused with spoofed sources |

- The reply is never longer than the received packet (it grows to the minimum of the table only when the received length is below that). Padding is truncated from the end to keep the same length (RFC 5357 §4.2.1).
- A Light reflector cannot verify the source (UDP sources can be spoofed). **Do not expose a Light reflector with an allow-all ACL on an Internet-facing address.** It can be used as a reflection-attack amplifier that sends replies up to 2.9x larger (3.1x with `stamp` or `dscp_ecn_monitoring`) to a spoofed source.

### Recommended settings

| Setting | Recommendation | Reason |
|------|------|------|
| `reflector.light.acl` | Allow only the prefixes of the measuring hosts | The default allows all. Stops reflection attacks and unrelated traffic (dropped as `acl`) |
| `reflector.light.rate_limit_pps` | A few times the expected measurement rate (e.g. 500 for a 100pps measurement) | Token bucket per source address (IPv6: per /64, `reflector.ipv6_source_prefix`). Excess is dropped as `rate_limit` |
| `reflector.control.acl` | Allow only the prefixes of the Control-Clients | Connections that do not match get a Greeting with Modes=0 and are closed |
| `reflector.control.rate_limit_pps` | A few times the fastest expected measurement rate | Token bucket per Full test session. Off by default. See [Limiting the packet rate](#limiting-the-packet-rate) |
| `reflector.light.listeners` | Listen only on the addresses you need | Default is `0.0.0.0:862` and `[::]:862` |
| `reflector.enabled` | `false` on sender-only hosts | Note that without a config file, the default enables only the reflector |
| Firewall | Restrict 862/tcp (control), 862/udp (Light), and `test_port_range` (default 20000-29999/udp, the Full reflection ports) to the measuring hosts | Defense in depth |

### Multihomed hosts and wildcard listeners

By default the Light reflector listens on `0.0.0.0:862` and `[::]:862`. Even on a wildcard listener, gotwampd learns the destination address of each packet through IP_PKTINFO / IPV6_PKTINFO and **replies from that address**. Flows (the unit over which the Reflector Sequence Number is counted) are also keyed by the actual destination address. So on a host with several addresses (router loopbacks, VIPs, multiple NICs), the sender does not discard replies when it matches them by (reflector address, port).

- **When listing specific addresses is better**:
  - To restrict the addresses you listen on (reduce exposure).
  - To pin the NIC for `timestamping: hardware` (a wildcard listener needs `hardware_interface`).
- **When replies come from a different address**: in environments where the socket does not report the destination, the kernel picks the reply's source address from the route (the old behavior). If a multihomed host shows total loss and the sender counts replies from another address as `foreign_source`, list specific addresses in `reflector.light.listeners`.

### Loops between reflectors

If someone sends a single packet with its source spoofed as `reflector A:862` and its destination set to `reflector B:862`, B reflects it to A, and A reflects that reply back to B as a new test packet. The packet can keep bouncing between the two hosts (the same pattern as UDP echo: no amplification, but it does not stop).

- On hosts that expose a Light reflector, restrict the measuring hosts with `reflector.light.acl`. If you do not allow the addresses of other reflectors, no loop occurs.
- With `reflector.light.rate_limit_pps` set, a loop is capped at the per-source rate.
- A packet that claims to come from the reflector itself, from the address and port of a listener or, for a wildcard listener, from its port and any address that an interface of the host has (in the same VRF), is dropped (`loop`), so that a reflector does not loop with itself. This does not cover two different addresses of a prefix that is routed to the host as a whole (`ip route add local PREFIX dev lo`): use the ACL or the rate limit there.
- gotwampd does not drop all packets with source port 862. Some senders, such as SONiC, can use 862 as their source port, and dropping them could break interoperability.

TWAMP Full can loop in the same way. A Request-TW-Session names the Sender Address, and by default (`reflector.control.sender_address: any`) the reflector accepts any. A client that the ACL allows can set up one unauthenticated session on reflector A that names B, and one on B that names A. One spoofed packet then bounces between the two sessions at full speed (about 200,000 reflections per second on each side over loopback), and REFWAIT does not end them, because they keep receiving packets. In the same way a client can name a third party as the sender.

- Limit `reflector.control.acl` to trusted clients.
- With `reflector.control.sender_address: peer`, a client can only name its own address (or 0, which means the same); anything else gets Accept=3. Keep `verify_sender` at `address` or `address_port`: `none` accepts the first source, whatever it is, and `gotwamp config validate` warns of that combination.
- `peer` breaks clients whose test packets come from another address than their control connection: control and sender on different hosts, multihomed senders, and clients behind NAT that send their private address (with gotwamp as the client, set `zero_addresses: true`). The reflector logs `control server: request refused` with `sender_address: peer` in `err`.
- Authenticated and encrypted sessions cannot loop, because each reflector rejects the other's replies (`auth`). Offer only those with `modes: [authenticated, encrypted]`. Mixed mode does not help: its test packets are unauthenticated.
- `reflector.control.rate_limit_pps` caps the rate of a loop. A loop that is faster than the limit ends, because the packet is dropped once the session has used up its burst.
- Without that limit, a loop ends when one of the two sessions does: when the client that set it up disconnects (after the Timeout of the session, at most REFWAIT), or when you restart one of the two daemons. `gotwamp_reflector_*` counters that rise far faster than the measurement rate are the sign of a loop.

### Limiting the packet rate

By default the reflector answers every packet of an accepted Full session, however many arrive, and of an allowed Light source. Two settings limit that, both off (0) by default:

| Setting | Limits | Dropped packets |
|------|------|------|
| `reflector.control.rate_limit_pps` | Each Full test session | `rate_limit` with `kind="full"` |
| `reflector.light.rate_limit_pps` | Each source of the Light listeners: an IPv4 address, or an IPv6 /64 (`reflector.ipv6_source_prefix`), whose hosts share the limit | `rate_limit` with `kind="light"` |

- Both are token buckets that hold one second of the rate: with 500, a session can send 500 packets at once, and 500 per second after that.
- **Dropped packets look like loss of the network to the sender**, in Full on the forward path. Before you set a limit, find the fastest measurement (1 / `interval`), and leave room: twice the rate for low rates and for `interval_distribution: exponential`, whose packets bunch. After setting it, `gotwamp_reflector_packets_dropped_total{reason="rate_limit"}` has to stay at 0 for your own measurements.
- The Full limit is per session. The most that all of them can use is `max_sessions` × `rate_limit_pps` packets per second of at most `max_packet_size` octets, in each direction.
- TWAMP has no way to tell a client the limit: Accept-Session does not mention it.

### Resource limits (defaults)

| Setting | Default | When exceeded |
|------|------|-----------|
| `reflector.control.max_connections` | 64 | Rejected with a Modes=0 Greeting (`gotwamp_reflector_control_connections_total{result="rejected"}`) |
| `reflector.control.max_connections_per_source` | 0 (no limit) | Rejected in the same way; the log line `control server: connection refused` has `reason=max_connections_per_source`. Set it (for example to 8) when one host must not be able to take every slot of `max_connections`. The clients of one IPv6 /64 share the limit (`reflector.ipv6_source_prefix`, 128 to count each address) |
| `reflector.control.max_sessions_per_connection` | 16 | Accept=4 (permanent resource limitation) in Accept-Session |
| `reflector.control.max_sessions` | 1024 | Accept=5 (temporary resource limitation) |
| `reflector.control.max_sessions_per_source` | 0 (no limit) | Accept=5 as well; the log line `control server: request refused` has `sessions per source limit` and the address or IPv6 prefix in `err`. Sessions left behind count until their Timeout or REFWAIT is over, so the refusals end by themselves. Set it when one host must not be able to take every slot of `max_sessions` |
| `reflector.control.rate_limit_pps` | 0 (no limit) | Test packets of a Full session are dropped (`rate_limit`) |
| `reflector.control.test_port_range` | 20000-29999 | Accept=5 if no port is free. A requested Receiver Port below 1024 (except 862 and ports inside this range) is not honored; a port is chosen from this range instead (because the daemon holds CAP_NET_BIND_SERVICE) |
| `reflector.control.max_padding` | 9000 | Accept=3 (not supported) |
| `reflector.light.max_flows` | 65536 | New flows are reflected statelessly (the Sender Sequence Number is copied). `gotwamp_reflector_light_flows_overflow_total` increases |
| `reflector.light.max_flows_per_source` | 0 (no limit) | The same, for new flows of a source (IPv4 address or IPv6 /64) that has this many. Other sources are not affected |
| `reflector.max_packet_size` | 9000 | Dropped (`malformed`) |
| `daemon.limits.max_sessions` | 10000 | Monitoring sessions of the sender, configured and API-created together. `gotwamp session add` fails with `too many sessions`, and so does a reload that would exceed it ([config.md](config.md)) |

### REFWAIT / SERVWAIT and timeouts

| Timer | Default | Behavior |
|----------|------|------|
| Set-up timeout (`reflector.control.setup_timeout`) | 30s | Closes a control connection whose complete Set-Up-Response has not arrived this long after the accept (log: `setup_timeout expired ...`). Afterwards SERVWAIT applies |
| SERVWAIT (`reflector.control.servwait`) | 900s | Closes an idle control connection outside a session (after the set-up, after Stop-Sessions). Paused while sessions are active |
| REFWAIT (`reflector.control.refwait`) | 900s | Releases a Full session that receives no test packets. When all sessions are released, SERVWAIT resumes |
| Timeout in the Request | Set by the client (gotwamp uses `timeout`, default 2s) | After Stop-Sessions (or after the control connection drops), reflection continues for this long; later packets are dropped as `drained`. **Capped at REFWAIT** (so a huge Timeout cannot hold sessions and sockets indefinitely) |
| `partial_message_timeout` | 60s | Closes the connection if the rest of a partially received control message does not arrive within this time |
| Control connection drop | - | Sessions not yet started are released immediately; started sessions are released after the Timeout |
| `reflector.light.flow_timeout` | 900s | Discards the state (Sequence Number) of an idle Light flow. The next packet starts again from 0. Setting the clock does not discard it |

A client is not told that REFWAIT ended its session. gotwamp asks for a new one by itself: after the reflector has closed the connection (SERVWAIT), or, on the shared connection of a `control_group`, after 10 minutes without a reply, or as many whole windows as fit in them, at least one. With a `window` of more than 7 minutes this can take longer than the default REFWAIT, and the loss is reported until then although the path works again.

Even if a client disappears without sending Stop-Sessions, its sessions are released after REFWAIT (default 15 minutes). To shorten this, lower `refwait` (keep it well above the measurement interval).

## 2. Privileges

`gotwamp doctor` tells whether the current user may bind port 862 (check `ports.privileged`).

- `gotwamp ping --direct` (measuring without gotwampd) needs no privileges.
- Binding port 862 (below 1024) needs `CAP_NET_BIND_SERVICE`. The systemd unit (`deploy/systemd/gotwampd.service`) grants it to the dedicated user `gotwamp` with `AmbientCapabilities=CAP_NET_BIND_SERVICE`.
- When starting manually: `sudo setcap cap_net_bind_service=+ep /usr/bin/gotwampd`, or use a listen port of 1024 or higher.
- Containers: Docker by default sets the unprivileged port floor inside the container to 0 (`net.ipv4.ip_unprivileged_port_start=0`), so the image's nonroot user can bind 862. This does not apply with `--network host`; there, run as root with `--cap-add NET_BIND_SERVICE`, or change the port.
- Timestamping (SO_TIMESTAMPING), setting and reading TTL / TOS, and reading the clock state (adjtimex) need no privileges.
- The exception is `timestamping: hardware` when NIC timestamping is disabled: for gotwampd to enable it (SIOCSHWTSTAMP) it needs `CAP_NET_ADMIN`. If you enable it with `hwstamp_ctl` before startup, no privilege is needed (see "Hardware timestamping" below).
- Binding to an interface or a VRF (`interface` keys, `gotwamp ping --interface`; `SO_BINDTODEVICE`) depends on the kernel (`uname -r`):

  | Kernel | Needs |
  |------|------|
  | 5.7 and later | Nothing |
  | Before 5.7 | `CAP_NET_RAW`. Under the systemd unit: `AmbientCapabilities=CAP_NET_BIND_SERVICE CAP_NET_RAW`, and the same in `CapabilityBoundingSet`. For the CLI with `--direct`: root, or `sudo setcap cap_net_raw=+ep /usr/bin/gotwamp`. Distributions may have backported the change |

  - `bind to interface "vrf-a" needs CAP_NET_RAW before Linux 5.7: operation not permitted` -> grant it as above.
  - `bind to interface "vrf-a": no such device` -> the interface does not exist in the network namespace of the process (`ip link show`; for VRFs `ip vrf show`). A run fails and the next one tries again; gotwampd does not start when it is the interface of a listener. If the VRF is created at boot, order gotwampd after it.
  - A listener stops receiving after its interface or VRF was deleted and created again -> restart gotwampd: the socket belongs to the old device.
  - `the interface a0 that the socket is bound to was removed or replaced` -> a continuous session could send nothing in a whole window. It tries again every 5 seconds and goes on when the interface is there: nothing to do.
  - `cannot assign requested address` with `source` -> the address is not in that VRF.
  - `link-local address fe80::1 needs the interface it is on` -> write the target as `fe80::1%eth0`, or set `interface` (`--interface`). `link-local address fe80::1%eth9: interface "eth9": no such device` -> the zone names no interface of this host. `no interface has a name of more than 15 octets` -> an alternative name (`altname`) that long cannot be used: write the name that `ip link` shows first.
  - `fe80::1 is a link-local address, which no run can use without its interface` with `source`, or `bind: invalid argument` -> set `interface` too, also when the target has a zone. `source` itself has none.
  - `link-local address fe80::1 cannot be measured in a VRF` -> use a global or unique local address of the target. On an interface outside VRFs, link-local addresses work.
  - No replies in a VRF although the interface is right -> name the VRF, not a physical port of it that the return path does not use, and look at the routes of the VRF (`ip route show vrf vrf-a`).
- Symptoms: `bind: permission denied` in the startup log -> do one of the above. `bind: address already in use` -> another process (twampd, for example) is using the same port (`ss -lntup | grep 862`).

## 3. Timestamps and clocks

`gotwamp doctor` checks the clock and the kernel timestamps on this host, and lists the interfaces that report hardware timestamping. `gotwamp selftest` tells which timestamps a measurement gets.

### Timestamping fallback

- `daemon.timestamping: auto` (default) enables kernel timestamping (SO_TIMESTAMPING) on the socket at startup, and falls back to user-space timestamps (the time right after `recvmsg`) if that fails.
- The method actually in use is shown in the `timestamping` line of `gotwamp status`, the metric `gotwamp_timestamping_mode{mode}`, and the run summary.
- If `kernel` is set explicitly and is not available, startup fails. If container or kernel constraints result in `userspace`, `daemon.clock.userspace_error` (default 50µs) is added to the Error Estimate.
- User-space timestamps are affected by CPU load and scheduling. If you need µs-level precision, make sure the method is kernel, and consider `realtime.lock_os_thread: true`.

### Hardware timestamping (`timestamping: hardware`)

**Not yet verified on a NIC.** The mode is tested with a simulated driver and on loopback only, where it falls back to kernel timestamps. Compare its results with `timestamping: kernel` before you rely on them, and please [report](https://github.com/Akkanbe/gotwamp/issues) what you find, with the NIC and its driver.

The NIC stamps receive (and transmit) times with its PTP hardware clock (PHC). This is more precise than kernel software timestamps by the amount of interrupt and driver latency.

**Prerequisite: the PHC must be synchronized to CLOCK_REALTIME.** gotwamp uses the PHC time as-is for T2 / T4 (and T1' on transmit) and does not correct for the offset between the PHC and CLOCK_REALTIME. T1 / T3, on the other hand, come from the system clock, so any PHC offset shifts the delays by the same amount.

- Hosts whose system clock is set by NTP: sync the PHC to the system clock with `phc2sys -s CLOCK_REALTIME -c <interface> -O 0`.
- Hosts where ptp4l syncs the PHC to a grandmaster: the PHC runs on TAI (37 seconds ahead of UTC), and gotwamp (v0.x) does not correct for this. The protection below only makes receive times fall back to software, so use `kernel`. Measuring and correcting the PHC/CLOCK_REALTIME offset with PTP_SYS_OFFSET is a possible future extension.
- Protection: if a received packet's NIC time differs from the kernel software time of the same packet by more than 1ms, the NIC time is discarded and the software time is used (the PHC is not synchronized, or is still on TAI). These are counted in `gotwamp_timestamping_hardware_rejected_total` and the `timestamping` line of `gotwamp status`, and logged at Warn (`hardware receive timestamp rejected`) at most once a minute. The sender then does not use the transmit time T1' of that packet either, and counts it as `tx_timestamp_invalid` (SPEC §8.2). If one-way delay is off by tens of seconds, or either count keeps increasing, check the PHC synchronization.

**Checking NIC support** (`ethtool -T <interface>`):

```
Capabilities:
	hardware-transmit
	hardware-receive
	hardware-raw-clock
PTP Hardware Clock: 0
Hardware Transmit Timestamp Modes:
	off
	on
Hardware Receive Filter Modes:
	none
	all
```

- Receive needs `hardware-receive` / `hardware-raw-clock` and the receive filter `all`. NICs that only offer PTP filters such as `ptpv2-event` (i40e, for example) do not stamp TWAMP UDP packets and cannot be used.
- Transmit (the sender's T1') needs `hardware-transmit` and transmit mode `on`. Without them, transmit uses kernel software timestamps.
- Virtual NICs (virtio_net, for example) and loopback are not supported.

**Enabling NIC timestamping**:

- At startup gotwampd reads the NIC configuration (SIOCGHWTSTAMP). If the receive filter is not `all`, it changes it to `all`; if the sender uses transmit times and transmit is `off`, it changes it to `on` (SIOCSHWTSTAMP, requires `CAP_NET_ADMIN`).
- Settings are only ever widened. Transmit modes such as ptp4l's one-step are left alone, so a ptp4l instance on the same NIC is not disturbed. Settings are not restored on exit either (other sockets may be using them).
- To run without granting privileges, enable it before startup: `hwstamp_ctl -i eth0 -r 1 -t 1` (linuxptp).
- To let gotwampd enable it under the systemd unit, use `AmbientCapabilities=CAP_NET_BIND_SERVICE CAP_NET_ADMIN` (and add it to `CapabilityBoundingSet` as well).

**Which sockets use NIC timestamps**:

- Sockets bound to a specific address (Full sender and reflector test sessions, Light listeners with listed addresses): the interface that owns that address.
- Sockets bound to a wildcard: the interface in `daemon.hardware_interface`. If it is empty, a Light sender uses the interface of the route to the destination, and a wildcard Light listener falls back to kernel timestamps.
- Sockets on a wildcard address that are bound to an interface with an `interface` key: that interface, whatever `daemon.hardware_interface` says. In a VRF, which has no card of its own, a Light sender uses the interface of the route within the VRF and a listener uses `daemon.hardware_interface`. The two settings are different things: `interface` decides where packets go and come from, `hardware_interface` only whose clock stamps them.
- Packets arriving on any other interface use software timestamps, per packet.

**How to verify**:

- `timestamping` in `gotwamp status` and `gotwamp_timestamping_mode{mode="hardware"}`. If the NIC is not supported, the startup log gives the reason at Warn level (`the card gives no receive timestamps`, `SIOCSHWTSTAMP needs CAP_NET_ADMIN`, and so on), and gotwampd runs with `kernel`.
- `daemon.clock.hardware_error` (default 1µs) is added to the Error Estimate. The reflector takes T3 in user space, so even with `hardware` the reflector's error stays at `userspace_error`.

**Manual verification procedure** (a host with two supported NIC ports, or two hosts):

1. On both ends, check `ethtool -T` and start `phc2sys -s CLOCK_REALTIME -c <if> -O 0 -m`. Wait until the offset in the `phc2sys` log settles within a few hundred ns.
2. Reflector side: list the NIC address in `reflector.light.listeners` and start gotwampd with `timestamping: hardware`. Confirm there is no Warn in the startup log and that `gotwamp status` shows `hardware`.
3. Set the sender side to `timestamping: hardware` as well and run `gotwamp ping --light <reflector NIC address> -c 1000 -i 10ms`. Confirm the output shows `timestamps: hardware`.
4. Run the same measurement with `timestamping: kernel` and compare: the rtt stddev and ipdv should be smaller with hardware.
5. Stop `phc2sys` and offset the PHC (`phc_ctl <if> adj 0.01` for 10ms). Confirm that receive times fall back to software (the receive-time difference protection), that `gotwamp_timestamping_hardware_rejected_total` increases, and that `tx_timestamp_invalid` increases.

### One-way delay missing / invalid

- One-way delay (forward / reverse) is **valid only when the clocks on both ends are synchronized**. If the S bit of either Error Estimate is 0, `gotwamp_sender_last_run_owd_valid = 0` and metrics such as `..._forward_delay_seconds` are not exported. RTT and IPDV are valid even when the clocks are not synchronized.
- gotwampd reads the synchronization state with adjtimex (`gotwamp_clock_synchronized`). Even with chrony / ntpd / systemd-timesyncd running, some environments do not reflect it in the kernel. In that case, override it with `daemon.clock.sync: synced` and `daemon.clock.max_error`.
- For the known bug where the peer reflector returns Multiplier=0 in the Error Estimate (older Cisco NX-OS releases), the default (`tolerate_zero_multiplier: true`) accepts the reply and only invalidates one-way delay.
- With PTPv2 timestamps on either end, the TAI offset must be known as well (next section).

### PTPv2 timestamps and the TAI offset

PTPv2 timestamps (RFC 8186, `timestamp_format: ptpv2` / `--timestamp-format ptpv2`) count TAI, which is ahead of UTC by a whole number of seconds (37 since 2017). The format says nothing about how good a clock is or how a timestamp was taken: the results report the three apart (`timestamps`, `clock.*_synced`, `clock.timestamping`).

- **`TAI offset unknown: one-way delays not valid`** (`gotwamp ping`), or `timestamps.tai_offset: null` in the results of a PTPv2 test: the sender's kernel does not know the offset. RTT is not affected. The one-way delays are then off by the offset (37 s), so that `negative_owd` counts, and a threshold on them can give `negative_delay` or `sender_not_synchronized` as the reason. If instead the summary shows an offset but `reflector synced: no`, the same may be the case on the reflector: gotwampd then sends PTPv2 timestamps with S=0 and an error of 64 s or more, and answers NTP senders as usual.
- **Checking the kernel**: `adjtimex --print` (package adjtimex) shows the offset as `tai`; 0 means that nobody set it. gotwampd logs it (`tai_offset`) at startup and when it changes.
- **Setting it**: chrony with `leapsectz right/UTC` in `chrony.conf` (3.5 and later; needs the `right/` time zones of tzdata) or `leapseclist` with the path of `leap-seconds.list` (4.6 and later), neither with leap-smeared time sources; ntpd with `leapfile`; with PTP, phc2sys sets it when the grandmaster announces its UTC offset as traceable. gotwampd follows a change within a second.
- **Overriding it**: `daemon.clock.tai_offset: 37s` (restart), or `--direct --tai-offset 37s`. A fixed value must be changed by hand when a leap second is announced.
- **One-way delays of about ±37 s, `owd_valid` false, `negative_owd` counting**: one end puts UTC, not TAI, into its PTPv2 timestamps while it claims to be synchronized. Set `tai_offset: 0s` on the gotwamp side if all its PTPv2 peers do so, or measure with `timestamp_format: ntp`.
- **`unsupported_timestamp_format` increases**: the format indicator (Z bit) of the replies is inconsistent, that is, the nanoseconds are not below 10^9, or the reflector did not return the sender's Error Estimate unchanged. Such replies count as received but give no delays. This is a defect of the peer; try `timestamp_format: ntp`.

### Drops at high packet rates

`gotwamp doctor -f /etc/gotwamp/gotwampd.yaml` checks that the kernel grants the configured receive buffers (check `buffers.receive`).

The reflector receives and replies in one goroutine per listener. Per-packet processing measured over loopback is about 20µs (sendmsg about 13µs, recvmsg about 5µs, gotwampd's own processing about 2µs, no allocations), so a single listener tops out at roughly 50,000 pps.

- **Receive buffer**: gotwampd requests 1 MiB for SO_RCVBUF by default, but the kernel caps it at `net.core.rmem_max` (208 KiB on many distributions). That holds only a few hundred small test packets, so if the host is busy and the reflector goroutine runs a few ms late, the kernel silently drops packets.
  - **Seeing the drops**: `receive buffer errors` in `netstat -su` (`nstat -az UdpRcvbufErrors`) counts them for the whole host. `ss -uanpm` shows each socket: in `skmem:(…)`, `d` is its drops and `rb` its buffer, which is twice the size granted because the kernel doubles it.
  - **A capped buffer**: at startup gotwampd logs a line such as `reflector.read_buffer: the kernel grants a receive buffer of 212992 octets instead of 1048576, …; set net.core.rmem_max to at least 1048576`.
  - **Remedy**: raise the limit first (`sysctl -w net.core.rmem_max=8388608`; persist it in `/etc/sysctl.d/`), then, if 1 MiB is not enough, set `reflector.read_buffer: 8MiB` (or `sender.read_buffer` for drops on the sender) and restart gotwampd. The buffer is set when a socket opens, so raising `rmem_max` alone also needs the restart.
- **CPU contention**: do not run other heavy workloads on the measurement host. Consider `realtime.lock_os_thread`. If that is still not enough, raise gotwampd's priority as described in "Scheduling priority" below.
- **Split listeners**: receive rates above the limit of one listener on multiple listeners with different ports or addresses.

### Scheduling priority (Nice / SCHED_FIFO)

The bundled unit (`deploy/systemd/gotwampd.service`) prioritizes hardening and sets `RestrictRealtime=yes`. With this setting gotwampd cannot use real-time scheduling. If reflector drops or delay jitter become a problem on a busy host, raise the priority with a drop-in (`systemctl edit gotwampd` creates `/etc/systemd/system/gotwampd.service.d/override.conf`).

Try `Nice=` first. It is not real-time, so `RestrictRealtime=yes` can stay.

```ini
[Service]
Nice=-10
```

Use SCHED_FIFO only if that is not enough. Set `RestrictRealtime=no` **in the same drop-in**.

```ini
[Service]
RestrictRealtime=no
CPUSchedulingPolicy=fifo
CPUSchedulingPriority=10
```

- **Applying**: after a change, run `systemctl daemon-reload && systemctl restart gotwampd` (a reload does not apply it).
- **Checking that it is in effect**: `chrt -p $(systemctl show -p MainPID --value gotwampd)` shows `SCHED_FIFO` and the priority. All Go runtime threads inherit this policy.
- **Priority**: keep it low (1-10). FIFO threads always run before normal processes (including `ksoftirqd` and sshd). If they keep the CPU busy, packet reception itself and management access can be delayed. Kernel RT throttling (`kernel.sched_rt_runtime_us`, by default 0.95 seconds per second) is the last safety valve, but do not rely on it.
- **Checking the effect**: it depends on the environment, so compare `gotwamp_reflector_packets_received_total` and `receive buffer errors` in `netstat -su` before and after the change. Raising the receive buffer (`rmem_max`) often helps first.

### Negative RTT

If a clock step (ntpdate, chrony makestep, a leap second) happens during a run, RTT can become negative. Negative values are excluded from delay statistics and only counted as invalid RTTs. If this happens often, configure the clock to slew instead of step.

A step forward has the opposite effect: the packets that were in flight have an RTT that is too long by the step. If that makes it longer than the timeout, their replies are counted as `late` and the packets as lost, once, at the time of the step. Packets sent after the step are not affected.

## 4. Cannot connect / measurement fails (sender side)

Start with `gotwamp selftest`, which measures on loopback and shows whether gotwamp works on this host, and `gotwamp doctor TARGET`, which shows how far a measurement of the target comes and what to look at next.

To tell a problem of the path or the peer from one of the local gotwampd, repeat the measurement without the daemon: `gotwamp ping --direct TARGET` (SPEC §10.5). It needs no configuration and no privileges, and its output, stages and exit codes are the same.

- **It works with `--direct` and fails through gotwampd**: look at what only the daemon has: `sender.defaults` (`--direct` uses the built-in defaults), `sender.keys_file`, `daemon.timestamping`, the sandbox of the systemd unit or container, and firewall rules by user.
- **It fails in the same way**: the cause is the path or the peer. Go on with the table below.
- With `--security`, name the keys file: `--keys-file PATH`. It must belong to the user who runs the command, with mode 0600; `sender.keys_file` is usually readable by `gotwamp` only.
- In the container image: `docker run --rm --entrypoint /usr/bin/gotwamp ghcr.io/akkanbe/gotwamp ping --direct TARGET`.

When `gotwamp ping` exits with code 4 (or `gotwamp_sender_run_errors_total{stage}` increases), narrow it down by the stage that failed.

| Stage / message | Cause | Fix |
|-------------------|------|------|
| `connect` | The control connection (TCP 862) cannot be established | Check the route, firewalls, and whether the TWAMP server is enabled on the peer |
| `greeting: server refused the connection (Modes 0)` | Rejected by the peer's ACL (Junos `client-list`, SR Linux `client-connection`, and so on) or connection limit | Allow the source on the peer |
| `greeting: no common mode` | The peer does not offer the mode set in `security` (e.g. unauthenticated against a peer that requires authentication, or authenticated against a peer that offers none) | Set `security` to a mode the peer offers (and `sender.keys_file` and `key_id`). Authentication failures (unknown KeyID, wrong passphrase) fail at the `setup` stage, because the peer returns Server-Start with Accept 1 |
| `setup: rejected by server: server-start accept=1 (failure)` (`security` other than unauthenticated) | The peer rejected authentication: the KeyID is not in the peer's keys file, the passphrase is wrong, or the Client-IV was reused | Compare the identity and passphrase in the keys files on both ends. If the peer is gotwampd, the `reason` of `control server: set-up refused` in its log is one of `unknown key id` / `token does not hold the challenge: wrong passphrase` / `client-iv used before` |
| `greeting: greeting count too small` | The peer offered a PBKDF2 Count below 1024 (a violation of RFC 4656). Rejected in authenticated modes | Set the peer's setting (`pbkdf2_count` in twampd, for example) to 1024 or more |
| `greeting: greeting count too large` | The peer's PBKDF2 Count is above `max_pbkdf2_count` (default 32768, RFC 5357 §6). Refused in every security mode | Lower the peer's setting (`pbkdf2_count` in twampd), or, if you trust the peer, raise `max_pbkdf2_count` (`--max-pbkdf2-count` of `gotwamp ping`) |
| `... control message hmac mismatch` | A control message HMAC did not match (wrong key, modification in transit), so the connection was closed (RFC 4656 §6.10) | Check the keys. Suspect a middlebox rewriting TCP. gotwampd logs Warn `message failed its integrity check` |
| `request: rejected by server: accept-session accept=3` (with `octets_to_reflect` / `padding_to_reflect` set) | For Reflect Octets (RFC 6038), the padding is too short for the length to be reflected (`padding` must be longer than `padding_to_reflect`, and without Symmetrical Size at least 27 + `padding_to_reflect`, or 64 + in authenticated modes; with both Symmetrical Size and `dscp_ecn_monitoring` in unauthenticated and mixed mode at least 2 +). gotwampd also answers this when the octets to be reflected would make a reply longer than `max_packet_size` | Increase `padding`. gotwamp also checks the padding before sending. On gotwampd, `dscp_ecn_monitoring` does not raise the 27 +, but other servers may ask for 30 + with it |
| `request: padding N is too short for reflect octets ...` | gotwamp refused the test itself: with Reflect Octets in use, `padding` is below the minimum of RFC 6038 §4.2, 27 octets (64 in authenticated modes) more than `padding_to_reflect`. This applies also when nothing is to be reflected, as with `extensions: [reflect_octets]` alone | Leave `padding` unset (the default is long enough without `padding_to_reflect`), or raise it to the minimum in the message |
| `request: server did not reflect the octets to be reflected` | The peer did not return Octets to be reflected in Accept-Session. It claims RFC 6038 but does not implement it | Check the peer's implementation. Removing `octets_to_reflect` lets the measurement run |
| `request: rejected by server: accept-session accept=3` | Part of the request is not acceptable (padding too large, Receiver Port restrictions, and so on) | Review `padding` and `receiver_port`. SR Linux / Junos Evolved accept only 862 or 49152-65535 as the Receiver Port |
| `request: rejected by server: accept-session accept=3` against a gotwampd behind published container ports or destination NAT | The Receiver Address in the request is the address the client connected to, which is not local to the reflector, so it cannot bind it (its log says `cannot assign requested address`) | Send zero addresses: `gotwamp ping -Z` or `zero_addresses: true`, `twping -Z`. The negotiated UDP port must be reachable too: see "TWAMP Full behind published ports" in the [README](../../README.md#twamp-full-behind-published-ports) |
| `accept=4` / `accept=5` | Peer resource limits | Reduce concurrent sessions, or raise the peer's limits |
| `request: server offered an alternate port` | `accept_alternate_port: false` and the peer returned a different port | Revert to the default (`true`), or set a port the peer accepts with `receiver_port` |
| `... control timeout in STAGE (after 15s)` | The peer does not respond. Juniper ACX has a known bug where Start-Ack is delayed by about 10 seconds | Increase `control_timeout` |
| `test: control connection lost` | The control connection dropped during the measurement (peer restart, NAT timeout) | The result is treated as invalid. Across NAT, check the keepalive interval. Sessions with the same `control_group` get it together: they share the connection |
| `test: no reply for 10m0s, the server may have ended the session` | A continuous session with a `control_group` had only windows with 100% loss for 10 minutes, or for the whole windows that fit in them (at least one); the message tells the time. The next run, 5 seconds later, asks for a new session on the same connection, because a reflector ends a session that gets no packets (REFWAIT) without telling | Look for the cause of the loss, as below. The error comes back after the same time until the path works. The windows are valid results |
| Total packet loss (exit code 1) | Test packets do not arrive, or replies do not come back | See "Total loss" below |

### TWAMP extensions (RFC 5938 / RFC 6038 / RFC 7750 / RFC 8186) and STAMP

- **Extension negotiation**: extensions listed in `extensions` are used only if the peer's Server Greeting offers them. If the peer does not, the measurement runs without them: `gotwamp ping` prints a warning, and `negotiation.skipped` in the results (and the notes of `gotwamp session list` and `gotwamp stats`) names them. To make such a run fail before any test packet is sent, list the extension in `require_extensions` or pass `--require-extension` (reason `extension_not_offered`).
- **No DSCP / ECN in the results of a Full session with `dscp_ecn_monitoring`**: the peer does not offer Modes bit 8 (RFC 7750), and the measurement runs without it (`negotiation.skipped` lists `dscp_ecn_monitoring`). On gotwampd, `reflector.control.extensions` must include `dscp_ecn_monitoring` (the default does).
- **A Full session with `timestamp_format: ptpv2` reports `ntp`**: the peer does not offer Modes bit 9 (RFC 8186), and both directions use NTP (`negotiation.skipped` lists `ptpv2_timestamp`). On gotwampd, `reflector.control.extensions` must include `ptpv2_timestamp` (the default does). `--require-extension ptpv2_timestamp` makes such a run fail instead.
- **A Light session with `timestamp_format: ptpv2` gets `ntp` replies**, or the other way round: Light negotiates nothing. The format of the replies is up to the reflector (`reflector.light.timestamp_format` on gotwampd), and gotwamp reads either.
- **Stop with ISC**: in runs that use Individual Session Control, Stop-N-Sessions has no Accept field. So even if a socket fails during the measurement, gotwamp cannot send the peer a Stop that "invalidates the results" (gotwamp records that run as failed on its side).
- **A test socket failed during a Full measurement**: gotwamp tells the peer with Accept 1 in Stop-Sessions that the results are not valid, but shows its own as aborted, not as invalid. They hold for the packets sent until the failure (run error with stage `test`; exit code 1 of `gotwamp ping`).
- **Sessions with a `control_group` do not share a connection**: `gotwamp session show NAME` says why in the row `control`, and gotwampd logs `session has a control connection of its own`. Either the peer does not offer Individual Session Control (on gotwampd, `reflector.control.extensions` must include `individual_session_control`), or the settings of the connection differ (the detail names them), or the peer refused one more session on the connection (`accept=4`; on gotwampd, raise `reflector.control.max_sessions_per_connection`). The measurement runs in all three cases. See [config.md](config.md#sharing-a-control-connection).
- **A session of a `control_group` fails with `the shared control connection is busy`**: the peer was so slow over the commands of the other sessions that this one did not get its turn within `control_timeout`. The connection and the other sessions go on, and the session tries again with its next run. Raise `control_timeout` for the group, or split it.
- **One session of a `control_group` fails with a control timeout, and then all do**: a command without an answer makes the connection unusable for all of its sessions. Each reconnects with its next run. If the peer often answers late, raise `control_timeout` for the whole group, or take the sessions out of the group.
- **`reflected_mismatch` increases**: the peer accepted Reflect Octets but the reflected padding does not match the request. This is a defect in the peer's implementation; the measurement still runs.
- **STAMP replies counted as `foreign_source`**: when sending with `stamp` and `ssid`, the SSID in the reply is neither your own SSID nor 0. These are replies for another sender sharing the same reflector, so pick non-overlapping `ssid` values.
- **Reply length of a reflector in STAMP mode**: with `reflector.light.stamp: true`, a 41-octet TWAMP request also gets a 44-octet reply (the STAMP base packet). For senders that compare reply lengths strictly, use a request padding of 30 or more.
- **`stamp …: … not understood`** in the summary: the reflector does not know that TLV of `stamp_tlvs`, or gotwampd has no room in its flow table (Direct Measurement) or no key for a packet with an HMAC TLV (`reflector.light.stamp_keys_file`). RTT and loss are not affected. `missing` means that the reply does not hold the TLV.
- **`stamp …: … not verified`**: the two ends have different keys for the HMAC TLV (`key_id` here, the line of the SSID or `default` in `reflector.light.stamp_keys_file` there), or the TLVs were changed on the way. The delays do not depend on the TLVs, but nothing else of them is used.
- **STAMP in the authenticated mode gets no reply** (100% loss): nothing is negotiated, and a reflector drops what it cannot verify. On gotwampd, `reflector.light.stamp_authenticated` and `stamp_keys_file` must be set, and the drops with reason `auth` (`gotwamp reflector status`, `gotwamp_reflector_packets_dropped_total`) tell that packets arrive with another key or from another mode. Packets of another mode under 112 octets count as `malformed` instead. If instead `replies_discarded.auth` counts on the sender, the replies arrive and it is they that cannot be verified: another key, or a reflector in the unauthenticated mode. A test with `security: authenticated` is TWAMP Full and never works with a STAMP reflector.
- **`ssid_not_returned`**: the reflector returns SSID 0. It is a TWAMP Light or RFC 8762 reflector that knows no SSID. The test goes on, unless `stamp_zero_ssid` is `stop`.
- **`stamp location` differs from the sender's own address**: there is a NAT on the way. Changes during a run mean that its mapping changed.

### Packets could not be sent

`N could not be sent` in a summary, `packets could not be sent` in the log of gotwampd or a rising `gotwamp_sender_packets_send_errors_total` mean that the kernel of the sending host refused the packets. They never left, and are not in the loss. The log of gotwampd has the cause, and so has the error of a `gotwamp ping` that could send none:

- `operation not permitted`: a packet filter on this host (nftables, iptables, a BPF program) or an IPsec policy blocks them. One such packet also ends the transmit timestamps of the kernel for this run, and `tx_timestamp_missing` rises with every reply from then on: the round-trip times then include the time from the program to the interface. For a continuous session that lasts until `gotwamp session stop NAME` and `gotwamp session start NAME`, or a restart
- `network is unreachable`, `no route to host`: there is no route to the target
- `no buffer space available`, `resource temporarily unavailable`: the queue of the interface or the send buffer is full. Send less

### Total loss (control succeeds but no replies come back)

When replies arrive but cannot be used, the summary has a `discarded` line with the reasons. Without that line nothing arrived; `gotwamp doctor TARGET` tries both modes.

- **Firewall**: allow UDP to the peer's reflection port (the Port in Accept-Session; testports for twampd, `test_port_range` for gotwampd) and from your source ports (`sender_port_range`, default 49152-57343).
- **NAT**: the address in Request-TW-Session is the one inside the NAT, and the peer discards packets after checking the source. Try `zero_addresses: true`. If gotwampd is the reflector, consider `verify_sender: none` (for PAT). When the reflector is the one behind the translation (published container ports, destination NAT), the Receiver Address the client names is not local to it and the session is refused with Accept=3; `zero_addresses: true` avoids that as well.
- **Start Time**: with `start_time: now` and a peer whose clock is behind, packets are discarded as arriving before the Start Time (SR Linux `enforce-test-session-start-time`). Use the default `zero` (start immediately).
- **Peer defines sessions by 4-tuple**: Cisco IOS-XE Light, Huawei, SONiC and others require the source port to match as well. Fix `sender_port`.
- **MTU**: a large `padding` causes fragmentation, and fragments may not be reflected. With `dont_fragment` it is lost on a path with a smaller MTU, or not sent, which the summary then says. Keep padding at or below 1458 on IPv4 and 1438 on IPv6, or 1424 and 1404 with `--security auth` / `encrypted` (`gotwamp ping` prints a warning otherwise).
- **IPv6 UDP checksum**: gotwamp always computes it. Combined with implementations that send 0, packets may be discarded on the peer side (Nokia's default).

### Comparing traffic classes and packet sizes

When only some traffic suffers, compare it with the rest in one test. The values take turns, so they see the path at the same time, and together they send what one test with that `-c` and `-i` sends. The first value is the baseline:

```bash
gotwamp ping -q -c 300 --dscp-ecn --compare dscp=be,af41,ef --fail-on 'loss>baseline+1%,rtt.p95>baseline+5ms' TARGET
gotwamp ping -q -c 300 --compare padding=0,500,1400,1472 --fail-on 'loss>baseline+1%' TARGET
```

Exit status 5 means that a value is worse than allowed, 6 that none is but one could not be compared.

| What the table shows | Likely cause |
|------|------|
| One class has loss, the others none | A policer or a full queue for that class. Loss that starts above a certain rate is a policer: repeat with a larger `-i` |
| One class has a higher delay, no loss | Its queue is served later: a shaper, or a scheduler that prefers others |
| A class has the loss and delay of `be`, and `DSCP AT` shows another value at the reflector | The path remarks it: look for the first hop that does not trust the marking. Without `--dscp-ecn` (or, with STAMP, `--stamp-tlv class_of_service`) the reflector does not tell, and the column has `-` |
| Only the DSCP at the sender differs | The way back remarks it, or the reflector does not copy the DSCP of the test packets to its replies |
| All loss begins at a size, and it is total | MTU. With `--dont-fragment`, that size is the limit of the path: [Finding the path MTU](#finding-the-path-mtu). Without it, fragments are dropped, usually by a firewall or the reflector |
| `N could not be sent` | This host refused packets for another reason: [Packets could not be sent](#packets-could-not-be-sent). A threshold on the loss of that value is then `not evaluated`, unless it is breached whatever had become of them |
| `N not sent, above the MTU of M` | With `--dont-fragment`: this host's own interface does not take that size, and nothing left the host |
| Loss grows with the size | A policer counts octets, or the line has bit errors |
| Delay grows with the size, no loss | Normal on a slow link: a larger packet takes longer to send |
| `no replies` or `too few samples` | Nothing can be said of the delay of that value, and thresholds on it are `not evaluated`. Its loss still counts |

- **Fragments**: unless told otherwise, gotwamp lets its test packets be fragmented, and all sizes pass where fragments do. `--dont-fragment` forbids it. `gotwamp ping` warns when a packet exceeds 1500 octets with its headers
- **Enough packets**: each value gets `-c` divided by the number of values. Set `--min-samples` so that a p95 over a handful of packets does not decide
- **`N rows with an interval of … make a cycle of …`**: each value is measured once per cycle of all of them, and a cycle takes at most 1 hour. Use a shorter `-i` or fewer values ([the limits](../SPEC.md#771-comparisons))
- **One replies, the others do not, in Light**: a peer that accepts one source port only cannot be compared against, since each value has a source port of its own
- **`N control connections, one for each value` in Full**: the values normally share one control connection. This server took a first session and then refused another one or closed the connection, so each value got its own; the results are as good. If the message of a failed comparison has `before, on one control connection`, the server allows neither: raise its limit of sessions by connection or of connections by client, or compare fewer values
- **One value loses everything in Full, and alone it does not**: a server may accept several sessions on one control connection and answer only one. Run the values as separate tests to tell
- **A difference that comes and goes**: with so few packets, chance plays a part. Repeat the test, or compare all the time with [a session for each class](metrics.md#comparing-traffic-classes-or-packet-sizes)

### Finding the path MTU

With `--dont-fragment` every test packet leaves whole, in IPv4 with the DF bit, or not at all. A size that the path does not take is then lost, also where a firewall filters the ICMP errors. Compare sizes on both sides of the ones you suspect:

```bash
gotwamp ping -q -c 100 --dont-fragment --compare padding=0,1258,1358,1430,1458,1459 --fail-on 'loss>baseline+1%' TARGET
```

```
PADDING  SENT  LOST           MEDIAN  P95     P99     P95 VS BASE  DSCP AT REFLECTOR/SENDER  NOTE
0 *      17    0 (0.000%)     0.03ms  0.05ms  0.05ms  -            -/be                      -
1258     17    0 (0.000%)     0.03ms  0.08ms  0.16ms  +0.03ms      -/be                      -
1358     17    0 (0.000%)     0.03ms  0.05ms  0.08ms  +0.01ms      -/be                      -
1430     17    17 (100.000%)  -       -       -       -            -/-                       no replies
1458     16    16 (100.000%)  -       -       -       -            -/-                       no replies
1459     16    16 (100.000%)  -       -       -       -            -/-                       16 not sent, above the MTU of 1500; no replies
```

- **The largest padding that passes gives the MTU**: padding plus the headers below. Here 1358 + 42 = 1400 passes and 1430 + 42 = 1472 does not, so the MTU is between 1400 and 1471. Repeat with values in between
- **A lost row** (`no replies`): the packets left this host and were dropped on the way. The limit is on the path
- **A row with `not sent`**: this host's own interface is the limit, and the path was not tested with that size. `not_sent_too_large` and `not_sent_mtu` in the JSON output have the same, and `gotwamp_sender_packets_not_sent_too_large_total` for monitoring sessions with `dont_fragment: true`
- **Loss at every size, or loss that is not total**, has another cause than the MTU

Octets of the IP packet that are not padding:

| Test | IPv4 | IPv6 | Largest padding at MTU 1500 (IPv4 / IPv6) |
|------|------|------|------|
| Default | 42 (20 IP + 8 UDP + 14) | 62 (40 + 8 + 14) | 1458 / 1438 |
| `--security auth` / `encrypted` | 76 | 96 | 1424 / 1404 |
| `--symmetrical`, where the server offers it | 69 | 89 | 1431 / 1411 |
| `--stamp` | 72 | 92 | 1428 / 1408 |

`--stamp-tlv` and the authenticated mode of STAMP add more. With `not sent`, the summary of a single test says which padding fits.

What a packet has to fit in depends on the way there. PPPoE takes 8 octets (MTU 1492), GRE over IPv4 24 (1476), VXLAN over IPv4 50 (1450), and IPsec an amount that depends on its algorithms and mode. A tunnel that fragments the packets it wraps, and joins them at its other end, does not show here.

**The way back.** `--dont-fragment` is about the test packets. The replies are as large (with gotwampd, with `--symmetrical` where the server offers it, and with STAMP), and they are fragmented where they have to be, so the result is the MTU of the way there. To test the way back as well:

- A gotwampd as the reflector: set `reflector.dont_fragment: true` there. Replies that its own interface does not take are counted as `reply_too_large` (`gotwamp reflector status`) and logged. Since that holds for every sender, set it on a reflector for such tests only
- Another vendor's reflector: unless it has such a setting, only the way there is tested. Swap the roles, with a sender at the other end

A lost row does not tell the direction when both forbid fragments. Compare `RECEIVED` of `gotwamp reflector status` before and after: if it grows by the packets of that row, the replies are lost.

The limits of this method: each value of a comparison has a source port of its own, so with several paths of the same cost (ECMP) they may go different ways and meet different MTUs; and a route of this host with an `mtu` below that of the interface is not respected.

## 5. Packets are not reflected (reflector side)

Check `gotwamp_reflector_packets_dropped_total{reason}`.

| reason | Meaning | Fix |
|--------|------|------|
| `acl` | Rejected by the Light ACL | Add the source to `reflector.light.acl` |
| `rate_limit` | A rate limit exceeded: per source for Light (`kind="light"`), per test session for Full (`kind="full"`) | Raise `reflector.light.rate_limit_pps` or `reflector.control.rate_limit_pps`. Check the measurement rate ([Limiting the packet rate](#limiting-the-packet-rate)) |
| `malformed` | Under 14 octets, or over `max_packet_size` (under 48 octets for Full Authenticated / Encrypted, under 112 with `light.stamp_authenticated`) | Check the sender's padding |
| `unknown_session` | Full: the source does not match the session's Sender | Behind NAT / PAT use `verify_sender: none`; if only the source port changes, use `address` (default) |
| `not_started` | Full: arrived before Start-Sessions (and, when Start Time is enforced, before the Start Time) | The sender is sending without waiting for Start-Ack. If Start Time is enforced, the first packets are dropped when the sender's clock is ahead (during an NTP adjustment, for example), so stop enforcing it (default) |
| `drained` | Full: arrived after Stop-Sessions + Timeout | Increase the sender's Timeout |
| `auth` | Full Authenticated / Encrypted: an HMAC mismatch. With `light.stamp_authenticated` also a packet without a key for its SSID | Light: see [STAMP](#twamp-extensions-rfc-5938--rfc-6038--rfc-7750--rfc-8186-and-stamp). Full: the test packet key (derived from the control connection key and the SID) does not match, or packets are changed or forged on the way. If every packet of a session is dropped, suspect an interoperability problem in the peer's implementation |
| `reply_too_large` | `reflector.dont_fragment` is set, and the reply exceeds the MTU of the outgoing interface. The log has the size and the MTU | Expected while the path MTU is tested. Otherwise unset the key, or use a smaller `padding` |
| `send_failed` | The packet was accepted, but the reply could not be sent. The log has the error, the first at once and later ones at most once a minute | `operation not permitted`: a firewall rule for the output. `network is unreachable`: no route back to the sender. `no buffer space available`: the send queue of the interface is full |
| `loop` | The source is an address and port that the reflector itself answers from | Forged, as a rule. gotwampd drops these packets, so nothing has to be done on this host; filter packets from outside whose source is an address inside. If a real sender is dropped, it has an address that this host has as well, and the port of a listener as its source port: remove the address from one of the two hosts (an address that moved away counts for a second more), or give the sender another source port |

On the sender side, replies that arrive but are not measured are counted in `gotwamp_sender_replies_discarded_total{reason}` ([metrics.md](metrics.md)): `late` means the `timeout` is shorter than the round trip, `auth` a key mismatch or tampering, `foreign_source` that replies come from another address or port than the target (NAT, or a reflector answering from another address).

If the Light Sequence Number resets to 0 mid-run, the sender is sending at intervals longer than `flow_timeout` (default 900s), or `max_flows` has been exceeded. If the replies copy the Sender Sequence Number although `sequence` is `per_flow`, `max_flows` or `max_flows_per_source` has been reached.

### Reflector in authenticated modes (`reflector.control.modes`)

- **Startup log**: the offered modes are logged at Info level. With `modes` empty and `keys_file` set, all four modes (including unauthenticated) are offered. To require authentication, remove unauthenticated, e.g. `modes: [authenticated, encrypted]`.
- **Per-connection logs**:
  - Success: Info `control server: client authenticated` (mode, key_id).
  - Rejection: Info `control server: set-up refused` (reason).
  - Reason for closing: one Info line per connection, `control server: connection closed` (`EOF`, `servwait expired`, `protocol violation ...`, and so on).
- **Connections from twping are rejected**: check that the identity and passphrase in `twping -A E -u <identity> -k <pfs>` match gotwampd's `reflector.control.keys_file`. twping prints `Server denied access`.

## 6. Checking logs and state

- `gotwamp status`: version, role, timestamping mode, clock synchronization state, session counts, and the result store and exporters with their counters.
  - `otlp` line: `failed` or `dropped` growing, or a `last error`, means that the results do not reach the receiver. `queued` near `queue_size` means that it is slow or away. `points rejected` counts what it refused out of requests it took; the log has the reason of the first.
  - `jsonl` line: `dropped` growing means that the disk is slow, full or not writable; `last error` says which.
  - No line means that the exporter is off (`export.otlp.enabled`, `export.jsonl.enabled`).
- `gotwamp session list`: every monitoring session with its latest result, by name. A gRPC client of its own gets at most 400 sessions per `ListSessions` response and has to follow `next_page_token` for the rest; `sessions_total` tells how many there are.
- `gotwamp stats NAME`: the results of one session. `the summaries take more than the 4 MiB that gRPC clients accept by default` comes from a client that does not ask in pages: a gotwamp older than gotwampd, which needs an update, a shorter `--since` or a `--last`, or a gRPC client of its own that does not set `page_size` ([config.md](config.md#store)).
- `gotwamp reflector`: reflector listeners, counters, and the list of Full sessions and Light flows (`ListReflectorSessions`).
  - `gotwamp reflector sessions` lists the oldest entries first and stops at 1,000; a last line such as `2 of 2 Full sessions and 998 of 65536 Light flows shown` says that there are more. `--limit N` shows more, `--limit 0` all of them.
  - Far more Light flows than measuring hosts means that spoofed or unwanted sources fill the flow table (`reflector.light.max_flows`). The flows of measurements that ran before the flood are at the top of the list. Set `reflector.light.acl` (§1). `reflector.light.max_flows_per_source` keeps one source from filling it.
- `journalctl -u gotwampd`: bind errors at startup, configuration warnings, reasons for run failures. `daemon.log.level: debug` logs details such as send failures (applied on reload).
- `thresholds breached` or `thresholds not evaluated` in the log: a monitoring session meets one of its `thresholds`, or has one without a usable value ([config.md](config.md#thresholds)). `breached` has the values and `not_evaluated` the reasons, by condition. The record comes when the outcome changes and then once per hour, with the number of runs or windows since the record before in `results`; `thresholds passed` (Info) ends it. For the outcome of every run or window, see `gotwamp stats` or `gotwamp_sender_threshold_results_total`.
- `/healthz`: 200 while the daemon is running.
- If you cannot connect over remote management (`daemon.api.tcp`), check the reason in gotwampd's Warn `API client refused`. The common reasons are: no client certificate, a different CA, in none of `allowed_names`, `delegated_names` and `read_only_names`, or the handshake deadline (10 seconds) expired. The CLI exits with code 3 (connection or authentication failure), or 2 for a malformed `--server` or missing TLS file options.
- `PermissionDenied` ("... needs full access", "... needs delegated access") over remote management: the client certificate matches `read_only_names` or `delegated_names`. gotwampd logs `API call refused` ([config.md](config.md#read-only-clients)).
- `PermissionDenied` or `ResourceExhausted` with a key of `daemon.delegation` in the message: the test of a delegated client exceeds that bound. The first needs another test or another configuration, the second passes with time, which the message tells if it is known. A key that ends in `_per_client` is the limit of that client; `max_concurrent` and `budget_packets` are those of all, and `used_by` in the log has the clients that use the most. A key that ends in `_ports` lacks the port of the reflector. gotwampd logs `delegated test refused` ([config.md](config.md#delegated-tests)).
- A renewed certificate is not served: gotwampd re-reads the files on a reload only. If the reload failed, the log has the reason, and the old certificate stays in use ([config.md](config.md#renewing-certificates)).

## 7. Result persistence (SQLite)

Operational notes for `store.backend: sqlite` (ADR 0013, [config.md, "`store`"](config.md#store)):

- **`result database is corrupt` at startup**: the DB file is corrupt or is not an SQLite file.
  - With `on_corrupt: reset` (default), the file is moved aside to `<path>.corrupt-<time>`, gotwampd starts with an empty DB, and logs a Warn. The moved file can sometimes be recovered with `sqlite3 <file> .recover`.
  - With `fail`, gotwampd does not start.
- **`result database has a newer schema` at startup**: a DB created by a newer gotwampd was opened by an older one. The file is not modified. Go back to the newer version, or use a different path.
- **`sqlite store: writer behind; results not kept`**: the disk is slow and writes cannot keep up. To avoid stopping measurements, those results are not saved. Reduce the disk load or move the DB to another disk.
- **`sqlite store: results of a deleted session not deleted; will be tried again`**: another process, such as `sqlite3` with a transaction open, held the DB for more than 5 seconds, or the disk is full. gotwampd deletes them with the next results, every hour and on shutdown; there is nothing to do but to remove the cause. The reload or the call that deleted the session takes those 5 seconds longer, and as much again for each result that was waiting to be written before the deletion; it waits once, however many sessions it deletes. Their metrics are gone at once.
- **`result database above its size limit`**: shorten the retention. Free space in the DB is not reclaimed automatically, so stop gotwampd and run `sqlite3 results.db VACUUM`.
- **Backup**: while running, use `sqlite3 results.db ".backup /path/backup.db"` (gives a consistent copy even in WAL mode). A plain file copy misses the latest results unless it includes the `-wal` file.
- **Inspecting the DB**: read results with `gotwamp stats NAME --since 720h` (from the DB, back to the retention limit). With `sqlite3`, the table `infos` (session descriptions) is readable as JSON, but the result rows `results.data` are compressed and cannot be read directly (the format is in the table `payload_formats`; counts and times can be seen with `SELECT session, COUNT(*), datetime(MAX(time_ns)/1e9, 'unixepoch') FROM results GROUP BY session`).
