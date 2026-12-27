//go:build interop

package twampy_test

import "github.com/Akkanbe/gotwamp/test/interop/interoptest"

// loseSome loses the requests 3 and 7 and the reply to request 11: 2 packets on
// the way to the reflector and 1 on the way back. Its caller says whether the
// tap is on the socket of the reflector.
//
//declscope:shared // the tests of every direction lose the same packets
func loseSome(reflector bool) func(interoptest.Datagram) bool {
	return func(d interoptest.Datagram) bool {
		if received := d.TTL >= 0; received == reflector {
			seq := d.SenderSeq(0)
			return seq == 3 || seq == 7
		}
		return d.SenderSeq(24) == 11
	}
}
