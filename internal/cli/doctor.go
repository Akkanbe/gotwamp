package cli

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/spf13/cobra"
	"google.golang.org/protobuf/proto"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
)

// doctorFlags are the flags of doctor.
type doctorFlags struct {
	file                   string
	controlPort, lightPort uint32
	ipv4, ipv6             bool
}

// newDoctorCommand returns "gotwamp doctor".
//
//declscope:shared // a subcommand of the root
func newDoctorCommand(g *globals) *cobra.Command {
	var df doctorFlags
	cmd := &cobra.Command{
		Use:   "doctor [TARGET]",
		Short: "Check what a measurement needs on this host and, with a target, how far one comes",
		Long: "Check the clock, the timestamps, the ports, the buffers and the network of this host, and\n" +
			"whether a gotwampd answers here. The checks send nothing to other hosts.\n\n" +
			fmt.Sprintf("With TARGET it also measures from this process, once with TWAMP Full and once with TWAMP\n"+
				"Light, %d packets each and unauthenticated, and tells how far each came. No reply does not\n"+
				"tell where the packets were lost: the suggestions are things to look at, not findings.", probePackets),
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			target := ""
			if len(args) > 0 {
				target = args[0]
			}
			if err := df.check(target, cmd.Flags().Changed); err != nil {
				return err
			}
			h := thisHost()
			if err := df.readBuffer(h); err != nil {
				return err
			}
			socket, ok, err := g.localAPI()
			if err != nil {
				return err
			}
			if ok {
				h.socket, h.status = socket, g.localStatus
			}
			return runDoctor(cmd.Context(), g, cmd.OutOrStdout(), h, plainDirect().runTest, df.probes(target))
		},
	}
	f := cmd.Flags()
	f.StringVarP(&df.file, "file", "f", "", "configuration file of gotwampd to take the receive buffers from")
	f.Uint32VarP(&df.controlPort, "control-port", "p", 862, "with TARGET: TWAMP-Control port (Full)")
	f.Uint32Var(&df.lightPort, "light-port", 862, "with TARGET: reflector UDP port (Light)")
	f.BoolVarP(&df.ipv4, "ipv4", "4", false, "with TARGET: use IPv4")
	f.BoolVarP(&df.ipv6, "ipv6", "6", false, "with TARGET: use IPv6")
	cmd.MarkFlagsMutuallyExclusive("ipv4", "ipv6")
	return cmd
}

// check refuses the flags that have no meaning or no valid value.
func (df *doctorFlags) check(target string, changed func(string) bool) error {
	for _, name := range []string{"control-port", "light-port", "ipv4", "ipv6"} {
		if target == "" && changed(name) {
			return exitf(ExitUsage, "--%s applies to the probe of a TARGET only", name)
		}
	}
	for _, p := range []struct {
		name string
		port uint32
	}{{"control-port", df.controlPort}, {"light-port", df.lightPort}} {
		if p.port < 1 || p.port > 65535 {
			return exitf(ExitUsage, "--%s %d is not 1-65535", p.name, p.port)
		}
	}
	return nil
}

// readBuffer makes h check for the larger receive buffer of the configuration
// file, when one is named.
func (df *doctorFlags) readBuffer(h *localHost) error {
	if df.file == "" {
		return nil
	}
	c, err := config.Load(df.file)
	if err != nil {
		return exitf(ExitUsage, "--file: %w", err)
	}
	size, key := c.Sender.ReadBuffer, "sender.read_buffer"
	// 0 is the default.
	if octets(c.Reflector.ReadBuffer) > octets(size) {
		size, key = c.Reflector.ReadBuffer, "reflector.read_buffer"
	}
	h.readBuffer = octets(size)
	if size != 0 {
		h.readBufferKey = key
	}
	return nil
}

func octets(size config.Size) int {
	if size == 0 {
		return tstamp.DefaultReadBuffer
	}
	return int(size)
}

// doctorInterval is the time between the packets of a probe: other hosts are
// on the way.
const doctorInterval = 100 * time.Millisecond

// probes returns the measurements against target; none without one.
func (df *doctorFlags) probes(target string) []*gotwampv1.TestSpec {
	if target == "" {
		return nil
	}
	full := probeSpec(gotwampv1.Mode_MODE_FULL, target, doctorInterval)
	full.ControlPort = df.controlPort
	light := probeSpec(gotwampv1.Mode_MODE_LIGHT, target, doctorInterval)
	light.ReceiverPort = proto.Uint32(df.lightPort)
	specs := []*gotwampv1.TestSpec{full, light}
	for _, s := range specs {
		switch {
		case df.ipv4:
			s.Ipv = gotwampv1.AddressFamily_ADDRESS_FAMILY_IPV4
		case df.ipv6:
			s.Ipv = gotwampv1.AddressFamily_ADDRESS_FAMILY_IPV6
		}
	}
	return specs
}

// localStatus asks gotwampd for its status over the local socket.
func (g *globals) localStatus(ctx context.Context) (*gotwampv1.GetStatusResponse, error) {
	conn, err := g.conn()
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	return gotwampv1.NewDaemonServiceClient(conn).GetStatus(ctx, &gotwampv1.GetStatusRequest{})
}

// doctorReport is the JSON output of doctor.
type doctorReport struct {
	// OK tells that the exit status is 0.
	OK     bool    `json:"ok"`
	Checks []check `json:"checks"`
	// Target is what was probed; without one it is empty and there are no
	// probes.
	Target string   `json:"target"`
	Probes []*probe `json:"probes"`
}

// runDoctor checks h, then measures each of specs with open. The table shows
// each part when it is done, since a probe may take a while.
func runDoctor(ctx context.Context, g *globals, w io.Writer, h *localHost, open openRun, specs []*gotwampv1.TestSpec) error {
	table := g.output == "table"
	rep := doctorReport{Checks: h.checks(ctx), Probes: []*probe{}}
	if ctx.Err() != nil {
		return exitf(ExitInterrupted, "")
	}
	if table {
		if err := printChecks(w, rep.Checks); err != nil {
			return err
		}
	}
	for _, spec := range specs {
		rep.Target = spec.GetTarget()
		p := runProbe(ctx, open, spec)
		if ctx.Err() != nil {
			return exitf(ExitInterrupted, "")
		}
		p.suggestions = suggest(p, rep.Probes)
		rep.Probes = append(rep.Probes, p)
		if table {
			if err := printProbe(w, p); err != nil {
				return err
			}
		}
		if p.exitCode() == ExitUsage {
			break // the target does not resolve: the other mode cannot either
		}
	}
	code := rep.exitCode()
	rep.OK = code == ExitOK
	if !table {
		if err := printReport(g, w, rep); err != nil {
			return err
		}
	}
	if !rep.OK {
		return exitf(code, "") // the report says it
	}
	return nil
}

// exitCode returns the exit status of doctor (SPEC §10.7): one mode that
// measures is enough, since many reflectors have only one.
func (r *doctorReport) exitCode() int {
	code := ExitOK
	for i, p := range r.Probes {
		c := p.exitCode()
		if c == ExitOK {
			code = ExitOK
			break
		}
		if i == 0 {
			code = c // of Full, which tells more than the silence of Light
		}
	}
	if code == ExitOK && anyFailed(r.Checks) {
		return ExitFailure
	}
	return code
}

// printProbe writes how far a probe came.
func printProbe(w io.Writer, p *probe) error {
	line := func(name, format string, args ...any) error {
		_, err := fmt.Fprintf(w, "  %-15s %s\n", name, printable(fmt.Sprintf(format, args...)))
		return err
	}
	if _, err := fmt.Fprintf(w, "\nprobe of %s, TWAMP %s:\n", printable(p.spec.GetTarget()), p.modeName()); err != nil {
		return err
	}
	if err := line("last stage", "%s", p.lastStage()); err != nil {
		return err
	}
	if p.local() != nil {
		if err := line("test ports", "%d to %s", p.local().GetPort(), endpoint(p.remote())); err != nil {
			return err
		}
	}
	if s := p.summary; s != nil {
		if err := line("packets", "%d sent, %d received, %d lost", s.GetSent(), s.GetReceived(), s.GetLost()); err != nil {
			return err
		}
		if d := discardList(s.GetRepliesDiscarded()); d != "" {
			if err := line("discarded", "%s", d); err != nil {
				return err
			}
		}
		if s.GetReceived() > 0 {
			if err := line("rtt median", "%s ms", msN(s.GetRtt().GetMedian())); err != nil {
				return err
			}
		}
	}
	if f := p.failure(); f != "" {
		if err := line("ended by", "%s", f); err != nil {
			return err
		}
	}
	for _, s := range p.suggestions {
		if err := line("suggestion", "%s", s); err != nil {
			return err
		}
	}
	return nil
}
