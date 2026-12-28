package testrun

import (
	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
)

// Warnings returns a sentence for each setting that the request spec, for
// which a was made, gives and the test does not use (config.TestParams.Warnings).
func (a *AdHoc) Warnings(spec *gotwampv1.TestSpec) []string {
	return warningTexts(a.Params.Warnings(requestedParams(spec)))
}

// SessionWarnings is AdHoc.Warnings for the monitoring session s, whose test
// was requested with spec.
func SessionWarnings(s *config.Session, spec *gotwampv1.TestSpec) []string {
	return warningTexts(s.Warnings(requestedParams(spec)))
}

// MayWarn reports whether the test of spec can have a warning. A client that
// only wants to know them need not ask gotwampd about another one.
func MayWarn(spec *gotwampv1.TestSpec) bool { return config.MayWarn(requestedParams(spec)) }

// requestedParams returns the built-in defaults with what spec sets in their
// place.
func requestedParams(spec *gotwampv1.TestSpec) *config.TestParams {
	p := config.Default().Sender.Defaults
	_ = overlay(&p, spec) // an invalid value, which is refused elsewhere
	return &p
}

func warningTexts(problems []config.Problem) []string {
	var list []string
	for _, p := range problems {
		list = append(list, p.Path+" "+p.Message)
	}
	return list
}
