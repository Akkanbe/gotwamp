"""Writes twping-machine.txt and twping-raw.txt next to itself.

The two files show how perfSONAR's twping reports the run described here, with
-M and with -R. They are NOT captured output of twping: this script applies the
format strings and the definitions of its source, read from
https://github.com/perfsonar/owamp at commit
2ec76087c5bfd112cd259ab0626a66ad1dd7f4df:

- owamp/stats.c, OWPStatsPrintMachine and IterateSummarizeTWSession (-M)
- owping/owping.c, printrawTW (-R)

It shares no code with gotwamp. Python's % operator formats %g as C does.
internal/cli/twping_test.go builds the same run and compares.
"""

import math
import pathlib

UNIT = 1 / 512  # seconds: exact both in nanoseconds and in NTP timestamps
START = (1700000000 + 2208988800) << 32
INTERVAL = 64  # units
COUNT, LOST = 20, 7
SEND_ERR, REFL_ERR = 100 * 2**16 / 2**32, 1 * 2**20 / 2**32
NONE_ERR = 1 / 2**32
WIDTH = 0.0001


def delays(seq):
    """Forward, processing and backward delay in units."""
    return (4, 1, -1) if seq == 11 else (2 + seq % 3, 1, 3 + seq % 2)


# sequence number, reflector sequence number, delays, duplicate
packets = [(s, s - (s > LOST), delays(s), False) for s in range(COUNT) if s != LOST]
packets += [(3, 19, (9, 2, 9), True), (5, 5, (4, 1, 8), True)]


def ntp(units):
    return START + units * 2**23


def ttl(seq):
    return 250 + seq % 2, 255 if seq == 4 else 251


def raw():
    line = "%d %020d %d %g %020d %d %g %d %d %020d %d %g %020d %d %g %d\n"
    out = ""
    for seq, rseq, (fwd, proc, bck), _ in packets:
        t1 = seq * INTERVAL
        t2, t3, t4 = t1 + fwd, t1 + fwd + proc, t1 + fwd + proc + bck
        fwd_ttl, bck_ttl = ttl(seq)
        out += line % (seq, ntp(t1), 1, SEND_ERR, ntp(t2), 1, REFL_ERR, fwd_ttl,
                       rseq, ntp(t3), 1, REFL_ERR, ntp(t4), 1, SEND_ERR, bck_ttl)
    return out + line % (LOST, ntp(LOST * INTERVAL), 0, NONE_ERR, 0, 0, NONE_ERR, 255,
                         0, 0, 0, NONE_ERR, 0, 0, NONE_ERR, 255)


def machine():
    kinds = {"": lambda f, p, b: f + b, "_FWD": lambda f, p, b: f,
             "_BCK": lambda f, p, b: b, "_PROC": lambda f, p, b: p}
    every = {k: [fn(*d) * UNIT for _, _, d, _ in packets] for k, fn in kinds.items()}
    first = {k: [fn(*d) * UNIT for _, _, d, dup in packets if not dup] for k, fn in kinds.items()}

    def bucket(d):
        return math.floor(d / WIDTH) if d < 0 else math.ceil(d / WIDTH)

    hist = {k: [bucket(d) for d in first[k]] for k in ("", "_FWD", "_BCK")}

    def percentile(k, alpha):
        return next(b for b in sorted(hist[k]) if sum(x <= b for x in hist[k]) >= alpha * COUNT) * WIDTH

    fwd_ttls = [ttl(s)[0] for s, _, _, dup in packets if not dup]
    bck_ttls = [ttl(s)[1] for s, _, _, dup in packets if not dup]
    rows = [
        ("SUMMARY", "%.2f" % 3.0),
        ("SID", "00112233445566778899aabbccddeeff"),
        ("FROM_HOST", "192.0.2.1"), ("FROM_ADDR", "192.0.2.1"), ("FROM_PORT", "50000"),
        ("TO_HOST", "192.0.2.10"), ("TO_ADDR", "192.0.2.10"), ("TO_PORT", "18760"),
        ("START_TIME", "%020d" % ntp(0)), ("END_TIME", "%020d" % ntp((COUNT - 1) * INTERVAL)),
        ("DSCP", "0x%2.2x" % 46), ("LOSS_TIMEOUT", "%d" % (2 << 32)), ("PACKET_PADDING", "27"),
        ("SESSION_PACKET_COUNT", "%d" % COUNT), ("SAMPLE_PACKET_COUNT", "%d" % COUNT),
        ("BUCKET_WIDTH", "%g" % WIDTH), ("SESSION_FINISHED", "1"),
        ("SENT", "%d" % COUNT), ("SYNC", "1"),
        ("MAXERR", "%g" % (2 * SEND_ERR + 2 * REFL_ERR)),
        ("MAXERR_FWD", "%g" % (SEND_ERR + REFL_ERR)), ("MAXERR_BCK", "%g" % (SEND_ERR + REFL_ERR)),
        ("DUPS_FWD", "1"), ("DUPS_BCK", "1"), ("LOST", "1"),
    ]
    rows += [("MIN" + k, "%g" % min(every[k])) for k in kinds]
    rows += [("MEDIAN" + k, "%g" % percentile(k, 0.5)) for k in hist]
    rows += [("MAX" + k, "%g" % max(every[k])) for k in kinds]
    rows += [("PDV" + k, "%g" % (percentile(k, 0.95) - percentile(k, 0.5))) for k in hist]
    out = "".join("%s\t%s\n" % r for r in rows)
    out += "<BUCKETS>\n"
    for b in sorted(set(sum(hist.values(), []))):
        out += "\t%d\t%d\t%d\t%d\n" % (b, *(hist[k].count(b) for k in hist))
    out += "</BUCKETS>\n"
    for name, ttls in (("FWD", fwd_ttls), ("BCK", bck_ttls)):
        out += "MINTTL_%s\t%d\nMAXTTL_%s\t%d\n" % (name, min(ttls), name, max(ttls))
    out += "<TTLBUCKETS>\n"
    for t in sorted(set(fwd_ttls + bck_ttls)):
        out += "\t%d\t%d\t%d\n" % (t, fwd_ttls.count(t), bck_ttls.count(t))
    return out + "</TTLBUCKETS>\n\n"


here = pathlib.Path(__file__).parent
(here / "twping-machine.txt").write_text(machine())
(here / "twping-raw.txt").write_text(raw())
