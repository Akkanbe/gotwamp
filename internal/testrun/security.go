package testrun

import (
	"fmt"

	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/control/keystore"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// testSecret is the TWAMP-Control security of a Full test: the mode to ask
// for and, but for unauthenticated, the shared secret.
//
//declscope:shared // NewPlan puts it into the Full configuration
type testSecret struct {
	modes      wire.Modes
	keyID      string
	passphrase []byte
}

// testSecurity resolves the security of a Full test against the sender's
// keys.
//
//declscope:shared // NewPlan resolves every Full test's security with it
func testSecurity(p config.TestParams, keys keystore.Store) (testSecret, error) {
	var s testSecret
	switch p.Security {
	case "", "unauthenticated":
		s.modes = wire.ModeUnauthenticated
		return s, nil
	case "authenticated":
		s.modes = wire.ModeAuthenticated
	case "encrypted":
		s.modes = wire.ModeEncrypted
	case "mixed":
		s.modes = wire.ModeMixed
	default:
		return s, fmt.Errorf("security %q is not unauthenticated, authenticated, encrypted or mixed", p.Security)
	}
	if keys == nil {
		return s, fmt.Errorf("security %s needs sender.keys_file", p.Security)
	}
	pass, ok := keys.Passphrase(p.KeyID)
	if !ok {
		return s, fmt.Errorf("key_id %q is not in sender.keys_file", p.KeyID)
	}
	s.keyID, s.passphrase = p.KeyID, pass
	return s, nil
}

// CheckSecurity reports whether keys hold what the security mode of p needs.
func CheckSecurity(p config.TestParams, keys keystore.Store) error {
	_, err := testSecurity(p, keys)
	return err
}
