package reflector_test

import (
	"bytes"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/reflector"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// repliesTooLarge checks what a reflector does with replies that the kernel
// refuses for their size. send delivers a test packet and returns the replies;
// next is the Reflector Sequence Number of the one after three refused ones.
//
//declscope:shared // the Light and Full tests call it
func repliesTooLarge(t *testing.T, dontFragment bool, next uint32, c *fakeConn, logs *bytes.Buffer, counters func() reflector.Counters, send func(seq uint32) []txPacket) {
	t.Helper()
	if c.opts.DontFragment != dontFragment {
		t.Errorf("socket opened with DontFragment %v", c.opts.DontFragment)
	}
	refuse := func(seq uint32) {
		c.writeErrs = []error{syscall.EMSGSIZE}
		if out := send(seq); len(out) != 0 {
			t.Errorf("packet %d: %d replies", seq, len(out))
		}
	}
	for seq := range uint32(3) {
		refuse(seq)
	}
	// The next one that fits is answered.
	out := send(3)
	if len(out) != 1 {
		t.Fatalf("%d replies after the refused ones", len(out))
	}
	var p wire.ReflectorPacket
	if err := p.Decode(out[0].b); err != nil || p.Seq != next {
		t.Errorf("Reflector Sequence Number %d, %v; want %d", p.Seq, err, next)
	}
	n := counters()
	const warning = "larger than the MTU"
	if !dontFragment {
		if n.Dropped[reflector.DropSendFailed] != 3 || n.Dropped[reflector.DropReplyTooLarge] != 0 || strings.Contains(logs.String(), warning) {
			t.Errorf("without the option: %+v\n%s", n, logs)
		}
		// The first is logged at once, the others are not.
		if text := logs.String(); strings.Count(text, "reply not sent") != 1 || !strings.Contains(text, "message too long") {
			t.Errorf("log of a failed send:\n%s", text)
		}
		return
	}
	if n.Dropped[reflector.DropSendFailed] != 0 || n.Dropped[reflector.DropReplyTooLarge] != 3 || n.Reflected != 1 || n.Received != 4 {
		t.Errorf("counters %+v", n)
	}
	if text := logs.String(); strings.Count(text, warning) != 1 || !strings.Contains(text, "udp_payload=1473 mtu=1500 suppressed=0") {
		t.Errorf("log of the first minute:\n%s", text)
	}
	time.Sleep(time.Minute)
	refuse(4)
	if text := logs.String(); strings.Count(text, warning) != 2 || !strings.Contains(text, "suppressed=2") {
		t.Errorf("log after a minute:\n%s", text)
	}
}
