package config

import (
	"fmt"
	"net/netip"
	"regexp"
	"slices"
)

// controlGroupRE matches the names of control groups, which are those of
// sessions, and the empty one.
var controlGroupRE = regexp.MustCompile(`^(?:[a-z0-9][a-z0-9_-]{0,62})?$`)

// controlGroup checks the control group of one session.
//
//declscope:shared // the check of a session (validate.go) includes it
func controlGroup(path string, s *Session) []Problem {
	switch {
	case !controlGroupRE.MatchString(s.ControlGroup):
		return []Problem{{Path: path + ".control_group", Message: fmt.Sprintf("%q does not match %s", s.ControlGroup, controlGroupRE)}}
	case s.ControlGroup != "" && s.Mode == "light":
		return []Problem{{Path: path + ".control_group", Message: "does not apply to light mode, which has no control connection"}}
	}
	return nil
}

// controlGroups checks that the sessions of each control group agree on
// everything that belongs to the control connection they share (SPEC §5.6.1).
// What shows only at run time, such as the address of a host name, is left to
// the run.
//
//declscope:shared // the check of sender.sessions (validate.go) includes it
func controlGroups(sessions []Session) []Problem {
	var problems []Problem
	first := map[string]int{}
	for i := range sessions {
		s := &sessions[i]
		if s.ControlGroup == "" || s.Mode == "light" {
			continue
		}
		j, found := first[s.ControlGroup]
		if !found {
			first[s.ControlGroup] = i
			continue
		}
		if key, mine, theirs, differ := controlDifference(s, &sessions[j]); differ {
			problems = append(problems, Problem{
				Path: fmt.Sprintf("sender.sessions[%d].%s", i, key),
				Message: fmt.Sprintf("%v differs from %v of sender.sessions[%d]: the sessions of control_group %q share one control connection",
					mine, theirs, j, s.ControlGroup),
			})
		}
	}
	return problems
}

// controlDifference returns the first setting of the control connection in
// which a and b differ, and its two values.
func controlDifference(a, b *Session) (key string, mine, theirs any, differ bool) {
	for _, d := range []struct {
		key          string
		mine, theirs any
	}{
		{"control_port", a.ControlPort, b.ControlPort},
		{"source", addressText(a.Source), addressText(b.Source)},
		{"interface", fmt.Sprintf("%q", a.Interface), fmt.Sprintf("%q", b.Interface)},
		{"security", a.Security, b.Security},
		{"key_id", fmt.Sprintf("%q", a.KeyID), fmt.Sprintf("%q", b.KeyID)},
		{"control_timeout", a.ControlTimeout, b.ControlTimeout},
		{"max_pbkdf2_count", a.MaxPBKDF2Count, b.MaxPBKDF2Count},
		{"control_dscp", a.ControlDSCP, b.ControlDSCP},
		{"dscp_ecn_monitoring", a.DSCPECNMonitoring, b.DSCPECNMonitoring},
		{"timestamp_format", a.TimestampFormat, b.TimestampFormat},
		{"extensions", extensionSet(a), extensionSet(b)},
		{"require_extensions", sortedSet(a.RequireExtensions), sortedSet(b.RequireExtensions)},
	} {
		if d.mine != d.theirs {
			return d.key, d.mine, d.theirs, true
		}
	}
	x, errX := netip.ParseAddr(a.Target)
	y, errY := netip.ParseAddr(b.Target)
	if errX == nil && errY == nil && x.Unmap() != y.Unmap() {
		return "target", a.Target, b.Target, true
	}
	return "", nil, nil, false
}

// addressText returns an address in one form, whichever way it was written.
func addressText(s string) string {
	if a, err := netip.ParseAddr(s); err == nil {
		return a.Unmap().String()
	}
	return fmt.Sprintf("%q", s)
}

// extensionSet returns the extensions that s asks for, including Reflect
// Octets where the fields that need it do.
func extensionSet(s *Session) string {
	e := slices.Clone(s.Extensions)
	if s.OctetsToReflect != 0 || s.PaddingToReflect != 0 {
		e = append(e, "reflect_octets")
	}
	return sortedSet(e)
}

func sortedSet(list []string) string {
	list = slices.Clone(list)
	slices.Sort(list)
	return fmt.Sprint(slices.Compact(list))
}
