package testrun

import (
	"errors"
	"fmt"
	"net/netip"
	"time"

	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/control/keystore"
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
)

// Plan is a test with every default resolved: what the runner needs to
// carry out one run. It is comparable with reflect.DeepEqual, so that the
// scheduler can tell a changed session from an unchanged one.
//
//declscope:shared // built here, carried out by the runner (run.go)
type Plan struct {
	// host, ipv and source select the target as configured; addr, when
	// valid, is the target already resolved (ad-hoc tests).
	host   string
	ipv    string
	source netip.Addr
	addr   netip.Addr
	// Full selects TWAMP Full; false is Light.
	Full bool
	// Test describes the test packets; its Target is set at each run.
	Test sender.Config
	// fc is the control side of a Full run; its Server is set at each run.
	fc sender.FullConfig
	// ControlPort is the TWAMP-Control port of a Full run.
	ControlPort uint16
	// session and group name a monitoring session that shares its control
	// connection, and its control group (Share); empty otherwise.
	session, group string
	// control is the connection that carries a Full run together with the
	// other rows of its comparison; nil otherwise.
	control *sender.Control
	// receiverPort is the reflector port of a Light run.
	receiverPort uint16
	// senderPort fixes the Sender Port of a Light run; zero picks one from
	// senderPorts.
	senderPort  uint16
	senderPorts config.PortRange
}

// NewPlan resolves a validated test definition against the settings of the
// sending process and its keys. A Full test's security mode takes its key
// from keys; TWAMP Light is unauthenticated only and ignores the mode. The
// key of a STAMP test comes from keys too.
func NewPlan(target, ipv, source string, p config.TestParams, d config.Daemon, keys keystore.Store) (Plan, error) {
	var secret testSecret
	var stampSecret []byte
	var err error
	if p.Mode == "full" {
		secret, err = testSecurity(p, keys)
	} else {
		stampSecret, err = stampKey(p, keys)
	}
	if err != nil {
		return Plan{}, err
	}
	senderPorts, err := config.ParsePortRange(p.SenderPortRange)
	if err != nil {
		return Plan{}, err
	}
	var src netip.Addr
	if source != "" {
		if src, err = netip.ParseAddr(source); err != nil {
			return Plan{}, fmt.Errorf("source %q is not an IP address", source)
		}
		src = src.Unmap()
	}
	fill := sender.PaddingAuto
	switch p.PaddingFill {
	case "random":
		fill = sender.PaddingRandom
	case "zero":
		fill = sender.PaddingZero
	}
	if p.Count < 0 || p.ReceiverPort < 0 || p.ReceiverPort > 65535 || p.SenderPort < 0 || p.SenderPort > 65535 ||
		p.ControlPort < 0 || p.ControlPort > 65535 {
		return Plan{}, errors.New("count or port out of range")
	}
	plan := Plan{
		host:   target,
		ipv:    ipv,
		source: src,
		Full:   p.Mode == "full",
		Test: sender.Config{
			Count:              uint32(p.Count), //nolint:gosec // G115: validated to 1-1,000,000
			Interval:           p.Interval,
			Poisson:            p.IntervalDistribution == "exponential",
			Timeout:            p.Timeout,
			Interface:          p.Interface,
			Padding:            p.Padding,
			PaddingFill:        fill,
			DSCP:               int(p.DSCP),
			TTL:                p.TTL,
			DontFragment:       p.DontFragment,
			Timestamping:       TimestampingMode(d.Timestamping),
			UserspaceError:     d.Clock.UserspaceError,
			KernelError:        d.Clock.KernelError,
			HardwareError:      d.Clock.HardwareError,
			StatelessReflector: p.ReflectorSequence == "copy_sender",
			DSCPECNMonitoring:  p.DSCPECNMonitoring,
			STAMP:              p.STAMP,
			SSID:               uint16(min(max(p.SSID, 0), 65535)), //nolint:gosec // G115: clamped
			STAMPTLVs:          stampRequest(&p),
			STAMPAuthenticated: p.STAMPAuthenticated,
			STAMPKey:           stampSecret,
			StopOnZeroSSID:     p.STAMPZeroSSID == "stop",
			PTPv2Timestamps:    p.TimestampFormat == "ptpv2",
			DropZeroMultiplier: !p.TolerateZeroMultiplier,
			MaxSamples:         d.Limits.MaxSamplesPerRun,
			LockOSThread:       d.Realtime.LockOSThread,
			TxTimestampWait:    txTimestampWait(p.TxTimestampWait),
		},
		fc: sender.FullConfig{
			ControlTimeout:      p.ControlTimeout,
			MaxPBKDF2Count:      u32(p.MaxPBKDF2Count),
			ControlDSCP:         int(p.ControlDSCP),
			SenderPort:          uint16(p.SenderPort), //nolint:gosec // G115: checked above
			SenderPorts:         sender.PortRange{Low: senderPorts.First, High: senderPorts.Last},
			ReceiverPort:        uint16(p.ReceiverPort), //nolint:gosec // G115: checked above
			ZeroAddresses:       p.ZeroAddresses,
			StartTimeNow:        p.StartTime == "now",
			RejectAlternatePort: !p.AcceptAlternatePort,
			EndDelay:            p.EndDelay,
			Modes:               secret.modes,
			KeyID:               secret.keyID,
			Passphrase:          secret.passphrase,
			Features:            FeatureModes(p.Extensions, p.OctetsToReflect != 0 || p.PaddingToReflect != 0),
			Required:            FeatureModes(p.RequireExtensions, false),
			OctetsToReflect:     uint16(min(max(p.OctetsToReflect, 0), 65535)),  //nolint:gosec // G115: clamped
			PaddingToReflect:    uint16(min(max(p.PaddingToReflect, 0), 65535)), //nolint:gosec // G115: clamped
		},
		ControlPort:  uint16(p.ControlPort),  //nolint:gosec // G115: checked above
		receiverPort: uint16(p.ReceiverPort), //nolint:gosec // G115: checked above
		senderPort:   uint16(p.SenderPort),   //nolint:gosec // G115: checked above
		senderPorts:  senderPorts,
	}
	if plan.receiverPort == 0 {
		plan.receiverPort = config.LightPort
	}
	return plan, nil
}

// Share makes the runs of p use the control connection of group (SPEC
// §5.6.1), for the monitoring session named session. An empty group leaves
// each run a connection of its own, as ad hoc tests have it.
func (p *Plan) Share(session, group string) {
	if group != "" {
		p.session, p.group = session, group
	}
}

// txTimestampWait converts tx_timestamp_wait, whose 0 means "do not wait",
// to the sender's convention, where 0 means the default and negative does
// not wait.
func txTimestampWait(d time.Duration) time.Duration {
	if d == 0 {
		return -1
	}
	return d
}

// TimestampingMode parses daemon.timestamping.
func TimestampingMode(s string) tstamp.Mode {
	switch s {
	case "hardware":
		return tstamp.ModeHardware
	case "kernel":
		return tstamp.ModeKernel
	case "userspace":
		return tstamp.ModeUserspace
	default:
		return tstamp.ModeAuto
	}
}
