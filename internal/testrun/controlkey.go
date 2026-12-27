//declscope:namespace controlpool

package testrun

import (
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// controlKey is everything that belongs to a TWAMP-Control connection and not
// to a test session: sessions share one only when it is the same (SPEC
// §5.6.1). It holds the passphrase, so it must not be printed.
type controlKey struct {
	server     netip.AddrPort
	source     netip.Addr
	iface      string
	modes      wire.Modes
	keyID      string
	passphrase string
	timeout    time.Duration
	maxCount   uint32
	dscp       int
	features   wire.Modes
	required   wire.Modes
}

// newControlKey returns the key of the connection that a run with cfg and fc
// would open.
//
//declscope:shared // runShared asks the pool for a connection with it
func newControlKey(cfg sender.Config, fc sender.FullConfig) controlKey {
	k := controlKey{
		server: fc.Server, source: cfg.Source.Addr(), iface: cfg.Interface,
		modes: fc.Modes, keyID: fc.KeyID, passphrase: string(fc.Passphrase),
		timeout: fc.ControlTimeout, maxCount: fc.MaxPBKDF2Count, dscp: fc.ControlDSCP,
		features: fc.Features | fc.Required, required: fc.Required,
	}
	if cfg.DSCPECNMonitoring {
		k.features |= wire.ModeDSCPECNMonitoring
	}
	if cfg.PTPv2Timestamps {
		k.features |= wire.ModePTPv2Timestamp
	}
	return k
}

// diff names the settings in which k differs from have, the key of the
// connection of its group. The passphrase is named only.
func (k controlKey) diff(have controlKey) string {
	var out []string
	add := func(name string, mine, theirs any) {
		if mine != theirs {
			out = append(out, fmt.Sprintf("%s %v instead of %v", name, mine, theirs))
		}
	}
	add("server", k.server, have.server)
	add("source", addrText(k.source), addrText(have.source))
	add("interface", fmt.Sprintf("%q", k.iface), fmt.Sprintf("%q", have.iface))
	add("security", k.modes, have.modes)
	add("key_id", fmt.Sprintf("%q", k.keyID), fmt.Sprintf("%q", have.keyID))
	if k.keyID == have.keyID && k.passphrase != have.passphrase {
		out = append(out, "another passphrase of the key")
	}
	add("control_timeout", k.timeout, have.timeout)
	add("max_pbkdf2_count", k.maxCount, have.maxCount)
	add("control_dscp", k.dscp, have.dscp)
	add("extensions", k.features, have.features)
	add("required extensions", k.required, have.required)
	return strings.Join(out, ", ")
}

func addrText(a netip.Addr) string {
	if !a.IsValid() {
		return "any"
	}
	return a.String()
}
