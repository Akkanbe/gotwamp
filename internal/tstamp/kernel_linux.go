//go:build linux

package tstamp

import (
	"errors"
	"fmt"
	"sync"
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
// the card's, then transmit timestamps; where SO_TIMESTAMPING is refused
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
	reset func(fd uintptr)
	// flags are those of SO_TIMESTAMPING on the socket.
	flags int

	// readMu admits one reader at a time and covers its callbacks. mu guards
	// what follows it and is never held during a callback: a callback may
	// take a lock that a sender holds while its send renumbers.
	readMu sync.Mutex
	mu     sync.Mutex
	oob    []byte
	msg    unix.Msghdr
	// base is the identifier of the packet that the kernel numbers 0: the
	// kernel counts from 0 again after renumber.
	base uint32
	// queued are the timestamps taken off the socket that no reader has
	// had yet, with the identifiers of their packets. spare is the buffer
	// of the reader's last batch.
	queued, spare []txStamp
	err           error
}

//declscope:shared // Listen creates one for a Conn with transmit timestamps
func newTxQueue(rc syscall.RawConn, hw bool) *txQueue {
	q := &txQueue{rc: rc, oob: make([]byte, errQueueOOBSize), flags: rxTimestamping | txTimestamping}
	if hw {
		q.flags |= rxHardware | txHardware
	}
	q.drain = q.drainFD
	q.reset = q.resetFD
	return q
}

// txStamp is a transmit timestamp with the identifier of its packet.
type txStamp struct {
	id uint32
	at time.Time
}

// renumber makes the kernel number the next packet it accepts 0, and takes
// that packet for next. After a send that the kernel refused, its counter may
// or may not have advanced: before Linux 6.8 it numbers a packet before it
// compares the size with the MTU, since then after. Setting OPT_ID anew
// starts the counter at 0 on every kernel. The timestamps in the queue belong
// to packets from before; they are kept for the next read. One that comes
// after this, for a packet sent before, would be taken for a later packet:
// that needs a timestamp later than a whole send that was refused in between.
//
//declscope:shared // the write of a Conn calls it after a send refused for its size
func (q *txQueue) renumber(next uint32) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.err = nil
	cerr := q.rc.Control(q.reset)
	if cerr == nil {
		cerr = q.err
	}
	if cerr != nil {
		return fmt.Errorf("tstamp: renumber transmit timestamps: %w", cerr)
	}
	q.base = next
	return nil
}

func (q *txQueue) resetFD(fd uintptr) {
	q.drainFD(fd)
	if q.err != nil {
		return
	}
	s := int(fd)
	if q.err = setsockoptInt(s, unix.SOL_SOCKET, unix.SO_TIMESTAMPING, q.flags&^unix.SOF_TIMESTAMPING_OPT_ID); q.err != nil {
		return
	}
	q.err = setsockoptInt(s, unix.SOL_SOCKET, unix.SO_TIMESTAMPING, q.flags)
}

// read drains the error queue without waiting and hands fn the timestamps,
// those that renumber found included. fn runs without the lock of the queue.
//
//declscope:shared // ReadTxTimestamps delegates to it
func (q *txQueue) read(fn func(id uint32, at time.Time)) (int, error) {
	q.readMu.Lock()
	defer q.readMu.Unlock()
	q.mu.Lock()
	q.err = nil
	err := q.rc.Control(q.drain)
	if err == nil {
		err = q.err
	}
	batch := q.queued
	q.queued, q.spare = q.spare[:0], batch
	q.mu.Unlock()
	for _, s := range batch {
		fn(s.id, s.at)
	}
	if err != nil {
		return len(batch), fmt.Errorf("tstamp: read error queue: %w", err)
	}
	return len(batch), nil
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
			q.queued = append(q.queued, txStamp{q.base + id, at})
		}
	}
}
