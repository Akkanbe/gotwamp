package cli

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
)

// lightByDefault are the settings of gotwampd with which a test that sets no
// mode is a TWAMP Light one, by the origin that the dry run names.
var lightByDefault = map[string]func(*config.Config){
	"profile twamp-light": func(c *config.Config) {
		c.Sender.Defaults.Profile = "twamp-light"
		c.Reflector.Light.Sequence = "copy_sender"
	},
	"sender.defaults of gotwampd": func(c *config.Config) { c.Sender.Defaults.Mode = "light" },
}

// quick are the flags of a short test.
var quick = []string{"-c", "2", "-i", "10ms", "-L", "500ms"}

// TestPingInheritedMode: a ping without --light, --full and --profile takes
// its mode from the peer profile of sender.defaults, else from its mode.
func TestPingInheritedMode(t *testing.T) {
	for origin, edit := range lightByDefault {
		t.Run(origin, func(t *testing.T) {
			p := startPeer(t, edit)
			ping := func(args ...string) outcome {
				return gotwamp(t.Context(), nil, nil, slices.Concat([]string{"ping", "--socket", p.socket}, quick, args, []string{"127.0.0.1"})...)
			}
			light := []string{"-r", fmt.Sprint(p.light.Port())}
			if o := ping(light...); o.code != ExitOK || !strings.HasPrefix(o.stdout, "TWAMP light ") || !strings.Contains(o.stdout, "2 sent, 0 lost") {
				t.Errorf("exit %d\n%s%s", o.code, o.stdout, o.stderr)
			}
			if o := ping("--dry-run"); o.code != ExitOK || !strings.Contains(strings.Join(strings.Fields(o.stdout), " "), " mode light "+origin+" ") {
				t.Errorf("dry run: exit %d, no mode from %q\n%s%s", o.code, origin, o.stdout, o.stderr)
			}
			if o := ping(append(light, "-M")...); o.code != ExitOK || !strings.Contains(o.stdout, "SENT\t2\n") || strings.Contains(o.stdout, "SID\t") {
				t.Errorf("-M: exit %d\n%s%s", o.code, o.stdout, o.stderr)
			}
			// The same test, stored as a session.
			o := gotwamp(t.Context(), nil, nil, slices.Concat([]string{"session", "add", "a", "--socket", p.socket, "--target", "127.0.0.1", "--frequency", "60s"}, quick, light)...)
			if o.code != ExitOK || !strings.Contains(o.stdout, "(light)") {
				t.Errorf("session add: exit %d\n%s%s", o.code, o.stdout, o.stderr)
			}
			// Without gotwampd, the built-in default applies.
			o = gotwamp(t.Context(), nil, nil, "ping", "--direct", "--dry-run", "127.0.0.1")
			if text := strings.Join(strings.Fields(o.stdout), " "); o.code != ExitOK || !strings.Contains(text, " mode full default ") {
				t.Errorf("--direct: exit %d\n%s%s", o.code, o.stdout, o.stderr)
			}
		})
	}
}

// TestPingFull: --full comes before the mode of sender.defaults, and before
// nothing else: a peer profile for Light refuses it.
func TestPingFull(t *testing.T) {
	p := startPeer(t, lightByDefault["sender.defaults of gotwampd"])
	for _, way := range [][]string{{"--socket", p.socket}, {"--direct"}} {
		args := slices.Concat([]string{"ping", "--full", "-p", fmt.Sprint(p.control.Port())}, way, quick, []string{"127.0.0.1"})
		if o := gotwamp(t.Context(), nil, nil, args...); o.code != ExitOK || !strings.HasPrefix(o.stdout, "TWAMP full ") {
			t.Errorf("%v: exit %d\n%s%s", args, o.code, o.stdout, o.stderr)
		}
		o := gotwamp(t.Context(), nil, nil, append(args, "--dry-run")...)
		if text := strings.Join(strings.Fields(o.stdout), " "); !strings.Contains(text, " mode full command line ") {
			t.Errorf("%v: dry run: exit %d\n%s%s", args, o.code, o.stdout, o.stderr)
		}
	}
	// "" drops the profile, not the mode of sender.defaults.
	if o := gotwamp(t.Context(), nil, nil, "ping", "--socket", p.socket, "--dry-run", "--output", "json", "--profile", "", "h"); !strings.Contains(o.stdout, `"MODE_LIGHT"`) {
		t.Errorf("--profile \"\": exit %d\n%s%s", o.code, o.stdout, o.stderr)
	}
}

// TestPingInheritedStamp: STAMP needs no --light where the test is Light, and
// --ssid no --stamp where the defaults have it.
func TestPingInheritedStamp(t *testing.T) {
	stamp := func(edit func(*config.Config)) func(*config.Config) {
		return func(c *config.Config) {
			c.Reflector.Light.STAMP = true
			edit(c)
		}
	}
	for name, tc := range map[string]struct {
		edit func(*config.Config)
		args []string
	}{
		"mode":         {func(c *config.Config) { c.Sender.Defaults.Mode = "light" }, []string{"--stamp", "--ssid", "7"}},
		"stamp":        {func(c *config.Config) { c.Sender.Defaults.Mode, c.Sender.Defaults.STAMP = "light", true }, []string{"--ssid", "7"}},
		"with --light": {func(c *config.Config) { c.Sender.Defaults.Mode, c.Sender.Defaults.STAMP = "light", true }, []string{"--light", "--ssid", "7"}},
	} {
		p := startPeer(t, stamp(tc.edit))
		o := gotwamp(t.Context(), nil, nil, slices.Concat([]string{"ping", "--socket", p.socket, "--output", "jsonl", "-r", fmt.Sprint(p.light.Port())}, quick, tc.args, []string{"127.0.0.1"})...)
		first, _, _ := strings.Cut(o.stdout, "\n")
		ev := &gotwampv1.TestEvent{}
		if err := protojson.Unmarshal([]byte(first), ev); err != nil || o.code != ExitOK {
			t.Fatalf("%s: exit %d, %v\n%s%s", name, o.code, err, o.stdout, o.stderr)
		}
		if s := ev.GetStarted().GetSpec(); s.GetMode() != gotwampv1.Mode_MODE_LIGHT || !s.GetStamp() || s.GetSsid() != 7 {
			t.Errorf("%s: the run has %v", name, s)
		}
	}
}

// TestPingModeRefusals: a flag of the mode that the test does not have is
// refused with the exit status of a wrong flag, wherever the mode comes from,
// and nothing is sent.
func TestPingModeRefusals(t *testing.T) {
	w := newTripwire(t)
	port := fmt.Sprint(w.port)
	full := startPeer(t, nil)
	profile := startPeer(t, lightByDefault["profile twamp-light"])
	light := startPeer(t, lightByDefault["sender.defaults of gotwampd"])

	const byDefaults, byProfile = "the defaults make it TWAMP Light: set mode full (--full)", `profile twamp-light makes it TWAMP Light: set mode full and no profile (--full --profile "")`
	type refusal struct {
		way, args []string
		want      []string
	}
	var cases []refusal
	for origin, p := range map[string]*peer{byDefaults: light, byProfile: profile} {
		way := []string{"--socket", p.socket}
		for name, args := range map[string][]string{
			"control_port":         {"-p", port},
			"security, key_id":     {"--security", "encrypted", "--key-id", "alice"},
			"key_id":               {"--key-id", "alice"},
			"max_pbkdf2_count":     {"--max-pbkdf2-count", "65536"},
			"extensions":           {"--isc", "--symmetrical"},
			"require_extensions":   {"--require-extension", "symmetrical_size"},
			"octets_to_reflect":    {"--reflect-octets", "0xbeef"},
			"padding_to_reflect":   {"--padding-to-reflect", "8"},
			"control_port, key_id": {"-p", "862", "--key-id", "alice"},
		} {
			cases = append(cases, refusal{way, args, []string{name + ": applies to TWAMP Full only", origin}})
		}
	}
	direct, daemon := []string{"--direct", "--keys-file", full.keysFile}, []string{"--socket", full.socket}
	for _, way := range [][]string{direct, daemon} {
		cases = append(
			cases,
			refusal{way, []string{"--stamp"}, []string{"stamp: applies to TWAMP Light only", "set mode light (--light)"}},
			refusal{way, []string{"--ssid", "7"}, []string{"ssid: applies to TWAMP Light only"}},
			refusal{way, []string{"--light", "--ssid", "7"}, []string{"ssid: needs stamp"}},
			refusal{way, []string{"--profile", "twamp-light", "-p", port}, []string{"control_port: applies to TWAMP Full only", byProfile, "receiver_port (--port)"}},
			refusal{way, []string{"--full", "--profile", "twamp-light"}, []string{"mode: full conflicts with profile twamp-light", "for mode light"}},
			refusal{way, []string{"--full", "--stamp"}, []string{"--stamp applies to TWAMP Light"}},
			refusal{way, []string{"--full", "--ssid", "7"}, []string{"--ssid applies to TWAMP Light"}},
			refusal{way, []string{"--full", "--light"}, []string{"--light and --full exclude each other"}},
			refusal{way, []string{"--profile", "nobody", "-p", port}, []string{`"nobody" is not one of`}},
		)
	}
	cases = append(cases, refusal{[]string{"--socket", profile.socket}, []string{"--full"}, []string{"mode: full conflicts with profile twamp-light", "an empty profile drops"}})

	for _, tc := range cases {
		for _, more := range [][]string{nil, {"--dry-run"}} {
			// What a case sends in spite of the refusal goes to the tripwire.
			args := slices.Concat([]string{"ping", "-r", port}, quick, tc.way, tc.args, more, []string{"127.0.0.1"})
			o := gotwamp(t.Context(), nil, nil, args...)
			for _, want := range tc.want {
				if o.code != ExitUsage || o.stdout != "" || !strings.Contains(o.stderr, want) {
					t.Errorf("%v: exit %d, want %d with %q:\n%s%s", args, o.code, ExitUsage, want, o.stdout, o.stderr)
				}
			}
		}
	}
	// The sessions of the API are checked in the same way.
	for _, verb := range []string{"add", "update"} {
		o := gotwamp(t.Context(), nil, nil, "session", verb, "a", "--socket", light.socket, "--target", "127.0.0.1", "-p", port, "--frequency", "60s")
		if o.code != ExitUsage || !strings.Contains(o.stderr, "control_port: applies to TWAMP Full only") {
			t.Errorf("session %s: exit %d\n%s%s", verb, o.code, o.stdout, o.stderr)
		}
	}
	time.Sleep(50 * time.Millisecond)
	if n := w.touched.Load(); n != 0 {
		t.Errorf("%d packets or connections", n)
	}
}

// TestControlFlagsWithLight: the flags that only TWAMP-Control uses are refused
// next to --light, whatever their value, in every command that takes them. They
// are not where something else makes the test a Light one.
func TestControlFlagsWithLight(t *testing.T) {
	h := newHarness(t)
	h.fake.events = scriptedRun()
	commands := [][]string{
		{"ping", "192.0.2.10"},
		{"ping", "192.0.2.10", "--direct", "-c", "1", "-L", "100ms"},
		{"ping", "192.0.2.10", "--dry-run", "--direct"},
		{"session", "add", "lab", "--target", "192.0.2.10"},
		{"session", "update", "lab", "--target", "192.0.2.10"},
	}
	for flag, values := range map[string][][]string{
		"--control-timeout": {{"--control-timeout", "3"}, {"--control-timeout", "15s"}},
		"--zero-addresses":  {{"-Z"}, {"--zero-addresses"}, {"--zero-addresses=false"}},
		"--start-time":      {{"--start-time", "now"}, {"--start-time", "zero"}},
		"--isc":             {{"--isc"}},
	} {
		want := flag + " applies to TWAMP Full, not --light, which has no control connection: leave out one of them"
		for _, args := range values {
			for _, command := range commands {
				args := slices.Concat(command, args)
				if code, out, errs := h.run(t.Context(), append(args, "--light")...); code != ExitUsage || out != "" || !strings.Contains(errs, want) {
					t.Errorf("%v --light: exit %d, want %d with %q: %s%s", args, code, ExitUsage, want, out, errs)
				}
				if slices.Contains(command, "--direct") && !slices.Contains(command, "--dry-run") {
					continue // it would measure
				}
				if code, _, errs := h.run(t.Context(), append(args, "--light=false")...); code != ExitOK {
					t.Errorf("%v --light=false: exit %d: %s", args, code, errs)
				}
			}
		}
	}

	flags := []string{"-Z", "--start-time", "now", "--control-timeout", "3s"}
	for origin, edit := range lightByDefault {
		p := startPeer(t, edit)
		if o := gotwamp(t.Context(), nil, nil, slices.Concat([]string{"ping", "--socket", p.socket, "--dry-run", "127.0.0.1"}, flags)...); o.code != ExitOK || !strings.Contains(o.stdout, "light") {
			t.Errorf("Light by %s: exit %d\n%s%s", origin, o.code, o.stdout, o.stderr)
		}
	}
	if o := gotwamp(t.Context(), nil, nil, slices.Concat([]string{"ping", "--direct", "--dry-run", "--profile", "twamp-light", "127.0.0.1"}, flags)...); o.code != ExitOK || !strings.Contains(o.stdout, "light") {
		t.Errorf("Light by --profile: exit %d\n%s%s", o.code, o.stdout, o.stderr)
	}
}
