//declscope:namespace security

package testrun

import (
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/control/keystore"
	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// TestSTAMPKey: the key of a STAMP test, its lookup and where it goes.
func TestSTAMPKey(t *testing.T) {
	keys := keystore.Map{"alice": []byte("the key of alice")}
	light := func(set func(*gotwampv1.TestSpec)) *gotwampv1.TestSpec {
		s := &gotwampv1.TestSpec{Target: "h", Mode: gotwampv1.Mode_MODE_LIGHT, Stamp: proto.Bool(true), KeyId: "alice", StampAuthenticated: proto.Bool(true)}
		set(s)
		return s
	}
	cfg := config.Default()
	for _, tc := range []struct {
		name string
		keys keystore.Store
		spec *gotwampv1.TestSpec
		want string // of the error; empty: valid
	}{
		{"authenticated", keys, light(func(*gotwampv1.TestSpec) {}), ""},
		{"hmac tlv", keys, light(func(s *gotwampv1.TestSpec) { s.StampAuthenticated, s.StampHmacTlv = nil, proto.Bool(true) }), ""},
		{"no keys file", nil, light(func(*gotwampv1.TestSpec) {}), "needs sender.keys_file"},
		{"unknown key", keys, light(func(s *gotwampv1.TestSpec) { s.KeyId = "bob" }), `key_id "bob" is not in sender.keys_file`},
		{"no key", keys, light(func(s *gotwampv1.TestSpec) { s.KeyId = "" }), "key_id: is required with stamp_authenticated"},
		{"no stamp", keys, light(func(s *gotwampv1.TestSpec) { s.Stamp = nil }), "stamp_authenticated: needs stamp"},
		{"mode of TWAMP", keys, light(func(s *gotwampv1.TestSpec) { s.Security = gotwampv1.SecurityMode_SECURITY_MODE_AUTHENTICATED }), "stamp_authenticated asks for"},
		{"full by default", keys, light(func(s *gotwampv1.TestSpec) { s.Mode = 0 }), "stamp, stamp_authenticated: applies to TWAMP Light only"},
	} {
		plan, p, err := checkRequest(cfg, tc.keys, tc.spec)
		if tc.want != "" {
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("%s: %v, want an error with %q", tc.name, err, tc.want)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if c := plan.Test; string(c.STAMPKey) != "the key of alice" || c.STAMPAuthenticated != tc.spec.GetStampAuthenticated() || c.STAMPTLVs.HMAC != tc.spec.GetStampHmacTlv() {
			t.Errorf("%s: %+v", tc.name, c)
		}
		// What is reported names the key and does not hold it.
		if text := SpecProto("h", "", "", p).String(); !strings.Contains(text, "alice") || strings.Contains(text, "the key") {
			t.Errorf("%s: %s", tc.name, text)
		}
	}
	// A Light default of the mode takes the key of a request.
	cfg.Sender.Defaults.Mode, cfg.Sender.Defaults.STAMP, cfg.Sender.Defaults.STAMPAuthenticated = "light", true, true
	if _, _, err := checkRequest(cfg, keys, &gotwampv1.TestSpec{Target: "h", KeyId: "alice"}); err != nil {
		t.Error(err)
	}
	// So does a request that names the mode too: the protection it
	// inherits uses the key.
	if _, p, err := checkRequest(cfg, keys, &gotwampv1.TestSpec{Target: "h", Mode: gotwampv1.Mode_MODE_LIGHT, KeyId: "alice"}); err != nil || p.KeyID != "alice" {
		t.Errorf("a Light request with a key under protected defaults: key_id %q, %v", p.KeyID, err)
	}
	if err := CheckSecurity(cfg.Sender.Defaults, keys); err == nil {
		t.Error("sender.defaults without a key are accepted")
	}
	// Without a protection to use it, the key of a Light request is refused:
	// the test would run unprotected and name a key.
	_, _, err := checkRequest(config.Default(), keys, &gotwampv1.TestSpec{Target: "h", Mode: gotwampv1.Mode_MODE_LIGHT, KeyId: "alice"})
	if want := "test.key_id: a TWAMP Light test uses a key only with stamp_authenticated or stamp_hmac_tlv"; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("a Light request with a key and no protection: %v, want %q", err, want)
	}
}

func TestSTAMPHeaderSizeProtected(t *testing.T) {
	location := []gotwampv1.StampTlv{gotwampv1.StampTlv_STAMP_TLV_LOCATION}
	for _, tc := range []struct {
		spec *gotwampv1.TestSpec
		want int
	}{
		{&gotwampv1.TestSpec{StampAuthenticated: proto.Bool(true)}, wire.STAMPAuthBaseSize},
		{&gotwampv1.TestSpec{StampAuthenticated: proto.Bool(true), StampTlvs: location}, wire.STAMPAuthBaseSize + 60 + 20},
		{&gotwampv1.TestSpec{StampHmacTlv: proto.Bool(true)}, wire.STAMPBaseSize + 20},
	} {
		if got := STAMPHeaderSize(tc.spec); got != tc.want {
			t.Errorf("%v: %d octets, want %d", tc.spec, got, tc.want)
		}
	}
}
