//go:build interop && linux

package emirica_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/control/client"
	"github.com/Akkanbe/gotwamp/internal/control/keystore"
	"github.com/Akkanbe/gotwamp/internal/control/server"
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// RFC 8186 §2 and §2.2: the server does not know the PTPv2 Timestamp mode, and
// does not offer it. So the Control-Client leaves the flag at 0, and the
// Session-Sender sends NTP timestamps although it was told to use PTPv2 ones.
func TestServerWithoutPTPv2Timestamp(t *testing.T) {
	requirePeer(t)
	stop := startServer(t, "-a", fmt.Sprint(uint32(allModes)))
	r, err := measure(t, 27, sender.FullConfig{Features: wire.ModePTPv2Timestamp})
	if err != nil {
		t.Fatalf("%v\n%s", err, stop())
	}
	if n := r.control.negotiated(t, false); n.offered != allModes || n.selected != wire.ModeUnauthenticated {
		t.Errorf("negotiated %+v", n)
	}
	if s := r.sum; s.Received != serverPackets || s.Timestamps.Sender != sender.TimestampNTP || s.Timestamps.Reflector != sender.TimestampNTP {
		t.Errorf("received %d, timestamps %+v", s.Received, s.Timestamps)
	}
	sent, _ := r.test.Capture()
	for i, d := range sent {
		if d.Data[12]&0x40 != 0 {
			t.Fatalf("packet %d: Error Estimate % x, want Z = 0", i, d.Data[12:14])
		}
	}
	checkServerRead(t, stop(), "with mode 1\n", serverPackets)
}

// The programs of the peer take the security modes as options, but have no
// cryptography (its README calls them "not yet supported"). So RFC 6038 and RFC
// 7750 with a security mode cannot be tried with it, and nothing here is
// evidence for them.
//
// The server offers the mode, takes the Set-Up-Response for one without
// encryption, and does not make sense of the encrypted request that follows:
// gotwamp gives up in the request stage, before it sends a test packet.
func TestServerSecurityModes(t *testing.T) {
	requirePeer(t)
	const extensions = reflectMode | symmetricalMode | dscpECNMode
	for _, mode := range securityModes {
		t.Run(mode.String(), func(t *testing.T) {
			stop := startServer(t, "-a", fmt.Sprint(uint32(mode|extensions)))
			r, err := measure(t, 200, sender.FullConfig{
				Modes: mode, KeyID: "gotwamp", Passphrase: []byte("secret"), Features: extensions, ControlTimeout: time.Second,
			})
			var failed *client.Error
			if !errors.As(err, &failed) || !errors.Is(err, client.ErrTimeout) || failed.Stage != client.StageRequest {
				t.Errorf("RunFull = %v, want a timeout in the request stage", err)
			}
			if r.test != nil {
				if sent, _ := r.test.Capture(); len(sent) != 0 {
					t.Errorf("%d test packets were sent", len(sent))
				}
			}
			if log := stop(); !strings.Contains(log, fmt.Sprintf("with mode %d\n", uint32(mode|extensions))) || strings.Contains(log, "SID: ") {
				t.Errorf("the server did not read mode %d, or opened a session\n%s", uint32(mode|extensions), log)
			}
		})
	}
}

// The client chooses the mode and sends neither a Key ID nor a Token, so
// gotwampd refuses it, and no session is opened.
func TestClientSecurityModes(t *testing.T) {
	requirePeer(t)
	const extensions = reflectMode | symmetricalMode | dscpECNMode
	for _, mode := range securityModes {
		t.Run(mode.String(), func(t *testing.T) {
			s, _ := startGotwampdWith(t, controlAddr, server.Config{
				Modes: mode | extensions,
				Keys:  keystore.Map{"gotwamp": []byte("secret")},
			}, 0)
			r := runClient(t, "-a", fmt.Sprint(uint32(mode|extensions)), "-m", "2")
			if r.selected != int(mode|extensions) || len(r.packets) != 0 {
				t.Errorf("the client chose mode %d and sent %d packets\n%s", r.selected, len(r.packets), r.log)
			}
			if specs, _ := s.Opened(t); len(specs) != 0 {
				t.Errorf("%d sessions were opened", len(specs))
			}
		})
	}
}

// securityModes are the modes with cryptography.
var securityModes = []wire.Modes{wire.ModeAuthenticated, wire.ModeEncrypted, wire.ModeMixed}
