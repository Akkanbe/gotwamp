package cli

import (
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
)

func TestRunDeadline(t *testing.T) {
	s := &gotwampv1.TestSpec{
		Count: proto.Uint32(40), Interval: durationpb.New(time.Second), Timeout: durationpb.New(2 * time.Second),
		Compat: &gotwampv1.CompatOptions{EndDelay: durationpb.New(time.Second)},
	}
	if got := runDeadline(s, 30*time.Second); got != 73*time.Second {
		t.Errorf("runDeadline = %v, want 73s", got)
	}
	// A Light test does not wait for end_delay, which only Stop-Sessions
	// follows.
	light := proto.CloneOf(s)
	light.Mode = gotwampv1.Mode_MODE_LIGHT
	if got := runDeadline(light, 30*time.Second); got != 72*time.Second {
		t.Errorf("runDeadline in Light = %v, want 72s", got)
	}
	// The rows of a comparison end with the whole, but on a random schedule
	// the few packets of a row can take longer than all together.
	compared := proto.CloneOf(s)
	compared.Compare = &gotwampv1.TestComparison{Values: []uint32{1, 2, 3, 4, 5, 6, 7, 8}}
	if got := runDeadline(compared, 30*time.Second); got != 73*time.Second {
		t.Errorf("runDeadline of a comparison = %v, want 73s", got)
	}
	s.IntervalDistribution, compared.IntervalDistribution = gotwampv1.IntervalDistribution_INTERVAL_DISTRIBUTION_EXPONENTIAL, gotwampv1.IntervalDistribution_INTERVAL_DISTRIBUTION_EXPONENTIAL
	if one, all := runDeadline(s, 0), runDeadline(compared, 0); all <= one {
		t.Errorf("runDeadline of a random comparison = %v, not more than the %v of one test", all, one)
	}
}

type comparisonStarts struct {
	gotwampv1.SenderService_RunTestClient
	row uint32
}

func (s *comparisonStarts) Recv() (*gotwampv1.TestEvent, error) {
	// Five packets, one every ten seconds, divided into rows of 2, 2, 1.
	row := s.row
	s.row++
	count := uint32(2)
	if row == 2 {
		count = 1
	}
	spec := &gotwampv1.TestSpec{Count: &count, Interval: durationpb.New(30 * time.Second), Timeout: durationpb.New(time.Second)}
	return &gotwampv1.TestEvent{Row: &row, Event: &gotwampv1.TestEvent_Started{Started: &gotwampv1.RunStarted{Spec: spec}}}, nil
}

func TestComparisonDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &daemonRun{g: &globals{timeout: time.Second}, stream: &comparisonStarts{}}
		r.deadline = time.AfterFunc(time.Hour, func() { r.expired.Store(true) })
		defer r.deadline.Stop()
		for range 3 {
			if _, err := r.recv(); err != nil {
				t.Fatal(err)
			}
		}
		time.Sleep(40 * time.Second)
		if r.expired.Load() {
			t.Error("the shortest row ended the RPC before the last packet")
		}
		time.Sleep(30 * time.Second)
		if !r.expired.Load() {
			t.Error("no deadline after all rows should have ended")
		}
	})
}

// TestPingControlTimeout: a server that does not answer is one of the control
// timeout, given or that of sender.defaults, and not a slow gotwampd, however
// short --rpc-timeout is next to it.
func TestPingControlTimeout(t *testing.T) {
	t.Parallel()
	p := startPeer(t, func(c *config.Config) { c.Sender.Defaults.ControlTimeout = 1300 * time.Millisecond })
	port := silentServer(t)
	for _, flags := range [][]string{{"--control-timeout", "1300ms"}, nil} {
		t.Run(fmt.Sprint(flags), func(t *testing.T) {
			t.Parallel()
			args := append([]string{"--socket", p.socket, "--rpc-timeout", "400ms", "ping", "-p", port}, flags...)
			o := gotwamp(t.Context(), nil, nil, append(args, "127.0.0.1")...)
			if o.code != ExitProtocol || !strings.Contains(o.stdout, "[control_timeout]") {
				t.Errorf("exit %d, want %d: %s%s", o.code, ExitProtocol, o.stdout, o.stderr)
			}
		})
	}
}

// TestPingHungDaemon: a gotwampd whose socket is there and that does not answer
// is told as by any other command, not as a canceled test.
func TestPingHungDaemon(t *testing.T) {
	t.Parallel()
	socket := filepath.Join(t.TempDir(), "s")
	l, err := new(net.ListenConfig).Listen(t.Context(), "unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	o := gotwamp(t.Context(), nil, nil, "--socket", socket, "--rpc-timeout", "100ms", "ping", "--light", "127.0.0.1")
	if want := "gotwampd did not answer within --rpc-timeout 100ms"; o.code != ExitFailure || !strings.Contains(o.stderr, want) {
		t.Errorf("exit %d, %q, want %d, %q", o.code, o.stderr, ExitFailure, want)
	}
}
