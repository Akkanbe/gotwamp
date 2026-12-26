//declscope:namespace server

package server

import (
	"errors"
	"testing"

	"github.com/Akkanbe/gotwamp/internal/control/keystore"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// TestUnknownKeyIDDerives: an unknown KeyID costs the same key derivation as
// a wrong passphrase, so that timing does not tell which identities exist,
// and it fails even when the Token matches the stand-in passphrase.
func TestUnknownKeyIDDerives(t *testing.T) {
	s, err := New(Config{Modes: wire.SecurityModes, Keys: keystore.Map{"alice": []byte("secretpass")}},
		handlerFunc(func(SessionSpec) (Session, error) { return nil, errors.New("not used") }), nil)
	if err != nil {
		t.Fatal(err)
	}
	var counts []uint32
	s.deriveKey = func(pass []byte, salt [16]byte, count uint32) ([16]byte, error) {
		counts = append(counts, count)
		return wire.DeriveKey(pass, salt, count)
	}
	g := wire.ServerGreeting{Modes: wire.SecurityModes, Count: 2048, Salt: [16]byte{1}, Challenge: [16]byte{2}}
	for i, c := range []struct {
		name, id, pass string
		want           error
	}{
		{"known", "alice", "secretpass", nil},
		{"wrong passphrase", "alice", "wrong", errBadToken},
		{"unknown", "mallory", "wrong", errUnknownKeyID},
		{"unknown with the stand-in passphrase", "mallory", string(unknownKeyPassphrase), errUnknownKeyID},
	} {
		t.Run(c.name, func(t *testing.T) {
			key, err := wire.DeriveKey([]byte(c.pass), g.Salt, g.Count)
			if err != nil {
				t.Fatal(err)
			}
			setup := wire.SetUpResponse{
				Mode:     wire.ModeEncrypted,
				Token:    wire.EncryptToken(key, g.Challenge, wire.SessionKeys{AES: [16]byte{3}}),
				ClientIV: [16]byte{byte(i + 1)},
			}
			if setup.KeyID, err = wire.KeyID(c.id); err != nil {
				t.Fatal(err)
			}
			counts = nil
			keys, err := s.authenticate(&g, &setup)
			if !errors.Is(err, c.want) || (err != nil && keys != wire.SessionKeys{}) {
				t.Errorf("authenticate = %v, %v, want %v", keys, err, c.want)
			}
			if len(counts) != 1 || counts[0] != g.Count {
				t.Errorf("derivations with counts %v, want one with %d", counts, g.Count)
			}
		})
	}
}

// handlerFunc is a SessionHandler for tests that open no session.
type handlerFunc func(SessionSpec) (Session, error)

func (f handlerFunc) Open(spec SessionSpec) (Session, error) { return f(spec) }
