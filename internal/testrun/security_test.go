package testrun

import (
	"strings"
	"testing"

	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/control/keystore"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// TestTestSecurity: a mode with a secret takes it from the keys, and what is
// missing is named by its configuration key.
func TestTestSecurity(t *testing.T) {
	keys := keystore.Map{"alice": []byte("secret")}
	for _, tc := range []struct {
		security, keyID string
		keys            keystore.Store
		modes           wire.Modes
		err             string // substring; empty for none
	}{
		{"", "", nil, wire.ModeUnauthenticated, ""},
		{"unauthenticated", "alice", keys, wire.ModeUnauthenticated, ""},
		{"authenticated", "alice", keys, wire.ModeAuthenticated, ""},
		{"encrypted", "alice", keys, wire.ModeEncrypted, ""},
		{"mixed", "alice", keys, wire.ModeMixed, ""},
		{"secret", "alice", keys, 0, `security "secret" is not`},
		{"encrypted", "alice", nil, 0, "security encrypted needs sender.keys_file"},
		{"mixed", "bob", keys, 0, `key_id "bob" is not in sender.keys_file`},
	} {
		p := config.TestParams{Security: tc.security, KeyID: tc.keyID}
		s, err := testSecurity(p, tc.keys)
		if cerr := CheckSecurity(p, tc.keys); (cerr == nil) != (err == nil) {
			t.Errorf("%+v: CheckSecurity = %v, testSecurity = %v", tc, cerr, err)
		}
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("%s with key %q: %v, want an error with %q", tc.security, tc.keyID, err, tc.err)
			}
			continue
		}
		if err != nil || s.modes != tc.modes {
			t.Errorf("%s: modes %v, %v; want %v", tc.security, s.modes, err, tc.modes)
		}
		// The secret goes only with the modes that use it.
		wantID, wantPass := "", ""
		if tc.modes != wire.ModeUnauthenticated {
			wantID, wantPass = "alice", "secret"
		}
		if s.keyID != wantID || string(s.passphrase) != wantPass {
			t.Errorf("%s: key %q with passphrase %q, want %q with %q", tc.security, s.keyID, s.passphrase, wantID, wantPass)
		}
	}
}
