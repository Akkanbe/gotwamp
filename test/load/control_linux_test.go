//go:build load && linux

package load

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"time"

	"github.com/Akkanbe/gotwamp/internal/control/client"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// The shared secret of the authenticated and encrypted modes. It protects
// nothing: both ends run in this test.
//
//declscope:shared // TestLoadFull gives it to the server
const (
	controlKeyID      = "load"
	controlPassphrase = "load test"
)

// controlTimeout bounds every step of the control protocol.
const controlTimeout = 10 * time.Second

// controlSession is a TWAMP Full session of the generator, on a control
// connection of its own.
//
//declscope:shared // a flow of the generator holds one
type controlSession struct {
	session *client.Session
	//declscope:private // stop uses it
	client *client.Client
}

// startControl negotiates mode with the TWAMP-Control server and starts a
// session for the packets sent from senderPort with padding octets of padding.
//
//declscope:shared // openFlows sets up every flow with it
func startControl(server netip.AddrPort, mode wire.SecurityMode, senderPort uint16, padding int) (*controlSession, error) {
	ctx, cancel := context.WithTimeout(context.Background(), controlTimeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", server.String())
	if err != nil {
		return nil, fmt.Errorf("control: %w", err)
	}
	c, err := client.Handshake(ctx, conn, client.Config{
		Modes: mode.Mode(), KeyID: controlKeyID, Passphrase: []byte(controlPassphrase),
	})
	if err != nil {
		return nil, fmt.Errorf("control: %w", err)
	}
	// The Receiver Port asked for is the Sender Port, which this host has in
	// use: the server offers another one.
	s, err := c.Request(ctx, client.Request{SenderPort: senderPort, PaddingLength: uint32(padding)}) //nolint:gosec // G115: a flag of the test; the server refuses what is too long
	if err != nil {
		return nil, fmt.Errorf("control: %w", err)
	}
	if err := c.Start(ctx); err != nil {
		return nil, fmt.Errorf("control: %w", err)
	}
	return &controlSession{session: s, client: c}, nil
}

// stop sends Stop-Sessions and closes the control connection. It fails when
// the connection was lost during the run.
//
//declscope:shared // the generator ends its flows with it
func (s *controlSession) stop() error {
	ctx, cancel := context.WithTimeout(context.Background(), controlTimeout)
	defer cancel()
	if err := s.client.Err(); err != nil {
		return fmt.Errorf("control: %w", err)
	}
	if err := s.client.Stop(ctx, wire.AcceptOK); err != nil {
		return fmt.Errorf("control: %w", err)
	}
	if err := s.client.Close(); err != nil {
		return fmt.Errorf("control: %w", err)
	}
	return nil
}
