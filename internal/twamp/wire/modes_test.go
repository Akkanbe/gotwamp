package wire

import "testing"

// TestModesDefinition: every assigned bit has the number and the RFC of the
// table in SPEC §5.4; anything but one assigned bit has none.
func TestModesDefinition(t *testing.T) {
	want := []struct {
		mode Modes
		rfc  int
	}{
		{ModeUnauthenticated, 4656},
		{ModeAuthenticated, 4656},
		{ModeEncrypted, 4656},
		{ModeMixed, 5618},
		{ModeIndividualSessionControl, 5938},
		{ModeReflectOctets, 6038},
		{ModeSymmetricalSize, 6038},
		{ModeIKEv2Derived, 7717},
		{ModeDSCPECNMonitoring, 7750},
		{ModePTPv2Timestamp, 8186},
	}
	if len(want) != len(modeNames) {
		t.Errorf("%d bits checked of %d", len(want), len(modeNames))
	}
	for i, w := range want {
		if bit, rfc, ok := w.mode.Definition(); bit != i || rfc != w.rfc || !ok {
			t.Errorf("%v.Definition() = %d, %d, %v, want %d, %d", w.mode, bit, rfc, ok, i, w.rfc)
		}
	}
	for _, m := range []Modes{0, ModeUnauthenticated | ModeEncrypted, 1 << 10, 1 << 31} {
		if bit, rfc, ok := m.Definition(); ok || bit != 0 || rfc != 0 {
			t.Errorf("%v.Definition() = %d, %d, %v, want none", m, bit, rfc, ok)
		}
	}
}
