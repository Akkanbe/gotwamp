//declscope:namespace client // reuse the addresses of the scripted control peer

package client_test

import (
	"bytes"
	"net"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/control/client"
	"github.com/Akkanbe/gotwamp/internal/twamp/ntptime"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// saidConn is a control connection whose server says said, whatever the
// client writes, and then hangs up.
type saidConn struct {
	said *bytes.Reader
}

func (c saidConn) Read(b []byte) (int, error)     { return c.said.Read(b) }
func (saidConn) Write(b []byte) (int, error)      { return len(b), nil }
func (saidConn) Close() error                     { return nil }
func (saidConn) LocalAddr() net.Addr              { return net.TCPAddrFromAddrPort(clientAddr) }
func (saidConn) RemoteAddr() net.Addr             { return net.TCPAddrFromAddrPort(serverAddr) }
func (saidConn) SetDeadline(time.Time) error      { return nil }
func (saidConn) SetReadDeadline(time.Time) error  { return nil }
func (saidConn) SetWriteDeadline(time.Time) error { return nil }

// FuzzClient lets a server say anything to a client that goes through a
// whole control connection: the client must not panic nor hang, and what it
// took for a session must have a port to send to.
func FuzzClient(f *testing.F) {
	var whole []byte
	for _, m := range []interface{ Append([]byte) []byte }{
		&wire.ServerGreeting{Modes: wire.ModeUnauthenticated | wire.ModeIndividualSessionControl, Count: 2048},
		&wire.ServerStart{StartTime: ntptime.New(100, 0)},
		&wire.AcceptSession{Port: 20000},
		&wire.AcceptSession{Port: 20001},
		&wire.StartAck{},
	} {
		whole = m.Append(whole)
		f.Add(bytes.Clone(whole), true)
		f.Add(bytes.Clone(whole), false)
	}
	f.Add((&wire.ServerGreeting{}).Append(nil), false) // a server that refuses
	f.Fuzz(func(t *testing.T, said []byte, individual bool) {
		cfg := client.Config{Timeout: time.Second, MaxCount: 1024, Modes: wire.ModeUnauthenticated, Rand: bytes.NewReader(make([]byte, 1024))}
		if individual {
			cfg.Features = wire.ModeIndividualSessionControl
		}
		c, err := client.Handshake(t.Context(), saidConn{bytes.NewReader(said)}, cfg)
		if err != nil {
			return
		}
		defer c.Close()
		var sessions []*client.Session
		for port := uint16(30000); port < 30002; port++ {
			s, err := c.Request(t.Context(), client.Request{SenderPort: port, Timeout: time.Second})
			if err != nil {
				break
			}
			if s.Reflector.Port() == 0 {
				t.Fatalf("a session without a port to send to: %+v", s)
			}
			sessions = append(sessions, s)
		}
		if len(sessions) == 0 {
			return
		}
		if c.Features().Has(wire.ModeIndividualSessionControl) {
			started, _ := c.StartN(t.Context(), sessions)
			_, _ = c.StopN(t.Context(), started)
			return
		}
		if c.Start(t.Context()) == nil {
			_ = c.Stop(t.Context(), wire.AcceptOK)
		}
	})
}
