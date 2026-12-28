//declscope:namespace keys

package daemon

import (
	"fmt"
	"maps"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
)

// stampKeyHex is the key of the default identity, and of the sender's alice.
const stampKeyHex = "c0ffee00c0ffee00c0ffee00c0ffee00"

// startSTAMP starts a gotwampd whose sender and Light reflector have STAMP
// keys.
func startSTAMP(t *testing.T, authenticated bool) *running {
	t.Helper()
	dir := t.TempDir()
	sender, refl := filepath.Join(dir, "sender.pfs"), filepath.Join(dir, "stamp.pfs")
	writeFile(t, sender, "alice "+stampKeyHex+"\nbob 0b0b\n")
	writeFile(t, refl, "default "+stampKeyHex+"\n7 0b0b\n")
	c := testConfig(t)
	c.Sender.KeysFile = sender
	c.Reflector.Light.STAMP, c.Reflector.Light.STAMPAuthenticated, c.Reflector.Light.STAMPKeysFile = true, authenticated, refl
	return start(t, c, Options{})
}

// TestRunTestSTAMPAuthenticated: STAMP tests in the authenticated mode, from
// the daemon's sender to its own Light reflector.
func TestRunTestSTAMPAuthenticated(t *testing.T) {
	t.Parallel()
	r := startSTAMP(t, true)
	defer r.stop(t)
	var seen strings.Builder
	for _, tc := range []struct {
		name     string
		ssid     uint32
		key      string
		plain    bool
		received uint32
	}{
		{"default key", 0, "alice", false, 3},
		{"default key and SSID", 9, "alice", false, 3},
		{"key of the SSID", 7, "bob", false, 3},
		{"key of another SSID", 9, "bob", false, 0},
		{"unauthenticated", 0, "", true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := lightSpec(r.d.LightAddrs()[0], 3)
			if tc.received == 0 { // the run takes the whole timeout
				spec.Timeout = durationpb.New(300 * time.Millisecond)
			}
			spec.Stamp, spec.Ssid, spec.KeyId, spec.StampAuthenticated = proto.Bool(true), &tc.ssid, tc.key, proto.Bool(!tc.plain)
			spec.StampTlvs = []gotwampv1.StampTlv{gotwampv1.StampTlv_STAMP_TLV_LOCATION}
			stream, err := gotwampv1.NewSenderServiceClient(r.conn).RunTest(t.Context(), &gotwampv1.RunTestRequest{Spec: spec})
			if err != nil {
				t.Fatal(err)
			}
			evs := collect(t, stream)
			fmt.Fprintln(&seen, evs)
			sum := evs[len(evs)-1].GetSummary()
			if s := sum.GetStamp(); sum.GetReceived() != tc.received || s.GetAuthenticated() == tc.plain {
				t.Errorf("received %d, stamp %v", sum.GetReceived(), s)
			}
			if tc.received == 0 {
				return
			}
			var tlvs []gotwampv1.StampTlv
			for _, n := range sum.GetStamp().GetTlvs() {
				if n.GetAnswered() == 3 {
					tlvs = append(tlvs, n.GetTlv())
				}
			}
			if len(tlvs) != 3 || tlvs[1] != gotwampv1.StampTlv_STAMP_TLV_HMAC {
				t.Errorf("TLVs answered: %v", tlvs)
			}
		})
	}
	st, err := gotwampv1.NewReflectorServiceClient(r.conn).GetReflectorStatus(t.Context(), &gotwampv1.GetReflectorStatusRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(fmt.Sprint(st), "reason:DROP_REASON_AUTH") {
		t.Errorf("no drops of failed packets in %v", st)
	}
	caps, err := gotwampv1.NewDaemonServiceClient(r.conn).GetCapabilities(t.Context(), &gotwampv1.GetCapabilitiesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if s := caps.GetCapabilities().GetStamp(); !s.GetAuthenticated() || s.GetReflectorTlvs()[len(s.GetReflectorTlvs())-1] != gotwampv1.StampTlv_STAMP_TLV_HMAC {
		t.Errorf("capabilities %v", s)
	}
	// Neither what the tests report nor the log holds a key.
	for _, text := range []string{seen.String(), r.logs.String(), fmt.Sprint(st, caps)} {
		if strings.Contains(strings.ToLower(text), stampKeyHex) || strings.Contains(text, `\xc0\xff\xee`) || strings.Contains(text, "192 255 238") {
			t.Errorf("a key in %s", text)
		}
	}
}

// TestSTAMPKeysFile: the identities of reflector.light.stamp_keys_file.
func TestSTAMPKeysFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys")
	load := func(body string) (keyStores, error) {
		writeFile(t, path, body)
		c := testConfig(t)
		c.Reflector.Light.STAMP, c.Reflector.Light.STAMPKeysFile = true, path
		return loadKeys(c)
	}
	ks, err := load("default 01\n7 02\n65535 03 # the last\n")
	if err != nil || string(ks.stamp.Default) != "\x01" || !maps.EqualFunc(ks.stamp.BySSID, map[uint16]string{7: "\x02", 65535: "\x03"},
		func(a []byte, b string) bool { return string(a) == b }) {
		t.Errorf("%+v, %v", ks.stamp, err)
	}
	for _, body := range []string{"", "0 01\n", "65536 01\n", "07 01\n", "+7 01\n", "Default 01\n", "deadbeef 07\n"} {
		_, err := load(body)
		if err == nil || !strings.Contains(err.Error(), "reflector.light.stamp_keys_file: ") {
			t.Errorf("%q: %v", body, err)
		} else if strings.Contains(err.Error(), "deadbeef") {
			// With the columns swapped it is the key.
			t.Errorf("the error quotes the identity: %v", err)
		}
	}
}

// TestSessionSSIDWarning: a session of the API with the SSID of another one is
// accepted, and logged (RFC 8972 §3).
func TestSessionSSIDWarning(t *testing.T) {
	c := testConfig(t)
	r := start(t, c, Options{})
	defer r.stop(t)
	client := gotwampv1.NewSenderServiceClient(r.conn)
	add := func(name string, ssid uint32) {
		t.Helper()
		ps := sessionSpecProto(config.Session{Name: name, Target: "127.0.0.1", Schedule: config.Schedule{Type: "periodic", Frequency: 3600e9, Jitter: 3600e9}, TestParams: c.Sender.Defaults})
		ps.Spec = lightSpec(r.d.LightAddrs()[0], 3)
		ps.Spec.Stamp, ps.Spec.Ssid = proto.Bool(true), &ssid
		if _, err := client.CreateSession(t.Context(), &gotwampv1.CreateSessionRequest{Spec: ps}); err != nil {
			t.Fatal(err)
		}
	}
	const warning = "two STAMP sessions have the same SSID"
	add("a", 7)
	add("b", 8)
	add("c", 0)
	add("d", 0)
	if strings.Contains(r.logs.String(), warning) {
		t.Errorf("a warning without cause:\n%s", r.logs)
	}
	add("e", 7)
	if !strings.Contains(r.logs.String(), warning) {
		t.Errorf("no warning in\n%s", r.logs)
	}
}
