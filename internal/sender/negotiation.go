//declscope:namespace sender

package sender

import (
	"github.com/Akkanbe/gotwamp/internal/control/client"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// NegotiationState tells where the features of a run come from.
type NegotiationState uint8

const (
	// NegotiationUnknown is the state of a Summary recorded without one, such
	// as those stored before gotwamp kept it.
	NegotiationUnknown NegotiationState = iota
	// NegotiationNegotiated is a TWAMP Full run: the server offered the
	// features and the client chose among them.
	NegotiationNegotiated
	// NegotiationConfigured is a TWAMP Light run: nothing is negotiated, and
	// the features are what the configuration assumes of the reflector.
	NegotiationConfigured
)

// Negotiation tells which features a run uses, apart from what was asked for
// (Config, FullConfig) and from what the replies showed (Summary). Its zero
// value means unknown.
//
// The JSON keys are those of the database, which keeps one with every
// result: short, because its compression dictionary cannot learn new names.
type Negotiation struct {
	// State tells which of the other fields apply.
	State NegotiationState `json:"s"`
	// Offered are the Modes of the Server Greeting, unknown bits included
	// (Full only).
	Offered wire.Modes `json:"o"`
	// Security is the security mode of the control connection (Full only).
	Security wire.SecurityMode `json:"m"`
	// InUse are the extensions asked for that the server offers (Full only).
	InUse wire.Modes `json:"u"`
	// Skipped are the extensions asked for that it does not (Full only).
	Skipped wire.Modes `json:"n"`
	// AssumesDSCPECN reports that the replies are read in the RFC 7750
	// layout (Light only).
	AssumesDSCPECN bool `json:"d"`
	// AssumesSTAMP reports that the reflector must answer STAMP packets
	// (Light only).
	AssumesSTAMP bool `json:"p"`
}

// negotiated returns the Negotiation of a Full run that asked for features
// and got c.
func negotiated(c *client.Client, features wire.Modes) Negotiation {
	return Negotiation{
		State: NegotiationNegotiated, Offered: c.Greeting().Modes, Security: c.Security(),
		InUse: c.Features(), Skipped: features &^ c.Features(),
	}
}

// withNegotiation tells the Sender of a TWAMP Full session what it uses.
func withNegotiation(n Negotiation) Option {
	return func(o *options) { o.negotiation = n }
}

// Negotiation returns the features the Sender uses, as its summaries report
// them: for TWAMP Light, what the configuration assumes of the reflector.
func (s *Sender) Negotiation() Negotiation {
	if s.opts.full {
		return s.opts.negotiation
	}
	return Negotiation{State: NegotiationConfigured, AssumesDSCPECN: s.cfg.DSCPECNMonitoring, AssumesSTAMP: s.cfg.STAMP}
}
