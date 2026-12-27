//go:build interop && linux

package emirica_test

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// clientReport is what the client of the peer printed about a run.
//
//declscope:shared // runClient returns it, and the tests compare it
type clientReport struct {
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
	// port is the one the client sent the last of them to.
	port int
	// delays are the round-trip time, the delay in the reflector, and the
	// one-way delays there and back of each packet answered, in ms. The client
	// takes every timestamp for NTP.
	//
	//declscope:private
	delays [][4]float64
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

// The Modes the client prints: those it is offered, and those it chooses.
//
//declscope:shared // the test of the access list looks for them in the output
var (
	offeredModes = regexp.MustCompile(`Received ServerGreeting message with mode (\d+)`)
	selectedMode = regexp.MustCompile(`Sending SetUpResponse with mode (\d+)`)
)

// reflectOctets are the fields of an Accept-Session with Reflect Octets that
// the client prints.
var reflectOctets = regexp.MustCompile(`Octets to be reflected: (\d+), Reflected octets: (\d+), Server Octets: (\d+)`)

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
		for _, i := range []int{1, 2, 4, 6, 7, 8, 9, 10} {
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
		r.port = v[4]
		if v[2] != noValue {
			var d [4]float64
			for i := range d {
				var err error
				if d[i], err = strconv.ParseFloat(strings.TrimSpace(cols[11+i]), 64); err != nil {
					return r, fmt.Errorf("column %d of %q: %w", 11+i, line, err)
				}
			}
			r.delays = append(r.delays, d)
		}
		r.packets = append(r.packets, clientPacket{
			seq: v[1], reflectorSeq: v[2], senderTTL: v[6], ttl: v[7], tos: v[8], senderTOS: v[9], replyTOS: v[10],
		})
	}
	return r, nil
}

// checkAnswered checks that every packet of the sessions, of count packets
// each, was answered by a reflector next door that counts them from 0, and
// that the client computed delays from all timestamps. want has the TOS octets
// of all of them.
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
	for i, d := range r.delays {
		// A timestamp in another format or of another epoch is off by years.
		if slices.Min(d[:]) < 0 || slices.Max(d[:]) > 100 {
			t.Errorf("packet %d: the client reported the delays %v ms", i, d)
		}
	}
}

// serverColumns are the columns of the table the server prints: the client's
// address, Time, Snd#, Rcv#, SndPt, RcvPt, Sync, FW TTL, SndTOS, FW_TOS and two
// delays.
const serverColumns = 12

// checkServerRead checks in what the server printed that it read the mode, for
// which it prints mode, and computed the forward delay of each of count
// packets. It takes every timestamp for NTP.
//
//declscope:shared // the tests of the timestamp format and IPv6 check a run with it
func checkServerRead(t *testing.T, log, mode string, count int) {
	t.Helper()
	if !strings.Contains(log, mode) {
		t.Errorf("the server did not print %q\n%s", mode, log)
	}
	n := 0
	for line := range strings.Lines(log) {
		cols := strings.Split(line, ",")
		if len(cols) != serverColumns || strings.Contains(line, "Snd#") {
			continue
		}
		n++
		if d, err := strconv.ParseFloat(strings.TrimSpace(cols[serverColumns-1]), 64); err != nil || d < 0 || d > 100 {
			t.Errorf("the server reported a forward delay of %s ms in %q", cols[serverColumns-1], line)
		}
	}
	if n != count {
		t.Errorf("the server reported %d packets, want %d\n%s", n, count, log)
	}
}
