package reflector

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"time"

	"github.com/Akkanbe/gotwamp/internal/tstamp"
)

// Defaults of the Light reflector (SPEC §9.2, §9.9, appendix A).
//
//declscope:ignore overexported // the exported ones document the defaults the tests check against
const (
	DefaultFlowTimeout    = 900 * time.Second // REFWAIT
	defaultMaxFlows       = 65536
	defaultIPv6Prefix     = 64
	DefaultUserspaceError = 50 * time.Microsecond
)

// Defaults the Light and the Full reflector share (SPEC appendix A).
//
//declscope:shared // Config and FullConfig take the same defaults
const (
	defaultTTL           = 255
	defaultMaxPacketSize = 9000
	defaultKernelError   = 5 * time.Microsecond
)

// maxUDPPayload is the largest UDP payload over IPv4.
//
//declscope:shared // bounds MaxPacketSize in Config and FullConfig
const maxUDPPayload = 65507

// DefaultListeners are the Light listeners used when none are configured.
//
//declscope:ignore overexported // documents the default; gotwampd's configuration lists its listeners itself
var DefaultListeners = []netip.AddrPort{
	netip.MustParseAddrPort("[::]:862"),
	netip.MustParseAddrPort("0.0.0.0:862"),
}

// Sequence selects how the Light reflector fills the Reflector Sequence
// Number (SPEC §6.6).
type Sequence uint8

// Sequence values.
const (
	// SequencePerFlow counts from 0 per flow, the default.
	SequencePerFlow Sequence = iota
	// SequenceCopySender copies the Sender Sequence Number (stateless,
	// RFC 5357 Appendix I).
	SequenceCopySender
)

// DSCPPolicy selects the DSCP of reflected Light packets (SPEC §6.4 step 7).
type DSCPPolicy uint8

// DSCPPolicy values.
const (
	// DSCPCopy copies the DSCP of each received packet, the default.
	DSCPCopy DSCPPolicy = iota
	// DSCPFixed sends every reply with Config.DSCPFixed.
	DSCPFixed
)

// TimestampFormat selects the format of the timestamps in Light replies
// (SPEC §6.6, CMP-24).
type TimestampFormat uint8

// TimestampFormat values.
const (
	// TimestampMatchSender answers each packet in the format its Z bit
	// names, the default.
	TimestampMatchSender TimestampFormat = iota
	// TimestampNTP answers every packet with NTP timestamps.
	TimestampNTP
	// TimestampPTPv2 answers every packet with truncated PTPv2 timestamps
	// (RFC 8186).
	TimestampPTPv2
)

// Config configures the Light reflector. Zero values take the defaults
// above; Sequence, DSCPPolicy and TimestampFormat default to their zero
// values.
type Config struct {
	// Listeners are the UDP addresses to listen on; empty means DefaultListeners.
	Listeners []netip.AddrPort
	// ListenerInterfaces are the network interfaces or VRFs the Listeners of
	// the same index are bound to (SPEC §6.1.1). An empty name, and a
	// missing one at the end, binds to none.
	ListenerInterfaces []string
	// ACL lists the source prefixes allowed; empty allows every source.
	ACL []netip.Prefix
	// Sequence selects per-flow counters or copying the sender's number.
	Sequence Sequence
	// FlowTimeout drops the state of a flow idle for this long.
	FlowTimeout time.Duration
	// MaxFlows caps the flow table; new flows beyond it are handled statelessly.
	MaxFlows int
	// MaxFlowsPerSource caps the flows with state of one source (see
	// IPv6SourcePrefix); new flows beyond it are handled statelessly. 0 means
	// no limit but MaxFlows.
	MaxFlowsPerSource int
	// RateLimitPPS is the per-source packet rate (see IPv6SourcePrefix); 0
	// means unlimited.
	RateLimitPPS int
	// IPv6SourcePrefix is the length of the prefix that MaxFlowsPerSource and
	// RateLimitPPS count an IPv6 source address by (32–128).
	IPv6SourcePrefix int
	// DSCPPolicy selects copying or fixing the DSCP of replies.
	DSCPPolicy DSCPPolicy
	// DSCPFixed is the DSCP (0–63) used with DSCPFixed.
	DSCPFixed uint8
	// DSCPECNMonitoring answers in the RFC 7750 layout, reporting the DSCP
	// and ECN of each received packet at offset 41 (TWAMP Light takes it from
	// configuration, RFC 7750 §2.2.3).
	DSCPECNMonitoring bool
	// STAMP answers in the STAMP format (RFC 8762 §4.3.1, SPEC §6.7): the
	// SSID at offset 14 copied (RFC 8972 §3), a 44-octet base with offsets
	// 41–43 MBZ, and the octets after the base copied back. When they start
	// with the flags a sender sets on a TLV (100xxxxx), they are the TLVs of
	// RFC 8972, which it answers; otherwise they are TWAMP padding, left
	// alone. A TWAMP sender is answered too. The SSID of a STAMP packet tells
	// sessions of the same addresses apart. It excludes DSCPECNMonitoring,
	// whose octet STAMP keeps MBZ.
	STAMP bool
	// STAMPHideLocation answers the Location TLV with zeros instead of the
	// addresses and ports of the packet (RFC 8972 §4.2.2, "local policy").
	STAMPHideLocation bool
	// STAMPAuthenticated answers only packets of STAMP's authenticated mode
	// (RFC 8762 §4.2.2) that a key of STAMPKeys verifies, in the same mode;
	// any other is dropped, those of TWAMP Light senders included.
	STAMPAuthenticated bool
	// STAMPKeys verify the packets of the authenticated mode, and the HMAC
	// TLVs (RFC 8972 §4.8) in both modes.
	STAMPKeys STAMPKeys
	// TimestampFormat selects the format of T2 and T3, in STAMP replies too.
	TimestampFormat TimestampFormat
	// TTL is the TTL or Hop Limit of replies (1–255).
	TTL int
	// DontFragment sends the replies without fragmentation (SPEC §6.1.2). One
	// that exceeds the MTU is dropped, counted as DropReplyTooLarge and logged.
	DontFragment bool
	// MaxPacketSize drops longer UDP payloads.
	MaxPacketSize int
	// Timestamping selects how receive timestamps are taken.
	Timestamping tstamp.Mode
	// ReadBuffer is SO_RCVBUF; 0 leaves the tstamp default.
	ReadBuffer int
	// UserspaceError and KernelError are the errors of the two timestamping
	// methods. A reply carries one estimate for T2 and T3, and T3 is always
	// taken in user space, so the larger of the two is added to the clock
	// error in the Error Estimate, whatever the timestamping (SPEC §8.4).
	UserspaceError time.Duration
	KernelError    time.Duration
}

// STAMPKeys are the keys of STAMP's HMACs. STAMP names no key on the wire: the
// SSID, which can be read before a packet is verified, tells which one it is.
type STAMPKeys struct {
	// BySSID are the keys of the sessions with these SSIDs.
	BySSID map[uint16][]byte
	// Default is the key of every other session, the one without an SSID
	// included; nil for none.
	Default []byte
}

// empty reports whether k has no key.
func (k STAMPKeys) empty() bool { return len(k.BySSID) == 0 && k.Default == nil }

// WithDefaults returns c with zero values replaced by the defaults.
func (c Config) WithDefaults() Config {
	if len(c.Listeners) == 0 {
		c.Listeners = slices.Clone(DefaultListeners)
	}
	if c.FlowTimeout == 0 {
		c.FlowTimeout = DefaultFlowTimeout
	}
	if c.MaxFlows == 0 {
		c.MaxFlows = defaultMaxFlows
	}
	if c.IPv6SourcePrefix == 0 {
		c.IPv6SourcePrefix = defaultIPv6Prefix
	}
	if c.TTL == 0 {
		c.TTL = defaultTTL
	}
	if c.MaxPacketSize == 0 {
		c.MaxPacketSize = defaultMaxPacketSize
	}
	if c.UserspaceError == 0 {
		c.UserspaceError = DefaultUserspaceError
	}
	if c.KernelError == 0 {
		c.KernelError = defaultKernelError
	}
	return c
}

// listenerInterface returns the interface that Listeners[i] is bound to, or
// "".
//
//declscope:shared // ListenLight binds each listener with it
func (c Config) listenerInterface(i int) string {
	if i < len(c.ListenerInterfaces) {
		return c.ListenerInterfaces[i]
	}
	return ""
}

// Validate checks a configuration that already has its defaults.
func (c Config) Validate() error {
	var errs []error
	if n := len(c.ListenerInterfaces); n > len(c.Listeners) {
		errs = append(errs, fmt.Errorf("%d listener interfaces for %d listeners", n, len(c.Listeners)))
	}
	type bound struct {
		addr   netip.AddrPort
		ifname string
	}
	seen := make(map[bound]bool, len(c.Listeners))
	for i, l := range c.Listeners {
		if !l.IsValid() {
			errs = append(errs, fmt.Errorf("listener %v is not an address and port", l))
		}
		b := bound{l, c.listenerInterface(i)}
		if seen[b] {
			errs = append(errs, fmt.Errorf("listener %v is listed twice", l))
		}
		seen[b] = true
	}
	for _, p := range c.ACL {
		if !p.IsValid() {
			errs = append(errs, fmt.Errorf("acl entry %v is not a prefix", p))
		}
	}
	if c.Sequence > SequenceCopySender {
		errs = append(errs, fmt.Errorf("unknown sequence mode %d", c.Sequence))
	}
	if c.FlowTimeout < 0 {
		errs = append(errs, fmt.Errorf("flow timeout %v is negative", c.FlowTimeout))
	}
	if c.MaxFlows < 0 {
		errs = append(errs, fmt.Errorf("max flows %d is negative", c.MaxFlows))
	}
	if c.MaxFlowsPerSource < 0 {
		errs = append(errs, fmt.Errorf("max flows per source %d is negative", c.MaxFlowsPerSource))
	}
	if c.IPv6SourcePrefix < 32 || c.IPv6SourcePrefix > 128 {
		errs = append(errs, fmt.Errorf("ipv6 source prefix %d is out of range 32-128", c.IPv6SourcePrefix))
	}
	if c.RateLimitPPS < 0 {
		errs = append(errs, fmt.Errorf("rate limit %d pps is negative", c.RateLimitPPS))
	}
	if c.STAMP && c.DSCPECNMonitoring {
		errs = append(errs, errors.New("stamp and dscp_ecn_monitoring exclude each other: STAMP keeps offset 41 MBZ (RFC 8762 §4.3.1)"))
	}
	switch {
	case (c.STAMPAuthenticated || !c.STAMPKeys.empty()) && !c.STAMP:
		errs = append(errs, errors.New("the stamp authentication needs stamp"))
	case c.STAMPAuthenticated && c.STAMPKeys.empty():
		errs = append(errs, errors.New("the stamp authenticated mode needs a key"))
	}
	if c.TimestampFormat > TimestampPTPv2 {
		errs = append(errs, fmt.Errorf("unknown timestamp format %d", c.TimestampFormat))
	}
	if c.DSCPPolicy > DSCPFixed {
		errs = append(errs, fmt.Errorf("unknown dscp policy %d", c.DSCPPolicy))
	}
	if c.DSCPFixed > 63 {
		errs = append(errs, fmt.Errorf("dscp %d is out of range 0-63", c.DSCPFixed))
	}
	if c.TTL < 1 || c.TTL > 255 {
		errs = append(errs, fmt.Errorf("ttl %d is out of range 1-255", c.TTL))
	}
	if c.MaxPacketSize < 14 || c.MaxPacketSize > maxUDPPayload {
		errs = append(errs, fmt.Errorf("max packet size %d is out of range 14-%d", c.MaxPacketSize, maxUDPPayload))
	}
	if c.UserspaceError < 0 || c.KernelError < 0 {
		errs = append(errs, errors.New("timestamping error is negative"))
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("light reflector config: %w", err)
	}
	return nil
}
