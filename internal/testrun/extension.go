package testrun

import (
	"fmt"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// extensions are the TWAMP extensions in the API, in the configuration and
// in the Modes field, in the order of their bits.
//
//declscope:shared // capabilities.go lists them
var extensions = []struct {
	ext  gotwampv1.Extension
	name string
	mode wire.Modes
}{
	{gotwampv1.Extension_EXTENSION_INDIVIDUAL_SESSION_CONTROL, "individual_session_control", wire.ModeIndividualSessionControl},
	{gotwampv1.Extension_EXTENSION_REFLECT_OCTETS, "reflect_octets", wire.ModeReflectOctets},
	{gotwampv1.Extension_EXTENSION_SYMMETRICAL_SIZE, "symmetrical_size", wire.ModeSymmetricalSize},
	{gotwampv1.Extension_EXTENSION_DSCP_ECN_MONITORING, "dscp_ecn_monitoring", wire.ModeDSCPECNMonitoring},
	{gotwampv1.Extension_EXTENSION_PTPV2_TIMESTAMP, "ptpv2_timestamp", wire.ModePTPv2Timestamp},
}

// FeatureModes converts the extensions a Full test asks for or requires, or
// those that reflector.control offers. reflect, set when the test fills a
// Reflect Octets field, asks for Reflect Octets too.
func FeatureModes(names []string, reflect bool) wire.Modes {
	var m wire.Modes
	for _, n := range names {
		for _, e := range extensions {
			if e.name == n {
				m |= e.mode
			}
		}
	}
	if reflect {
		m |= wire.ModeReflectOctets
	}
	return m
}

// extensionsProto converts the extensions among m.
//
//declscope:shared // test definitions and negotiations list extensions
func extensionsProto(m wire.Modes) []gotwampv1.Extension {
	var exts []gotwampv1.Extension
	for _, e := range extensions {
		if m.Has(e.mode) {
			exts = append(exts, e.ext)
		}
	}
	return exts
}

// overlayExtensions replaces names with those of exts, unless there are none.
//
//declscope:shared // overlay (spec.go) applies the lists of a request with it
func overlayExtensions(names *[]string, exts []gotwampv1.Extension) error {
	if len(exts) == 0 {
		return nil
	}
	list := make([]string, 0, len(exts))
	for _, e := range exts {
		name, ok := extensionName(e)
		if !ok {
			return fmt.Errorf("unknown extension %v", e)
		}
		list = append(list, name)
	}
	*names = list
	return nil
}

// extensionName converts an extension of the API.
//
//declscope:shared // requests check the extensions they name with it
func extensionName(e gotwampv1.Extension) (string, bool) {
	for _, x := range extensions {
		if x.ext == e {
			return x.name, true
		}
	}
	return "", false
}
