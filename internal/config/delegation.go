//declscope:namespace validate

package config

import (
	"fmt"
	"math"
)

// delegation checks the bounds of the delegated tests.
func (k *checker) delegation(d *Daemon) {
	const path = "daemon.delegation"
	l := &d.Delegation
	for i, s := range l.Destinations {
		p, err := ParsePrefix(s)
		switch at := fmt.Sprintf("%s.destinations[%d]", path, i); {
		case err != nil:
			k.errorf(at, "%v", err)
		case p.Addr().Is4In6():
			// Targets are compared as IPv4: such a prefix would match none.
			k.errorf(at, "%q is an IPv4 address in IPv6 form; write the IPv4 prefix", s)
		case p.Bits() == 0:
			k.warnf(at, "%s allows delegated clients to send test packets to every address of its family", p)
		}
	}
	k.portRanges(path+".control_ports", l.ControlPorts)
	k.portRanges(path+".light_ports", l.LightPorts)
	k.portRanges(path+".sender_ports", l.SenderPorts)
	if len(l.SenderPorts) == 0 {
		k.errorf(path+".sender_ports", "is empty: every test has a sender port")
	}
	k.between(path+".max_rate_pps", l.MaxRatePPS, 1, maxDelegatedRate)
	k.between(path+".max_packets", l.MaxPackets, 1, maxDelegatedPackets)
	k.positive(path+".max_duration", l.MaxDuration)
	k.atMost(path+".max_duration", l.MaxDuration, maxTestDuration)
	k.between(path+".max_padding", l.MaxPadding, 0, maxPadding)
	k.between(path+".max_concurrent", l.MaxConcurrent, 1, maxConcurrency)
	k.between(path+".max_concurrent_per_client", l.MaxConcurrentPerClient, 0, maxConcurrency)
	k.between(path+".budget_packets", l.BudgetPackets, 1, maxPacketBudget)
	k.between(path+".budget_packets_per_client", l.BudgetPacketsPerClient, 0, maxPacketBudget)
	k.positive(path+".budget_period", l.BudgetPeriod)
	k.atMost(path+".budget_period", l.BudgetPeriod, maxScheduleDuration)
	k.perClient(path+".max_concurrent", l.MaxConcurrentPerClient, l.MaxConcurrent, d)
	k.perClient(path+".budget_packets", l.BudgetPacketsPerClient, l.BudgetPackets, d)
	if len(l.Destinations) == 0 {
		if d.API.TCP.Listen != "" && len(d.API.TCP.DelegatedNames) > 0 {
			k.warnf(path+".destinations", "is empty: the clients of daemon.api.tcp.delegated_names may only read")
		}
		return
	}
	for _, p := range []struct {
		key   string
		ports []string
	}{{"control_ports", l.ControlPorts}, {"light_ports", l.LightPorts}} {
		if r, err := ParsePortRanges(p.ports); err == nil && r.Contain(PortRange{First: 1, Last: math.MaxUint16}) {
			k.warnf(path+"."+p.key, "allows delegated clients to reach every port of the destinations, with the address of this host")
		}
	}
	if d.Log.Level == "warn" || d.Log.Level == "error" {
		k.warnf("daemon.log.level", "%s leaves the audit records of delegated tests out of the log, but for refusals at warn; they need info", d.Log.Level)
	}
}

// perClient checks a limit of one client against total, that of all clients
// together at path.
func (k *checker) perClient(path string, limit, total int, d *Daemon) {
	switch {
	case limit > total:
		k.warnf(path+"_per_client", "%d is never reached: all clients together have %d (%s)", limit, total, path)
	case limit == 0 && len(d.Delegation.Destinations) > 0 && d.API.TCP.Listen != "" && len(d.API.TCP.DelegatedNames) > 1:
		k.warnf(path+"_per_client", "is 0: one client of daemon.api.tcp.delegated_names can use all of %s, and the others are then refused; set it to %d if that is meant", path, total)
	}
}

// delegatedDefaults warns of ports in sender.defaults that delegated tests
// may not use: one that names no port is then refused.
func (k *checker) delegatedDefaults(c *Config) {
	const path = "daemon.delegation"
	l := &c.Daemon.Delegation
	if len(l.Destinations) == 0 || !c.Sender.Enabled {
		return
	}
	p := c.Sender.Defaults
	if p.Profile != "" {
		p = p.WithProfile(p.Profile)
		p.takeProfileMode()
	}
	key, port, allowed := "control_port", p.ControlPort, l.ControlPorts
	list := "control_ports"
	if p.Mode == "light" {
		key, port, allowed, list = "receiver_port", p.ReceiverPort, l.LightPorts, "light_ports"
		if port == 0 {
			port = LightPort
		}
	}
	if ports, err := ParsePortRanges(allowed); err == nil && !ports.Contain(SinglePort(port)) {
		k.warnf(path+"."+list, "lacks %d, the %s of sender.defaults: a delegated test that does not name another one is refused", port, key)
	}
	key = "sender_port"
	from, err := SinglePort(p.SenderPort), error(nil)
	if p.SenderPort == 0 {
		key = "sender_port_range"
		from, err = ParsePortRange(p.SenderPortRange)
	}
	if ports, listErr := ParsePortRanges(l.SenderPorts); err == nil && listErr == nil && !ports.Contain(from) {
		k.warnf(path+".sender_ports", "lacks %s, the %s of sender.defaults: a delegated test that does not name another one is refused", from, key)
	}
}
