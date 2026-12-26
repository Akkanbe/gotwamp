//go:build load && linux

package load

import (
	"fmt"

	"github.com/Akkanbe/gotwamp/internal/control/client"
	"github.com/Akkanbe/gotwamp/internal/twamp/ntptime"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// packetCodec builds the test packets of a flow and reads the replies. The
// zero value is for unauthenticated packets, whose format TWAMP Light and Full
// share.
//
//declscope:shared // a flow of the generator holds one
type packetCodec struct {
	// A TestCrypto serves one goroutine, and a flow sends and receives in two.
	//
	//declscope:private
	seal, open *wire.TestCrypto
}

// newPacketCodec returns the codec of an accepted session, with the keys the
// Control-Client derived for it.
//
//declscope:shared // openFlows
func newPacketCodec(s *client.Session) (packetCodec, error) {
	var c packetCodec
	if s.Security == wire.SecurityUnauthenticated {
		return c, nil
	}
	for _, p := range []**wire.TestCrypto{&c.seal, &c.open} {
		crypto, err := wire.NewTestCrypto(s.Security, s.TestKeys)
		if err != nil {
			return c, fmt.Errorf("test packets: %w", err)
		}
		*p = crypto
	}
	return c, nil
}

// headerSize is the length of a test packet without padding.
//
//declscope:shared // generate sizes its packet buffer with it
func (c packetCodec) headerSize() int {
	if c.seal != nil {
		return c.seal.Mode().SenderHeaderSize()
	}
	return wire.SenderHeaderSize
}

// put writes the header of the test packet seq into b, sealed as the mode
// requires. The padding after it stays as it is.
//
//declscope:shared // generate
func (c packetCodec) put(b []byte, seq uint32, t1 ntptime.Timestamp) error {
	if c.seal == nil {
		return (&wire.SenderPacket{Seq: seq, Timestamp: t1}).PutHeader(b)
	}
	if err := (&wire.AuthSenderPacket{Seq: seq, Timestamp: t1}).PutHeader(b); err != nil {
		return err
	}
	return c.seal.SealSender(b)
}

// decode returns the Sender Sequence Number and Sender Timestamp of the reply
// in b, which it decrypts in place. A reply whose HMAC is wrong is an error.
//
//declscope:shared // flow.receive
func (c packetCodec) decode(b []byte) (seq uint32, t1 ntptime.Timestamp, err error) {
	if c.open == nil {
		var p wire.ReflectorPacket
		err = p.Decode(b)
		return p.SenderSeq, p.SenderTimestamp, err
	}
	if err := c.open.OpenReflector(b); err != nil {
		return 0, 0, err
	}
	var p wire.AuthReflectorPacket
	err = p.Decode(b)
	return p.SenderSeq, p.SenderTimestamp, err
}
