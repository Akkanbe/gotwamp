package cli

import (
	"context"
	"fmt"
	"io"
	"strings"

	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// resolveTest resolves a test without running it: gotwampd does
// (daemonrun.go), or gotwamp itself with --direct (directrun.go).
type resolveTest = func(ctx context.Context, spec *gotwampv1.TestSpec) (*gotwampv1.ResolveTestResponse, error)

// printDryRun prints the test that a ping of spec would run. It has nothing
// that could run it.
//
//declscope:shared // ping --dry-run ends here
func printDryRun(ctx context.Context, g *globals, w io.Writer, resolve resolveTest, spec *gotwampv1.TestSpec) error {
	resp, err := resolve(ctx, spec)
	if err != nil {
		return err
	}
	// The warning looks at the address family of the peer, which is known
	// when the target is an address.
	started := &gotwampv1.RunStarted{Spec: widestRow(resp.GetSpec()), Remote: &gotwampv1.Endpoint{Address: resp.GetSpec().GetTarget()}}
	if msg := fragmentWarning(started); msg != "" {
		g.warn(msg)
	}
	for _, msg := range resp.GetWarnings() {
		g.warn(msg)
	}
	if g.output != "table" {
		return g.printProto(resp)
	}
	if _, err := fmt.Fprint(w, "dry run: nothing was sent, and the name of the target was not looked up\n\n"); err != nil {
		return err
	}
	origins := map[string]string{}
	for _, s := range resp.GetSources() {
		origins[s.GetParameter()] = originText(s.GetOrigin(), resp.GetSpec().GetProfile())
	}
	tw := newTable(w, "PARAMETER", "VALUE", "FROM")
	compare := resp.GetSpec().GetCompare()
	for _, p := range parameterList("", resp.GetSpec().ProtoReflect()) {
		from := origins[p.name]
		switch {
		case p.name == "compare" && compare == nil:
			continue
		case compare != nil && p.name == comparedName(compare):
			p.value, from = "-", "each row has its own"
		}
		if from == "" {
			from = "default"
		}
		tw.row(p.name, p.value, from)
	}
	if err := tw.flush(); err != nil {
		return err
	}
	_, err = fmt.Fprint(w, "\nWhat the peer supports is not known before a run.\n")
	return err
}

func originText(o gotwampv1.ParameterOrigin, profile string) string {
	switch o {
	case gotwampv1.ParameterOrigin_PARAMETER_ORIGIN_REQUEST:
		return "command line"
	case gotwampv1.ParameterOrigin_PARAMETER_ORIGIN_DERIVED:
		return "follows from the command line"
	case gotwampv1.ParameterOrigin_PARAMETER_ORIGIN_SENDER_DEFAULTS:
		return "sender.defaults of gotwampd"
	case gotwampv1.ParameterOrigin_PARAMETER_ORIGIN_PROFILE:
		return "profile " + profile
	default:
		return "unknown"
	}
}

// parameter is a field of a TestSpec as text.
type parameter struct{ name, value string }

// parameterList lists every field of m, a TestSpec or its compat options,
// whose names start with prefix.
func parameterList(prefix string, m protoreflect.Message) []parameter {
	var list []parameter
	fields := m.Descriptor().Fields()
	for i := range fields.Len() {
		f := fields.Get(i)
		name := prefix + string(f.Name())
		if c, ok := m.Get(f).Interface().(protoreflect.Message); ok {
			if _, ok := c.Interface().(*gotwampv1.CompatOptions); ok {
				list = append(list, parameterList(name+".", c)...)
				continue
			}
		}
		list = append(list, parameter{name, parameterText(f, m.Get(f))})
	}
	return list
}

// parameterText renders the value of a field as the flags and the
// configuration write it.
func parameterText(f protoreflect.FieldDescriptor, v protoreflect.Value) string {
	if f.IsList() {
		list := v.List()
		items := make([]string, list.Len())
		for i := range items {
			items[i] = enumText(f, list.Get(i))
		}
		return orDash(strings.Join(items, ","))
	}
	if f.Enum() != nil {
		return enumText(f, v)
	}
	if f.Message() != nil {
		switch m := v.Message().Interface().(type) {
		case *durationpb.Duration:
			return m.AsDuration().String()
		case *gotwampv1.PortRange:
			return fmt.Sprintf("%d-%d", m.GetFirst(), m.GetLast())
		case *gotwampv1.TestComparison:
			return comparisonText(m)
		}
	}
	return orDash(v.String())
}

// enumText is an enum value in lower case without the prefix of its type.
func enumText(f protoreflect.FieldDescriptor, v protoreflect.Value) string {
	if f.Enum() == nil {
		return v.String()
	}
	values := f.Enum().Values()
	d := values.ByNumber(v.Enum())
	if d == nil {
		return v.String()
	}
	// Value 0 is always PREFIX_UNSPECIFIED.
	prefix := strings.TrimSuffix(string(values.ByNumber(0).Name()), "UNSPECIFIED")
	return strings.ToLower(strings.TrimPrefix(string(d.Name()), prefix))
}
