package config

import (
	"maps"
	"slices"
	"strings"
)

// noEffectRule is one setting of a test that can be without effect.
type noEffectRule struct {
	// key is the setting, as in the configuration file, and value reads it.
	key   string
	value func(p *TestParams) any
	// why completes the sentence that begins with the setting, for a test
	// that does not use it. It is empty for one that does.
	why func(p *TestParams) string
}

// noEffectRules are the settings that a valid test can give itself without
// using them, in the order of the warnings. A setting that is refused wherever
// it is not used needs no rule.
var noEffectRules = []noEffectRule{
	{"key_id", func(p *TestParams) any { return p.KeyID }, noEffectKey},
	// What only TWAMP-Control uses.
	{"control_port", func(p *TestParams) any { return p.ControlPort }, noEffectControl},
	{"control_timeout", func(p *TestParams) any { return p.ControlTimeout }, noEffectControl},
	{"max_pbkdf2_count", func(p *TestParams) any { return p.MaxPBKDF2Count }, noEffectControl},
	{"control_dscp", func(p *TestParams) any { return p.ControlDSCP }, noEffectControl},
	{"end_delay", func(p *TestParams) any { return p.EndDelay }, noEffectControl},
	{"zero_addresses", func(p *TestParams) any { return p.ZeroAddresses }, noEffectControl},
	{"start_time", func(p *TestParams) any { return p.StartTime }, noEffectControl},
	{"accept_alternate_port", func(p *TestParams) any { return p.AcceptAlternatePort }, noEffectControl},
	// These are refused in a Light test, and those of STAMP in a Full one,
	// unless they are what the test would inherit: Resolve clears them then.
	{"security", func(p *TestParams) any { return p.Security }, noEffectControl},
	{"extensions", func(p *TestParams) any { return len(p.Extensions) }, noEffectControl},
	{"require_extensions", func(p *TestParams) any { return len(p.RequireExtensions) }, noEffectControl},
	{"octets_to_reflect", func(p *TestParams) any { return p.OctetsToReflect }, noEffectControl},
	{"padding_to_reflect", func(p *TestParams) any { return p.PaddingToReflect }, noEffectControl},
	{"stamp", func(p *TestParams) any { return p.STAMP }, noEffectSTAMP},
	{"ssid", func(p *TestParams) any { return p.SSID }, noEffectSTAMP},
	{"stamp_tlvs", func(p *TestParams) any { return len(p.STAMPTLVs) }, noEffectSTAMP},
	{"stamp_reply_dscp", func(p *TestParams) any { return p.STAMPReplyDSCP }, noEffectSTAMP},
	{"stamp_authenticated", func(p *TestParams) any { return p.STAMPAuthenticated }, noEffectSTAMP},
	{"stamp_hmac_tlv", func(p *TestParams) any { return p.STAMPHMACTLV }, noEffectSTAMP},
	{"stamp_zero_ssid", func(p *TestParams) any { return p.STAMPZeroSSID }, noEffectSTAMP},
	{"min_samples", func(p *TestParams) any { return p.MinSamples }, noEffectSamples},
}

func noEffectKey(p *TestParams) string {
	switch {
	case p.Mode == "light" && !p.STAMPProtected():
		return "has no effect: a TWAMP Light test uses a key only with stamp_authenticated or stamp_hmac_tlv"
	case p.Mode == "full" && p.Security == "unauthenticated":
		return "has no effect: a TWAMP Full test with security unauthenticated uses no key"
	}
	return ""
}

func noEffectControl(p *TestParams) string {
	if p.Mode == "light" {
		return "has no effect: it belongs to TWAMP-Control, which a TWAMP Light test does without"
	}
	return ""
}

func noEffectSTAMP(p *TestParams) string {
	if p.Mode == "full" {
		return "has no effect: it belongs to STAMP, which a TWAMP Full test does not use"
	}
	return ""
}

func noEffectSamples(p *TestParams) string {
	if p.Thresholds == "" {
		// Not "has no effect": the quality in the results goes by it.
		return "decides no outcome, as the test has no thresholds: it only sets which metrics the results call usable"
	}
	return ""
}

// noEffectUnset is what a test has that sets nothing itself.
var noEffectUnset = Default().Sender.Defaults

// given reports whether own sets r. A value that is the built-in default asks
// for nothing, so a test that is a resolved one, with the parameters of both
// modes, gives no more than what was changed.
func (r *noEffectRule) given(own *TestParams) bool { return r.value(own) != r.value(&noEffectUnset) }

// MayWarn reports whether Warnings can find anything in a test that sets own,
// whatever it resolves to.
func MayWarn(own *TestParams) bool {
	return slices.ContainsFunc(noEffectRules, func(r noEffectRule) bool { return r.given(own) })
}

// Warnings lists the settings that the resolved test p gives itself, and does
// not use. own has them: it holds the built-in defaults, with the values that
// the test sets itself in their place. What a test takes from sender.defaults
// or a peer profile is not its own, and gives no warning.
//
// The path of a Problem is the setting, and its message completes the sentence
// that begins with it.
func (p *TestParams) Warnings(own *TestParams) []Problem {
	var list []Problem
	for i := range noEffectRules {
		r := &noEffectRules[i]
		if why := r.why(p); why != "" && r.given(own) {
			list = append(list, Problem{Path: r.key, Message: why})
		}
	}
	return list
}

// Warnings is that of the test of s, with the settings of the schedule and the
// labels, which a session always gives itself, and the link-local addresses that
// no run can use.
func (s *Session) Warnings(own *TestParams) []Problem {
	list := append(s.TestParams.Warnings(own), linkLocalProblems(s)...)
	if s.Schedule.Type == "continuous" {
		const why = "has no effect: a continuous session has one run that does not end"
		if own.Count != noEffectUnset.Count {
			list = append(list, Problem{Path: "count", Message: why})
		}
		if s.Schedule.Frequency != 0 {
			list = append(list, Problem{Path: "schedule.frequency", Message: why})
		}
		if s.Schedule.Jitter != 0 {
			list = append(list, Problem{Path: "schedule.jitter", Message: why})
		}
	} else if s.Schedule.Window != 0 {
		list = append(list, Problem{Path: "schedule.window", Message: "has no effect: a periodic session has a summary for each run"})
	}
	for _, key := range slices.Sorted(maps.Keys(s.Labels)) {
		if strings.HasPrefix(key, "__") {
			list = append(list, Problem{
				Path:    entryPath("labels", key),
				Message: "is missing from the Prometheus metrics: Prometheus reserves the label names that begin with __",
			})
		}
	}
	return list
}
