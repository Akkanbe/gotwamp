package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/profile"
)

// TestProfileCommands: list and show need no gotwampd, and tell apart what a
// record backs and what comes from documentation.
func TestProfileCommands(t *testing.T) {
	none := []string{"--socket", filepath.Join(t.TempDir(), "none.sock")}
	run := func(args ...string) string {
		t.Helper()
		o := gotwamp(t.Context(), nil, nil, append(append([]string{"profile"}, args...), none...)...)
		if o.code != ExitOK || o.stderr != "" {
			t.Fatalf("%v: exit %d, %s", args, o.code, o.stderr)
		}
		return o.stdout
	}
	table := strings.Join(strings.Fields(run("list")), " ")
	for _, want := range []string{"5.2.6 (gotwamp as sender), 5.2.6 (gotwamp as reflector)", "srlinux 1 Nokia SR Linux", "no: from documentation"} {
		if !strings.Contains(table, want) {
			t.Errorf("no %q in the list\n%s", want, table)
		}
	}
	var l profileList
	if err := json.Unmarshal([]byte(run("list", "--output", "json")), &l); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range l.Profiles {
		names = append(names, p.Name)
	}
	if !slices.Equal(names, profile.Names()) {
		t.Errorf("the list has %v, want %v", names, profile.Names())
	}
	for _, p := range profile.All() {
		text := run("show", p.Name)
		wants := []string{p.Peer.Implementation, "  mode: " + p.Mode + "\n", "Not verified\n"}
		for _, s := range slices.Concat(p.Defaults, p.Reflector) {
			wants = append(wants, fmt.Sprintf("  %s: %v\n      %s", s.Key, s.Value, s.Reason))
		}
		for _, c := range p.Constraints {
			wants = append(wants, "  "+c.Key+": ", c.Reason)
		}
		for _, e := range p.Evidence {
			wants = append(wants, e.ID, e.Date, e.Outcome)
		}
		if documented := strings.Contains(text, "from documentation"); documented != (len(p.Evidence) == 0) {
			t.Errorf("%s has %d records, but the text says from documentation: %v", p.Name, len(p.Evidence), documented)
		}
		for _, want := range append(wants, p.NotVerified...) {
			if !strings.Contains(text, want) {
				t.Errorf("%s: no %q in\n%s", p.Name, want, text)
			}
		}
		var raw map[string]any
		if err := json.Unmarshal([]byte(run("show", p.Name, "--output", "jsonl")), &raw); err != nil {
			t.Fatal(err)
		}
		for key, v := range raw {
			if v == nil {
				t.Errorf("%s: %s is null", p.Name, key)
			}
		}
	}
	if o := gotwamp(t.Context(), nil, nil, "profile", "show", "nobody"); o.code != ExitUsage || !strings.Contains(o.stderr, "perfsonar") {
		t.Errorf("unknown profile: exit %d, %s", o.code, o.stderr)
	}
}

// TestPingProfile: with and without gotwampd, a flag comes before the profile
// and this before sender.defaults, and the dry run says where a value is
// from.
func TestPingProfile(t *testing.T) {
	p := startPeer(t, func(c *config.Config) {
		c.Sender.Defaults.ReflectorSequence, c.Sender.Defaults.TTL = "stateful", 77
		c.Reflector.Light.Sequence = "copy_sender"
	})
	for name, way := range map[string][]string{"direct": {"--direct"}, "gotwampd": {"--socket", p.socket}} {
		ping := func(args ...string) outcome {
			return gotwamp(t.Context(), nil, nil, slices.Concat([]string{"ping", "-c", "3", "-i", "10ms", "-L", "500ms", "--profile", "twamp-light"}, way, args, []string{"127.0.0.1"})...)
		}
		port := fmt.Sprint(p.light.Port())
		o := ping("-r", port, "--output", "jsonl")
		ev := &gotwampv1.TestEvent{}
		first, _, _ := strings.Cut(o.stdout, "\n")
		if err := protojson.Unmarshal([]byte(first), ev); err != nil || o.code != ExitOK {
			t.Fatalf("%s: exit %d, %v\n%s%s", name, o.code, err, o.stdout, o.stderr)
		}
		s := ev.GetStarted().GetSpec()
		if s.GetProfile() != "twamp-light" || s.GetMode() != gotwampv1.Mode_MODE_LIGHT ||
			s.GetCompat().GetReflectorSequence() != gotwampv1.ReflectorSequence_REFLECTOR_SEQUENCE_COPY_SENDER {
			t.Errorf("%s: the run has %v", name, s)
		}

		o = ping("--dry-run")
		text := strings.Join(strings.Fields(o.stdout), " ")
		for _, want := range []string{"profile twamp-light command line", "mode light profile twamp-light", "compat.reflector_sequence copy_sender profile twamp-light", "count 3 command line"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s: no %q in\n%s%s", name, want, o.stdout, o.stderr)
			}
		}
		if inherits := strings.Contains(text, "ttl 77 sender.defaults of gotwampd"); inherits != (name == "gotwampd") {
			t.Errorf("%s: ttl of sender.defaults: %v", name, inherits)
		}
		o = ping("--dry-run", "--reflector-sequence", "stateful")
		if text := strings.Join(strings.Fields(o.stdout), " "); !strings.Contains(text, "compat.reflector_sequence stateful command line") {
			t.Errorf("%s: the flag does not come first:\n%s%s", name, o.stdout, o.stderr)
		}
	}
}

// TestPingProfileConflicts: a value that the peer does not take is refused
// with the exit status of a wrong flag, and nothing is sent.
func TestPingProfileConflicts(t *testing.T) {
	w := newTripwire(t)
	p := startPeer(t, nil)
	// What a case sends in spite of the conflict goes to the tripwire.
	port := fmt.Sprint(w.port)
	full, light := []string{"-p", port, "--profile"}, []string{"-r", port, "--profile"}
	encrypted := []string{"--security", "encrypted", "--key-id", "alice"}
	for _, way := range [][]string{{"--direct", "--keys-file", p.keysFile}, {"--socket", p.socket}} {
		for _, tc := range []struct {
			args, more []string
			want       string
		}{
			{append(full, "srlinux"), []string{"-r", "5000"}, "receiver_port: 5000 conflicts with profile srlinux, which takes 862, 49152-65535"},
			{append(full, "srlinux"), encrypted, "security: encrypted conflicts with profile srlinux, which takes unauthenticated"},
			{append(full, "perfsonar"), []string{"--require-extension", "symmetrical_size"}, "require_extensions: symmetrical_size conflicts"},
			{append(full, "nobody"), nil, `"nobody" is not one of`},
			{append(light, "srlinux"), []string{"--light"}, "mode: light conflicts with profile srlinux"},
			{append(light, "twamp-light"), encrypted, "TWAMP Light is unauthenticated only"},
			{append(light, "twamp-light"), []string{"-s", "0"}, "padding: 0 conflicts"},
			{append(light, "twamp-light"), []string{"--require-extension", "symmetrical_size"}, "applies to TWAMP Full"},
		} {
			args := slices.Concat([]string{"ping", "-c", "2", "-i", "10ms", "-L", "100ms", "127.0.0.1"}, way, tc.args, tc.more)
			if o := gotwamp(t.Context(), nil, nil, args...); o.code != ExitUsage || o.stdout != "" || !strings.Contains(o.stderr, tc.want) {
				t.Errorf("%v: exit %d, want %d with %q:\n%s%s", args, o.code, ExitUsage, tc.want, o.stdout, o.stderr)
			}
		}
	}
	time.Sleep(50 * time.Millisecond)
	if n := w.touched.Load(); n != 0 {
		t.Errorf("%d packets or connections", n)
	}
}

// TestProfileOldDaemon: a gotwampd that would ignore the profile is not asked
// to measure or to add a session.
func TestProfileOldDaemon(t *testing.T) {
	file := filepath.Join(t.TempDir(), "s.yaml")
	if err := os.WriteFile(file, []byte("name: a\ntarget: 192.0.2.1\nprofile: junos\nschedule: {type: periodic, frequency: 60s}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	commands := [][]string{
		{"ping", "--profile", "junos", "192.0.2.1"},
		{"ping", "--dry-run", "--profile", "junos", "192.0.2.1"},
		{"session", "add", "a", "--target", "192.0.2.1", "--profile", "junos", "--frequency", "60s"},
		{"session", "add", "-f", file},
	}
	for name, resolve := range map[string]func(*gotwampv1.TestSpec) *gotwampv1.ResolveTestResponse{
		"no ResolveTest": nil,
		"no profiles": func(s *gotwampv1.TestSpec) *gotwampv1.ResolveTestResponse {
			s = proto.CloneOf(s)
			s.Profile = nil
			return &gotwampv1.ResolveTestResponse{Spec: s}
		},
	} {
		h := newHarness(t)
		h.fake.resolve = resolve
		for _, args := range commands {
			code, _, stderr := h.run(t.Context(), args...)
			if code != ExitProtocol || !strings.Contains(stderr, "too old for peer profiles") {
				t.Errorf("%s: %v: exit %d, %q", name, args, code, stderr)
			}
		}
		if s, r := h.fake.lastSpec(), h.fake.last("CreateSession"); s != nil || r != nil {
			t.Errorf("%s: gotwampd was asked for %v %v", name, s, r)
		}
		// Without a profile, nothing changes.
		if code, _, stderr := h.run(t.Context(), "session", "add", "a", "--target", "192.0.2.1", "--frequency", "60s"); code != ExitOK {
			t.Errorf("%s: exit %d, %q", name, code, stderr)
		}
	}
}

// TestSessionProfile: a session of the API keeps the name of its profile.
func TestSessionProfile(t *testing.T) {
	p := startPeer(t, nil)
	o := gotwamp(t.Context(), nil, nil, "session", "add", "a", "--socket", p.socket, "--target", "127.0.0.1", "--profile", "srlinux-stamp", "-c", "1", "--frequency", "60s")
	if o.code != ExitOK {
		t.Fatalf("exit %d: %s", o.code, o.stderr)
	}
	o = gotwamp(t.Context(), nil, nil, "session", "show", "a", "--socket", p.socket)
	if !strings.Contains(o.stdout, "profile    srlinux-stamp\n") || !strings.Contains(o.stdout, "(light)") {
		t.Errorf("exit %d\n%s%s", o.code, o.stdout, o.stderr)
	}
	o = gotwamp(t.Context(), nil, nil, "session", "update", "a", "--socket", p.socket, "--target", "127.0.0.1", "--profile", "srlinux-stamp", "-r", "5000", "--frequency", "60s")
	if o.code != ExitUsage || !strings.Contains(o.stderr, "receiver_port: 5000 conflicts") {
		t.Errorf("conflict: exit %d, %s", o.code, o.stderr)
	}
}
