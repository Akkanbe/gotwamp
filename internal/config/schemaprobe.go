package config

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// schemaRules are the rules of one key that hold whatever the other keys
// are, as far as Validate tells them.
//
//declscope:shared // schema.go writes them as JSON Schema
type schemaRules struct {
	enum []string
	// min and max bound an integer, or a duration in nanoseconds.
	min, max *int64
	// positive excludes the 0 of a duration.
	positive             bool
	pattern              string
	minLength, maxLength int
	// maxEntries is the size limit of a map, 0 for none.
	maxEntries int
	// unique is set for a list that refuses an entry listed twice.
	unique bool
	// number is set for a string that may look like a number.
	number bool
	// notes are the rules that have no form in JSON Schema, in words.
	notes []string
}

// schemaRulesAt returns the rules of the key at path, which has type t.
//
// path is written as Validate writes it, with [] for every index:
// "sender.sessions[].name", "reflector.control.acl[]". The rules are read
// off the problems Validate reports for values that are out of any range, so
// that they cannot differ from what gotwampd checks. A rule that holds only
// together with another key, or whose message has a form that learn does not
// know, is left out: the schema is then too lenient, never too strict.
//
//declscope:shared // schema.go describes every key with them
func schemaRulesAt(path string, t reflect.Type) schemaRules {
	var r schemaRules
	try := func(values ...any) {
		for _, v := range values {
			for _, m := range schemaProbe(path, func(f reflect.Value) { f.Set(reflect.ValueOf(v).Convert(f.Type())) }, path) {
				r.learn(m)
			}
		}
	}
	switch {
	case t == reflect.TypeFor[time.Duration]():
		try(time.Duration(math.MinInt64), time.Duration(math.MaxInt64), time.Duration(0))
	case t == reflect.TypeFor[Size]():
		try(Size(1), Size(1<<50))
	case t.Kind() == reflect.Int:
		const far = int64(1 << 40) // beyond any range, and not paddingUnset
		try(-far, far)
		if r.min != nil {
			// A value within the range shows what else is asked for, such
			// as a power of 2.
			try(*r.min + 1)
		}
	case t.Kind() == reflect.String:
		r.probeString(path)
	case t.Kind() == reflect.Slice:
		r.unique = schemaListUnique(path, t)
	case t.Kind() == reflect.Map:
		m := map[string]string{}
		for i := range 1000 {
			m[fmt.Sprintf("a%d", i)] = ""
		}
		try(m)
	}
	return r
}

// schemaMapRules returns the rules of the names and of the values of the map
// at path.
//
//declscope:shared // schema.go describes the labels and headers with them
func schemaMapRules(path string) (names, values schemaRules) {
	try := func(r *schemaRules, name, value string) {
		set := func(f reflect.Value) { f.Set(reflect.ValueOf(map[string]string{name: value})) }
		for _, m := range schemaProbe(path, set, path+"."+name) {
			r.learn(m)
		}
	}
	try(&names, " ", "")
	try(&values, "a", "\x00")
	try(&values, "a", strings.Repeat("a", schemaLongString))
	return names, values
}

// schemaKeyRequired reports whether an element of a list needs the key at
// path: Validate refuses every element without it.
//
//declscope:shared // schema.go lists the required keys with it
func schemaKeyRequired(path string) bool {
	c := schemaProbeBase()
	fields := schemaFieldsAt(reflect.ValueOf(c).Elem(), path)
	for _, f := range fields {
		f.SetZero()
	}
	parent, _, _ := cutLast(path, ".")
	refused := map[string]bool{}
	for _, p := range schemaProblems(c) {
		if at := schemaIndexRE.ReplaceAllString(p.Path, "[]"); at == path || at == parent || strings.HasPrefix(at, path+".") {
			refused[schemaIndexRE.FindString(p.Path)] = true
		}
	}
	return len(refused) == len(fields)
}

// schemaLongString is longer than any string of the configuration may be.
const schemaLongString = 2000

// schemaIndexRE matches the index in the path of a Problem.
var schemaIndexRE = regexp.MustCompile(`\[\d+\]`)

// schemaProbeBase is a valid configuration with every role, exporter and
// kind of session on, so that Validate checks as many keys as it can. A
// check behind a switch that is off here is missing from the schema.
func schemaProbeBase() *Config {
	c := Default()
	c.Daemon.API.TCP = APITCP{Listen: "127.0.0.1:9443", CA: "/ca.pem", Cert: "/cert.pem", Key: "/key.pem"}
	c.Sender.Enabled, c.Reflector.Enabled = true, true
	c.Sender.KeysFile, c.Reflector.Control.KeysFile = "/keys.pfs", "/keys.pfs"
	c.Export.JSONL.Enabled, c.Export.OTLP.Enabled = true, true
	c.Export.OTLP.Endpoint = "localhost:4317"
	c.Store.Backend = "sqlite"
	for _, s := range []Schedule{
		{Type: "periodic", Frequency: time.Minute},
		{Type: "continuous", Window: time.Minute},
	} {
		ss := Session{Name: s.Type, Target: "localhost", Schedule: s, TestParams: c.Sender.Defaults}
		ss.Resolve(c.Sender.Defaults)
		c.Sender.Sessions = append(c.Sender.Sessions, ss)
	}
	return c
}

// schemaProbe sets the key at path in the base configuration, in every
// element of the lists on the way, and returns what Validate says about the
// key at about.
func schemaProbe(path string, set func(reflect.Value), about string) []string {
	c := schemaProbeBase()
	for _, f := range schemaFieldsAt(reflect.ValueOf(c).Elem(), path) {
		set(f)
	}
	// The address of a listener is reported at the listener.
	parent, _, _ := cutLast(path, ".")
	var messages []string
	for _, p := range schemaProblems(c) {
		at := schemaIndexRE.ReplaceAllString(p.Path, "[]")
		if at == about || strings.HasSuffix(parent, "[]") && at == parent {
			messages = append(messages, p.Message)
		}
	}
	return messages
}

func schemaProblems(c *Config) []Problem {
	var e *Error
	if errors.As(c.Validate(), &e) {
		return e.Problems
	}
	return nil
}

// schemaFieldsAt returns the fields of the key at path below v, one for each
// element of the lists on the way. A list of plain values gets one element.
func schemaFieldsAt(v reflect.Value, path string) []reflect.Value {
	at := []reflect.Value{v}
	for part := range strings.SplitSeq(path, ".") {
		name, list := strings.CutSuffix(part, "[]")
		var next []reflect.Value
		for _, v := range at {
			f := schemaFieldNamed(v, name)
			if !list {
				next = append(next, f)
				continue
			}
			if f.Type().Elem().Kind() != reflect.Struct {
				f.Set(reflect.MakeSlice(f.Type(), 1, 1))
			}
			for i := range f.Len() {
				next = append(next, f.Index(i))
			}
		}
		at = next
	}
	for i, f := range at {
		if f.Kind() == reflect.Pointer {
			f.Set(reflect.New(f.Type().Elem()))
			at[i] = f.Elem()
		}
	}
	return at
}

// probeString learns the rules of the string at path.
func (r *schemaRules) probeString(path string) {
	try := func(s string) []string {
		return schemaProbe(path, func(f reflect.Value) { f.SetString(s) }, path)
	}
	const absolute = "is not an absolute path"
	isAbsolute := func(m string) bool { return strings.HasSuffix(m, absolute) }
	empty, odd := try(""), try("\x00")
	for _, m := range odd {
		if isAbsolute(m) {
			r.pattern = "^/"
			if !slices.ContainsFunc(empty, isAbsolute) {
				r.pattern = "^(?:/|$)"
			}
			continue
		}
		r.learn(m)
	}
	for _, m := range empty {
		if m == "is required" || m == "is empty" {
			r.minLength = 1
		} else if when, ok := strings.CutPrefix(m, "is required when "); ok {
			r.note("Required when " + when + ".")
		}
	}
	long := strings.Repeat("a", schemaLongString)
	for _, m := range slices.Concat(try(long), try("/"+long)) {
		if !isAbsolute(m) {
			r.learn(m)
		}
	}
	if len(empty) == 0 {
		// The problem of the odd value names the values that are set: the
		// empty string, which stands for none of them, is valid too.
		if len(r.enum) > 0 {
			r.enum = append(r.enum, "")
		}
		for i, n := range r.notes {
			r.notes[i] = strings.TrimSuffix(n, ".") + ", or empty."
		}
	}
	// Every entry of a list gets the value: names are then alike as well, which
	// says nothing about numbers.
	r.number = !slices.ContainsFunc(try("1"), func(m string) bool { return !strings.Contains(m, " is also the name of ") })
}

// schemaListUnique reports whether the list at path refuses an entry listed
// twice. It repeats an entry Validate takes: one of the default, or one of
// the values the entries may have.
func schemaListUnique(path string, t reflect.Type) bool {
	list := schemaFieldsAt(reflect.ValueOf(Default()).Elem(), path)
	var entry reflect.Value
	if len(list) == 1 && list[0].Len() > 0 {
		entry = list[0].Index(0)
	} else if t.Elem().Kind() == reflect.String {
		entry = reflect.New(t.Elem()).Elem()
		entry.SetString("a")
		if enum := schemaRulesAt(path+"[]", t.Elem()).enum; len(enum) > 0 {
			entry.SetString(enum[0])
		}
	} else {
		return false
	}
	messages := schemaProbe(path, func(f reflect.Value) {
		f.Set(reflect.Append(reflect.MakeSlice(t, 0, 2), entry, entry))
	}, path+"[]")
	return slices.ContainsFunc(messages, func(m string) bool { return strings.HasSuffix(m, "is listed twice") })
}

// The forms of the problems Validate reports (validate.go).
var (
	schemaOneOfRE   = regexp.MustCompile(` is not one of (.+)$`)
	schemaWantRE    = regexp.MustCompile(` \(want (\d+)\)$`)
	schemaRangeRE   = regexp.MustCompile(` is out of range ([0-9a-z.]+)-([0-9a-z.]+)$`)
	schemaExceedsRE = regexp.MustCompile(` exceeds (\S+)$`)
	schemaShorterRE = regexp.MustCompile(` is shorter than (\S+)$`)
	schemaMatchRE   = regexp.MustCompile(` does not match (\^.+\$)$`)
	schemaLengthRE  = regexp.MustCompile(`(?:at most (\d+) octets|allow at most (\d+))$`)
	schemaEntriesRE = regexp.MustCompile(` exceed the limit of (\d+)$`)
	schemaNeitherRE = regexp.MustCompile(`(?:^| )is neither (.+) nor (.+)$`)
	schemaNotRE     = regexp.MustCompile(`(?:^| )(?:is not|does not) (.+)$`)
)

// learn adds the rule that the message of a problem states.
func (r *schemaRules) learn(message string) {
	match := func(re *regexp.Regexp) []string { return re.FindStringSubmatch(message) }
	if m := match(schemaOneOfRE); m != nil {
		r.enum = strings.Split(m[1], ", ")
	} else if m := match(schemaWantRE); m != nil {
		r.enum = m[1:]
	} else if m := match(schemaRangeRE); m != nil {
		r.min, r.max = schemaNumber(m[1]), schemaNumber(m[2])
	} else if m := match(schemaExceedsRE); m != nil {
		r.max = schemaNumber(m[1])
	} else if m := match(schemaShorterRE); m != nil {
		r.min = schemaNumber(m[1])
	} else if strings.Contains(message, "must be positive") {
		r.positive = true
	} else if strings.HasPrefix(message, "must not be negative") {
		r.min = new(int64)
	} else if m := match(schemaMatchRE); m != nil {
		r.pattern = m[1]
	} else if m := match(schemaLengthRE); m != nil {
		// The limit counts octets, JSON Schema characters: no string within
		// the limit has more.
		r.maxLength, _ = strconv.Atoi(m[1] + m[2])
	} else if m := match(schemaEntriesRE); m != nil {
		r.maxEntries, _ = strconv.Atoi(m[1])
	} else if m := match(schemaNeitherRE); m != nil {
		r.note("Must be " + m[1] + " or " + m[2] + ".")
	} else if m := match(schemaNotRE); m != nil {
		if strings.Contains(message, "does not ") {
			r.note("Must " + m[1] + ".")
		} else {
			r.note("Must be " + m[1] + ".")
		}
	}
}

// note adds a sentence once.
func (r *schemaRules) note(s string) {
	if !slices.Contains(r.notes, s) {
		r.notes = append(r.notes, s)
	}
}

// schemaNumber parses a bound of a range: an integer, or a duration in
// nanoseconds.
func schemaNumber(s string) *int64 {
	if v, err := strconv.ParseInt(s, 10, 64); err == nil {
		return &v
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return nil
	}
	v := int64(d)
	return &v
}

// cutLast cuts s around the last sep.
func cutLast(s, sep string) (before, after string, found bool) {
	if i := strings.LastIndex(s, sep); i >= 0 {
		return s[:i], s[i+len(sep):], true
	}
	return "", s, false
}
