package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
)

// short are the flags of a short test.
var short = []string{"-c", "2", "-i", "10ms", "-L", "500ms"}

// TestPingSTAMPAuthenticated: the flags of the integrity protection of STAMP,
// from a ping without gotwampd to the reflector of one.
func TestPingSTAMPAuthenticated(t *testing.T) {
	const key = "c0ffee00c0ffee00c0ffee00c0ffee00"
	keys := filepath.Join(t.TempDir(), "keys")
	if err := os.WriteFile(keys, []byte("default "+key+"\nother 01\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	reflKeys := filepath.Join(t.TempDir(), "keys")
	if err := os.WriteFile(reflKeys, []byte("default "+key+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, authenticated := range []bool{true, false} {
		p := startPeer(t, func(c *config.Config) {
			c.Reflector.Light.STAMP, c.Reflector.Light.STAMPKeysFile, c.Reflector.Light.STAMPAuthenticated = true, reflKeys, authenticated
		})
		ping := func(args ...string) outcome {
			return gotwamp(t.Context(), nil, nil, slices.Concat([]string{"ping", "--direct", "--light", "--stamp", "--keys-file", keys, "-r", fmt.Sprint(p.light.Port())}, short, args, []string{"127.0.0.1"})...)
		}
		protect := "--stamp-hmac-tlv"
		if authenticated {
			protect = "--stamp-authenticated"
		}
		o := ping(protect, "--key-id", "default", "--stamp-tlv", "class_of_service")
		if o.code != ExitOK || !strings.Contains(o.stdout, "stamp hmac: answered by 2 of 2 replies\n") ||
			strings.Contains(o.stdout, "stamp: authenticated mode\n") != authenticated {
			t.Errorf("%s: exit %d\n%s%s", protect, o.code, o.stdout, o.stderr)
		}
		o = ping(protect, "--key-id", "other", "--stamp-tlv", "class_of_service")
		if authenticated && !strings.Contains(o.stdout, "2 sent, 2 lost") ||
			!authenticated && !strings.Contains(o.stdout, "stamp hmac: answered by 0 of 2 replies, 2 not verified\n") {
			t.Errorf("%s with another key: exit %d\n%s%s", protect, o.code, o.stdout, o.stderr)
		}
		if strings.Contains(o.stdout+o.stderr, key) {
			t.Errorf("the key is shown:\n%s%s", o.stdout, o.stderr)
		}
	}
}

// TestPingZeroSSID: a TWAMP Light reflector knows no SSID.
func TestPingZeroSSID(t *testing.T) {
	p := startPeer(t, func(*config.Config) {})
	for _, tc := range []struct {
		behavior string
		code     int
		want     string
	}{
		{"continue", ExitOK, "stamp ssid: 2 of 2 replies did not return it\n"},
		{"stop", ExitProtocol, "the reflector returned SSID 0"},
	} {
		o := gotwamp(t.Context(), nil, nil, slices.Concat([]string{"ping", "--direct", "--light", "--stamp", "--ssid", "7", "--stamp-zero-ssid", tc.behavior, "-r", fmt.Sprint(p.light.Port())}, short, []string{"127.0.0.1"})...)
		if o.code != tc.code || !strings.Contains(o.stdout+o.stderr, tc.want) {
			t.Errorf("%s: exit %d\n%s%s", tc.behavior, o.code, o.stdout, o.stderr)
		}
	}
}

// The summary of a monitoring session that stopped: a Light run has no control
// connection that could have failed.
func TestInvalidLightSummary(t *testing.T) {
	sum := &gotwampv1.RunSummary{Invalid: true, Spec: &gotwampv1.TestSpec{Mode: gotwampv1.Mode_MODE_LIGHT}}
	if got := summaryText("x", sum); !strings.Contains(got, "(invalid: the run failed)") {
		t.Errorf("%s", got)
	}
}

func TestSTAMPProtectionUsage(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--light", "--stamp", "--key-id", "a"}, "test.key_id: a TWAMP Light test uses a key only with stamp_authenticated or stamp_hmac_tlv"},
		{[]string{"--full", "--stamp-hmac-tlv"}, "--stamp-hmac-tlv applies to TWAMP Light"},
		{[]string{"--light", "--stamp", "--stamp-zero-ssid", "wait"}, `--stamp-zero-ssid: "wait" is not continue or stop`},
		{[]string{"--light", "--stamp", "--stamp-authenticated", "--key-id", "a"}, "--stamp-authenticated with --direct needs --keys-file"},
		{[]string{"--light", "--stamp", "--stamp-tlv", "hmac"}, `"hmac" is not location`},
		{[]string{"--light", "--security", "auth"}, "--stamp-authenticated is the authenticated mode of STAMP"},
	} {
		o := gotwamp(t.Context(), nil, nil, slices.Concat([]string{"ping", "--direct"}, tc.args, []string{"127.0.0.1"})...)
		if o.code != ExitUsage || !strings.Contains(o.stderr, tc.want) {
			t.Errorf("%v: exit %d, %s", tc.args, o.code, o.stderr)
		}
	}
}

// TestSessionFileSTAMPProtection: the keys of a session file.
func TestSessionFileSTAMPProtection(t *testing.T) {
	h := newHarness(t)
	file := filepath.Join(t.TempDir(), "session.yaml")
	add := func(zero string) (int, string) {
		body := "name: a\ntarget: 192.0.2.1\nmode: light\nstamp: true\nkey_id: k\nstamp_authenticated: true\nstamp_hmac_tlv: false\nstamp_zero_ssid: " + zero +
			"\nschedule: {type: periodic, frequency: 60s}\n"
		if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		code, _, stderr := h.run(t.Context(), "session", "add", "-f", file)
		return code, stderr
	}
	if code, stderr := add("stop"); code != ExitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	s := h.fake.last("CreateSession").(*gotwampv1.CreateSessionRequest).GetSpec().GetSpec()
	if s.GetKeyId() != "k" || !s.GetStampAuthenticated() || s.StampHmacTlv == nil || s.GetStampHmacTlv() || s.GetStampZeroSsid() != gotwampv1.StampZeroSsid_STAMP_ZERO_SSID_STOP {
		t.Errorf("spec %v", s)
	}
	if code, stderr := add("wait"); code == ExitOK || !strings.Contains(stderr, `stamp_zero_ssid: "wait" is not continue or stop`) {
		t.Errorf("exit %d: %s", code, stderr)
	}
}
