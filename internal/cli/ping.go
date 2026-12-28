package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/netip"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/testrun"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// pingFlags are the flags of gotwamp ping (SPEC §10.3).
type pingFlags struct {
	light, full    bool
	profile        string
	controlPort    uint32
	receiverPort   uint32
	senderPort     uint32
	count          uint32
	interval       intervalFlag
	timeout        seconds
	padding        uint32
	paddingFill    string
	dscp           string
	compare        string // of ping only: a monitoring session has none
	ttl            uint32
	dontFragment   bool
	source         string
	iface          string
	ipv4, ipv6     bool
	zeroAddresses  bool
	startTime      string
	controlTimeout seconds
	maxPBKDF2Count uint32
	reflectorSeq   string
	dscpECN        bool
	security       string
	keyID          string
	// The TWAMP extensions of Full (RFC 5938, RFC 6038) and STAMP of Light.
	isc, symmetrical bool
	reflectOctets    uint32
	paddingToReflect uint32
	requireExtension []string
	stamp            bool
	ssid             uint32
	stampTLVs        []string
	stampReplyDSCP   string
	stampAuth        bool
	stampHMACTLV     bool
	stampZeroSSID    string
	timestampFormat  string
	thresholds       thresholdFlags
	quiet            bool
	// ownDefaults is set where the defaults are those of gotwamp (--direct),
	// not gotwampd's sender.defaults, which can ask for extensions.
	ownDefaults bool
}

// seconds is a duration flag that also takes plain seconds, as twping does:
// "0.1", "100ms" and "1s" are all accepted.
//
//declscope:shared // the interval flag takes a suffix after them
type seconds time.Duration

func (s *seconds) String() string { return time.Duration(*s).String() }

func (s *seconds) Set(v string) error {
	if f, err := strconv.ParseFloat(v, 64); err == nil {
		f *= float64(time.Second)
		if !(math.Abs(f) < math.MaxInt64) { // nor a NaN
			return fmt.Errorf("%q is out of range", v)
		}
		*s = seconds(math.Round(f)) // 1.001 is not a double: 1000999999.99…
		return nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return fmt.Errorf("%q is neither seconds nor a duration", v)
	}
	*s = seconds(d)
	return nil
}

func (*seconds) Type() string { return "duration" }

// newTestFlags returns the test parameter flags; call register to add
// them to a command.
//
//declscope:shared // session add and update take the same test flags
func newTestFlags() *pingFlags { return &pingFlags{} }

// newPingCommand returns "gotwamp ping".
//
//declscope:shared // a subcommand of the root
func newPingCommand(g *globals) *cobra.Command {
	var (
		pf     pingFlags
		direct directFlags
		dryRun bool
	)
	twping := newTwpingFlags()
	cmd := &cobra.Command{
		Use:   "ping TARGET",
		Short: "Run an ad-hoc measurement through gotwampd, or without it (--direct)",
		Long: "Run an ad-hoc TWAMP measurement through gotwampd, printing each reply as it\n" +
			"arrives and a summary at the end. Flags left unset take gotwampd's sender.defaults,\n" +
			"the mode included: TWAMP Full, unless a peer profile or sender.defaults says Light.\n\n" +
			"With --direct, gotwamp measures by itself and needs no gotwampd. Flags left unset\n" +
			"then take the built-in defaults.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			pf.ownDefaults = direct.on
			spec, err := pf.spec(cmd.Flags(), args[0])
			if err != nil {
				return err
			}
			if err := direct.check(cmd.Flags().Changed); err != nil {
				return err
			}
			if err := twping.check(g.output, pf.quiet, spec.GetCompare() != nil); err != nil {
				return err
			}
			if dryRun {
				resolve := g.resolveTest
				if direct.on {
					resolve = direct.resolveTest
				}
				return printDryRun(cmd.Context(), g, cmd.OutOrStdout(), resolve, spec)
			}
			open := g.runTest
			if direct.on {
				open = direct.runTest
			}
			w := cmd.OutOrStdout()
			return runPing(cmd.Context(), g, w, open, spec, pf.quiet, twping.printer(w, g.warn))
		},
	}
	pf.register(cmd.Flags())
	direct.register(cmd.Flags(), g.getenv)
	cmd.Flags().StringVar(&pf.compare, "compare", "",
		"compare 2-8 values of one parameter in one test: `DIMENSION=VALUES`, such as dscp=be,af41,ef or padding=0,500,1400. The values take turns and share --count and --interval; the first is the baseline")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "check the test and print its parameters with every default resolved; send nothing, not even a DNS query")
	cmd.Flags().BoolVarP(&pf.quiet, "quiet", "q", false, "print the summary only")
	twping.register(cmd.Flags())
	return cmd
}

// register adds the test parameter flags of SPEC §10.3 to f.
//
//declscope:shared // session add takes the same flags
func (pf *pingFlags) register(f *pflag.FlagSet) {
	f.BoolVar(&pf.light, "light", false, "TWAMP Light (no TWAMP-Control)")
	f.BoolVar(&pf.full, "full", false, "TWAMP Full (with TWAMP-Control), whatever sender.defaults says; without --full and --light, the mode is that of the peer profile, else of sender.defaults, else Full")
	f.StringVar(&pf.profile, "profile", "", "use the settings of peer profile NAME where no flag sets them, and refuse what that peer does not take (gotwamp profile list)")
	f.Uint32VarP(&pf.controlPort, "control-port", "p", 862, "TWAMP-Control port (Full)")
	f.Uint32VarP(&pf.receiverPort, "port", "r", 0, "reflector UDP port (Full: the Sender Port; Light: 862)")
	f.Uint32Var(&pf.receiverPort, "receiver-port", 0, "same as --port")
	f.Uint32Var(&pf.senderPort, "sender-port", 0, "sender UDP port (0 picks one from 49152-57343)")
	f.Uint32VarP(&pf.count, "count", "c", 100, "number of packets")
	pf.interval = defaultInterval()
	f.VarP(&pf.interval, "interval", "i", "interval between packets (0.1, 100ms, 1s), or 0.1e: exponentially distributed with this mean, 0.1f: fixed")
	pf.timeout = seconds(2 * time.Second)
	f.VarP(&pf.timeout, "timeout", "L", "loss timeout")
	f.Uint32VarP(&pf.padding, "padding", "s", 0, "padding octets (default 27, or 64 with --security auth or encrypted)")
	f.StringVar(&pf.paddingFill, "padding-fill", "auto", "padding content: auto, random or zero")
	f.StringVarP(&pf.dscp, "dscp", "D", "0", "DSCP value or name (ef, af41, cs5, ...)")
	f.Uint32Var(&pf.ttl, "ttl", 255, "TTL / Hop Limit")
	f.BoolVar(&pf.dontFragment, "dont-fragment", false, "send the test packets with the DF bit and never fragment them: one too large for the path is lost or not sent; with ping --compare padding=... it finds the path MTU")
	f.StringVarP(&pf.source, "source", "S", "", "source address")
	f.StringVarP(&pf.iface, "interface", "B", "", "network interface or VRF to bind the control connection and the test socket to")
	f.BoolVarP(&pf.ipv4, "ipv4", "4", false, "use IPv4")
	f.BoolVarP(&pf.ipv6, "ipv6", "6", false, "use IPv6")
	f.BoolVarP(&pf.zeroAddresses, "zero-addresses", "Z", false, "send zero addresses in Request-TW-Session (NAT, Full)")
	f.StringVar(&pf.startTime, "start-time", "zero", "Start Time field of Request-TW-Session: zero or now (Full)")
	pf.controlTimeout = seconds(15 * time.Second)
	f.Var(&pf.controlTimeout, "control-timeout", "TWAMP-Control timeout (Full)")
	f.Uint32Var(&pf.maxPBKDF2Count, "max-pbkdf2-count", 32768,
		"largest Count (PBKDF2 iterations) of a Server Greeting to accept, 1024-4194304 (RFC 5357 section 6, Full)")
	f.StringVar(&pf.reflectorSeq, "reflector-sequence", "stateful",
		"how the reflector numbers replies: stateful or copy_sender (no loss split)")
	f.BoolVar(&pf.dscpECN, "dscp-ecn", false, "read the DSCP and ECN the reflector received (RFC 7750; Full: where the server offers it)")
	f.StringVar(&pf.security, "security", "unauthenticated",
		"TWAMP-Control mode: unauthenticated, auth, encrypted or mixed (Full only; the key comes from gotwampd's sender.keys_file, or --keys-file with ping --direct)")
	f.StringVar(&pf.keyID, "key-id", "", "KeyID of the shared secret in gotwampd's sender.keys_file, or in --keys-file with ping --direct (for --security, --stamp-authenticated and --stamp-hmac-tlv)")
	f.BoolVar(&pf.isc, "isc", false, "use Individual Session Control where the server offers it (RFC 5938, Full)")
	f.BoolVar(&pf.symmetrical, "symmetrical", false, "use Symmetrical Size where the server offers it (RFC 6038, Full)")
	f.Uint32Var(&pf.reflectOctets, "reflect-octets", 0,
		"two octets, 0-65535 (0x... too), the server must echo in Accept-Session: RFC 6038 \"Octets to be reflected\" (Full)")
	f.Uint32Var(&pf.paddingToReflect, "padding-to-reflect", 0,
		"octets of padding the reflector must return unchanged: RFC 6038 \"Length of padding to reflect\" (Full; -s must be longer)")
	f.StringSliceVar(&pf.requireExtension, "require-extension", nil,
		"fail before any test packet when the server does not offer extension NAME, which the test then uses: "+
			"individual_session_control, reflect_octets, symmetrical_size, dscp_ecn_monitoring or ptpv2_timestamp (repeatable, Full)")
	f.BoolVar(&pf.stamp, "stamp", false, "send STAMP packets (RFC 8762, Light)")
	f.Uint32Var(&pf.ssid, "ssid", 0, "STAMP Session-Sender Identifier, 1-65535 (RFC 8972, with --stamp)")
	f.StringSliceVar(&pf.stampTLVs, "stamp-tlv", nil,
		"ask the STAMP reflector with TLV NAME (RFC 8972, with --stamp): "+
			"location, timestamp_information, class_of_service, direct_measurement or follow_up_telemetry (repeatable)")
	f.StringVar(&pf.stampReplyDSCP, "stamp-reply-dscp", "",
		"DSCP the replies should have, with --stamp-tlv class_of_service; without it that of the test packets")
	f.BoolVar(&pf.stampAuth, "stamp-authenticated", false,
		"use the authenticated mode of STAMP (RFC 8762, with --stamp) with the key --key-id, for which the reflector must be configured too")
	f.BoolVar(&pf.stampHMACTLV, "stamp-hmac-tlv", false,
		"protect the TLVs with an HMAC TLV of the key --key-id (RFC 8972, with --stamp); --stamp-authenticated with --stamp-tlv always does")
	f.StringVar(&pf.stampZeroSSID, "stamp-zero-ssid", "continue",
		"what to do when the reflector does not return the --ssid: continue, or stop (RFC 8972)")
	f.StringVar(&pf.timestampFormat, "timestamp-format", "ntp",
		"timestamps of the test packets: ntp, or ptpv2 (RFC 8186; Full: where the server offers it, for both directions)")
	pf.thresholds.register(f)
}

// spec builds the request. Only the flags given on the command line are
// set, so that the others, the count and the mode included, take gotwampd's
// defaults (ADR 0005). A flag of one mode is refused here when --light or
// --full gives the other. Where the mode is left open, only the resolution of
// the test knows it, and refuses such a flag (testrun.Params).
//
//declscope:shared // session add builds its test the same way
func (pf *pingFlags) spec(fs *pflag.FlagSet, target string) (*gotwampv1.TestSpec, error) {
	set := fs.Changed
	mode, err := pf.mode(set("light"))
	if err != nil {
		return nil, err
	}
	s := &gotwampv1.TestSpec{Target: target, Mode: mode, SourceAddress: pf.source}
	if set("profile") {
		s.Profile = &pf.profile
	}
	light := mode == gotwampv1.Mode_MODE_LIGHT
	if light {
		// TWAMP Light has no control connection: -p would be ignored and
		// the packets would go to 862.
		if set("control-port") {
			return nil, exitf(ExitUsage, "--control-port (-p) is the TWAMP-Control port of Full; with --light give the reflector port with -r/--port")
		}
	}
	switch {
	case pf.ipv4 && pf.ipv6:
		return nil, exitf(ExitUsage, "-4 and -6 exclude each other")
	case pf.ipv4:
		s.Ipv = gotwampv1.AddressFamily_ADDRESS_FAMILY_IPV4
	case pf.ipv6:
		s.Ipv = gotwampv1.AddressFamily_ADDRESS_FAMILY_IPV6
	}
	// Zero in these fields means "the default" on the wire to gotwampd, so
	// a zero given on the command line is refused rather than replaced.
	if set("control-port") {
		if pf.controlPort < 1 || pf.controlPort > 65535 {
			return nil, exitf(ExitUsage, "--control-port %d is not in 1-65535", pf.controlPort)
		}
		s.ControlPort = pf.controlPort
	}
	if set("port") && set("receiver-port") {
		return nil, exitf(ExitUsage, "--port (-r) and --receiver-port are the same flag: give one of them")
	}
	if set("port") || set("receiver-port") {
		s.ReceiverPort = &pf.receiverPort
	}
	if set("sender-port") {
		s.SenderPort = &pf.senderPort
	}
	if set("interface") {
		s.Interface = &pf.iface
	}
	if set("count") {
		s.Count = &pf.count
	}
	if set("interval") {
		pf.interval.apply(s)
	}
	if set("timeout") {
		s.Timeout = durationpb.New(time.Duration(pf.timeout))
	}
	if set("padding") {
		s.Padding = &pf.padding
	}
	if set("padding-fill") {
		switch pf.paddingFill {
		case "auto":
			s.PaddingFill = gotwampv1.PaddingFill_PADDING_FILL_AUTO
		case "random":
			s.PaddingFill = gotwampv1.PaddingFill_PADDING_FILL_RANDOM
		case "zero":
			s.PaddingFill = gotwampv1.PaddingFill_PADDING_FILL_ZERO
		default:
			return nil, exitf(ExitUsage, "--padding-fill %q is not auto, random or zero", pf.paddingFill)
		}
	}
	if set("dscp") {
		d, err := config.ParseDSCP(pf.dscp)
		if err != nil {
			return nil, exitf(ExitUsage, "--dscp: %w", err)
		}
		v := uint32(d)
		s.Dscp = &v
	}
	if set("compare") {
		if s.Compare, err = parseComparison(pf.compare); err != nil {
			return nil, exitf(ExitUsage, "--compare: %w", err)
		}
		switch {
		case s.Dscp != nil && s.GetCompare().GetDimension() == gotwampv1.ComparisonDimension_COMPARISON_DIMENSION_DSCP:
			return nil, exitf(ExitUsage, "--compare dscp=... gives the DSCPs; --dscp (-D) excludes it")
		case s.Padding != nil && s.GetCompare().GetDimension() == gotwampv1.ComparisonDimension_COMPARISON_DIMENSION_PADDING:
			return nil, exitf(ExitUsage, "--compare padding=... gives the padding; --padding (-s) excludes it")
		}
	}
	if set("ttl") {
		if pf.ttl < 1 || pf.ttl > 255 {
			return nil, exitf(ExitUsage, "--ttl %d is not in 1-255", pf.ttl)
		}
		s.Ttl = pf.ttl
	}
	if set("dont-fragment") {
		s.DontFragment = &pf.dontFragment
	}
	if set("dscp-ecn") {
		s.DscpEcnMonitoring = &pf.dscpECN
	}
	if set("timestamp-format") {
		if s.TimestampFormat, err = parseTimestampFormat(pf.timestampFormat); err != nil {
			return nil, exitf(ExitUsage, "--timestamp-format: %w", err)
		}
	}
	if err := pf.thresholds.apply(set, s); err != nil {
		return nil, err
	}
	if set("security") {
		if light && pf.security != "unauthenticated" && pf.security != "open" {
			return nil, exitf(ExitUsage, "--security applies to TWAMP-Control (Full); TWAMP Light is unauthenticated only (--stamp-authenticated is the authenticated mode of STAMP)")
		}
		switch pf.security {
		case "unauthenticated", "open":
			s.Security = gotwampv1.SecurityMode_SECURITY_MODE_UNAUTHENTICATED
		case "auth", "authenticated":
			s.Security = gotwampv1.SecurityMode_SECURITY_MODE_AUTHENTICATED
		case "encrypted":
			s.Security = gotwampv1.SecurityMode_SECURITY_MODE_ENCRYPTED
		case "mixed":
			s.Security = gotwampv1.SecurityMode_SECURITY_MODE_MIXED
		default:
			return nil, exitf(ExitUsage, "--security %q is not unauthenticated, auth, encrypted or mixed", pf.security)
		}
	}
	if set("key-id") {
		if pf.keyID != "" && mode == gotwampv1.Mode_MODE_FULL && s.GetSecurity() == gotwampv1.SecurityMode_SECURITY_MODE_UNAUTHENTICATED {
			return nil, exitf(ExitUsage, "--security unauthenticated excludes --key-id with --full: the test would use no key. Leave out --key-id, or give --security auth, encrypted or mixed")
		}
		// Whether a Light test uses the key is known once the test is
		// resolved: the protection of STAMP can come from sender.defaults.
		s.KeyId = pf.keyID
	}
	if set("control-timeout") {
		s.ControlTimeout = durationpb.New(time.Duration(pf.controlTimeout))
	}
	if set("max-pbkdf2-count") {
		if light {
			return nil, exitf(ExitUsage, "--max-pbkdf2-count applies to TWAMP-Control (Full), not --light")
		}
		if pf.maxPBKDF2Count == 0 {
			return nil, exitf(ExitUsage, "--max-pbkdf2-count 0 is not in 1024-4194304")
		}
		s.MaxPbkdf2Count = pf.maxPBKDF2Count
	}
	if err := pf.extensions(set, s); err != nil {
		return nil, err
	}
	var compat gotwampv1.CompatOptions
	if set("zero-addresses") {
		compat.ZeroAddresses = &pf.zeroAddresses
		s.Compat = &compat
	}
	if set("start-time") {
		switch pf.startTime {
		case "zero":
			compat.StartTime = gotwampv1.StartTime_START_TIME_ZERO
		case "now":
			compat.StartTime = gotwampv1.StartTime_START_TIME_NOW
		default:
			return nil, exitf(ExitUsage, "--start-time %q is not zero or now", pf.startTime)
		}
		s.Compat = &compat
	}
	if set("reflector-sequence") {
		switch pf.reflectorSeq {
		case "stateful":
			compat.ReflectorSequence = gotwampv1.ReflectorSequence_REFLECTOR_SEQUENCE_STATEFUL
		case "copy_sender":
			compat.ReflectorSequence = gotwampv1.ReflectorSequence_REFLECTOR_SEQUENCE_COPY_SENDER
		default:
			return nil, exitf(ExitUsage, "--reflector-sequence %q is not stateful or copy_sender", pf.reflectorSeq)
		}
		s.Compat = &compat
	}
	return s, nil
}

// mode returns the mode that --light and --full ask for, or
// MODE_UNSPECIFIED: the test then takes that of its peer profile, else that
// of the defaults. --light=false (lightGiven) says as much as --full.
func (pf *pingFlags) mode(lightGiven bool) (gotwampv1.Mode, error) {
	switch {
	case pf.light && pf.full:
		return 0, exitf(ExitUsage, "--light and --full exclude each other")
	case pf.light:
		return gotwampv1.Mode_MODE_LIGHT, nil
	case pf.full || lightGiven:
		return gotwampv1.Mode_MODE_FULL, nil
	default:
		return gotwampv1.Mode_MODE_UNSPECIFIED, nil
	}
}

// extensions sets the TWAMP extensions of Full and STAMP of Light, and
// refuses those of the other mode than the one s asks for, and with them the
// other flags that only TWAMP-Control uses.
func (pf *pingFlags) extensions(set func(string) bool, s *gotwampv1.TestSpec) error {
	for _, name := range []string{"isc", "symmetrical", "reflect-octets", "padding-to-reflect", "require-extension", "control-timeout", "zero-addresses", "start-time"} {
		if s.GetMode() == gotwampv1.Mode_MODE_LIGHT && set(name) {
			return exitf(ExitUsage, "--%s applies to TWAMP Full, not --light, which has no control connection: leave out one of them", name)
		}
	}
	for _, name := range []string{"stamp", "ssid", "stamp-tlv", "stamp-reply-dscp", "stamp-authenticated", "stamp-hmac-tlv", "stamp-zero-ssid"} {
		if s.GetMode() == gotwampv1.Mode_MODE_FULL && set(name) {
			return exitf(ExitUsage, "--%s applies to TWAMP Light, not --full", name)
		}
	}
	if pf.isc {
		s.Extensions = append(s.Extensions, gotwampv1.Extension_EXTENSION_INDIVIDUAL_SESSION_CONTROL)
	}
	if pf.symmetrical {
		s.Extensions = append(s.Extensions, gotwampv1.Extension_EXTENSION_SYMMETRICAL_SIZE)
	}
	var err error
	if s.RequireExtensions, err = parseExtensions(pf.requireExtension); err != nil {
		return exitf(ExitUsage, "--require-extension: %w", err)
	}
	if err := pf.extensionsOff(set, s); err != nil {
		return err
	}
	if set("reflect-octets") {
		if pf.reflectOctets > 65535 {
			return exitf(ExitUsage, "--reflect-octets %d is not in 0-65535", pf.reflectOctets)
		}
		s.OctetsToReflect = &pf.reflectOctets
	}
	if set("padding-to-reflect") {
		if pf.paddingToReflect > 65535 {
			return exitf(ExitUsage, "--padding-to-reflect %d is not in 0-65535", pf.paddingToReflect)
		}
		s.PaddingToReflect = &pf.paddingToReflect
	}
	if set("stamp") {
		s.Stamp = &pf.stamp
	}
	if set("ssid") {
		// It needs STAMP, which a profile or sender.defaults can turn on
		// too: the validation of the resolved test tells.
		if pf.ssid > 65535 {
			return exitf(ExitUsage, "--ssid %d is not in 0-65535", pf.ssid)
		}
		s.Ssid = &pf.ssid
	}
	if s.StampTlvs, err = parseStampTLVs(pf.stampTLVs); err != nil {
		return exitf(ExitUsage, "--stamp-tlv: %w", err)
	}
	if set("stamp-reply-dscp") {
		d, err := config.ParseDSCP(pf.stampReplyDSCP)
		if err != nil {
			return exitf(ExitUsage, "--stamp-reply-dscp: %w", err)
		}
		s.StampReplyDscp = new(uint32(d))
	}
	if set("stamp-authenticated") {
		s.StampAuthenticated = &pf.stampAuth
	}
	if set("stamp-hmac-tlv") {
		s.StampHmacTlv = &pf.stampHMACTLV
	}
	if set("stamp-zero-ssid") {
		if s.StampZeroSsid, err = parseStampZeroSSID(pf.stampZeroSSID); err != nil {
			return exitf(ExitUsage, "--stamp-zero-ssid: %w", err)
		}
	}
	return nil
}

// extensionsOff refuses --isc=false and --symmetrical=false where the test s
// could use the extension all the same.
func (pf *pingFlags) extensionsOff(set func(string) bool, s *gotwampv1.TestSpec) error {
	for _, e := range []struct {
		flag string
		on   bool
		ext  gotwampv1.Extension
	}{
		{"isc", pf.isc, gotwampv1.Extension_EXTENSION_INDIVIDUAL_SESSION_CONTROL},
		{"symmetrical", pf.symmetrical, gotwampv1.Extension_EXTENSION_SYMMETRICAL_SIZE},
	} {
		switch {
		case e.on || !set(e.flag):
		case slices.Contains(s.GetRequireExtensions(), e.ext):
			return exitf(ExitUsage, "--%s=false excludes --require-extension %s", e.flag, enumName(e.ext, "EXTENSION_"))
		case len(s.GetExtensions()) == 0 && !pf.ownDefaults:
			// An empty list in the request stands for the default.
			return exitf(ExitUsage, "--%s=false: a request to gotwampd cannot ask for no extension, and a TWAMP Full test then uses those of sender.defaults. Leave out the flag (a TWAMP Light test has no extension), or change sender.defaults", e.flag)
		}
	}
	return nil
}

// fragmentWarning warns of test packets too large for one packet on a
// 1500-octet path (SPEC §9.2): the resolved padding is known only now. Of
// the replies it looks at those that DSCP and ECN Monitoring makes longer
// than a large test packet; the others that are longer are at most the bare
// Session-Reflector header, of 112 octets.
//
//declscope:shared // a dry run warns as the run would
func fragmentWarning(s *gotwampv1.RunStarted) string {
	limit := 1472 // IPv4: 1500 - 20 - 8
	if a, err := netip.ParseAddr(s.GetRemote().GetAddress()); err == nil && a.Is6() && !a.Is4In6() {
		limit = 1452 // IPv6: 1500 - 40 - 8
	}
	header, exact := senderHeaderSize(s.GetSpec())
	size := header + int(s.GetSpec().GetPadding())
	sent := size
	if spec := s.GetSpec(); exact && header == wire.SenderHeaderSize && spec.GetDscpEcnMonitoring() && spec.GetMode() != gotwampv1.Mode_MODE_LIGHT {
		size = max(size, wire.ReflectorDSCPECNHeaderSize+int(spec.GetPaddingToReflect()))
	}
	upTo := ""
	if !exact {
		upTo = "up to "
	}
	switch {
	case s.GetSpec().GetDontFragment() && sent > limit:
		return fmt.Sprintf("test packets of %s%d octets exceed %d, the largest UDP payload on a 1500-octet path; with dont_fragment they are lost there, or not sent", upTo, sent, limit)
	case size > limit:
		return fmt.Sprintf("test packets of %s%d octets exceed %d, the largest UDP payload unfragmented on a 1500-octet path", upTo, size, limit)
	}
	return ""
}

// senderHeaderSize returns the octets of a test packet of spec before its
// padding (SPEC Appendix B). It is not exact but the most possible with
// Symmetrical Size, which is used only where the server offers it.
func senderHeaderSize(spec *gotwampv1.TestSpec) (size int, exact bool) {
	if spec.GetStamp() {
		return testrun.STAMPHeaderSize(spec), true
	}
	l := wire.PaddingLayout{
		SymmetricalSize: slices.Contains(spec.GetExtensions(), gotwampv1.Extension_EXTENSION_SYMMETRICAL_SIZE),
		DSCPECN:         spec.GetDscpEcnMonitoring(),
	}
	return l.SenderHeaderSize(wireSecurity(spec.GetSecurity())), !l.SymmetricalSize
}

// runPing carries out one run and prints its events in the chosen output
// format; twping, if not nil, prints them instead.
func runPing(ctx context.Context, g *globals, w io.Writer, open openRun, spec *gotwampv1.TestSpec, quiet bool, twping func(*gotwampv1.TestEvent) error) error {
	src, err := open(ctx, spec)
	if err != nil {
		return err
	}
	defer src.close()
	for _, msg := range src.warnings() {
		g.warn(msg)
	}

	// The first interrupt stops the run, which then delivers the aborted
	// summary; a second one gives up on it (Main cancels ctx).
	var stopped atomic.Bool
	g.onInterrupt(func() {
		stopped.Store(true)
		src.stop()
	})
	defer g.onInterrupt(nil)

	out := newPingPrinter(w, g.output, quiet, spec, twping)
	warned := map[string]bool{"": true} // the rows of a comparison have the same
	for {
		ev, err := src.recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			_, overdue := errors.AsType[overdueError](err)
			if !overdue && (ctx.Err() != nil || stopped.Load()) {
				// Interrupted before the run could deliver the summary: show
				// what arrived.
				return errors.Join(out.interrupted(), exitf(ExitInterrupted, ""))
			}
			return err
		}
		if s := ev.GetStarted(); s != nil {
			for _, msg := range []string{fragmentWarning(s), skippedWarning(s.GetNegotiation())} {
				if !warned[msg] {
					warned[msg] = true
					g.warn(msg)
				}
			}
		}
		if d := ev.GetDropped(); d != nil && g.output == "table" && !quiet && twping == nil {
			warnDropped(g.warn, d) // JSON has the event, and twping's formats warn themselves
		}
		if err := out.event(ev); err != nil {
			return err
		}
	}
	if err := out.finish(); err != nil {
		return err
	}
	if stopped.Load() {
		return exitf(ExitInterrupted, "")
	}
	return out.exitStatus(spec)
}
