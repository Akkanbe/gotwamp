package cli

import (
	"encoding/hex"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/spf13/pflag"
	"google.golang.org/protobuf/types/known/timestamppb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/twamp/errest"
	"github.com/Akkanbe/gotwamp/internal/twamp/ntptime"
)

// twpingFlags select one of the output formats of perfSONAR's twping for
// ping (SPEC §10.3).
type twpingFlags struct {
	machine, raw bool
}

// newTwpingFlags returns the flags; call register to add them to a command.
//
//declscope:shared // the ping command has them
func newTwpingFlags() *twpingFlags { return &twpingFlags{} }

// register adds the flags to f.
//
//declscope:shared // the ping command has them
func (t *twpingFlags) register(f *pflag.FlagSet) {
	f.BoolVarP(&t.machine, "machine", "M", false, "print the summary as twping -M does, as KEY<TAB>VALUE lines")
	f.BoolVarP(&t.raw, "raw", "R", false, "print one line per packet and no summary, as twping -R does")
}

// check refuses what does not go together with a format of twping.
//
//declscope:shared // the ping command checks its flags with it
func (t *twpingFlags) check(output string, quiet, comparison bool) error {
	switch {
	case !t.machine && !t.raw:
		return nil
	case t.machine && t.raw:
		return exitf(ExitUsage, "--machine (-M) and --raw (-R) exclude each other")
	case output != "table":
		return exitf(ExitUsage, "--machine (-M) and --raw (-R) are output formats of their own; --output %s excludes them", output)
	case comparison:
		return exitf(ExitUsage, "--machine (-M) and --raw (-R) have no form for a comparison; --compare excludes them")
	case t.raw && quiet:
		return exitf(ExitUsage, "--raw (-R) prints nothing but packets; --quiet (-q) excludes it")
	}
	return nil
}

// printer returns what renders the events of the run in the chosen format,
// or nil when neither is chosen. warn reports what makes the output
// incomplete.
//
//declscope:shared // the ping command hands it to the ping printer
func (t *twpingFlags) printer(w io.Writer, warn func(string)) func(*gotwampv1.TestEvent) error {
	switch {
	case t.machine:
		return newTwpingSummary(w, warn).event
	case t.raw:
		return func(ev *gotwampv1.TestEvent) error { return printTwpingRaw(w, warn, ev) }
	default:
		return nil
	}
}

// unknownTTL is what twping shows for a TTL it does not know.
const unknownTTL = 255

// lostError is the error estimate of the times a lost packet does not have:
// Multiplier 1 and Scale 0, 2^-32 s.
const lostError = 1.0 / (1 << 32)

// printTwpingRaw prints a packet as twping -R does:
//
//	SSEQ STIME SS SERR SRTIME SRS SRERR STTL RSEQ RSTIME RSS RSERR RTIME RS RERR RTTL
//
// the sequence number, time, synchronized flag and error estimate of T1; the
// last three for T2; the TTL the reflector received; and the same for the
// reflected packet with T3 and T4.
func printTwpingRaw(w io.Writer, warn func(string), ev *gotwampv1.TestEvent) error {
	const format = "%d %020d %d %.6g %020d %d %.6g %d %d %020d %d %.6g %020d %d %.6g %d\n"
	var err error
	switch e := ev.GetEvent().(type) {
	case *gotwampv1.TestEvent_Packet:
		p := e.Packet
		ss, serr := twpingErrest(p.GetSenderErrest())
		rs, rerr := twpingErrest(p.GetReflectorErrest())
		_, err = fmt.Fprintf(w, format,
			p.GetSeq(), twpingTime(p.GetT1()), ss, serr, twpingTime(p.GetT2()), rs, rerr, twpingTTL(p.GetSenderTtlAtReflector()),
			p.GetReflectorSeq(), twpingTime(p.GetT3()), rs, rerr, twpingTime(p.GetT4()), ss, serr, twpingTTL(p.GetReflectorTtlReceived()))
	case *gotwampv1.TestEvent_Lost:
		_, err = fmt.Fprintf(w, format,
			e.Lost.GetSeq(), twpingTime(e.Lost.GetT1()), 0, lostError, 0, 0, lostError, unknownTTL,
			0, 0, 0, lostError, 0, 0, lostError, unknownTTL)
	case *gotwampv1.TestEvent_Dropped:
		warnDropped(warn, e.Dropped)
	}
	return err
}

// warnDropped tells that d packets have no line, or no part in the summary.
//
//declscope:shared // the lines of ping's own table can be missing too
func warnDropped(warn func(string), d *gotwampv1.EventsDropped) {
	warn(fmt.Sprintf("%d packets are missing in the output: gotwamp was too slow to take them", d.GetCount()))
}

// twpingTime converts a time to the 64-bit NTP timestamp twping prints as
// one decimal number.
func twpingTime(t *timestamppb.Timestamp) ntptime.Timestamp { return ntptime.FromTime(t.AsTime()) }

// twpingErrest returns the synchronized flag and the error in seconds.
func twpingErrest(e *gotwampv1.ErrorEstimate) (synced int, seconds float64) {
	if e.GetSynchronized() {
		synced = 1
	}
	scale, multiplier := uint8(min(e.GetScale(), 63)), uint8(min(e.GetMultiplier(), 255)) //nolint:gosec // G115: clamped
	return synced, errest.New(false, false, scale, multiplier).Seconds()
}

func twpingTTL(ttl uint32) uint32 {
	if ttl == 0 || ttl > 255 { // 0: gotwamp does not know it
		return unknownTTL
	}
	return ttl
}

// The delays of a packet, in the order of twping -M, and the suffixes of
// their keys. There is no histogram of the processing time.
const (
	twpingRTT = iota
	twpingFwd
	twpingBck
	twpingProc
	twpingHistograms = twpingProc
)

var twpingSuffix = [...]string{twpingRTT: "", twpingFwd: "_FWD", twpingBck: "_BCK", twpingProc: "_PROC"}

// twpingBucket is the width of the histogram buckets, twping's default (-b).
const twpingBucket = 100 * time.Microsecond

// twpingSummary collects the packets of a run and prints them as twping -M
// does. The delay statistics are computed here from the packets, by the
// definitions of twping, which differ from those of gotwamp's own summary
// (SPEC §10.3).
type twpingSummary struct {
	w    io.Writer
	warn func(string)

	spec *gotwampv1.TestSpec
	// last is the latest packet sent, and end its T1.
	last uint32
	end  *timestamppb.Timestamp

	replies  int
	unsynced bool
	maxErr   [twpingHistograms]float64
	min, max [len(twpingSuffix)]time.Duration
	delays   int
	buckets  map[int64]*[twpingHistograms]uint32
	// ttls counts the TTLs of the test packets at the reflector and of the
	// replies here.
	ttls [256][2]uint32
}

func newTwpingSummary(w io.Writer, warn func(string)) *twpingSummary {
	return &twpingSummary{w: w, warn: warn, buckets: make(map[int64]*[twpingHistograms]uint32)}
}

func (s *twpingSummary) event(ev *gotwampv1.TestEvent) error {
	switch e := ev.GetEvent().(type) {
	case *gotwampv1.TestEvent_Started:
		s.spec = e.Started.GetSpec()
	case *gotwampv1.TestEvent_Packet:
		s.packet(e.Packet)
	case *gotwampv1.TestEvent_Lost:
		s.sent(e.Lost.GetSeq(), e.Lost.GetT1())
	case *gotwampv1.TestEvent_Dropped:
		warnDropped(s.warn, e.Dropped)
	case *gotwampv1.TestEvent_Summary:
		_, err := io.WriteString(s.w, s.text(e.Summary))
		return err
	}
	return nil
}

func (s *twpingSummary) sent(seq uint32, t1 *timestamppb.Timestamp) {
	if s.end == nil || seq >= s.last {
		s.last, s.end = seq, t1
	}
}

func (s *twpingSummary) packet(p *gotwampv1.PacketResult) {
	s.sent(p.GetSeq(), p.GetT1())
	s.replies++
	ss, serr := twpingErrest(p.GetSenderErrest())
	rs, rerr := twpingErrest(p.GetReflectorErrest())
	s.unsynced = s.unsynced || ss == 0 || rs == 0
	// T1 and T4 have the error of the sender's clock, T2 and T3 that of the
	// reflector's.
	for i, e := range [...]float64{twpingRTT: 2*serr + 2*rerr, twpingFwd: serr + rerr, twpingBck: serr + rerr} {
		s.maxErr[i] = max(s.maxErr[i], e)
	}
	if !p.GetDuplicate() {
		s.ttls[twpingTTL(p.GetSenderTtlAtReflector())][0]++
		s.ttls[twpingTTL(p.GetReflectorTtlReceived())][1]++
	}
	if p.GetRtt() == nil || p.GetRtt().AsDuration() < 0 {
		return // timestamps no delay can be computed from, or a clock step
	}
	s.delays++
	for i, d := range [...]time.Duration{
		twpingRTT: p.GetRtt().AsDuration(), twpingFwd: p.GetFwdDelay().AsDuration(),
		twpingBck: p.GetRevDelay().AsDuration(), twpingProc: p.GetReflectorDelay().AsDuration(),
	} {
		// Duplicates count here, as in twping, but not in the histograms.
		if s.delays == 1 || d < s.min[i] {
			s.min[i] = d
		}
		if s.delays == 1 || d > s.max[i] {
			s.max[i] = d
		}
		if i < twpingHistograms && !p.GetDuplicate() {
			b := twpingBucketOf(d)
			if s.buckets[b] == nil {
				s.buckets[b] = new([twpingHistograms]uint32)
			}
			s.buckets[b][i]++
		}
	}
}

// twpingBucketOf returns the bucket of d: the number of bucket widths,
// rounded away from 0.
func twpingBucketOf(d time.Duration) int64 {
	b, rest := int64(d/twpingBucket), d%twpingBucket
	switch {
	case rest > 0:
		b++
	case rest < 0:
		b--
	}
	return b
}

// percentile returns the lowest bucket that at least the share alpha of the
// sent packets does not exceed, in seconds. Lost packets count as slower
// than any other: with too many of them there is no result.
func (s *twpingSummary) percentile(keys []int64, delay int, alpha float64, sent uint32) (float64, bool) {
	var sum uint32
	for _, b := range keys {
		if sum += s.buckets[b][delay]; float64(sum) >= alpha*float64(sent) {
			return float64(b) * twpingBucket.Seconds(), true
		}
	}
	return 0, false
}

// text returns the lines of twping -M, in its order.
func (s *twpingSummary) text(sum *gotwampv1.RunSummary) string {
	var b strings.Builder
	row := func(key, format string, value any) { fmt.Fprintf(&b, "%s\t"+format+"\n", key, value) }
	flag := func(key string, on bool) {
		row(key, "%d", map[bool]int{true: 1}[on])
	}
	spec := s.spec
	if spec == nil {
		spec = sum.GetSpec()
	}
	end := s.end
	if end == nil {
		end = sum.GetStartedAt()
	}

	row("SUMMARY", "%s", "3.00")
	if sid := sum.GetSid(); len(sid) > 0 {
		row("SID", "%s", hex.EncodeToString(sid))
	}
	row("FROM_HOST", "%s", printable(sum.GetLocal().GetAddress()))
	row("FROM_ADDR", "%s", printable(sum.GetLocal().GetAddress()))
	row("FROM_PORT", "%d", sum.GetLocal().GetPort())
	row("TO_HOST", "%s", printable(spec.GetTarget()))
	row("TO_ADDR", "%s", printable(sum.GetRemote().GetAddress()))
	row("TO_PORT", "%d", sum.GetRemote().GetPort())
	row("START_TIME", "%020d", twpingTime(sum.GetStartedAt()))
	row("END_TIME", "%020d", twpingTime(end))
	row("DSCP", "0x%02x", spec.GetDscp())
	row("LOSS_TIMEOUT", "%d", ntptime.FromDuration(spec.GetTimeout().AsDuration()))
	row("PACKET_PADDING", "%d", spec.GetPadding())
	row("SESSION_PACKET_COUNT", "%d", spec.GetCount())
	row("SAMPLE_PACKET_COUNT", "%d", spec.GetCount())
	row("BUCKET_WIDTH", "%.6g", twpingBucket.Seconds())
	flag("SESSION_FINISHED", !sum.GetAborted() && !sum.GetInvalid())

	row("SENT", "%d", sum.GetSent())
	flag("SYNC", s.replies > 0 && !s.unsynced)
	for i, v := range s.maxErr {
		row("MAXERR"+twpingSuffix[i], "%.6g", v)
	}
	row("DUPS_FWD", "%d", sum.GetDupForward())
	row("DUPS_BCK", "%d", sum.GetDupReverse())
	row("LOST", "%d", sum.GetLost())

	extreme := func(key string, values [len(twpingSuffix)]time.Duration) {
		for i, v := range values {
			if s.delays > 0 {
				row(key+twpingSuffix[i], "%.6g", v.Seconds())
			}
		}
	}
	extreme("MIN", s.min)
	// All three histograms and the bucket table share the same order.
	keys := slices.Sorted(maps.Keys(s.buckets))
	var medians [twpingHistograms]float64
	for i := range twpingHistograms {
		if v, ok := s.percentile(keys, i, 0.5, sum.GetSent()); ok {
			medians[i] = v
			row("MEDIAN"+twpingSuffix[i], "%.6g", v)
		}
	}
	extreme("MAX", s.max)
	for i, median := range medians {
		// A defined p95 implies a defined median, even with packet loss.
		if p95, ok := s.percentile(keys, i, 0.95, sum.GetSent()); ok {
			row("PDV"+twpingSuffix[i], "%.6g", p95-median)
		}
	}
	if sum.GetSent() > sum.GetLost() {
		b.WriteString("<BUCKETS>\n")
		for _, k := range keys {
			n := s.buckets[k]
			fmt.Fprintf(&b, "\t%d\t%d\t%d\t%d\n", k, n[twpingRTT], n[twpingFwd], n[twpingBck])
		}
		b.WriteString("</BUCKETS>\n")
	}
	s.ttlText(&b)
	b.WriteString("\n")
	return b.String()
}

// ttlText prints the range of the TTLs and how many packets had each.
func (s *twpingSummary) ttlText(b *strings.Builder) {
	var counts strings.Builder
	low, high := [2]int{math.MaxUint8, math.MaxUint8}, [2]int{}
	for ttl, n := range s.ttls {
		for dir := range n {
			if n[dir] > 0 {
				low[dir], high[dir] = min(low[dir], ttl), max(high[dir], ttl)
			}
		}
		if n[0] > 0 || n[1] > 0 {
			fmt.Fprintf(&counts, "\t%d\t%d\t%d\n", ttl, n[0], n[1])
		}
	}
	for dir, suffix := range [...]string{twpingSuffix[twpingFwd], twpingSuffix[twpingBck]} {
		fmt.Fprintf(b, "MINTTL%s\t%d\nMAXTTL%s\t%d\n", suffix, low[dir], suffix, high[dir])
	}
	if counts.Len() > 0 {
		fmt.Fprintf(b, "<TTLBUCKETS>\n%s</TTLBUCKETS>\n", counts.String())
	}
}
