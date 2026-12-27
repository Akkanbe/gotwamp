//go:build linux

package tstamp

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// setsockoptInt is unix.SetsockoptInt. Tests replace it to simulate kernels
// that refuse an option.
var setsockoptInt = unix.SetsockoptInt

const (
	// rxTimestamping asks for software receive timestamps, reported in
	// ts[0] of SCM_TIMESTAMPING (SPEC §8.1).
	rxTimestamping = unix.SOF_TIMESTAMPING_RX_SOFTWARE | unix.SOF_TIMESTAMPING_SOFTWARE
	// txTimestamping adds software transmit timestamps on the error queue,
	// identified by a per-socket packet counter and without the packet
	// itself (SPEC §8.2).
	txTimestamping = unix.SOF_TIMESTAMPING_TX_SOFTWARE | unix.SOF_TIMESTAMPING_OPT_ID | unix.SOF_TIMESTAMPING_OPT_TSONLY
	// errQueueOOBSize holds SCM_TIMESTAMPING and IP(V6)_RECVERR with its
	// offender address.
	errQueueOOBSize = 256
)

// enableKernelTimestamping switches the socket to kernel software receive
// timestamps, adding the card's (hw) and transmit timestamps (tx) when asked.
// It tries the richest set of flags first and drops what the kernel refuses:
// transmit timestamps, then the card's instead; where SO_TIMESTAMPING is refused
// altogether, SO_TIMESTAMPNS still gives receive timestamps. It reports what
// is on, and fails only when the kernel gives no receive timestamps at all.
//
//declscope:shared // called by Listen when the requested mode allows kernel timestamps
func enableKernelTimestamping(rc syscall.RawConn, hw, tx bool) (txOn, hwOn bool, err error) {
	type attempt struct{ hw, tx bool }
	var attempts []attempt
	for _, a := range []attempt{{true, true}, {true, false}, {false, true}} {
		if (!a.hw || hw) && (!a.tx || tx) {
			attempts = append(attempts, a)
		}
	}
	var serr error
	cerr := rc.Control(func(fd uintptr) {
		s := int(fd)
		for _, a := range attempts {
			flags := rxTimestamping
			if a.hw {
				flags |= rxHardware
			}
			if a.tx {
				flags |= txTimestamping
				if a.hw {
					flags |= txHardware
				}
			}
			if setsockoptInt(s, unix.SOL_SOCKET, unix.SO_TIMESTAMPING, flags) == nil {
				txOn, hwOn = a.tx, a.hw
				return
			}
		}
		e1 := setsockoptInt(s, unix.SOL_SOCKET, unix.SO_TIMESTAMPING, rxTimestamping)
		if e1 == nil {
			return
		}
		e2 := setsockoptInt(s, unix.SOL_SOCKET, unix.SO_TIMESTAMPNS, 1)
		if e2 == nil {
			return
		}
		serr = errors.Join(fmt.Errorf("SO_TIMESTAMPING: %w", e1), fmt.Errorf("SO_TIMESTAMPNS: %w", e2))
	})
	if cerr != nil {
		return false, false, cerr
	}
	return txOn, hwOn, serr
}

// txQueue reads transmit timestamps from the error queue. Its buffers and
// the callback handed to RawConn.Control are made once, so that reading
// does not allocate.
//
//declscope:shared // a Conn with transmit timestamps holds one
type txQueue struct {
	rc    syscall.RawConn
	drain func(fd uintptr)
	// stopped is set when the numbers of the packets are lost.
	stopped atomic.Bool

	mu    sync.Mutex // admits one reader at a time and covers its callbacks
	oob   []byte
	msg   unix.Msghdr
	batch []txStamp // the timestamps of one read
	err   error
}

// txStamp is a transmit timestamp with the identifier of its packet.
type txStamp struct {
	id uint32
	at time.Time
}

//declscope:shared // Listen creates one for a Conn with transmit timestamps
func newTxQueue(rc syscall.RawConn) *txQueue {
	q := &txQueue{rc: rc, oob: make([]byte, errQueueOOBSize)}
	q.drain = q.drainFD
	return q
}

// stop ends the transmit timestamps of the socket: a packet that the kernel
// may have numbered or not has left the numbers of the later ones unknown, and
// a timestamp of another packet is worse than none.
//
//declscope:shared // the transmitter calls it after such a packet
func (q *txQueue) stop() { q.stopped.Store(true) }

// read drains the error queue without waiting and hands fn the timestamps. fn
// runs outside RawConn.Control, which would keep Close waiting for it, and may
// take a lock that a sender holds: sending never waits for a reader.
//
//declscope:shared // ReadTxTimestamps delegates to it
func (q *txQueue) read(fn func(id uint32, at time.Time)) (int, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.batch, q.err = q.batch[:0], nil
	err := q.rc.Control(q.drain)
	if err == nil {
		err = q.err
	}
	if q.stopped.Load() {
		q.batch = q.batch[:0]
	}
	for _, s := range q.batch {
		fn(s.id, s.at)
	}
	if err != nil {
		return len(q.batch), fmt.Errorf("tstamp: read error queue: %w", err)
	}
	return len(q.batch), nil
}

func (q *txQueue) drainFD(fd uintptr) {
	for {
		q.msg = unix.Msghdr{Control: &q.oob[0]}
		q.msg.SetControllen(len(q.oob))
		_, _, errno := unix.Syscall(unix.SYS_RECVMSG, fd,
			uintptr(unsafe.Pointer(&q.msg)), //nolint:gosec // G103: recvmsg(2) takes the msghdr by pointer
			unix.MSG_ERRQUEUE|unix.MSG_DONTWAIT)
		switch errno {
		case 0:
		case unix.EINTR:
			continue
		case unix.EAGAIN:
			return
		default:
			q.err = errno
			return
		}
		if q.msg.Flags&unix.MSG_CTRUNC != 0 {
			continue
		}
		if id, at, ok := parseTxTimestamp(q.oob[:q.msg.Controllen]); ok {
			q.batch = append(q.batch, txStamp{id, at})
		}
	}
}
