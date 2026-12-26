package testrun

import (
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/sender"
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
	if p.Test != want || p.Full || p.receiverPort != 862 || p.senderPort != 50000 || p.senderPorts != (config.PortRange{First: 49152, Last: 57343}) {
		t.Errorf("plan = %+v\nwant test %+v", p, want)
	}

	// tx_timestamp_wait 0 does not wait, which the sender spells negative.
	c.Sender.Defaults.TxTimestampWait = 0
	if p, err := NewPlan("x", "", "", c.Sender.Defaults, c.Daemon, nil); err != nil || p.Test.TxTimestampWait >= 0 {
		t.Errorf("tx_timestamp_wait 0: %v, %v", p.Test.TxTimestampWait, err)
	}

	// Explicit zeros in a request override non-zero defaults.
	params := c.Sender.Defaults
	if err := Overlay(&params, &gotwampv1.TestSpec{Padding: proto.Uint32(0), Dscp: proto.Uint32(0), SenderPort: proto.Uint32(0), Mode: gotwampv1.Mode_MODE_FULL}); err != nil {
		t.Fatal(err)
	}
	if params.Padding != 0 || params.DSCP != 0 || params.SenderPort != 0 || params.Mode != "full" {
		t.Errorf("overlay = %+v", params)
	}
}
