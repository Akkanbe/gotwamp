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

// notSentNote tells in a few words how many packets the sending host refused
// for their size (SPEC §6.1.2); it is empty when there were none.
//
//declscope:shared // the one-line summaries and the rows of a comparison have it
func notSentNote(s *gotwampv1.RunSummary) string {
	n := s.GetNotSentTooLarge()
	switch {
	case n == 0:
		return ""
	case s.GetNotSentMtu() == 0:
		return fmt.Sprintf("%d not sent, above the MTU", n)
	}
	return fmt.Sprintf("%d not sent, above the MTU of %d", n, s.GetNotSentMtu())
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
