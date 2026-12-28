package testrun

import (
	"slices"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/control/keystore"
)

// Resolve checks the request spec and resolves its parameters exactly as
// NewAdHoc does for a run, and tells where they come from. It has no Runner,
// so it cannot reach the network: the target stays a name. An error means that
// the request is invalid.
func Resolve(cfg *config.Config, keys keystore.Store, spec *gotwampv1.TestSpec) (*gotwampv1.ResolveTestResponse, error) {
	test, err := NewAdHoc(cfg, keys, spec)
	if err != nil {
		return nil, err
	}
	return test.Resolved(spec)
}

// Resolved reports the parameters of an already planned test and their
// sources. spec is the original request passed to NewAdHoc.
func (a *AdHoc) Resolved(spec *gotwampv1.TestSpec) (*gotwampv1.ResolveTestResponse, error) {
	// What the request gives over the built-in defaults, and what a request
	// for the same target and mode without any parameter does.
	requested, err := builtInSpec(spec, a.Params.Profile)
	if err != nil {
		return nil, err
	}
	bare, err := builtInSpec(&gotwampv1.TestSpec{Target: spec.GetTarget(), Mode: spec.GetMode()}, a.Params.Profile)
	if err != nil {
		return nil, err
	}
	sources := parameterSources("", config.ProfileKeys(a.Params.Profile),
		spec.ProtoReflect(), a.spec.ProtoReflect(), requested.ProtoReflect(), bare.ProtoReflect())
	// The rows of a comparison have a value of their own each.
	compared := comparedField(a.spec)
	sources = slices.DeleteFunc(sources, func(s *gotwampv1.ParameterSource) bool { return s.GetParameter() == compared })
	return &gotwampv1.ResolveTestResponse{Spec: a.spec, Sources: sources, Warnings: a.Warnings(spec)}, nil
}

// builtInSpec resolves a request over the built-in defaults and the peer
// profile that applies to it. The spec it returns names the profile only when
// the request does: otherwise the name comes from sender.defaults.
func builtInSpec(spec *gotwampv1.TestSpec, profile string) (*gotwampv1.TestSpec, error) {
	defaults := config.Default().Sender.Defaults
	defaults.Profile = profile
	p, err := resolveParams(defaults, spec)
	if err != nil {
		return nil, err
	}
	p.Profile = spec.GetProfile()
	return SpecProto(spec.GetTarget(), IPVName(spec.GetIpv()), spec.GetSourceAddress(), p), nil
}

// parameterSources lists where the fields of the test resolved come from:
// from the request, from the peer profile, which sets profileKeys, or by
// comparison with the request resolved over the built-in defaults (requested)
// and with these defaults alone (bare). It looks into the compat options,
// whose names it prefixes.
func parameterSources(prefix string, profileKeys []string, request, resolved, requested, bare protoreflect.Message) []*gotwampv1.ParameterSource {
	var sources []*gotwampv1.ParameterSource
	fields := resolved.Descriptor().Fields()
	for i := range fields.Len() {
		f := fields.Get(i)
		if f.Message() != nil && f.Message().FullName() == (&gotwampv1.CompatOptions{}).ProtoReflect().Descriptor().FullName() {
			sources = append(sources, parameterSources(prefix+string(f.Name())+".", profileKeys,
				request.Get(f).Message(), resolved.Get(f).Message(), requested.Get(f).Message(), bare.Get(f).Message())...)
			continue
		}
		var origin gotwampv1.ParameterOrigin
		switch {
		case request.Has(f) && sameField(f, request, resolved):
			origin = gotwampv1.ParameterOrigin_PARAMETER_ORIGIN_REQUEST
		case !request.Has(f) && slices.Contains(profileKeys, string(f.Name())):
			// The fields have the names of the keys.
			origin = gotwampv1.ParameterOrigin_PARAMETER_ORIGIN_PROFILE
		case !sameField(f, resolved, requested):
			origin = gotwampv1.ParameterOrigin_PARAMETER_ORIGIN_SENDER_DEFAULTS
		case !sameField(f, resolved, bare):
			origin = gotwampv1.ParameterOrigin_PARAMETER_ORIGIN_DERIVED
		default:
			continue // the built-in default
		}
		sources = append(sources, &gotwampv1.ParameterSource{Parameter: prefix + string(f.Name()), Origin: origin})
	}
	return sources
}

// sameField reports whether a and b have the same value in f. A value that is
// set to its zero is that zero, and the lists (of extensions) are sets.
func sameField(f protoreflect.FieldDescriptor, a, b protoreflect.Message) bool {
	switch {
	case f.IsList():
		return subset(a.Get(f).List(), b.Get(f).List()) && subset(b.Get(f).List(), a.Get(f).List())
	case f.Message() != nil:
		return proto.Equal(a.Get(f).Message().Interface(), b.Get(f).Message().Interface())
	default:
		return a.Get(f).Equal(b.Get(f))
	}
}

// subset reports whether b holds every value of a.
func subset(a, b protoreflect.List) bool {
	for i := range a.Len() {
		found := false
		for j := range b.Len() {
			found = found || a.Get(i).Equal(b.Get(j))
		}
		if !found {
			return false
		}
	}
	return true
}
