package cli

import (
	"fmt"
	"net/netip"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// dontFragmentText is what the line on the parameters of a test ends with when
// its packets are not fragmented, and empty otherwise.
//
//declscope:shared // the first line of ping and of a comparison, and session show
func dontFragmentText(spec *gotwampv1.TestSpec) string {
	if spec.GetDontFragment() {
		return ", dont_fragment"
	}
	return ""
}

// sendErrorNote tells how many packets the sending host could not send, for
// another reason than their size; it is empty when there were none.
//
//declscope:shared // the summary block has it on its first line
func sendErrorNote(s *gotwampv1.RunSummary) string {
	if n := s.GetSendErrors(); n > 0 {
		return fmt.Sprintf("%d could not be sent", n)
	}
	return ""
}

// nothingSent reports whether packets were due and none could be sent.
//
//declscope:shared // the summary block has other words then
func nothingSent(s *gotwampv1.RunSummary) bool {
	return s.GetSent() == 0 && s.GetSendErrors() > 0
}

// notSentNote tells in a few words how many packets the sending host could not
// send, and how many it refused for their size (SPEC §6.1.2); it is empty when
// there were none.
//
//declscope:shared // the one-line summaries and the rows of a comparison have it
func notSentNote(s *gotwampv1.RunSummary) string {
	note := sendErrorNote(s)
	n := s.GetNotSentTooLarge()
	if n == 0 {
		return note
	}
	if note != "" {
		note += "; "
	}
	note += fmt.Sprintf("%d not sent, above the MTU", n)
	if mtu := s.GetNotSentMtu(); mtu > 0 {
		note += fmt.Sprintf(" of %d", mtu)
	}
	return note
}

// notSentText renders the line of a summary on these packets, with the sizes to
// compare and the largest padding that fits.
//
//declscope:shared // the summary block holds it
func notSentText(s *gotwampv1.RunSummary) string {
	n := s.GetNotSentTooLarge()
	if n == 0 {
		return ""
	}
	ip := 20 + 8 // IPv4 and UDP
	if a, err := netip.ParseAddr(s.GetRemote().GetAddress()); err == nil && a.Is6() && !a.Is4In6() {
		ip = 40 + 8
	}
	header, _ := packetSizes(s)
	size := ip + header + int(s.GetSpec().GetPadding())
	mtu := int(s.GetNotSentMtu())
	if mtu == 0 {
		return fmt.Sprintf("not sent %d of them: IP packets of %d octets exceed the MTU of the sending host's interface\n", n, size)
	}
	text := fmt.Sprintf("not sent %d of them: IP packets of %d octets exceed the MTU of the sending host's interface, %d", n, size, mtu)
	if fits := mtu - ip - header; fits >= 0 {
		text += fmt.Sprintf("; padding fits up to %d", fits)
	}
	return text + "\n"
}
