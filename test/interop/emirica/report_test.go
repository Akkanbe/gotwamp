//go:build interop && linux

package emirica_test

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// clientReport is what the client of the peer printed about a run.
//
//declscope:shared // runClient returns it, and the tests compare it
type clientReport struct {
	//declscope:private
	log string
	// offered and selected are the Modes of the Server Greeting and of the
	// Set-Up-Response.
	offered, selected int
	// octets are the Reflect Octets fields of each session accepted, when the
	// mode is in use: those asked to be reflected, the Reflected octets and
	// the Server octets.
	octets [][3]int
	// packets are the test packets, of one session after the other.
	packets []clientPacket
}

// clientPacket is one line about a test packet. Every field but seq is
// noValue for a packet that got no reply, and senderTOS is without DSCP and ECN
// Monitoring.
//
//declscope:shared // the tests compare them
type clientPacket struct {
	seq, reflectorSeq int
	// senderTTL is the Sender TTL of the reply, ttl the TTL it came with.
	//
	//declscope:private
	senderTTL, ttl int
	// tos and senderTOS are of the request: as sent, and as S-DSCP-ECN of the
	// reply reports it.
	tos, senderTOS int
	replyTOS       int
}

// noValue is what a dash in the client's table stands for.
//
//declscope:shared // the tests expect it where the client has nothing to report
const noValue = -1

var (
	offeredModes  = regexp.MustCompile(`Received ServerGreeting message with mode (\d+)`)
	selectedMode  = regexp.MustCompile(`Sending SetUpResponse with mode (\d+)`)
	reflectOctets = regexp.MustCompile(`Octets to be reflected: (\d+), Reflected octets: (\d+), Server Octets: (\d+)`)
)

// clientColumns are the columns of the client's table: Time, Snd#, Rcv#,
// SndPt, RcvPt, Sync, FW TTL, SW TTL, SndTOS, FW_TOS, SW_TOS and four delays.
const clientColumns = 15

// parseClientReport reads the output of the client.
//
//declscope:shared // runClient reads the output with it
func parseClientReport(out string) (clientReport, error) {
	r := clientReport{log: out}
	for _, f := range []struct {
		re *regexp.Regexp
		to *int
	}{{offeredModes, &r.offered}, {selectedMode, &r.selected}} {
		m := f.re.FindStringSubmatch(out)
		if m == nil {
			return r, fmt.Errorf("no %q", f.re)
		}
		*f.to, _ = strconv.Atoi(m[1])
	}
	for _, m := range reflectOctets.FindAllStringSubmatch(out, -1) {
		var o [3]int
		for i := range o {
			o[i], _ = strconv.Atoi(m[i+1])
		}
		r.octets = append(r.octets, o)
	}
	for line := range strings.Lines(out) {
		cols := strings.Split(line, ",")
		if len(cols) != clientColumns || strings.Contains(line, "Snd#") {
			continue
		}
		var v [clientColumns]int
		for _, i := range []int{1, 2, 6, 7, 8, 9, 10} {
			col := strings.TrimSpace(cols[i])
			if col == "-" {
				v[i] = noValue
				continue
			}
			n, err := strconv.Atoi(col)
			if err != nil {
				return r, fmt.Errorf("column %d of %q: %w", i, line, err)
			}
			v[i] = n
		}
		r.packets = append(r.packets, clientPacket{
			seq: v[1], reflectorSeq: v[2], senderTTL: v[6], ttl: v[7], tos: v[8], senderTOS: v[9], replyTOS: v[10],
		})
	}
	return r, nil
}

// checkAnswered checks that every packet of the sessions, of count packets
// each, was answered by a reflector next door that counts them from 0. want has
// the TOS octets of all of them.
//
//declscope:shared // the tests of gotwampd and of its binaries check a run with it
func (r clientReport) checkAnswered(t *testing.T, sessions, count int, want clientPacket) {
	t.Helper()
	if len(r.packets) != sessions*count {
		t.Fatalf("the client reported %d packets, want %d\n%s", len(r.packets), sessions*count, r.log)
	}
	want.senderTTL, want.ttl = 255, 255
	for i, p := range r.packets {
		want.seq, want.reflectorSeq = i%count, i%count
		if p != want {
			t.Errorf("packet %d: the client reported %+v, want %+v", i, p, want)
		}
	}
}
