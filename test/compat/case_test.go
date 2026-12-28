//go:build compat

package compat

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// compatCase is a command that has to do the same whichever versions meet.
//
//declscope:shared // the tables of the API and of the wire are made of them
type compatCase struct {
	name     string   // of the subtest
	command  string   // what the JSON differences are listed under
	args     []string // of gotwamp
	json     bool     // the output is JSON
	measures int      // packets of the measurement whose summary the JSON output has; 0 for none
}

// caseRun is the running of the cases by one pair of versions.
//
//declscope:shared // the API and the wire run a reference and then the pairs
type caseRun struct {
	accepted *acceptedDifferences
	cli      version
	// ref has the outcomes by the name of the case of the base with itself.
	// The run fills it in when it is that of the base, and else compares.
	ref map[string]outcome
	// isRef tells that this run is that of the base with itself.
	isRef bool
}

// check runs c in a subtest and compares it with the reference.
//
//declscope:shared // the API and the wire run their cases with it
func (r caseRun) check(t *testing.T, name string, c compatCase) {
	t.Run(name, func(t *testing.T) {
		if r.isRef {
			r.reference(t, c)
			return
		}
		ref, ok := r.ref[c.name]
		if !ok {
			t.Skip("the base alone does not do this")
		}
		got := r.cli.run(t, c.args...)
		if got.exit != ref.exit {
			r.accepted.differCase(t, "gotwamp %s: exit status %d, and %d with the base alone\n%s", strings.Join(c.args, " "), got.exit, ref.exit, got.stderr)
			return
		}
		if len(bytes.TrimSpace(got.stdout)) == 0 {
			r.accepted.differCase(t, "gotwamp %s prints nothing", strings.Join(c.args, " "))
			return
		}
		if !c.json {
			return
		}
		if !json.Valid(got.stdout) {
			r.accepted.differCase(t, "expected one JSON document from gotwamp %s, got %s", c.command, got.stdout)
			return
		}
		compareJSON(t, r.accepted, c.command, ref.stdout, got.stdout)
		if c.measures > 0 {
			if err := checkMeasured(got.stdout, c.measures); err != nil {
				r.accepted.differCase(t, "gotwamp %s: %v", strings.Join(c.args, " "), err)
			}
		}
	})
}

// reference runs c with the base alone. That has to work, or there is nothing
// to compare with, unless the base does not know the command or a flag.
func (r caseRun) reference(t *testing.T, c compatCase) {
	t.Helper()
	o := r.cli.run(t, c.args...)
	if o.exit == exitUsage {
		t.Skipf("the base does not have this: gotwamp %s: %s", strings.Join(c.args, " "), o.stderr)
	}
	if o.exit != 0 {
		t.Fatalf("the base alone fails: gotwamp %s: exit status %d\n%s", strings.Join(c.args, " "), o.exit, o.stderr)
	}
	if c.json && !json.Valid(o.stdout) {
		t.Fatalf("the base alone: expected one JSON document from gotwamp %s, got %s", c.command, o.stdout)
	}
	if c.measures > 0 {
		if err := checkMeasured(o.stdout, c.measures); err != nil {
			t.Fatalf("the base alone: gotwamp %s: %v", strings.Join(c.args, " "), err)
		}
	}
	r.ref[c.name] = o
}

// measured is what checkMeasured reads of gotwamp ping --output json.
type measured struct {
	Events []struct {
		Summary *struct {
			Sent       int            `json:"sent"`
			Received   int            `json:"received"`
			Lost       int            `json:"lost"`
			DupForward int            `json:"dup_forward"`
			DupReverse int            `json:"dup_reverse"`
			RTT        measuredDelay  `json:"rtt"`
			Forward    measuredDelay  `json:"fwd_delay"`
			Reverse    measuredDelay  `json:"rev_delay"`
			Reflector  measuredDelay  `json:"reflector_delay"`
			Hops       map[string]int `json:"hops"`
		} `json:"summary"`
	} `json:"events"`
}

type measuredDelay struct {
	Min string `json:"min"`
	Max string `json:"max"`
}

// checkMeasured checks a measurement of count packets over loopback: every one
// comes back once, no router is on the way, and as both ends read one clock,
// no delay is negative or long. A field of the packets that is not where the
// other version looks for it shows in one of them.
func checkMeasured(doc []byte, count int) error {
	var m measured
	if err := json.Unmarshal(doc, &m); err != nil {
		return err
	}
	if len(m.Events) == 0 || m.Events[len(m.Events)-1].Summary == nil {
		return errors.New("the output does not end with a summary")
	}
	s := m.Events[len(m.Events)-1].Summary
	if s.Sent != count || s.Received != count || s.Lost != 0 || s.DupForward != 0 || s.DupReverse != 0 {
		return fmt.Errorf("%d of %d packets came back, %d sent, %d lost, %d and %d duplicates",
			s.Received, count, s.Sent, s.Lost, s.DupForward, s.DupReverse)
	}
	for name, d := range map[string]measuredDelay{"rtt": s.RTT, "fwd_delay": s.Forward, "rev_delay": s.Reverse, "reflector_delay": s.Reflector} {
		shortest, err1 := time.ParseDuration(d.Min)
		longest, err2 := time.ParseDuration(d.Max)
		if err := errors.Join(err1, err2); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if shortest < 0 || longest < shortest || longest > 10*time.Second {
			return fmt.Errorf("%s is %v to %v on loopback", name, shortest, longest)
		}
	}
	for name, n := range s.Hops {
		if n != 0 {
			return fmt.Errorf("hops.%s is %d on loopback", name, n)
		}
	}
	return nil
}
