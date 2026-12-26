//go:build load && linux

package load

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	// ready is what the generator writes once it can send, so that setting up
	// the sessions is not measured.
	ready = "ready"
)

// generatorSpec tells the generator process what to send.
//
//declscope:shared // the tests fill it from the flags
type generatorSpec struct {
	// Target is the Light reflector, or the TWAMP-Control server when
	// Security is set.
	Target netip.AddrPort
	// Security makes every flow a TWAMP Full session in this mode; 0 sends
	// TWAMP Light packets.
	Security wire.SecurityMode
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

// generator is the child process that sends the packets, seen from the test.
type generator struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out *json.Decoder
}

// startGenerator starts the generator in a child process and returns once its
// sockets, and for TWAMP Full its sessions, are ready.
//
//declscope:shared // measure runs it against the reflector
func startGenerator(ctx context.Context, spec generatorSpec) (*generator, error) {
	arg, err := json.Marshal(spec)
	if err != nil {
		return nil, fmt.Errorf("generator: %w", err)
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("generator: %w", err)
	}
	cmd := exec.CommandContext(ctx, exe)
	cmd.Env = append(os.Environ(), generatorEnv+"="+string(arg))
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("generator: %w", err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("generator: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("generator: %w", err)
	}
	g := &generator{cmd: cmd, in: in, out: json.NewDecoder(out)}
	var msg string
	if err := g.out.Decode(&msg); err != nil || msg != ready {
		return nil, fmt.Errorf("generator: not ready (%q): %w", msg, errors.Join(err, g.stop()))
	}
	return g, nil
}

// run makes the generator send and returns its result. The sessions stay open
// until stop, so that the reflector's sockets can still be examined.
//
//declscope:shared // measure
func (g *generator) run() (generatorResult, error) {
	var res generatorResult
	if _, err := io.WriteString(g.in, "\n"); err != nil {
		return res, fmt.Errorf("generator: %w", errors.Join(err, g.stop()))
	}
	if err := g.out.Decode(&res); err != nil {
		return res, fmt.Errorf("generator: no result: %w", errors.Join(err, g.stop()))
	}
	return res, nil
}

// stop makes the generator end its sessions and exit.
//
//declscope:shared // measure
func (g *generator) stop() error {
	_ = g.in.Close()
	if err := g.cmd.Wait(); err != nil {
		return fmt.Errorf("generator: %w", err)
	}
	return nil
}

// isGenerator reports whether this process is the generator.
//
//declscope:shared // TestMain asks before running the tests
func isGenerator() bool { return os.Getenv(generatorEnv) != "" }

// generatorMain is the generator process: it opens the flows of its
// generatorSpec, reports that it is ready, sends once it reads a line, writes
// its generatorResult to standard output, and ends the sessions when standard
// input is closed.
//
//declscope:shared // TestMain runs it in the child process
func generatorMain() int {
	if err := serveGenerator(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "generator:", err)
		return 1
	}
	return 0
}

func serveGenerator(in io.Reader, out io.Writer) error {
	var spec generatorSpec
	if err := json.Unmarshal([]byte(os.Getenv(generatorEnv)), &spec); err != nil {
		return fmt.Errorf("spec: %w", err)
	}
	flows, err := openFlows(spec)
	if err != nil {
		return err
	}
	enc, lines := json.NewEncoder(out), bufio.NewReader(in)
	if err := enc.Encode(ready); err != nil {
		return fmt.Errorf("report ready: %w", err)
	}
	if _, err := lines.ReadString('\n'); err != nil {
		return fmt.Errorf("wait for the start: %w", err)
	}
	res, err := generate(spec, flows)
	if err != nil {
		return err
	}
	if err := enc.Encode(res); err != nil {
		return fmt.Errorf("report the result: %w", err)
	}
	_, _ = io.Copy(io.Discard, lines)
	var errs []error
	for i, f := range flows {
		if f.control == nil {
			continue
		}
		if err := f.control.stop(); err != nil {
			errs = append(errs, fmt.Errorf("flow %d: %w", i, err))
		}
	}
	return errors.Join(errs...)
}

// flow is one source port: its socket, where it sends, and the replies it got.
type flow struct {
	conn       *net.UDPConn
	target     netip.AddrPort
	packets    packetCodec
	control    *controlSession // nil for TWAMP Light
	seq        uint32          // next Sender Sequence Number
	seen       []uint64        // a bit per sequence number answered
	replies    uint64
	duplicates uint64
	maxRTT     time.Duration
}

// openFlows binds a socket per flow and, for TWAMP Full, sets up and starts a
// session for it. The process exits on an error, so nothing is closed then.
func openFlows(spec generatorSpec) ([]*flow, error) {
	perFlow := uint64(float64(spec.PPS)*spec.Duration.Seconds()) / uint64(spec.Flows)
	flows := make([]*flow, spec.Flows)
	for i := range flows {
		conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			return nil, fmt.Errorf("flow %d: %w", i, err)
		}
		if err := conn.SetReadBuffer(replyBuffer); err != nil {
			return nil, fmt.Errorf("flow %d: SO_RCVBUF: %w", i, err)
		}
		f := &flow{conn: conn, target: spec.Target, seen: make([]uint64, perFlow/64+1)}
		if spec.Security != 0 {
			f.control, err = startControl(spec.Target, spec.Security, f.port(), spec.Padding)
			if err != nil {
				return nil, fmt.Errorf("flow %d: %w", i, err)
			}
			f.target = f.control.session.Reflector
			if f.packets, err = newPacketCodec(f.control.session); err != nil {
				return nil, fmt.Errorf("flow %d: %w", i, err)
			}
		}
		flows[i] = f
	}
	return flows, nil
}

func (f *flow) port() uint16 { return f.conn.LocalAddr().(*net.UDPAddr).AddrPort().Port() }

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
		seq, t1, err := f.packets.decode(buf[:n])
		if err != nil || int(seq/64) >= len(f.seen) {
			continue // not a reply to us: the accounting in report shows it
		}
		word, bit := &f.seen[seq/64], uint64(1)<<(seq%64)
		if *word&bit != 0 {
			f.duplicates++
			continue
		}
		*word |= bit
		f.replies++
		f.maxRTT = max(f.maxRTT, now.Sub(t1.Time(now)))
		answered.Add(1)
	}
}

// generate sends spec.PPS × spec.Duration packets on an absolute schedule in
// slots of 1 ms, round robin over the flows, and closes their sockets. After a stall it catches up at
// no more than twice the rate, so that its own stall does not reach the
// reflector as one large burst.
func generate(spec generatorSpec, flows []*flow) (generatorResult, error) {
	var res generatorResult
	total := uint64(float64(spec.PPS) * spec.Duration.Seconds())
	var (
		answered atomic.Uint64
		readers  sync.WaitGroup
	)
	for _, f := range flows {
		readers.Go(func() { f.receive(&answered) })
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pkt := make([]byte, flows[0].packets.headerSize()+spec.Padding)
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
			if err := f.packets.put(pkt, f.seq, ntptime.FromTime(time.Now())); err != nil {
				return res, fmt.Errorf("build a packet: %w", err)
			}
			f.seq++
			tried++
			if _, err := f.conn.WriteToUDPAddrPort(pkt, f.target); err != nil {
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
		res.Drops += socketDrops(f.port())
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
