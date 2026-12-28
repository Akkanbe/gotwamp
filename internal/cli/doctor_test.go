package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// doctorJSON is what the tests read of the JSON output.
type doctorJSON struct {
	OK     bool
	Checks []check
	Target string
	Probes []struct {
		Mode          string
		LastStage     string `json:"last_stage"`
		Local, Remote struct{ Port int }
		Error         struct{ Reason string }
		Summary       struct {
			Sent             int
			RepliesDiscarded map[string]string `json:"replies_discarded"`
		}
		Suggestions []string
	}
}

func doctor(t *testing.T, args ...string) (outcome, doctorJSON) {
	t.Helper()
	o := gotwamp(t.Context(), nil, nil, append([]string{"doctor", "--json"}, args...)...)
	var d doctorJSON
	if err := json.Unmarshal([]byte(o.stdout), &d); err != nil {
		t.Fatalf("%v in %+v", err, o)
	}
	return o, d
}

// TestDoctorLocal: without a target there is no probe, and warnings do not
// fail.
func TestDoctorLocal(t *testing.T) {
	p := startPeer(t, nil)
	o, d := doctor(t, "--socket", p.socket)
	api := d.Checks[len(d.Checks)-1]
	if o.code != ExitOK || !d.OK || d.Target != "" || len(d.Probes) != 0 || api.ID != "daemon.api" || api.Result != checkOK || !strings.Contains(api.Detail, "sender, reflector") {
		t.Errorf("%+v", o)
	}
	o = gotwamp(t.Context(), nil, nil, "doctor", "--socket", filepath.Join(t.TempDir(), "none"))
	if o.code != ExitOK || o.stderr != "" || !strings.Contains(o.stdout, "daemon.api") || !strings.Contains(o.stdout, "no gotwampd at") || strings.Contains(o.stdout, "probe of") {
		t.Errorf("%+v", o)
	}
}

// TestDoctorProbes: how far each mode comes against reflectors that answer,
// refuse, keep silent, or answer too short.
func TestDoctorProbes(t *testing.T) {
	t.Parallel()
	p := startPeer(t, nil)
	control, light := fmt.Sprint(p.control.Port()), fmt.Sprint(p.light.Port())
	nobody, quiet, short := refused(t), fmt.Sprint(silent(t).Port()), fmt.Sprint(echoLength(t).Port())
	for _, tc := range []struct {
		name           string
		control, light string
		code           int
		stages         [2]string
		reason         string
		// suggested has a part of the suggestions of the two probes.
		suggested [2]string
	}{
		{"both", control, light, ExitOK, [2]string{"replies", "replies"}, "", [2]string{}},
		{"full only", control, quiet, ExitOK, [2]string{"replies", "packets_sent"}, "", [2]string{"", "this may only mean that it does not offer TWAMP light"}},
		{"light only", nobody, light, ExitOK, [2]string{"none", "replies"}, "RUN_ERROR_REASON_CONNECT_FAILED", [2]string{"Possible: the reflector offers TWAMP Light only"}},
		{"none", nobody, quiet, ExitProtocol, [2]string{"none", "packets_sent"}, "RUN_ERROR_REASON_CONNECT_FAILED", [2]string{"no connection to port", "does not tell whether the test packets or the replies were lost"}},
		// At the default padding, the replies of this one are long enough.
		{"echo", nobody, short, ExitOK, [2]string{"none", "replies"}, "RUN_ERROR_REASON_CONNECT_FAILED", [2]string{"no connection to port"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := []string{"127.0.0.1", "-p", tc.control, "--light-port", tc.light, "--socket", p.socket}
			o, d := doctor(t, args...)
			if o.code != tc.code || d.OK != (tc.code == ExitOK) || d.Target != "127.0.0.1" || len(d.Probes) != 2 {
				t.Fatalf("%+v, want exit %d", o, tc.code)
			}
			if r := d.Probes[0].Error.Reason; r != tc.reason {
				t.Errorf("reason %q, want %q", r, tc.reason)
			}
			for i, probe := range d.Probes {
				all := strings.Join(probe.Suggestions, "\n")
				if probe.LastStage != tc.stages[i] || !strings.Contains(all, tc.suggested[i]) || (all == "") != (tc.suggested[i] == "") {
					t.Errorf("%s: last stage %s, want %s; suggestions %q, want %q", probe.Mode, probe.LastStage, tc.stages[i], all, tc.suggested[i])
				}
				if strings.Contains(strings.ToLower(all), "acl") || strings.Contains(all, "blocked") {
					t.Errorf("%s: a finding that silence does not support: %q", probe.Mode, all)
				}
				if tc.stages[i] != "none" && (probe.Local.Port == 0 || probe.Remote.Port == 0 || probe.Summary.Sent != probePackets) {
					t.Errorf("%s: %+v", probe.Mode, probe)
				}
			}
			if o.stderr != "" {
				t.Errorf("stderr %q", o.stderr)
			}
		})
	}
	o := gotwamp(t.Context(), nil, nil, "doctor", "127.0.0.1", "-4", "-p", nobody, "--light-port", quiet)
	for _, want := range []string{"\nprobe of 127.0.0.1, TWAMP full:\n  last stage      none\n  ended by        error in connect: ", "[connect_failed]", "TWAMP light:\n  last stage      packets_sent\n  test ports ", "5 sent, 0 received, 5 lost", "  suggestion      no reply came from 127.0.0.1:"} {
		if o.code != ExitProtocol || !strings.Contains(o.stdout, want) {
			t.Errorf("exit %d, no %q in\n%s", o.code, want, o.stdout)
		}
	}
}

// TestDoctorUsage: wrong arguments, and a target that does not resolve.
func TestDoctorUsage(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "bad.yaml")
	if err := os.WriteFile(bad, []byte("nosuchkey: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"-p", "863"}, "--control-port applies to the probe of a TARGET only"},
		{[]string{"-6"}, "--ipv6 applies to the probe"},
		{[]string{"x", "-p", "0"}, "--control-port 0 is not 1-65535"},
		{[]string{"x", "--light-port", "65536"}, "--light-port 65536 is not"},
		{[]string{"x", "--light-port", "65536", "-p", "0"}, "--control-port 0 is not 1-65535"},
		{[]string{"x", "-4", "-6"}, "none of the others can be"},
		{[]string{"x", "y"}, "accepts at most 1 arg"},
		{[]string{"-f", bad}, "--file: "},
	} {
		if o := gotwamp(t.Context(), nil, nil, append([]string{"doctor"}, tc.args...)...); o.code != ExitUsage || !strings.Contains(o.stderr, tc.want) || o.stdout != "" {
			t.Errorf("%v: %+v, want %q", tc.args, o, tc.want)
		}
	}
	// One family of addresses only: the second mode is not tried.
	if o, d := doctor(t, "-6", "127.0.0.1"); o.code != ExitUsage || d.OK || len(d.Probes) != 1 || len(d.Probes[0].Suggestions) != 1 {
		t.Errorf("%+v", o)
	}
}

// TestDoctorReadBuffer: the larger buffer of the configuration is checked.
// Older kernels cap a receive buffer at 212992 octets unless told otherwise.
func TestDoctorReadBuffer(t *testing.T) {
	granted := "the kernel grants the 1048576 octets of the default"
	if b, err := os.ReadFile("/proc/sys/net/core/rmem_max"); err == nil {
		limit, err := strconv.Atoi(strings.TrimSpace(string(b)))
		if err != nil {
			t.Fatal(err)
		}
		if limit < 1<<20 {
			granted = fmt.Sprintf("the kernel grants %d octets instead of the 1048576 of the default", limit)
		}
	}
	file := filepath.Join(t.TempDir(), "gotwampd.yaml")
	for _, tc := range []struct{ body, want string }{
		{"sender: {read_buffer: 8KiB}\n", granted},
		{"sender: {read_buffer: 8KiB}\nreflector: {read_buffer: 4KiB}\n", "the kernel grants the 8192 octets of sender.read_buffer"},
		{"reflector: {read_buffer: 512MiB}\n", "instead of the 536870912 of reflector.read_buffer"},
	} {
		if err := os.WriteFile(file, []byte(tc.body), 0o600); err != nil {
			t.Fatal(err)
		}
		if o := gotwamp(t.Context(), nil, nil, "doctor", "-f", file); o.code != ExitOK || !strings.Contains(o.stdout, tc.want) {
			t.Errorf("%s: no %q in %+v", tc.body, tc.want, o)
		}
	}
}
