//go:build load && linux

package load

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Akkanbe/gotwamp/internal/twamp/ntptime"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

const (
	// generatorEnv marks the child process and carries its generatorSpec.
	generatorEnv = "GOTWAMP_LOAD_GENERATOR"
	// slot is the pacing step: each slot sends its share of the packets.
	slot = time.Millisecond
	// replyBuffer is the SO_RCVBUF of each flow, large so that the
	// generator is not the one losing replies.
	replyBuffer = 8 << 20
	// drain is how long the generator waits for the last replies.
	drain = 2 * time.Second
)

// generatorSpec tells the generator process what to send.
//
//declscope:shared // TestLoadLight fills it from the flags
type generatorSpec struct {
	Target   netip.AddrPort
	PPS      int
	Duration time.Duration
	Flows    int
	Padding  int
}

// generatorResult is what the generator process reports.
//
//declscope:shared // report compares it with the reflector's counters
type generatorResult struct {
	Sent       uint64 // packets the kernel accepted
	SendErrors uint64
	Replies    uint64 // distinct packets answered
	Duplicates uint64
	Drops      uint64 // replies lost in the generator's own receive buffers
	Elapsed    time.Duration
	MaxLate    time.Duration // the furthest a packet was behind schedule
	MaxRTT     time.Duration
	CPU        time.Duration // user + system of the generator process
}

// startGenerator runs the generator in a child process and waits for it.
//
//declscope:shared // TestLoadLight runs it against the reflector
func startGenerator(ctx context.Context, spec generatorSpec) (generatorResult, error) {
	var res generatorResult
	in, err := json.Marshal(spec)
	if err != nil {
		return res, fmt.Errorf("generator: %w", err)
	}
	exe, err := os.Executable()
	if err != nil {
		return res, fmt.Errorf("generator: %w", err)
	}
	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, exe)
	cmd.Env = append(os.Environ(), generatorEnv+"="+string(in))
	cmd.Stdout, cmd.Stderr = &out, os.Stderr
	if err := cmd.Run(); err != nil {
		return res, fmt.Errorf("generator: %w", err)
	}
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		return res, fmt.Errorf("generator: result %q: %w", out.String(), err)
	}
	return res, nil
}

// isGenerator reports whether this process is the generator.
//
//declscope:shared // TestMain asks before running the tests
func isGenerator() bool { return os.Getenv(generatorEnv) != "" }

// generatorMain is the generator process: it reads its generatorSpec, sends,
// and writes its generatorResult to standard output.
//
//declscope:shared // TestMain runs it in the child process
func generatorMain() int {
	var spec generatorSpec
	err := json.Unmarshal([]byte(os.Getenv(generatorEnv)), &spec)
	if err == nil {
		var res generatorResult
		if res, err = generate(spec); err == nil {
			err = json.NewEncoder(os.Stdout).Encode(res)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "generator:", err)
		return 1
	}
	return 0
}

// flow is one source port: its socket and the replies it got.
type flow struct {
	conn       *net.UDPConn
	seq        uint32   // next Sender Sequence Number
	seen       []uint64 // a bit per sequence number answered
	replies    uint64
	duplicates uint64
	maxRTT     time.Duration
}

// receive counts the replies until the socket is closed; answered counts the
// distinct ones of every flow.
func (f *flow) receive(answered *atomic.Uint64) {
	buf := make([]byte, 65536)
	for {
		n, _, err := f.conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			return
		}
		now := time.Now()
		var p wire.ReflectorPacket
		if p.Decode(buf[:n]) != nil || int(p.SenderSeq/64) >= len(f.seen) {
			continue // not a reply to us: the accounting in report shows it
		}
		word, bit := &f.seen[p.SenderSeq/64], uint64(1)<<(p.SenderSeq%64)
		if *word&bit != 0 {
			f.duplicates++
			continue
		}
		*word |= bit
		f.replies++
		f.maxRTT = max(f.maxRTT, now.Sub(p.SenderTimestamp.Time(now)))
		answered.Add(1)
	}
}

// generate sends spec.PPS × spec.Duration packets on an absolute schedule in
// slots of 1 ms, round robin over the flows. After a stall it catches up at
// no more than twice the rate, so that its own stall does not reach the
// reflector as one large burst.
func generate(spec generatorSpec) (generatorResult, error) {
	var res generatorResult
	total := uint64(float64(spec.PPS) * spec.Duration.Seconds())
	flows := make([]*flow, spec.Flows)
	var (
		answered atomic.Uint64
		readers  sync.WaitGroup
	)
	for i := range flows {
		conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			return res, fmt.Errorf("flow %d: %w", i, err)
		}
		defer conn.Close()
		if err := conn.SetReadBuffer(replyBuffer); err != nil {
			return res, fmt.Errorf("flow %d: SO_RCVBUF: %w", i, err)
		}
		flows[i] = &flow{conn: conn, seen: make([]uint64, total/uint64(spec.Flows)/64+1)}
		readers.Go(func() { flows[i].receive(&answered) })
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pkt := (&wire.SenderPacket{Padding: make([]byte, spec.Padding)}).Append(nil)
	share := float64(spec.PPS) * slot.Seconds()
	burst := uint64(2*share) + 1
	start := time.Now()
	next := start
	for tried := uint64(0); tried < total; {
		now := time.Now()
		planned := start.Add(time.Duration(float64(tried)/share) * slot)
		res.MaxLate = max(res.MaxLate, now.Sub(planned))
		due := min(total, uint64(share*float64(now.Sub(start)/slot+1)))
		for range min(due-min(due, tried), burst) {
			f := flows[tried%uint64(len(flows))]
			hdr := wire.SenderPacket{Seq: f.seq, Timestamp: ntptime.FromTime(time.Now())}
			if err := hdr.PutHeader(pkt); err != nil {
				return res, fmt.Errorf("build a packet: %w", err)
			}
			f.seq++
			tried++
			if _, err := f.conn.WriteToUDPAddrPort(pkt, spec.Target); err != nil {
				res.SendErrors++
				continue
			}
			res.Sent++
		}
		if next = next.Add(slot); time.Now().After(next) {
			// Behind: the catch-up runs one burst per slot from here.
			next = time.Now().Add(slot)
		}
		time.Sleep(time.Until(next))
	}
	res.Elapsed = time.Since(start)

	for end := time.Now().Add(drain); answered.Load() < res.Sent && time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
	}
	// The drop counters go away with the sockets: read them first.
	for _, f := range flows {
		res.Drops += socketDrops(f.conn.LocalAddr().(*net.UDPAddr).AddrPort().Port())
		_ = f.conn.Close()
	}
	readers.Wait()
	for _, f := range flows {
		res.Replies += f.replies
		res.Duplicates += f.duplicates
		res.MaxRTT = max(res.MaxRTT, f.maxRTT)
	}
	res.CPU = selfCPU()
	return res, nil
}
