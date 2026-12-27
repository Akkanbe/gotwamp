package testrun

import (
	"net/netip"
	"runtime"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// Capabilities reports what the calling program supports as the sender of
// tests, on this host (SPEC §9.5). It takes the entries from the tables that
// the tests themselves use. gotwampd adds what it has beyond that: its
// reflector, stores and exporters.
//
// To learn whether a timestamp source works it opens a UDP socket on
// loopback. It sends nothing.
func Capabilities(version, commit string) *gotwampv1.Capabilities {
	full, light := gotwampv1.Mode_MODE_FULL, gotwampv1.Mode_MODE_LIGHT
	c := &gotwampv1.Capabilities{
		Version: version, Commit: commit, GoVersion: runtime.Version(), Platform: runtime.GOOS + "/" + runtime.GOARCH,
		ApiVersion: string(gotwampv1.File_gotwamp_v1_daemon_proto.Package()),
		Roles: []*gotwampv1.RoleCapability{
			{Role: gotwampv1.TwampRole_TWAMP_ROLE_CONTROL_CLIENT, Modes: []gotwampv1.Mode{full}, Enabled: true},
			{Role: gotwampv1.TwampRole_TWAMP_ROLE_SESSION_SENDER, Modes: []gotwampv1.Mode{full, light}, Enabled: true},
		},
		// SPEC §6.7, ADR 0024 and ADR 0025 draw this line.
		Stamp: &gotwampv1.StampCapability{
			Base: true, Ssid: true, Authenticated: true, Tlvs: true,
			SenderTlvs: STAMPTLVsProto(append(append([]wire.TLVType{wire.TLVExtraPadding}, wire.RequestTLVs...), wire.TLVHMAC)),
		},
		Timestamping: []*gotwampv1.TimestampingCapability{
			timestampingCapability(tstamp.ModeUserspace), timestampingCapability(tstamp.ModeKernel),
			timestampingCapability(tstamp.ModeHardware),
		},
	}
	for _, m := range securityModes {
		bit, rfc, _ := m.Mode().Definition()
		c.SecurityModes = append(c.SecurityModes, &gotwampv1.SecurityModeCapability{
			Mode: securityProto(m), Name: m.String(), ModesBit: u32(bit), Rfc: u32(rfc),
		})
	}
	for _, e := range extensions {
		bit, rfc, _ := e.mode.Definition()
		c.Extensions = append(c.Extensions, &gotwampv1.ExtensionCapability{Extension: e.ext, Name: e.name, ModesBit: u32(bit), Rfc: u32(rfc)})
	}
	reasons := gotwampv1.RunErrorReason_RUN_ERROR_REASON_UNSPECIFIED.Descriptor().Values()
	for i := range reasons.Len() {
		c.RunErrorReasons = append(c.RunErrorReasons, gotwampv1.RunErrorReason(reasons.Get(i).Number()))
	}
	return c
}

// timestampingCapability tells whether timestamps can be taken with mode.
func timestampingCapability(mode tstamp.Mode) *gotwampv1.TimestampingCapability {
	c := &gotwampv1.TimestampingCapability{Mode: TimestampingProto(mode)}
	if mode == tstamp.ModeHardware {
		// Opening a socket for it may switch the timestamping of the network
		// card on, for every program of the host (SPEC §8.1).
		c.Availability = gotwampv1.Availability_AVAILABILITY_UNKNOWN
		c.Detail = "not tried, as that can change the settings of the network card"
		return c
	}
	var err error
	for _, loopback := range []netip.Addr{netip.AddrFrom4([4]byte{127, 0, 0, 1}), netip.IPv6Loopback()} {
		network := "udp4"
		if loopback.Is6() {
			network = "udp6"
		}
		var conn tstamp.Conn
		if conn, err = tstamp.Listen(network, netip.AddrPortFrom(loopback, 0), tstamp.Options{Mode: mode}); err == nil {
			_ = conn.Close()
			c.Availability = gotwampv1.Availability_AVAILABILITY_AVAILABLE
			return c
		}
	}
	c.Availability, c.Detail = gotwampv1.Availability_AVAILABILITY_UNAVAILABLE, err.Error()
	return c
}
