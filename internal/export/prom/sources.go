package prom

import "time"

// ClockSource reports the local clock state; *clock.Monitor satisfies it.
type ClockSource interface {
	Status() (synced bool, maxErr time.Duration)
}

// ReflectorSource reports the reflector counters at scrape time. The daemon
// adapts the reflector and the control server to it.
type ReflectorSource interface {
	ReflectorSnapshot() ReflectorSnapshot
}

// ReflectorSourceFunc adapts a function to ReflectorSource.
type ReflectorSourceFunc func() ReflectorSnapshot

// ReflectorSnapshot implements ReflectorSource.
func (f ReflectorSourceFunc) ReflectorSnapshot() ReflectorSnapshot { return f() }

// ReflectorSnapshot is the state of the reflector role.
type ReflectorSnapshot struct {
	// Listeners are the packet counters per listener.
	Listeners []ReflectorListener
	// Dropped are the discarded packets per kind and reason.
	Dropped []ReflectorDrops
	// ControlConnectionsActive is the number of open TWAMP-Control
	// connections.
	ControlConnectionsActive int
	// ControlConnections counts TWAMP-Control connections by result.
	ControlConnections map[string]uint64
	// SessionsActive is the number of Full sessions ("full") and Light
	// flows ("light").
	SessionsActive map[string]int
	// LightFlowsOverflow counts packets of new Light flows handled
	// statelessly because the flow table, or the share of their source, was full.
	LightFlowsOverflow uint64
}

// ReflectorListener holds the counters of one listener.
type ReflectorListener struct {
	// Kind is "full" or "light".
	Kind string
	// Listener is the bound address and port.
	Listener string
	// Received counts the datagrams read.
	Received uint64
	// Reflected counts the replies sent.
	Reflected uint64
}

// ReflectorDrops counts the packets dropped for one reason.
type ReflectorDrops struct {
	// Kind is "full" or "light".
	Kind string
	// Reason is acl, malformed, unknown_session, rate_limit, not_started,
	// drained, auth, reply_too_large, send_failed or loop.
	Reason string
	// Count is the number of packets.
	Count uint64
}

// DelegationStats describe the ad hoc tests of delegated clients.
type DelegationStats struct {
	// Tests counts the tests that ended, by result: completed, stopped,
	// time_limit or failed.
	Tests map[string]uint64
	// Refused counts the tests refused, by the bound they exceed.
	Refused map[string]uint64
	// Running is the number of tests now.
	Running int
	// PacketsSent counts the test packets of the tests that ended.
	PacketsSent uint64
	// BudgetRemaining is what is left of the packet budget.
	BudgetRemaining int
	// Clients has the same by client. The source bounds their number.
	Clients map[string]DelegationClientStats
}

// DelegationClientStats describe the ad hoc tests of one delegated client.
type DelegationClientStats struct {
	// Refused counts the tests refused, whatever the bound.
	Refused uint64
	// Running is the number of tests now.
	Running int
	// PacketsSent counts the test packets of the tests that ended.
	PacketsSent uint64
	// BudgetUsed is what the tests take of the packet budget now.
	BudgetUsed int
}
