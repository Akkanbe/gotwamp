//declscope:namespace validate

package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSTAMPProtection: what the tests of a file resolve to when STAMP is
// authenticated or has an HMAC TLV, next to the security of TWAMP Full.
func TestSTAMPProtection(t *testing.T) {
	c, err := Parse([]byte(`
sender:
  enabled: true
  keys_file: /keys
  defaults: {security: authenticated, key_id: alice}
  sessions:
    - {name: inherited, target: x, mode: light, stamp: true, stamp_authenticated: true, schedule: {frequency: 1m}}
    - {name: own, target: x, mode: light, stamp: true, stamp_hmac_tlv: true, key_id: bob, schedule: {frequency: 1m}}
    - {name: plain, target: x, mode: light, stamp: true, ssid: 7, stamp_zero_ssid: stop, schedule: {frequency: 1m}}
    - {name: full, target: x, schedule: {frequency: 1m}}
`))
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []struct {
		security, key   string
		protected, hmac bool
		size            int
	}{
		{"unauthenticated", "alice", true, false, 112},
		{"unauthenticated", "bob", true, true, 64},
		{"unauthenticated", "", false, false, 44},
		{"authenticated", "alice", false, false, 44},
	} {
		p := &c.Sender.Sessions[i].TestParams
		if p.Security != want.security || p.KeyID != want.key || p.STAMPProtected() != want.protected || p.STAMPHMAC() != want.hmac || stampPacketSize(p) != want.size {
			t.Errorf("%s: security %s, key %q, protected %v, hmac %v, %d octets", c.Sender.Sessions[i].Name,
				p.Security, p.KeyID, p.STAMPProtected(), p.STAMPHMAC(), stampPacketSize(p))
		}
	}
	// The authenticated mode adds the HMAC TLV by itself.
	p := TestParams{STAMP: true, STAMPAuthenticated: true, STAMPTLVs: []string{"class_of_service"}}
	if !p.STAMPHMAC() || stampPacketSize(&p) != 112+8+20 {
		t.Errorf("authenticated with a TLV: hmac %v, %d octets", p.STAMPHMAC(), stampPacketSize(&p))
	}
}

// TestSTAMPOffDropsProtection: a test that turns STAMP off, and a Full one,
// do without the protection they inherit.
func TestSTAMPOffDropsProtection(t *testing.T) {
	c, err := Parse([]byte(`
sender:
  enabled: true
  keys_file: /keys
  defaults: {mode: light, stamp: true, stamp_authenticated: true, stamp_hmac_tlv: true, stamp_zero_ssid: stop, key_id: alice}
  sessions:
    - {name: twamp, target: x, stamp: false, schedule: {frequency: 1m}}
    - {name: full, target: x, mode: full, schedule: {frequency: 1m}}
`))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range c.Sender.Sessions {
		if s.STAMP || s.STAMPAuthenticated || s.STAMPHMACTLV || s.STAMPZeroSSID != "continue" || s.STAMPProtected() {
			t.Errorf("%s: %+v", s.Name, s.TestParams)
		}
	}
	if c.Sender.Sessions[0].KeyID != "" {
		t.Errorf("a TWAMP Light test with key %q", c.Sender.Sessions[0].KeyID)
	}
}

func TestSTAMPProtectionErrors(t *testing.T) {
	_, err := Parse([]byte(`
sender:
  enabled: true
  defaults: {mode: light, stamp: true, stamp_authenticated: true}
  sessions:
    - {name: a, target: x, stamp: false, stamp_hmac_tlv: true, schedule: {frequency: 1m}}
    - {name: b, target: x, stamp_authenticated: false, stamp_hmac_tlv: true, schedule: {frequency: 1m}}
    - {name: c, target: x, mode: full, stamp_zero_ssid: stop, schedule: {frequency: 1m}}
    - {name: d, target: x, stamp_zero_ssid: wait, schedule: {frequency: 1m}}
reflector: {light: {stamp_authenticated: true}}
`))
	if err == nil {
		t.Fatal("accepted")
	}
	for _, want := range []string{
		"sender.defaults.key_id: is required with stamp_authenticated",
		"sender.keys_file: is required with stamp_authenticated at sender.defaults",
		"sender.sessions[0].stamp_hmac_tlv: needs stamp",
		"sender.sessions[1].key_id: is required with stamp_hmac_tlv",
		"sender.keys_file: is required with stamp_hmac_tlv at sender.sessions[1]",
		"sender.sessions[2].stamp_zero_ssid: needs stamp",
		`sender.sessions[3].stamp_zero_ssid: "wait" is not one of`,
		"reflector.light.stamp_authenticated: needs stamp",
		"reflector.light.stamp_authenticated: needs stamp_keys_file",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("no %q in\n%v", want, err)
		}
	}
}

// TestSTAMPSSIDWarning: "An implementation MUST NOT assign the same
// identifier to different STAMP test sessions" (RFC 8972 §3).
func TestSTAMPSSIDWarning(t *testing.T) {
	c, err := Parse([]byte(`
sender:
  enabled: true
  defaults: {mode: light, stamp: true}
  sessions:
    - {name: a, target: x, ssid: 7, schedule: {frequency: 1m}}
    - {name: b, target: x, schedule: {frequency: 1m}}
    - {name: c, target: x, schedule: {frequency: 1m}}
    - {name: d, target: y, ssid: 7, schedule: {frequency: 1m}}
    - {name: e, target: x, ssid: 8, schedule: {frequency: 1m}}
reflector: {light: {stamp_keys_file: /keys}}
`))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, w := range c.Warnings() {
		got = append(got, w.Path)
	}
	if strings.Join(got, " ") != "sender.sessions[3].ssid reflector.light.stamp_keys_file" {
		t.Errorf("warnings %v", c.Warnings())
	}
}

// TestSTAMPKeysFileMode: others than its owner must not read the keys.
func TestSTAMPKeysFileMode(t *testing.T) {
	dir := t.TempDir()
	keys, file := filepath.Join(dir, "keys"), filepath.Join(dir, "gotwampd.yaml")
	if err := os.WriteFile(keys, []byte("default 01\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("reflector: {light: {stamp: true, stamp_authenticated: true, stamp_keys_file: "+keys+"}}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(keys, 0o640); err != nil { //nolint:gosec // G302: the mode that Load refuses
		t.Fatal(err)
	}
	if _, err := Load(file); err == nil || !strings.Contains(err.Error(), "reflector.light.stamp_keys_file: ") {
		t.Errorf("a keys file that the group can read: %v", err)
	}
}
