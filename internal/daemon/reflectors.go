package daemon

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"strings"
	"sync"
	"syscall"
	"time"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/clock"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/control/keystore"
	"github.com/Akkanbe/gotwamp/internal/control/server"
	"github.com/Akkanbe/gotwamp/internal/export/prom"
	"github.com/Akkanbe/gotwamp/internal/reflector"
	"github.com/Akkanbe/gotwamp/internal/testrun"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// reflectors is the reflector role: the Light reflector and the TWAMP-Control
// server with its Full Session-Reflector. It serves the ReflectorService. A
// nil *reflectors is a disabled role.
//
//declscope:shared // Start builds it; the daemon service and the exporter read it
type reflectors struct {
	gotwampv1.UnimplementedReflectorServiceServer
	// disabled marks the service of a daemon without the reflector role.
	//
	//declscope:private
	disabled bool
	//declscope:private
	light *reflector.Light
	//declscope:private
	full *reflector.Full
	//declscope:private
	control *server.Server
	//declscope:private
	controlLns []net.Listener
	// controlInterface is the interface controlLns are bound to, or empty.
	//
	//declscope:private
	controlInterface string
}

// startReflectors binds every listener of the reflector role. Call serve to
// start reflecting.
//
//declscope:shared // Start builds the reflector role with it
func startReflectors(cfg *config.Config, keys keyStores, open *socketOpener, clk *clock.Monitor, log *slog.Logger) (*reflectors, error) {
	r := &reflectors{}
	lcfg, err := lightConfig(cfg, keys.stamp)
	if err != nil {
		return nil, err
	}
	if len(lcfg.Listeners) > 0 {
		if r.light, err = reflector.ListenLight(lcfg, reflector.Deps{Listen: open.listen, Clock: clk.Status, TAIOffset: clk.TAIOffset, Logger: log.With("component", "light")}); err != nil {
			return nil, err
		}
		log.Info("light reflector listening", "addresses", r.lightListeners())
	}

	c := cfg.Reflector.Control
	if len(c.Listen) == 0 {
		return r, nil
	}
	verify := reflector.VerifyAddress
	switch c.VerifySender {
	case "address_port":
		verify = reflector.VerifyAddressPort
	case "none":
		verify = reflector.VerifyNone
	}
	r.full, err = reflector.NewFull(reflector.FullConfig{
		VerifySender:     verify,
		TTL:              cfg.Reflector.TTL,
		MaxPacketSize:    cfg.Reflector.MaxPacketSize,
		DontFragment:     cfg.Reflector.DontFragment,
		RateLimitPPS:     c.RateLimitPPS,
		Timestamping:     testrun.TimestampingMode(cfg.Daemon.Timestamping),
		UserspaceError:   cfg.Daemon.Clock.UserspaceError,
		KernelError:      cfg.Daemon.Clock.KernelError,
		EnforceStartTime: c.EnforceStartTime,
		Interface:        c.Interface,
		ReadBuffer:       int(cfg.Reflector.ReadBuffer),
	}, reflector.Deps{Listen: open.listen, Clock: clk.Status, TAIOffset: clk.TAIOffset, Logger: log.With("component", "full")})
	if err != nil {
		r.close()
		return nil, err
	}
	scfg, err := controlConfig(cfg.Reflector, keys.reflector)
	if err != nil {
		r.close()
		return nil, err
	}
	if r.control, err = server.New(scfg, r.full, log.With("component", "control")); err != nil {
		r.close()
		return nil, err
	}
	r.controlInterface = c.Interface
	for _, s := range c.Listen {
		ap, err := config.ParseAddrPort(s)
		if err != nil {
			r.close()
			return nil, fmt.Errorf("reflector.control.listen: %w", err)
		}
		network := "tcp6"
		if ap.Addr().Is4() {
			network = "tcp4"
		}
		ln, err := listenControl(network, ap, c.Interface)
		if err != nil {
			r.close()
			return nil, fmt.Errorf("twamp-control listen %v: %w", ap, err)
		}
		r.controlLns = append(r.controlLns, ln)
	}
	log.Info("TWAMP-Control server listening", "addresses", r.controlListeners(), "modes", c.OfferedModes(), "extensions", c.Extensions)
	return r, nil
}

// controlKeepAlive is the TCP keepalive of the accepted control
// connections, as the Client's (SPEC §5.1, the Junos defaults).
var controlKeepAlive = net.KeepAliveConfig{Enable: true, Idle: 120 * time.Second, Interval: 5 * time.Second, Count: 6}

// listenControl binds a TWAMP-Control listener, to the interface ifname when it
// is not empty; the connections it accepts keep controlKeepAlive and stay on
// that interface.
func listenControl(network string, ap netip.AddrPort, ifname string) (net.Listener, error) {
	lc := net.ListenConfig{KeepAliveConfig: controlKeepAlive}
	if ifname != "" {
		lc.Control = func(_, _ string, rc syscall.RawConn) error { return tstamp.BindToInterface(rc, ifname) }
	}
	return lc.Listen(context.Background(), network, ap.String())
}

// controlConfig translates reflector.control and what the reflector section r
// has for both reflectors; keys are its keys file, nil without one.
func controlConfig(r config.Reflector, keys keystore.Store) (server.Config, error) {
	c := r.Control
	ports, err := config.ParsePortRange(c.TestPortRange)
	if err != nil {
		return server.Config{}, err
	}
	out := server.Config{
		MaxConnections:           c.MaxConnections,
		MaxConnectionsPerSource:  c.MaxConnectionsPerSource,
		MaxSessionsPerConnection: c.MaxSessionsPerConnection,
		MaxSessions:              c.MaxSessions,
		MaxSessionsPerSource:     c.MaxSessionsPerSource,
		IPv6SourcePrefix:         r.IPv6SourcePrefix,
		SetupTimeout:             c.SetupTimeout,
		ServWait:                 c.ServWait,
		RefWait:                  c.RefWait,
		PartialMessageTimeout:    c.PartialMessageTimeout,
		TestPorts:                server.PortRange{Low: ports.First, High: ports.Last},
		IgnoreRequestedPort:      !c.HonorRequestedPort,
		RequirePeerSender:        c.SenderAddress == "peer",
		MaxPadding:               uint32(max(c.MaxPadding, 0)),  //nolint:gosec // G115: validated to 0-65507
		Count:                    uint32(max(c.PBKDF2Count, 0)), //nolint:gosec // G115: validated to 1024-32768
		Modes:                    offeredModes(c) | testrun.FeatureModes(c.Extensions, false),
	}
	if keys != nil {
		// A nil Store in the interface would read as a configured one.
		out.Keys = keys
	}
	for _, s := range c.ACL {
		p, err := config.ParsePrefix(s)
		if err != nil {
			return server.Config{}, fmt.Errorf("reflector.control.acl: %w", err)
		}
		out.ACL = append(out.ACL, p)
	}
	return out, nil
}

// lightConfig translates the reflector section of a validated configuration
// into the Light reflector's configuration; keys are its STAMP keys.
func lightConfig(cfg *config.Config, keys reflector.STAMPKeys) (reflector.Config, error) {
	r := cfg.Reflector
	out := reflector.Config{
		FlowTimeout:       r.Light.FlowTimeout,
		MaxFlows:          r.Light.MaxFlows,
		MaxFlowsPerSource: r.Light.MaxFlowsPerSource,
		RateLimitPPS:      r.Light.RateLimitPPS,
		IPv6SourcePrefix:  r.IPv6SourcePrefix,
		DSCPFixed:         uint8(r.Light.DSCPFixed),
		TTL:               r.TTL,
		MaxPacketSize:     r.MaxPacketSize,
		DontFragment:      r.DontFragment,
		ReadBuffer:        int(r.ReadBuffer),
		Timestamping:      testrun.TimestampingMode(cfg.Daemon.Timestamping),
		UserspaceError:    cfg.Daemon.Clock.UserspaceError,
		KernelError:       cfg.Daemon.Clock.KernelError,
		// Light takes RFC 7750 from configuration (RFC 7750 §2.2.3).
		DSCPECNMonitoring:  r.Light.DSCPECNMonitoring,
		STAMP:              r.Light.STAMP,
		STAMPHideLocation:  !r.Light.STAMPLocation,
		STAMPAuthenticated: r.Light.STAMPAuthenticated,
		STAMPKeys:          keys,
	}
	switch r.Light.TimestampFormat {
	case "ntp":
		out.TimestampFormat = reflector.TimestampNTP
	case "ptpv2":
		out.TimestampFormat = reflector.TimestampPTPv2
	}
	if r.Light.Sequence == "copy_sender" {
		out.Sequence = reflector.SequenceCopySender
	}
	if r.Light.DSCPPolicy == "fixed" {
		out.DSCPPolicy = reflector.DSCPFixed
	}
	for _, l := range r.Light.Listeners {
		ap, err := config.ParseAddrPort(l.Listen)
		if err != nil {
			return reflector.Config{}, fmt.Errorf("reflector.light.listeners: %w", err)
		}
		out.Listeners = append(out.Listeners, ap)
		out.ListenerInterfaces = append(out.ListenerInterfaces, l.Interface)
	}
	for _, s := range r.Light.ACL {
		p, err := config.ParsePrefix(s)
		if err != nil {
			return reflector.Config{}, fmt.Errorf("reflector.light.acl: %w", err)
		}
		out.ACL = append(out.ACL, p)
	}
	return out, nil
}

// serve reflects until ctx is done, reporting failures to fail.
//
//declscope:shared // Start serves the reflector role with it
func (r *reflectors) serve(ctx context.Context, wg *sync.WaitGroup, fail func(error)) {
	if r == nil {
		return
	}
	if r.light != nil {
		wg.Go(func() {
			if err := r.light.Serve(ctx); err != nil {
				fail(fmt.Errorf("light reflector: %w", err))
			}
		})
	}
	for _, ln := range r.controlLns {
		wg.Go(func() {
			if err := r.control.Serve(ctx, ln); err != nil {
				fail(fmt.Errorf("twamp-control %v: %w", ln.Addr(), err))
			}
		})
	}
}

// close releases the sockets of a reflector role that will not be served.
//
//declscope:shared // Start releases them when a later step fails
func (r *reflectors) close() {
	if r == nil {
		return
	}
	if r.light != nil {
		_ = r.light.Close()
	}
	for _, ln := range r.controlLns {
		_ = ln.Close()
	}
}

// lightAddrs returns the bound addresses of the Light reflector.
//
//declscope:shared // Daemon.LightAddrs reports them
func (r *reflectors) lightAddrs() []netip.AddrPort {
	if r == nil || r.light == nil {
		return nil
	}
	return r.light.Addrs()
}

// controlAddrs returns the bound addresses of the TWAMP-Control server.
//
//declscope:shared // Daemon.ControlAddrs reports them
func (r *reflectors) controlAddrs() []netip.AddrPort {
	if r == nil {
		return nil
	}
	out := make([]netip.AddrPort, len(r.controlLns))
	for i, ln := range r.controlLns {
		out[i] = ln.Addr().(*net.TCPAddr).AddrPort()
	}
	return out
}

// lightListeners names the listeners of the Light reflector (listenerName).
func (r *reflectors) lightListeners() []string {
	st := r.light.Status()
	out := make([]string, len(st.Listeners))
	for i, l := range st.Listeners {
		out[i] = listenerName(l.Address, l.Interface)
	}
	return out
}

// controlListeners names the TWAMP-Control listeners (listenerName).
func (r *reflectors) controlListeners() []string {
	addrs := r.controlAddrs()
	out := make([]string, len(addrs))
	for i, a := range addrs {
		out[i] = listenerName(a, r.controlInterface)
	}
	return out
}

// listenerName is the address and port of a listener with the interface it is
// bound to, as ss(8) writes it: "0.0.0.0%vrf-a:862". Only the interface tells
// apart the listeners on one address in several VRFs.
func listenerName(ap netip.AddrPort, ifname string) string {
	if ifname == "" {
		return ap.String()
	}
	host := ap.Addr().String()
	if ap.Addr().Is6() {
		host = "[" + host + "]"
	}
	return fmt.Sprintf("%s%%%s:%d", host, ifname, ap.Port())
}

// timestamping returns the timestamping mode of the reflector's sockets,
// or false when no socket reports one.
//
//declscope:shared(test) // daemon_test.go checks GetStatus against it
func (r *reflectors) timestamping() (tstamp.Mode, bool) {
	if r == nil || r.light == nil {
		return 0, false
	}
	ls := r.light.Status().Listeners
	if len(ls) == 0 {
		return 0, false
	}
	return ls[0].Timestamping, true
}

// timestampingInEffect returns the timestamping mode of the daemon's
// sockets: that of the Light reflector's, or else that of a probe socket
// opened in the configured mode (SPEC §8.1). A hardware probe binds the
// wildcard address on daemon.hardware_interface, iface, since the loopback
// device has no card.
//
//declscope:shared // Start reports it in GetStatus and the metrics
func timestampingInEffect(r *reflectors, configured, iface string) tstamp.Mode {
	if m, ok := r.timestamping(); ok {
		return m
	}
	opts := tstamp.Options{Mode: testrun.TimestampingMode(configured)}
	probes := []struct {
		network string
		addr    netip.AddrPort
	}{{"udp4", netip.MustParseAddrPort("127.0.0.1:0")}, {"udp6", netip.MustParseAddrPort("[::1]:0")}}
	if opts.Mode == tstamp.ModeHardware && iface != "" {
		opts.Interface = iface
		probes[0].addr, probes[1].addr = netip.MustParseAddrPort("0.0.0.0:0"), netip.MustParseAddrPort("[::]:0")
	}
	for _, probe := range probes {
		c, err := tstamp.Listen(probe.network, probe.addr, opts)
		if err != nil {
			continue
		}
		m := c.Mode()
		_ = c.Close()
		return m
	}
	return tstamp.ModeUserspace
}

// GetReflectorStatus implements gotwamp.v1.ReflectorService.
func (r *reflectors) GetReflectorStatus(context.Context, *gotwampv1.GetReflectorStatusRequest) (*gotwampv1.GetReflectorStatusResponse, error) {
	resp := &gotwampv1.GetReflectorStatusResponse{Enabled: r.enabled()}
	if r.light != nil {
		st := r.light.Status()
		for _, l := range st.Listeners {
			resp.Listeners = append(resp.Listeners, &gotwampv1.ReflectorListener{
				Kind:             gotwampv1.ReflectorKind_REFLECTOR_KIND_LIGHT,
				Address:          l.Address.String(),
				Interface:        l.Interface,
				PacketsReceived:  l.Counters.Received,
				PacketsReflected: l.Counters.Reflected,
			})
		}
		resp.LightFlowsActive = count32(st.FlowsActive)
		resp.LightFlowsOverflow = st.FlowsOverflow
		resp.Counters = append(resp.Counters, protoCounters(gotwampv1.ReflectorKind_REFLECTOR_KIND_LIGHT, st.Counters))
	}
	if r.control != nil {
		for _, a := range r.controlAddrs() {
			resp.Listeners = append(resp.Listeners, &gotwampv1.ReflectorListener{Kind: gotwampv1.ReflectorKind_REFLECTOR_KIND_FULL, Address: a.String(), Interface: r.controlInterface})
		}
		st := r.control.Status()
		resp.ControlConnectionsActive = count32(st.ConnectionsActive)
		resp.ControlConnectionsAccepted = st.ConnectionsAccepted
		resp.ControlConnectionsRejected = st.ConnectionsRejected
		resp.FullSessionsActive = count32(st.SessionsActive)
		resp.Counters = append(resp.Counters, protoCounters(gotwampv1.ReflectorKind_REFLECTOR_KIND_FULL, r.full.Counters()))
	}
	return resp, nil
}

func (r *reflectors) enabled() bool { return r != nil && !r.disabled }

// reflectorService returns the ReflectorService of r, which may be nil.
//
//declscope:shared // Start registers it
func reflectorService(r *reflectors) *reflectors {
	if r == nil {
		return &reflectors{disabled: true}
	}
	return r
}

func protoCounters(kind gotwampv1.ReflectorKind, c reflector.Counters) *gotwampv1.ReflectorCounters {
	out := &gotwampv1.ReflectorCounters{Kind: kind, PacketsReceived: c.Received, PacketsReflected: c.Reflected}
	for _, reason := range reflector.DropReasons() {
		out.Dropped = append(out.Dropped, &gotwampv1.DropCount{Reason: protoDropReason(reason), Count: c.Dropped[reason]})
	}
	return out
}

// protoDropReason maps a reflector drop reason to the API enum by its metric
// label ("acl" is DROP_REASON_ACL).
func protoDropReason(r reflector.DropReason) gotwampv1.DropReason {
	return gotwampv1.DropReason(gotwampv1.DropReason_value["DROP_REASON_"+strings.ToUpper(r.String())])
}

// ListReflectorSessions implements gotwamp.v1.ReflectorService.
func (r *reflectors) ListReflectorSessions(_ context.Context, req *gotwampv1.ListReflectorSessionsRequest) (*gotwampv1.ListReflectorSessionsResponse, error) {
	kind := req.GetKind()
	if err := checkReflectorKind(kind); err != nil {
		return nil, err
	}
	var sessions []server.SessionInfo
	var flows []reflector.Flow
	if r != nil && r.control != nil && kind != gotwampv1.ReflectorKind_REFLECTOR_KIND_LIGHT {
		sessions = r.control.Sessions()
	}
	if r != nil && r.light != nil && kind != gotwampv1.ReflectorKind_REFLECTOR_KIND_FULL {
		flows = r.light.Flows()
	}
	return reflectorPage(req, sessions, flows)
}

// sessionSecurity converts the security mode of a control connection.
//
//declscope:shared // reflectorpage.go reports it
func sessionSecurity(m wire.SecurityMode) gotwampv1.SecurityMode {
	switch m {
	case wire.SecurityUnauthenticated:
		return gotwampv1.SecurityMode_SECURITY_MODE_UNAUTHENTICATED
	case wire.SecurityAuthenticated:
		return gotwampv1.SecurityMode_SECURITY_MODE_AUTHENTICATED
	case wire.SecurityEncrypted:
		return gotwampv1.SecurityMode_SECURITY_MODE_ENCRYPTED
	case wire.SecurityMixed:
		return gotwampv1.SecurityMode_SECURITY_MODE_MIXED
	default:
		return gotwampv1.SecurityMode_SECURITY_MODE_UNSPECIFIED
	}
}

// snapshot reports the reflector counters to the Prometheus exporter.
//
//declscope:shared // Start hands it to the exporter
func (r *reflectors) snapshot() prom.ReflectorSnapshot {
	var s prom.ReflectorSnapshot
	if r == nil {
		return s
	}
	s.SessionsActive = map[string]int{}
	drops := func(kind string, c reflector.Counters) {
		for _, reason := range reflector.DropReasons() {
			s.Dropped = append(s.Dropped, prom.ReflectorDrops{Kind: kind, Reason: reason.String(), Count: c.Dropped[reason]})
		}
	}
	if r.light != nil {
		st := r.light.Status()
		for _, l := range st.Listeners {
			s.Listeners = append(s.Listeners, prom.ReflectorListener{Kind: "light", Listener: listenerName(l.Address, l.Interface), Received: l.Counters.Received, Reflected: l.Counters.Reflected})
		}
		drops("light", st.Counters)
		s.SessionsActive["light"] = st.FlowsActive
		s.LightFlowsOverflow = st.FlowsOverflow
	}
	if r.control != nil {
		c := r.full.Counters()
		// Full sessions have their own sockets; their counters are summed
		// under the control listeners' addresses (B28).
		s.Listeners = append(s.Listeners, prom.ReflectorListener{Kind: "full", Listener: strings.Join(r.controlListeners(), ","), Received: c.Received, Reflected: c.Reflected})
		drops("full", c)
		st := r.control.Status()
		s.ControlConnectionsActive = st.ConnectionsActive
		s.ControlConnections = map[string]uint64{"accepted": st.ConnectionsAccepted, "rejected": st.ConnectionsRejected}
		s.SessionsActive["full"] = st.SessionsActive
	}
	return s
}
