package testrun

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/control/keystore"
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

func TestPlanDefaults(t *testing.T) {
	c := config.Default()
	c.Sender.Defaults.Mode = "light"
	c.Sender.Defaults.Padding = 100
	c.Sender.Defaults.DSCP = 34
	c.Sender.Defaults.PaddingFill = "random"
	c.Sender.Defaults.SenderPort = 50000
	c.Sender.Defaults.TolerateZeroMultiplier = false
	c.Daemon.Clock.UserspaceError = 70 * time.Microsecond
	c.Daemon.Clock.KernelError = 3 * time.Microsecond
	c.Sender.Defaults.ReflectorSequence = "copy_sender"
	c.Sender.Defaults.DSCPECNMonitoring = true

	p, err := NewPlan("reflector.example", "", "", c.Sender.Defaults, c.Daemon, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := sender.Config{
		Count:              100,
		Interval:           100 * time.Millisecond,
		Timeout:            2 * time.Second,
		Padding:            100,
		PaddingFill:        sender.PaddingRandom,
		DSCP:               34,
		TTL:                255,
		UserspaceError:     70 * time.Microsecond,
		KernelError:        3 * time.Microsecond,
		HardwareError:      time.Microsecond,
		StatelessReflector: true,
		DSCPECNMonitoring:  true,
		DropZeroMultiplier: true,
		MaxSamples:         100_000,
		TxTimestampWait:    time.Millisecond,
	}
	if !reflect.DeepEqual(p.Test, want) || p.Full || p.receiverPort != 862 || p.senderPort != 50000 || p.senderPorts != (config.PortRange{First: 49152, Last: 57343}) {
		t.Errorf("plan = %+v\nwant test %+v", p, want)
	}

	// STAMP has the same default port, and takes any other (RFC 8762 §4.1).
	for port, want := range map[int]uint16{0: 862, 1024: 1024, 65535: 65535} {
		stamp := c.Sender.Defaults
		stamp.STAMP, stamp.DSCPECNMonitoring, stamp.ReceiverPort = true, false, port
		if p, err := NewPlan("x", "", "", stamp, c.Daemon, nil); err != nil || !p.Test.STAMP || p.receiverPort != want {
			t.Errorf("STAMP to port %d: %+v, %v; want %d", port, p, err, want)
		}
	}

	c.Sender.Defaults.IntervalDistribution = "exponential"
	if p, err := NewPlan("x", "", "", c.Sender.Defaults, c.Daemon, nil); err != nil || !p.Test.Poisson || p.Test.Interval != 100*time.Millisecond {
		t.Errorf("interval_distribution exponential: %+v, %v", p.Test, err)
	}

	// tx_timestamp_wait 0 does not wait, which the sender spells negative.
	c.Sender.Defaults.TxTimestampWait = 0
	if p, err := NewPlan("x", "", "", c.Sender.Defaults, c.Daemon, nil); err != nil || p.Test.TxTimestampWait >= 0 {
		t.Errorf("tx_timestamp_wait 0: %v, %v", p.Test.TxTimestampWait, err)
	}

	// Explicit zeros in a request override non-zero defaults.
	params := c.Sender.Defaults
	if err := overlay(&params, &gotwampv1.TestSpec{Padding: proto.Uint32(0), Dscp: proto.Uint32(0), SenderPort: proto.Uint32(0), Mode: gotwampv1.Mode_MODE_FULL}); err != nil {
		t.Fatal(err)
	}
	if params.Padding != 0 || params.DSCP != 0 || params.SenderPort != 0 || params.Mode != "full" {
		t.Errorf("overlay = %+v", params)
	}
}

// TestPlanErrors: NewPlan refuses what it cannot convert, also from callers
// that did not validate the parameters.
func TestPlanErrors(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		change       func(*config.TestParams)
		want         string
	}{
		{"source", "192.0.2.300", func(*config.TestParams) {}, `source "192.0.2.300" is not an IP address`},
		{"sender port range", "", func(p *config.TestParams) { p.SenderPortRange = "9-1" }, "9-1"},
		{"count", "", func(p *config.TestParams) { p.Count = -1 }, "out of range"},
		{"sender port", "", func(p *config.TestParams) { p.SenderPort = 65536 }, "out of range"},
		{"receiver port", "", func(p *config.TestParams) { p.ReceiverPort = 65536 }, "out of range"},
		{"control port", "", func(p *config.TestParams) { p.ControlPort = -1 }, "out of range"},
		{"no keys", "", func(p *config.TestParams) { p.Mode, p.Security = "full", "encrypted" }, "sender.keys_file"},
	} {
		c := config.Default()
		tc.change(&c.Sender.Defaults)
		if _, err := NewPlan("x", "", tc.source, c.Sender.Defaults, c.Daemon, nil); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want an error with %q", tc.name, err, tc.want)
		}
	}
}

// TestPlanFull: the control side of a Full test takes its settings and its
// secret, and Light ignores a security mode it inherits.
func TestPlanFull(t *testing.T) {
	c := config.Default()
	p := &c.Sender.Defaults
	p.Mode, p.Security, p.KeyID, p.PaddingFill, p.StartTime = "full", "encrypted", "alice", "zero", "now"
	p.AcceptAlternatePort, p.SenderPort, p.ReceiverPort, p.ControlPort, p.MaxPBKDF2Count = false, 50001, 20001, 8620, 65536
	c.Daemon.Timestamping = "kernel"
	keys := keystore.Map{"alice": []byte("secret")}
	plan, err := NewPlan("x", "", "::ffff:192.0.2.1", *p, c.Daemon, keys)
	if err != nil {
		t.Fatal(err)
	}
	fc := plan.fc
	if !plan.Full || plan.ControlPort != 8620 || fc.Modes != wire.ModeEncrypted || fc.KeyID != "alice" || string(fc.Passphrase) != "secret" ||
		!fc.StartTimeNow || !fc.RejectAlternatePort || fc.SenderPort != 50001 || fc.ReceiverPort != 20001 || fc.MaxPBKDF2Count != 65536 {
		t.Errorf("plan = %+v", plan)
	}
	if plan.Test.PaddingFill != sender.PaddingZero || plan.Test.Timestamping != tstamp.ModeKernel || plan.source.String() != "192.0.2.1" {
		t.Errorf("padding fill %v, timestamping %v, source %v", plan.Test.PaddingFill, plan.Test.Timestamping, plan.source)
	}
	p.Mode = "light"
	if plan, err = NewPlan("x", "", "", *p, c.Daemon, nil); err != nil || plan.fc.Modes != 0 || plan.fc.KeyID != "" {
		t.Errorf("Light with an inherited security mode: %v, modes %v", err, plan.fc.Modes)
	}
}

// TestTimestampingMode: every value of daemon.timestamping, and the way back
// into the API of the modes a socket can be in.
func TestTimestampingMode(t *testing.T) {
	for s, want := range map[string]struct {
		mode  tstamp.Mode
		proto gotwampv1.TimestampingMode
	}{
		"auto":      {tstamp.ModeAuto, gotwampv1.TimestampingMode_TIMESTAMPING_MODE_UNSPECIFIED},
		"hardware":  {tstamp.ModeHardware, gotwampv1.TimestampingMode_TIMESTAMPING_MODE_HARDWARE},
		"kernel":    {tstamp.ModeKernel, gotwampv1.TimestampingMode_TIMESTAMPING_MODE_KERNEL},
		"userspace": {tstamp.ModeUserspace, gotwampv1.TimestampingMode_TIMESTAMPING_MODE_USERSPACE},
	} {
		if m := TimestampingMode(s); m != want.mode || TimestampingProto(m) != want.proto {
			t.Errorf("%s: mode %v and %v, want %v and %v", s, m, TimestampingProto(m), want.mode, want.proto)
		}
	}
}
