package config

import (
	"bytes"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"

	"github.com/Akkanbe/gotwamp/internal/profile"
)

// profileParams holds the defaults of every peer profile as test parameters.
// Only the keys that the profile sets have a meaning.
var profileParams = sync.OnceValue(func() map[string]TestParams {
	all := map[string]TestParams{}
	for _, pr := range profile.All() {
		p, err := profileDefaults(&pr)
		if err != nil {
			panic(err) // a broken build, which the tests exclude
		}
		all[pr.Name] = p
	}
	return all
})

// profileDefaults reads the defaults of a profile as the configuration file
// is read: strictly, under the keys of sender.defaults.
func profileDefaults(pr *profile.Profile) (TestParams, error) {
	var p TestParams
	values := map[string]any{}
	for _, s := range pr.Defaults {
		values[s.Key] = s.Value
	}
	b, err := yaml.Marshal(values)
	if err != nil {
		return p, fmt.Errorf("profile %s: %w", pr.Name, err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&p); err != nil {
		return p, fmt.Errorf("profile %s: %w", pr.Name, err)
	}
	return p, nil
}

// WithProfile returns what a test with the peer profile name starts from: p,
// which holds sender.defaults, with the defaults of the profile in it. An
// empty name is no profile, whatever p names. Validate refuses a name that
// does not exist.
//
// The mode is left empty. A test that does not set one itself takes that of
// the profile in Resolve, which can then tell the two apart.
func (p TestParams) WithProfile(name string) TestParams {
	p.Profile = name
	pr, ok := profile.Find(name)
	if !ok {
		return p
	}
	p.Mode = ""
	from, to := reflect.ValueOf(profileParams()[name]), reflect.ValueOf(&p).Elem()
	for _, s := range pr.Defaults {
		schemaFieldNamed(to, s.Key).Set(schemaFieldNamed(from, s.Key))
	}
	return p
}

// Profiled returns p, which is sender.defaults, as a test that names no
// profile of its own starts from it: with the defaults and the mode of the
// profile that p names.
func (p TestParams) Profiled() TestParams {
	if p.Profile != "" {
		p = p.WithProfile(p.Profile)
		p.takeProfileMode()
	}
	return p
}

// ProfileKeys lists the keys of sender.defaults that the peer profile name
// sets, its mode included.
func ProfileKeys(name string) []string {
	pr, ok := profile.Find(name)
	if !ok {
		return nil
	}
	keys := []string{"mode"}
	for _, s := range pr.Defaults {
		keys = append(keys, s.Key)
	}
	return keys
}

// writtenKeys lists the keys of the mapping n, those it merges included.
//
//declscope:shared // Parse (config.go) tells them from the ones a profile sets
func writtenKeys(n *yaml.Node) []string {
	var m map[string]yaml.Node
	if n.Decode(&m) != nil {
		return nil // the decoding of the values reports it
	}
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

// profileOverrides warns of the values written in sender.defaults that no
// test sees, because the profile named next to them sets the same key.
//
//declscope:shared // Parse (config.go) knows which keys are written
func profileOverrides(name string, written []string) []Problem {
	var list []Problem
	for _, key := range ProfileKeys(name) {
		if slices.Contains(written, key) {
			list = append(list, Problem{Path: "sender.defaults." + key, Message: fmt.Sprintf(
				"has no effect: profile %s sets %s, and comes before sender.defaults. Set it in the session or test", name, key)})
		}
	}
	return list
}

// takeProfileMode gives a test that sets no mode the one of its profile.
//
// TWAMP Light has neither security modes nor extensions. A test that asks for
// Light itself ignores those it inherits, but a profile must not lower what is
// configured or requested: the test is then refused.
//
//declscope:shared // Resolve (config.go) calls it
func (p *TestParams) takeProfileMode() {
	pr, ok := profile.Find(p.Profile)
	if !ok {
		return
	}
	p.Mode = pr.Mode
	if p.Mode != "light" {
		return
	}
	if p.Security != "" && p.Security != "unauthenticated" {
		p.lightLoses = append(p.lightLoses, [2]string{"security", p.Security})
	}
	if len(p.RequireExtensions) > 0 {
		p.lightLoses = append(p.lightLoses, [2]string{"require_extensions", strings.Join(p.RequireExtensions, ", ")})
	}
}

// profileConflicts lists what the profile of a test does not take of its
// parameters, by key. The values that the test inherits count like those it
// sets itself: a value that the peer does not take is an error, and never
// replaced.
//
//declscope:shared // Validate (validate.go) checks every test with it
func profileConflicts(p *TestParams) []Problem {
	pr, ok := profile.Find(p.Profile)
	if !ok {
		return nil
	}
	if p.Mode != pr.Mode {
		// The constraints are about the other mode.
		return []Problem{{Path: "mode", Message: fmt.Sprintf("%s conflicts with profile %s, which is for mode %s; an empty profile drops one that is inherited", p.Mode, pr.Name, pr.Mode)}}
	}
	var list []Problem
	for _, lost := range p.lightLoses {
		list = append(list, Problem{Path: lost[0], Message: fmt.Sprintf(
			"%s does not exist in TWAMP Light, the mode of profile %s, which never lowers what is asked for; set mode light to do without it", lost[1], pr.Name)})
	}
	for _, c := range pr.Constraints {
		refuse := func(value string) {
			list = append(list, Problem{Path: c.Key, Message: fmt.Sprintf("%s conflicts with profile %s, which takes %v: %s", value, pr.Name, &c, c.Reason)})
		}
		if c.Key == "receiver_port" {
			if first, last := receiverPorts(p); !c.AllowsRange(first, last) {
				refuse(portsText(p, first, last))
			}
			continue
		}
		if p.Mode == "light" && c.Key == "security" {
			continue // Light ignores the security it inherits
		}
		for _, v := range profileValues(p, c.Key) {
			if !c.Allows(v) {
				refuse(v)
			}
		}
	}
	return list
}

// profileValues returns the value of key in p as text, or the entries of a
// list.
func profileValues(p *TestParams, key string) []string {
	v := schemaFieldNamed(reflect.ValueOf(p).Elem(), key)
	if v.Kind() != reflect.Slice {
		return []string{fmt.Sprint(v.Interface())}
	}
	list := make([]string, v.Len())
	for i := range list {
		list[i] = fmt.Sprint(v.Index(i).Interface())
	}
	return list
}

// receiverPorts returns the ports that a test may ask the reflector to use:
// one, or the range that a Full test picks its Sender Port from.
func receiverPorts(p *TestParams) (first, last int) {
	switch {
	case p.ReceiverPort != 0:
		return p.ReceiverPort, p.ReceiverPort
	case p.Mode == "light":
		return 862, 862
	case p.SenderPort != 0:
		return p.SenderPort, p.SenderPort
	}
	r, err := ParsePortRange(p.SenderPortRange)
	if err != nil {
		return 0, 0 // reported at sender_port_range
	}
	return int(r.First), int(r.Last)
}

// portsText names the ports of receiverPorts and the key they come from.
func portsText(p *TestParams, first, last int) string {
	switch {
	case p.ReceiverPort != 0 || p.Mode == "light":
		return strconv.Itoa(first)
	case p.SenderPort != 0:
		return fmt.Sprintf("the port of sender_port, %d,", first)
	default:
		return fmt.Sprintf("a port of sender_port_range, %d-%d,", first, last)
	}
}
