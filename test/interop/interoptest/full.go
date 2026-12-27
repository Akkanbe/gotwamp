//go:build interop

package interoptest

import (
	"bytes"
	"context"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/control/server"
	"github.com/Akkanbe/gotwamp/internal/reflector"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
)

// FullServer is gotwampd's TWAMP-Control server with the Full reflector on
// tapped sockets, and what the tests want to know about its sessions.
type FullServer struct {
	*server.Server
	Full *reflector.Full

	mu    sync.Mutex
	log   bytes.Buffer
	specs []server.SessionSpec
	taps  []*Tap
}

// StartFull runs the server on ln until the test ends. lose, when set, picks
// the packets that are lost before or after the reflector.
func StartFull(t *testing.T, ln net.Listener, cfg server.Config, fullCfg reflector.FullConfig, lose func(Datagram) bool) *FullServer {
	t.Helper()
	s := &FullServer{}
	var err error
	s.Full, err = reflector.NewFull(fullCfg, reflector.Deps{
		Listen: func(network string, local netip.AddrPort, opts tstamp.Options) (tstamp.Conn, error) {
			conn, err := ListenTap(network, local, opts)
			if err != nil {
				return nil, err
			}
			conn.LoseSent, conn.LoseReceived = lose, lose
			s.mu.Lock()
			s.taps = append(s.taps, conn)
			s.mu.Unlock()
			return conn, nil
		},
	})
	if err == nil {
		s.Server, err = server.New(cfg, s, slog.New(slog.NewTextHandler(s, nil)))
	}
	if err != nil {
		_ = ln.Close()
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx, ln) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})
	return s
}

// Write takes the log of the server.
func (s *FullServer) Write(b []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.log.Write(b)
}

// Open implements server.SessionHandler.
func (s *FullServer) Open(spec server.SessionSpec) (server.Session, error) {
	sess, err := s.Full.Open(spec)
	if err == nil {
		s.mu.Lock()
		s.specs = append(s.specs, spec)
		s.mu.Unlock()
	}
	return sess, err
}

// Opened returns the sessions opened so far, each with the tap of its socket.
func (s *FullServer) Opened(t *testing.T) ([]server.SessionSpec, []*Tap) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.specs) != len(s.taps) {
		t.Fatalf("%d sessions on %d sockets", len(s.specs), len(s.taps))
	}
	return slices.Clone(s.specs), slices.Clone(s.taps)
}

// AwaitLog waits until the log of the server has text.
func (s *FullServer) AwaitLog(t *testing.T, text string) {
	t.Helper()
	logged := func() string {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.log.String()
	}
	for deadline := time.Now().Add(5 * time.Second); !strings.Contains(logged(), text); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the server did not log %q:\n%s", text, logged())
		}
	}
}
