package cli

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// echoLength answers every test packet with the reply of a TWAMP Light
// reflector cut to the length of the request, as getCUJO/twamp-light does.
//
//declscope:shared // the tests of the doctor probe it too
func echoLength(t *testing.T) netip.AddrPort {
	t.Helper()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	t.Cleanup(func() {
		_ = c.Close()
		<-done
	})
	go func() {
		defer close(done)
		in := make([]byte, 2048)
		for {
			n, from, err := c.ReadFromUDPAddrPort(in)
			if err != nil {
				return
			}
			if n < 14 {
				continue
			}
			out := make([]byte, max(n, 41))
			copy(out, in[:4])         // Sequence Number
			copy(out[4:], in[4:12])   // Timestamp
			copy(out[12:], in[12:14]) // Error Estimate
			copy(out[16:], in[4:12])  // Receive Timestamp
			copy(out[24:], in[:14])   // the Sender's fields
			out[40] = 255
			_, _ = c.WriteToUDPAddrPort(out[:n], from)
		}
	}()
	return c.LocalAddr().(*net.UDPAddr).AddrPort()
}

// TestDiscardedReplies: replies that arrive too short are told from none, in
// every output and alike with --direct and through gotwampd.
func TestDiscardedReplies(t *testing.T) {
	t.Parallel()
	p := startPeer(t, nil)
	port := fmt.Sprint(echoLength(t).Port())
	for _, tc := range []struct {
		name    string
		args    []string
		code    int
		counts  map[string]string
		lines   []string
		without string
	}{
		{
			"short", []string{"-s", "0"}, ExitFailure, map[string]string{"malformed": "3"}, []string{
				"3 sent, 3 lost (100.000%), 0 dup (fwd 0 / rev 0), 0 reordered\ndiscarded 3 datagrams that arrived: 3 malformed\n" +
					"  malformed: shorter than the 41 octets of a reply",
				"have 14 octets", "at least 27 (-s 27)\nrtt      no reply could be used\n",
			}, "no replies",
		},
		{"dscp-ecn", []string{"--dscp-ecn"}, ExitFailure, map[string]string{"malformed": "3"}, []string{"the 44 octets of a reply", "have 41 octets", "at least 30 (-s 30)"}, "no replies"},
		{"long enough", []string{"-s", "27", "-L", "5s"}, ExitOK, map[string]string{"malformed": "0"}, []string{"3 sent, 0 lost"}, "discarded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"ping", "--light", "-r", port, "-c", "3", "-i", "10ms", "-L", "200ms", "127.0.0.1"}, tc.args...)
			for _, format := range []string{"table", "json", "jsonl"} {
				direct := gotwamp(t.Context(), nil, nil, append(args, "--direct", "--output", format)...)
				through := gotwamp(t.Context(), nil, nil, append(args, "--socket", p.socket, "--output", format)...)
				if got, want := direct.shape(t), through.shape(t); got != want || direct.code != tc.code {
					t.Errorf("--direct:\n%s\nthrough gotwampd:\n%s\nwant exit %d", got, want, tc.code)
				}
				for path, o := range map[string]outcome{"direct": direct, "gotwampd": through} {
					if format == "table" {
						for _, line := range tc.lines {
							if !strings.Contains(o.stdout, line) || strings.Contains(o.stdout, tc.without) {
								t.Errorf("%s: no %q, or %q, in\n%s", path, line, tc.without, o.stdout)
							}
						}
						continue
					}
					evs := o.events(t, format)
					d, _ := evs[len(evs)-1]["summary"]["replies_discarded"].(map[string]any)
					for reason, want := range tc.counts {
						if d[reason] != want || len(d) != 5 {
							t.Errorf("%s %s: replies_discarded %v, want %s %s", path, format, d, want, reason)
						}
					}
				}
			}
		})
	}
}

// TestDiscardedInMonitoring: the results of a monitoring session have the
// counts, in stats and in the last result of session list.
func TestDiscardedInMonitoring(t *testing.T) {
	p := startPeer(t, nil)
	run := func(args ...string) outcome {
		return gotwamp(t.Context(), nil, nil, append(args, "--socket", p.socket)...)
	}
	if o := run("session", "add", "short", "--target", "127.0.0.1", "--light", "-r", fmt.Sprint(echoLength(t).Port()),
		"-s", "0", "-c", "2", "-i", "10ms", "-L", "100ms", "--frequency", "10s"); o.code != ExitOK {
		t.Fatalf("%+v", o)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	for {
		list, stats, show := run("session", "list"), run("stats", "short"), run("session", "show", "short")
		if strings.Contains(list.stdout, "discarded: 2 malformed") && strings.Contains(stats.stdout, "discarded: 2 malformed") &&
			strings.Contains(show.stdout, "discarded 2 datagrams that arrived: 2 malformed") {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("no counts in\n%s%s%s", list.stdout, stats.stdout, show.stdout)
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// TestDiscardText: every reason has its count and its causes, and a summary
// without the counts, or without discards, has no line.
func TestDiscardText(t *testing.T) {
	spec := &gotwampv1.TestSpec{Padding: proto.Uint32(64), Timeout: durationpb.New(2 * time.Second), Compat: &gotwampv1.CompatOptions{TolerateZeroMultiplier: proto.Bool(false)}}
	s := &gotwampv1.RunSummary{
		Spec: spec, Remote: &gotwampv1.Endpoint{Address: "192.0.2.1", Port: 862},
		RepliesDiscarded: &gotwampv1.RepliesDiscarded{Malformed: 1, Auth: 2, Late: 3, Stray: 4, ForeignSource: 5},
		Negotiation: &gotwampv1.Negotiation{
			State: gotwampv1.NegotiationState_NEGOTIATION_STATE_NEGOTIATED, Security: gotwampv1.SecurityMode_SECURITY_MODE_ENCRYPTED,
		},
	}
	got := discardText(s)
	for _, want := range []string{
		"discarded 15 datagrams that arrived: 1 malformed, 2 auth, 3 late, 4 stray, 5 foreign_source\n",
		"  malformed: shorter than the 112 octets of a reply, or not a reply, or with an Error Estimate Multiplier of 0, which the test does not tolerate\n",
		"  auth: the HMAC does not match", "  late: arrived after the loss timeout of 2s", "  stray: ", "  foreign_source: not from 192.0.2.1:862",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	stamp := &gotwampv1.RunSummary{Spec: &gotwampv1.TestSpec{StampAuthenticated: proto.Bool(true)}, RepliesDiscarded: &gotwampv1.RepliesDiscarded{Auth: 1}}
	if got := discardText(stamp); !strings.Contains(got, "the reflector may not use the authenticated mode of STAMP") {
		t.Errorf("no hint at the mode in %q", got)
	}
	for _, s := range []*gotwampv1.RunSummary{{}, {RepliesDiscarded: &gotwampv1.RepliesDiscarded{}}} {
		if text := summaryText("t", s) + summaryLine(s); strings.Contains(text, "discarded") || !strings.Contains(text, "no replies") {
			t.Errorf("nothing discarded, but %q", text)
		}
	}
}

// TestDiscardPacketSizes: the sizes follow from the features in use.
func TestDiscardPacketSizes(t *testing.T) {
	const (
		symmetrical = gotwampv1.Extension_EXTENSION_SYMMETRICAL_SIZE
		dscpECN     = gotwampv1.Extension_EXTENSION_DSCP_ECN_MONITORING
	)
	for name, tc := range map[string]struct {
		n              *gotwampv1.Negotiation
		stamp          bool
		request, reply int
	}{
		"unknown":       {nil, false, 14, 41},
		"unknown mode":  {&gotwampv1.Negotiation{Security: 99}, false, 14, 41},
		"mixed":         {&gotwampv1.Negotiation{Security: gotwampv1.SecurityMode_SECURITY_MODE_MIXED}, false, 14, 41},
		"authenticated": {&gotwampv1.Negotiation{Security: gotwampv1.SecurityMode_SECURITY_MODE_AUTHENTICATED}, false, 48, 112},
		"symmetrical":   {&gotwampv1.Negotiation{Extensions: []gotwampv1.Extension{symmetrical}}, false, 41, 41},
		"both":          {&gotwampv1.Negotiation{Extensions: []gotwampv1.Extension{symmetrical, dscpECN}}, false, 42, 44},
		"light":         {&gotwampv1.Negotiation{Assumed: []gotwampv1.Assumption{gotwampv1.Assumption_ASSUMPTION_DSCP_ECN_MONITORING}}, false, 14, 44},
		"stamp":         {&gotwampv1.Negotiation{Assumed: []gotwampv1.Assumption{gotwampv1.Assumption_ASSUMPTION_STAMP}}, true, 44, 41},
	} {
		request, reply := packetSizes(&gotwampv1.RunSummary{Negotiation: tc.n, Spec: &gotwampv1.TestSpec{Stamp: &tc.stamp}})
		if request != tc.request || reply != tc.reply {
			t.Errorf("%s: %d and %d, want %d and %d", name, request, reply, tc.request, tc.reply)
		}
	}
	// The negotiation of a Light test says nothing of the authenticated mode.
	stamp := &gotwampv1.TestSpec{Stamp: proto.Bool(true), StampAuthenticated: proto.Bool(true)}
	if request, reply := packetSizes(&gotwampv1.RunSummary{Spec: stamp}); request != 112 || reply != 112 {
		t.Errorf("authenticated STAMP: %d and %d, want 112 and 112", request, reply)
	}
}
