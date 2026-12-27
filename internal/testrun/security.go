package testrun

import (
	"errors"
	"fmt"
	"slices"

	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/control/keystore"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// securityModes are the security modes of TWAMP-Control that a test can use,
// in the order of their bits. Their names are those of the configuration.
//
//declscope:shared // negotiation.go and capabilities.go list them
var securityModes = []wire.SecurityMode{
	wire.SecurityUnauthenticated, wire.SecurityAuthenticated, wire.SecurityEncrypted, wire.SecurityMixed,
}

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
	s := testSecret{modes: wire.ModeUnauthenticated}
	if p.Security == "" || p.Security == wire.SecurityUnauthenticated.String() {
		return s, nil
	}
	i := slices.IndexFunc(securityModes, func(m wire.SecurityMode) bool { return m.String() == p.Security })
	if i < 0 {
		return testSecret{}, fmt.Errorf("security %q is not unauthenticated, authenticated, encrypted or mixed", p.Security)
	}
	s.modes = securityModes[i].Mode()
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

// stampKey returns the key of a STAMP test that is authenticated or has an
// HMAC TLV, and nil for the others.
//
//declscope:shared // NewPlan resolves every Light test's key with it
func stampKey(p config.TestParams, keys keystore.Store) ([]byte, error) {
	if !p.STAMPProtected() {
		return nil, nil
	}
	if keys == nil {
		return nil, errors.New("the integrity protection of STAMP needs sender.keys_file")
	}
	key, ok := keys.Passphrase(p.KeyID)
	if !ok {
		return nil, fmt.Errorf("key_id %q is not in sender.keys_file", p.KeyID)
	}
	return key, nil
}

// CheckSecurity reports whether keys hold what p needs of them.
func CheckSecurity(p config.TestParams, keys keystore.Store) error {
	if p.Mode == "light" {
		_, err := stampKey(p, keys)
		return err
	}
	_, err := testSecurity(p, keys)
	return err
}
