package cli

import (
	"fmt"
	"slices"
	"strings"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/testrun"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// discardCount is how many datagrams were discarded for one reason.
type discardCount struct {
	reason string
	n      uint64
}

// discardCounts lists the reasons that occurred, in the order of the API.
func discardCounts(d *gotwampv1.RepliesDiscarded) (counts []discardCount, total uint64) {
	for _, c := range []discardCount{
		{"malformed", d.GetMalformed()},
		{"auth", d.GetAuth()},
		{"late", d.GetLate()},
		{"stray", d.GetStray()},
		{"foreign_source", d.GetForeignSource()},
	} {
		if c.n > 0 {
			counts = append(counts, c)
			total += c.n
		}
	}
	return counts, total
}

// discardList names the reasons that occurred with their counts, as in
// "5 malformed, 1 late"; it is empty when nothing was discarded.
//
//declscope:shared // the one-line summaries and the probes of the doctor list them
func discardList(d *gotwampv1.RepliesDiscarded) string {
	counts, _ := discardCounts(d)
	names := make([]string, len(counts))
	for i, c := range counts {
		names[i] = fmt.Sprintf("%d %s", c.n, c.reason)
	}
	return strings.Join(names, ", ")
}

// discardText renders the lines of a summary on the datagrams that arrived
// and were not measured (SPEC §10.3); it is empty when there were none.
//
//declscope:shared // the summary block holds it
func discardText(s *gotwampv1.RunSummary) string {
	_, total := discardCounts(s.GetRepliesDiscarded())
	if total == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "discarded %d datagrams that arrived: %s\n", total, discardList(s.GetRepliesDiscarded()))
	for _, line := range discardCauses(s) {
		fmt.Fprintf(&b, "  %s\n", line)
	}
	return b.String()
}

// discardCauses tells for each reason that occurred what usually causes it.
//
//declscope:shared // the doctor suggests them
func discardCauses(s *gotwampv1.RunSummary) []string {
	counts, _ := discardCounts(s.GetRepliesDiscarded())
	lines := make([]string, len(counts))
	for i, c := range counts {
		var cause string
		switch c.reason {
		case "malformed":
			cause = malformedCause(s)
		case "auth":
			cause = "the HMAC does not match: the two ends may use different keys, or the replies were changed on the way. Compare the key of the KeyID on both"
			if s.GetSpec().GetStampAuthenticated() {
				cause = "the HMAC does not match: the reflector may not use the authenticated mode of STAMP, or another key for this SSID, or the replies were changed on the way"
			}
		case "late":
			cause = fmt.Sprintf("arrived after the loss timeout of %v: a longer one (-L) would measure them", s.GetSpec().GetTimeout().AsDuration())
		case "stray":
			cause = "their Sequence Number is of no packet in flight: duplicates that came after the timeout, or replies to an earlier test on the same ports"
		case "foreign_source":
			cause = fmt.Sprintf("not from %s, or of another STAMP session: a reflector may answer from another of its addresses or ports", endpoint(s.GetRemote()))
		}
		lines[i] = c.reason + ": " + cause
	}
	return lines
}

// malformedCause tells how long a reply must be, and which padding makes the
// test packets that long when they are shorter: some reflectors answer with
// no more octets than they received (CMP-12).
func malformedCause(s *gotwampv1.RunSummary) string {
	request, reply := packetSizes(s)
	cause := fmt.Sprintf("shorter than the %d octets of a reply, or not a reply", reply)
	if c := s.GetSpec().GetCompat(); c != nil && c.TolerateZeroMultiplier != nil && !c.GetTolerateZeroMultiplier() {
		cause += ", or with an Error Estimate Multiplier of 0, which the test does not tolerate"
	}
	padding := int(s.GetSpec().GetPadding())
	if missing := reply - request - padding; missing > 0 {
		cause += fmt.Sprintf(". The test packets have %d octets, and some reflectors answer with no more than they received: try a padding of at least %d (-s %d)",
			request+padding, padding+missing, padding+missing)
	}
	return cause
}

// packetSizes returns the octets of a test packet of s before its padding,
// and the fewest of a reply that can be read, with the features in use.
//
//declscope:shared // the line on packets not sent has their size
func packetSizes(s *gotwampv1.RunSummary) (request, reply int) {
	n, spec := s.GetNegotiation(), s.GetSpec()
	mode := wireSecurity(n.GetSecurity())
	l := wire.PaddingLayout{
		SymmetricalSize: slices.Contains(n.GetExtensions(), gotwampv1.Extension_EXTENSION_SYMMETRICAL_SIZE),
		DSCPECN: slices.Contains(n.GetExtensions(), gotwampv1.Extension_EXTENSION_DSCP_ECN_MONITORING) ||
			slices.Contains(n.GetAssumed(), gotwampv1.Assumption_ASSUMPTION_DSCP_ECN_MONITORING),
	}
	request = l.SenderHeaderSize(mode)
	if spec.GetStamp() {
		request = testrun.STAMPHeaderSize(spec)
	}
	reply = l.ReplySize(mode, 0)
	if spec.GetStampAuthenticated() { // not in the negotiation, which a Light test does not have
		reply = wire.STAMPAuthBaseSize
	}
	return request, reply
}

// wireSecurity is the mode whose packets a test in security mode m has. One
// that is not set, or that only a newer gotwampd knows, counts as
// unauthenticated.
//
//declscope:shared // ping warns of long test packets by their size
func wireSecurity(m gotwampv1.SecurityMode) wire.SecurityMode {
	switch m {
	case gotwampv1.SecurityMode_SECURITY_MODE_AUTHENTICATED:
		return wire.SecurityAuthenticated
	case gotwampv1.SecurityMode_SECURITY_MODE_ENCRYPTED:
		return wire.SecurityEncrypted
	case gotwampv1.SecurityMode_SECURITY_MODE_MIXED:
		return wire.SecurityMixed
	}
	return wire.SecurityUnauthenticated
}
