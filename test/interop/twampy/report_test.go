//go:build interop

package twampy_test

import (
	"cmp"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"testing"
	"time"
)

// report is what twampy sender or controller printed about its run, with -d.
//
//declscope:shared // runPeer returns it, and the tests of both reflectors check it
type report struct {
	log string
	// sent and received are the octets of the test packets that passed its
	// socket.
	sent, received [][]byte
	replies        []replyLine
	// loss are the percentages of its statistics. twampy takes the numbers
	// of the last reply for them: lost on the way out is the difference
	// between the two Sequence Numbers, and lost on the way back that of the
	// reflector's and the count of replies before it.
	loss lossTable
	// noStats is set when no reply came: twampy then prints no percentages.
	noStats bool
}

// replyLine is one line of the log for a reply.
//
//declscope:shared // a field of report
type replyLine struct {
	reflectorSeq, senderSeq int
	//declscope:private
	rtt time.Duration
}

// lossTable is the column "Loss" of the statistics, in percent.
//
//declscope:shared // the test of copy_sender names the loss it expects
type lossTable struct{ outbound, inbound, roundtrip float64 }

var (
	packetLine = regexp.MustCompile(`(?m) (transmit|received): b'([0-9a-f]*)'$`)
	replyFrom  = regexp.MustCompile(`(?m) Reply from \S+ \[rseq=(\d+) sseq=(\d+) rtt=([0-9.]+)ms outbound=[0-9.]+ms inbound=[0-9.]+ms\]$`)
	lossLine   = regexp.MustCompile(`(?m)^  (Outbound|Inbound|Roundtrip): .* (-?[0-9.]+)%$`)
	noStats    = regexp.MustCompile(`(?m)^  NO STATS AVAILABLE \(100% loss\)$`)
)

// parseReport reads the output of twampy sender -d or controller -d.
//
//declscope:shared // runPeer reads the output with it
func parseReport(out string) (report, error) {
	r := report{log: out, noStats: noStats.MatchString(out)}
	var err error
	r.sent, r.received, err = packets(out)
	if err != nil {
		return r, err
	}
	for _, m := range replyFrom.FindAllStringSubmatch(out, -1) {
		rseq, err1 := strconv.Atoi(m[1])
		sseq, err2 := strconv.Atoi(m[2])
		rtt, err3 := time.ParseDuration(m[3] + "ms")
		if err := errors.Join(err1, err2, err3); err != nil {
			return r, fmt.Errorf("line %q: %w", m[0], err)
		}
		r.replies = append(r.replies, replyLine{reflectorSeq: rseq, senderSeq: sseq, rtt: rtt})
	}
	lines := lossLine.FindAllStringSubmatch(out, -1)
	for _, m := range lines {
		v, err := strconv.ParseFloat(m[2], 64)
		if err != nil {
			return r, fmt.Errorf("line %q: %w", m[0], err)
		}
		switch m[1] {
		case "Outbound":
			r.loss.outbound = v
		case "Inbound":
			r.loss.inbound = v
		case "Roundtrip":
			r.loss.roundtrip = v
		}
	}
	if r.noStats != (len(lines) == 0) || !r.noStats && len(lines) != 3 {
		// The controller prints no statistics when the server refuses it.
		if len(r.sent) > 0 {
			return r, fmt.Errorf("%d lines of statistics", len(lines))
		}
	}
	return r, nil
}

// packets returns the test packets in a log of twampy -d.
//
//declscope:shared // the test of the responder reads its log with it
func packets(log string) (sent, received [][]byte, err error) {
	for _, m := range packetLine.FindAllStringSubmatch(log, -1) {
		b, err := hex.DecodeString(m[2])
		if err != nil {
			return nil, nil, fmt.Errorf("line %q: %w", m[0], err)
		}
		if m[1] == "transmit" {
			sent = append(sent, b)
		} else {
			received = append(received, b)
		}
	}
	return sent, received, nil
}

// checkMeasured checks a run of count packets in which twampy got a reply to
// each of them: with the Sequence Number of the request and that of the
// reflector, which starts at first, and as long as the request or, if that is
// shorter, of the 41 octets a reply needs.
//
//declscope:shared // the tests of both reflectors check with it
func (r report) checkMeasured(t *testing.T, count, first int) {
	t.Helper()
	if len(r.sent) != count || len(r.received) != count || len(r.replies) != count {
		t.Fatalf("twampy sent %d, received %d and read %d packets, want %d\n%s", len(r.sent), len(r.received), len(r.replies), count, r.log)
	}
	if want := 100 * float64(first) / float64(count); r.loss != (lossTable{outbound: -want, inbound: want}) {
		t.Errorf("twampy reports the loss %+v, want none, and the reflector's first number %d on each way", r.loss, first)
	}
	for i, reply := range r.replies {
		if reply.senderSeq != i || reply.reflectorSeq != first+i {
			t.Fatalf("reply %d: rseq %d, sseq %d, want %d and %d", i, reply.reflectorSeq, reply.senderSeq, first+i, i)
		}
		if got, want := len(r.received[i]), max(len(r.sent[i]), reflectorHeaderLen); got != want {
			t.Fatalf("reply %d has %d octets, want %d", i, got, want)
		}
	}
	sorted := slices.SortedFunc(slices.Values(r.replies), func(a, b replyLine) int { return cmp.Compare(a.rtt, b.rtt) })
	if median := sorted[count/2].rtt; median > 20*time.Millisecond {
		t.Errorf("median RTT %v", median)
	}
}

// checkLossSplit checks a run of 20 packets with loseSome at a reflector that
// counts for itself: twampy found the direction of each loss, and the numbers
// went on by one, whatever those of the requests did.
//
//declscope:shared // the tests of both reflectors check with it
func (r report) checkLossSplit(t *testing.T) {
	t.Helper()
	if want := (lossTable{outbound: 10, inbound: 5, roundtrip: 15}); r.loss != want || len(r.replies) != 17 {
		t.Fatalf("twampy got %d replies and reports the loss %+v, want 17 and %+v", len(r.replies), r.loss, want)
	}
	for i, reply := range r.replies {
		want := i
		if i >= 9 {
			want++ // the reflector's 9 was in the reply that was lost: request 11, the tenth to arrive
		}
		if reply.reflectorSeq != want {
			t.Fatalf("reply %d: rseq %d, want %d", i, reply.reflectorSeq, want)
		}
	}
}
