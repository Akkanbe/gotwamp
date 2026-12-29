package daemon

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/control/keystore"
	"github.com/Akkanbe/gotwamp/internal/reflector"
	"github.com/Akkanbe/gotwamp/internal/testrun"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// keyStores are the shared secrets of the authenticated, encrypted and
// mixed modes and of STAMP (perfSONAR pfs files), read once at startup: a
// changed file takes a restart, as sender.keys_file and the reflector section
// are listed in config.Diff's Restart.
//
//declscope:shared // Start reads them for the sender service and the control server
type keyStores struct {
	// sender is sender.keys_file; nil without one.
	sender keystore.Store
	// reflector is reflector.control.keys_file; nil without one.
	reflector keystore.Store
	// stamp is reflector.light.stamp_keys_file.
	stamp reflector.STAMPKeys
}

// loadKeys reads the keys files of cfg and checks that sender.defaults
// names a key that exists. A failure is a configuration error; it never
// shows a passphrase.
//
//declscope:shared // Start reads the keys with it
func loadKeys(cfg *config.Config) (keyStores, error) {
	var ks keyStores
	if path := cfg.Sender.KeysFile; path != "" {
		m, err := keystore.LoadPFS(path)
		if err != nil {
			return ks, fmt.Errorf("sender.keys_file: %w", err)
		}
		ks.sender = m
	}
	if path := cfg.Reflector.Control.KeysFile; path != "" && cfg.Reflector.Enabled {
		m, err := keystore.LoadPFS(path)
		if err != nil {
			return ks, fmt.Errorf("reflector.control.keys_file: %w", err)
		}
		ks.reflector = m
	}
	if l := cfg.Reflector.Light; l.STAMPKeysFile != "" && l.STAMP && cfg.Reflector.Enabled {
		m, err := keystore.LoadPFS(l.STAMPKeysFile)
		if err == nil {
			ks.stamp, err = stampKeys(m)
		}
		if err != nil {
			return ks, fmt.Errorf("reflector.light.stamp_keys_file: %w", err)
		}
	}
	return ks, checkDefaultKey(cfg, ks.sender)
}

// checkDefaultKey checks that keys hold the key of sender.defaults.
//
//declscope:shared // a reload checks its new defaults too
func checkDefaultKey(cfg *config.Config, keys keystore.Store) error {
	if err := testrun.CheckSecurity(cfg.Sender.Defaults.Profiled(), keys); err != nil {
		return fmt.Errorf("sender.defaults: %w", err)
	}
	return nil
}

// checkSessionKeys checks that keys hold the keys of the monitoring sessions.
//
//declscope:shared // a reload tells a missing key from other errors of a session with it
func checkSessionKeys(cfg *config.Config, keys keystore.Store) error {
	for _, s := range cfg.Sender.Sessions {
		if err := testrun.CheckSecurity(s.TestParams, keys); err != nil {
			return fmt.Errorf("session %s: %w", s.Name, err)
		}
	}
	return nil
}

// stampKeys reads the identities of a keys file as those of STAMP sessions:
// an SSID in decimal, or default. An error does not quote the identity: when
// the columns are swapped, it is the key.
func stampKeys(m keystore.Map) (reflector.STAMPKeys, error) {
	keys := reflector.STAMPKeys{BySSID: map[uint16][]byte{}}
	for id, key := range m {
		if id == "default" {
			keys.Default = key
			continue
		}
		ssid, err := strconv.ParseUint(id, 10, 16)
		if err != nil || ssid == 0 || strconv.FormatUint(ssid, 10) != id {
			return reflector.STAMPKeys{}, errors.New(`an identity (first column) is neither "default" nor an SSID, 1 to 65535 in decimal`)
		}
		keys.BySSID[uint16(ssid)] = key
	}
	if len(m) == 0 {
		return keys, errors.New("holds no key")
	}
	return keys, nil
}

// offeredModes converts reflector.control.modes.
//
//declscope:shared // the control server offers them
func offeredModes(c config.ControlServer) wire.Modes {
	var m wire.Modes
	for _, name := range c.OfferedModes() {
		switch name {
		case "unauthenticated":
			m |= wire.ModeUnauthenticated
		case "authenticated":
			m |= wire.ModeAuthenticated
		case "encrypted":
			m |= wire.ModeEncrypted
		case "mixed":
			m |= wire.ModeMixed
		}
	}
	return m
}
