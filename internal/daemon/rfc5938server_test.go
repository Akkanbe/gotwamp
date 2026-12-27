package daemon

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"slices"
	"sync"
	"testing"
	"time"
)

// rfc5938Server is a TWAMP server with Individual Session Control, written
// from the figures of RFC 4656 §3.1 and §3.5, RFC 5357 §4.2.1 and RFC 5938
// §3.2–§3.5, and from nothing of gotwamp's: neither its server nor its wire
// package, so that a mistake those two share would show. It is no independent
// peer, as the same people read the RFC.
//
// It answers a Start-N-Sessions or Stop-N-Sessions with one acknowledgement
// for each session, the last one first, which RFC 5938 §3.3 and §3.5 allow.
//
//declscope:shared // the test of the control groups measures against it
type rfc5938Server struct {
	ln net.Listener

	mu sync.Mutex
	//declscope:private
	sessions []*rfc5938Session
	//declscope:private
	connections int
	//declscope:private
	commands []rfc5938Command
	//declscope:private
	violations []string
}

// rfc5938Session is a session the server accepted.
type rfc5938Session struct {
	sid     [16]byte
	conn    *net.UDPConn
	started bool
	stopped bool
	seq     uint32
}

// rfc5938Command is a Start-N-Sessions (7) or Stop-N-Sessions (9) with the
// sessions it named, by their number in the order they were accepted, from 0.
//
//declscope:shared // the test compares them
type rfc5938Command struct {
	command  byte
	sessions []int
}

// rfc5938StopDelay is how long the server takes over a Stop-N-Sessions, for
// other stops to wait meanwhile.
const rfc5938StopDelay = 500 * time.Millisecond

// startRFC5938Server runs the server on a port of its own until the test
// ends.
//
//declscope:shared // the test of the control groups starts one
func startRFC5938Server(t *testing.T) *rfc5938Server {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &rfc5938Server{ln: ln}
	var running sync.WaitGroup
	running.Go(func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			running.Go(func() {
				defer conn.Close()
				s.serve(conn, &running)
			})
		}
	})
	t.Cleanup(func() {
		_ = ln.Close()
		running.Wait() // the client is gone by now: the test stops it
	})
	return s
}

// port returns the control port.
//
//declscope:shared // the test configures its sessions with it
func (s *rfc5938Server) port() uint16 { return uint16(s.ln.Addr().(*net.TCPAddr).Port) }

// seen returns the control connections so far, the sessions accepted and the
// commands about them, and fails the test for what broke the RFC.
//
//declscope:shared // the test compares them
func (s *rfc5938Server) seen(t *testing.T) (connections, sessions int, commands []rfc5938Command) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range s.violations {
		t.Error(v)
	}
	return s.connections, len(s.sessions), slices.Clone(s.commands)
}

func (s *rfc5938Server) violation(format string, args ...any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.violations = append(s.violations, fmt.Sprintf(format, args...))
}

// serve is one control connection, unauthenticated.
func (s *rfc5938Server) serve(conn net.Conn, running *sync.WaitGroup) {
	s.mu.Lock()
	s.connections++
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, sess := range s.sessions {
			_ = sess.conn.Close()
		}
	}()

	const unauthenticated, individual = 1, 1 << 4
	greeting := make([]byte, 64) // 12 Unused, Modes, 16 Challenge, 16 Salt, Count, 12 MBZ
	binary.BigEndian.PutUint32(greeting[12:], unauthenticated|individual)
	binary.BigEndian.PutUint32(greeting[48:], 1024)
	_, _ = conn.Write(greeting)
	setup := make([]byte, 164) // Mode, 80 KeyID, 64 Token, 16 Client-IV
	if _, err := io.ReadFull(conn, setup); err != nil {
		return
	}
	if mode := binary.BigEndian.Uint32(setup); mode != unauthenticated|individual {
		s.violation("Set-Up-Response with mode %d", mode)
		return
	}
	_, _ = conn.Write(make([]byte, 48)) // Server-Start: 15 MBZ, Accept 0, ...

	for {
		block := make([]byte, 16)
		if _, err := io.ReadFull(conn, block); err != nil {
			return
		}
		switch command := block[0]; command {
		case 5: // Request-TW-Session, 112 octets
			if _, err := io.ReadFull(conn, make([]byte, 112-16)); err != nil {
				return
			}
			_, _ = conn.Write(s.accept(running))
		case 7, 9:
			if !bytes.Equal(block[1:12], make([]byte, 11)) {
				s.violation("command %d with MBZ octets % x", command, block[1:12])
			}
			sids := make([]byte, 16*binary.BigEndian.Uint32(block[12:]))
			if _, err := io.ReadFull(conn, sids); err != nil {
				return
			}
			if _, err := io.ReadFull(conn, make([]byte, 16)); err != nil { // HMAC
				return
			}
			_, _ = conn.Write(s.control(command, slices.Collect(slices.Chunk(sids, 16))))
		default:
			// Start-Sessions (2) and Stop-Sessions (3) among them: RFC 5938
			// §2 and §3.1 forbid them on this connection.
			s.violation("command %d", command)
			return
		}
	}
}

// accept opens a session and returns the Accept-Session: Accept, MBZ, Port, 16
// SID, 12 MBZ, 16 HMAC.
func (s *rfc5938Server) accept(running *sync.WaitGroup) []byte {
	b := make([]byte, 48)
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		b[0] = 5 // temporary resource limitation
		return b
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sess := &rfc5938Session{conn: conn}
	copy(sess.sid[:], []byte{127, 0, 0, 1})
	binary.BigEndian.PutUint64(sess.sid[4:], ntp(time.Now()))
	binary.BigEndian.PutUint32(sess.sid[12:], uint32(len(s.sessions)))
	s.sessions = append(s.sessions, sess)
	running.Go(func() { s.reflect(sess) })
	binary.BigEndian.PutUint16(b[2:], uint16(conn.LocalAddr().(*net.UDPAddr).Port))
	copy(b[4:], sess.sid[:])
	return b
}

// control starts or stops the sessions of a command, and returns the
// acknowledgements: Command, Accept, 10 MBZ, Number of Sessions, the SIDs, 16
// HMAC.
func (s *rfc5938Server) control(command byte, sids [][]byte) []byte {
	if command == 9 {
		time.Sleep(rfc5938StopDelay)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c := rfc5938Command{command: command}
	var acks []byte
	for _, sid := range slices.Backward(sids) {
		ack := make([]byte, 16+16+16)
		ack[0] = command + 1
		binary.BigEndian.PutUint32(ack[12:], 1)
		copy(ack[16:], sid)
		i := slices.IndexFunc(s.sessions, func(sess *rfc5938Session) bool { return bytes.Equal(sess.sid[:], sid) })
		switch {
		case i < 0:
			s.violations = append(s.violations, fmt.Sprintf("command %d for the unknown SID % x", command, sid))
			ack[1] = 1 // failure
		case s.sessions[i].stopped, (command == 9) != s.sessions[i].started:
			s.violations = append(s.violations, fmt.Sprintf("command %d for session %d, %+v", command, i, s.sessions[i]))
			ack[1] = 1
		case command == 7:
			s.sessions[i].started = true
		default:
			s.sessions[i].stopped = true
		}
		c.sessions = append(c.sessions, i)
		acks = append(acks, ack...)
	}
	if len(sids) == 0 {
		s.violations = append(s.violations, fmt.Sprintf("command %d without a session", command))
	}
	s.commands = append(s.commands, c)
	return acks
}

// reflect answers the test packets of sess (RFC 5357 §4.2.1, unauthenticated),
// which must arrive between its start and its stop, until the control
// connection is gone.
func (s *rfc5938Server) reflect(sess *rfc5938Session) {
	defer sess.conn.Close()
	b := make([]byte, 2048)
	for {
		n, from, err := sess.conn.ReadFromUDPAddrPort(b)
		if err != nil {
			return
		}
		received := ntp(time.Now())
		s.mu.Lock()
		if !sess.started || sess.stopped {
			s.violations = append(s.violations, fmt.Sprintf("a test packet for session %+v", sess))
		}
		seq := sess.seq
		sess.seq++
		s.mu.Unlock()
		if n < 14 {
			s.violation("a test packet of %d octets", n)
			continue
		}
		reply := make([]byte, max(n, 41))
		binary.BigEndian.PutUint32(reply, seq)
		binary.BigEndian.PutUint64(reply[4:], ntp(time.Now()))
		const errorEstimate = 0x8001 // S, Multiplier 1
		binary.BigEndian.PutUint16(reply[12:], errorEstimate)
		binary.BigEndian.PutUint64(reply[16:], received)
		copy(reply[24:], b[:14]) // Sender Sequence Number, Timestamp and Error Estimate
		reply[40] = 255          // Sender TTL
		_, _ = sess.conn.WriteToUDPAddrPort(reply, from)
	}
}

// ntp returns t in the format of RFC 4656 §4.1.2: seconds since 1900 and a
// binary fraction.
func ntp(t time.Time) uint64 {
	const secondsTo1970 = 2208988800
	return uint64(t.Unix()+secondsTo1970)<<32 | uint64(t.Nanosecond())<<32/1e9
}
