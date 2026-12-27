package daemon

import (
	"slices"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/testrun"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// daemonCapabilities reports what gotwampd supports, and which of it cfg, the
// configuration it runs on, enables. ts is the timestamping mode of its
// sockets.
//
//declscope:shared // GetCapabilities returns it
func daemonCapabilities(cfg *config.Config, opts Options, ts tstamp.Mode) *gotwampv1.Capabilities {
	c := testrun.Capabilities(opts.Version, opts.Commit)
	for _, r := range c.GetRoles() { // those of the sender
		r.Enabled = cfg.Sender.Enabled
	}
	server := cfg.Reflector.Enabled && len(cfg.Reflector.Control.Listen) > 0
	light := cfg.Reflector.Enabled && len(cfg.Reflector.Light.Listeners) > 0
	c.Roles = append(c.Roles,
		&gotwampv1.RoleCapability{
			Role: gotwampv1.TwampRole_TWAMP_ROLE_SERVER, Modes: []gotwampv1.Mode{gotwampv1.Mode_MODE_FULL}, Enabled: server,
		},
		&gotwampv1.RoleCapability{
			Role:  gotwampv1.TwampRole_TWAMP_ROLE_SESSION_REFLECTOR,
			Modes: []gotwampv1.Mode{gotwampv1.Mode_MODE_FULL, gotwampv1.Mode_MODE_LIGHT}, Enabled: server || light,
		})

	tlvs := slices.Clone(wire.ReflectedTLVs)
	if l := cfg.Reflector.Light; l.STAMP && l.STAMPKeysFile != "" {
		tlvs = append(tlvs, wire.TLVHMAC)
	}
	c.GetStamp().ReflectorTlvs = testrun.STAMPTLVsProto(tlvs)

	control := cfg.Reflector.Control
	for _, m := range c.GetSecurityModes() {
		m.Offered = new(server && slices.Contains(control.OfferedModes(), m.GetName()))
	}
	for _, e := range c.GetExtensions() {
		e.Offered = new(server && slices.Contains(control.Extensions, e.GetName()))
	}
	if ts == tstamp.ModeHardware {
		for _, t := range c.GetTimestamping() {
			if t.GetMode() == gotwampv1.TimestampingMode_TIMESTAMPING_MODE_HARDWARE {
				t.Availability, t.Detail = gotwampv1.Availability_AVAILABILITY_AVAILABLE, "" // in use
			}
		}
	}
	for _, name := range config.StoreBackends {
		c.Stores = append(c.Stores, &gotwampv1.ComponentCapability{Name: name, Enabled: cfg.Store.Backend == name})
	}
	for _, x := range exporters {
		c.Exporters = append(c.Exporters, &gotwampv1.ComponentCapability{Name: x.name, Enabled: x.enabled(cfg)})
	}
	return c
}
