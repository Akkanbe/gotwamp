//go:build integration && linux

package component

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/tstamp"
)

// TestInterface runs the binding tests with two VRFs, and with two plain
// interfaces, which every kernel has.
func TestInterface(t *testing.T) {
	requireRoot(t)
	for _, kind := range []string{"vrf", "veth"} {
		t.Run(kind, func(t *testing.T) { testInterface(t, newLinks(t, kind == "vrf"), kind == "vrf") })
	}
}

// testInterface: a gotwampd with a Light listener on each of two interfaces
// and the control listener on the first, measured with ping --direct from
// each: the packets arrive on the interface that both ends name, although
// the addresses are the same on both.
func testInterface(t *testing.T, l *links, vrf bool) {
	d := startDaemon(t, l.b, fmt.Sprintf(`
reflector:
  control: {listen: ["0.0.0.0:862"], interface: %[1]s}
  light:
    listeners:
      - {listen: "0.0.0.0:862", interface: %[1]s}
      - {listen: "0.0.0.0:862", interface: %[2]s}
`, l.first, l.second))
	target := l.addrB4.String()
	ping := func(want int, args ...string) string {
		t.Helper()
		args = append([]string{"ping", "--direct", "-q", "-i", "0.01", "-L", "1", target}, args...)
		if !slices.Contains(args, "--light") {
			args = append(args, "--control-timeout", "2")
		}
		out, code := runProcess(t, l.a, "gotwamp", args...)
		if code != want {
			logLines(t, "ping: ", out)
			t.Errorf("%s: exit status %d, want %d", strings.Join(args, " "), code, want)
		}
		return out
	}

	ping(0, "--light", "-c", "5", "--interface", l.first)
	ping(0, "--light", "-c", "7", "-B", l.second)
	ping(0, "--light", "-c", "2", "-B", l.second, "-S", l.addrA4.String())
	light := map[string]string{l.first: "5/5", l.second: "9/9"}
	if vrf {
		// A member of the VRF is an interface of it too.
		ping(0, "--light", "-c", "3", "-B", "v1")
		light[l.first] = "8/8"
	}
	if got := d.light(t); !mapsEqual(got, light) {
		t.Errorf("Light listeners received/reflected %v, want %v", got, light)
	}

	// Of the two routes to the target, each interface has its own.
	l.in(l.a, func() {
		for bind, veth := range map[string]string{l.first: "v1", l.second: "v2"} {
			if got, err := tstamp.RouteInterface(l.addrB4, bind); err != nil || got != veth || tstamp.IsVRF(bind) != vrf {
				t.Errorf("route on %s: %q, %v, VRF %t; want %s, VRF %t", bind, got, err, tstamp.IsVRF(bind), veth, vrf)
			}
		}
	})

	// The control listener is on the first interface only: no connection
	// from the second. (It is refused in a VRF. Without VRFs the unbound
	// reset leaves through the first veth, and the connection times out.)
	ping(0, "-c", "5", "--interface", l.first)
	if out := ping(4, "-c", "5", "--interface", l.second); !strings.Contains(out, "connect_failed") {
		t.Errorf("ping through %s: %s, want connect_failed", l.second, out)
	}
	if out := ping(4, "-c", "5", "--interface", "absent0"); !strings.Contains(out, `bind to interface "absent0": no such device`) {
		t.Errorf("ping through a missing interface: %s", out)
	}
	if vrf {
		// The default VRF has no route to the target, and no address in it.
		ping(4, "-c", "5")
	}
	if got := d.light(t); !mapsEqual(got, light) {
		t.Errorf("Light listeners after the Full runs: %v, want %v", got, light)
	}

	// The flows of one source address and port range are kept per interface.
	var sessions struct {
		LightFlows []struct{ Interface string } `json:"light_flows"`
	}
	d.json(t, &sessions, "reflector", "sessions")
	seen := map[string]bool{}
	for _, f := range sessions.LightFlows {
		seen[f.Interface] = true
	}
	if !seen[l.first] || !seen[l.second] || len(seen) != 2 {
		t.Errorf("flows on %v, want %s and %s", seen, l.first, l.second)
	}

	// A listener on a missing interface: gotwampd does not start.
	out, code := runProcess(t, l.b, "gotwampd", writeConfig(t, `
reflector:
  control: {listen: []}
  light: {listeners: [{listen: "0.0.0.0:863", interface: absent0}]}
`))
	if code != 2 || !strings.Contains(out, `bind to interface "absent0"`) {
		t.Errorf("gotwampd on a missing interface: exit status %d, want 2\n%s", code, out)
	}
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// daemonProcess is a gotwampd in a namespace.
//
//declscope:shared // dontfragment_linux_test.go runs one too
type daemonProcess struct {
	//declscope:private
	ns, socket string
}

// writeConfig writes the configuration of a gotwampd whose API socket is next
// to it, and returns its path.
func writeConfig(t *testing.T, yaml string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "gotwampd.yaml")
	head := fmt.Sprintf("daemon:\n  api: {socket: %q}\n  metrics: {listen: \"\"}\n", filepath.Join(dir, "api.sock"))
	if err := os.WriteFile(path, []byte(head+yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// startDaemon runs gotwampd in namespace ns until the test ends, and returns
// once it answers.
//
//declscope:shared // dontfragment_linux_test.go runs one too
func startDaemon(t *testing.T, ns, yaml string) *daemonProcess {
	t.Helper()
	path := writeConfig(t, yaml)
	log, err := os.Create(filepath.Join(filepath.Dir(path), "log"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := processCommand(ns, "gotwampd", path)
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(os.Interrupt)
		if err := cmd.Wait(); err != nil {
			t.Errorf("gotwampd: %v", err)
		}
		_ = log.Close()
		if b, err := os.ReadFile(log.Name()); err == nil && t.Failed() {
			logLines(t, "gotwampd: ", string(b))
		}
	})
	d := &daemonProcess{ns: ns, socket: filepath.Join(filepath.Dir(path), "api.sock")}
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		out, code := runProcess(t, ns, "gotwamp", "status", "--socket", d.socket)
		if code == 0 {
			return d
		}
		if time.Now().After(deadline) {
			t.Fatalf("gotwampd does not answer: %s", out)
		}
	}
}

// light returns "received/reflected" of each Light listener by interface.
func (d *daemonProcess) light(t *testing.T) map[string]string {
	t.Helper()
	var st struct {
		Listeners []struct {
			Kind, Interface  string
			PacketsReceived  string `json:"packets_received"`
			PacketsReflected string `json:"packets_reflected"`
		}
	}
	d.json(t, &st, "reflector", "status")
	out := map[string]string{}
	for _, l := range st.Listeners {
		if strings.HasSuffix(l.Kind, "LIGHT") {
			out[l.Interface] = l.PacketsReceived + "/" + l.PacketsReflected
		}
	}
	return out
}

// json decodes the --json output of a gotwamp command.
//
//declscope:shared // dontfragment_linux_test.go reads the counters with it
func (d *daemonProcess) json(t *testing.T, v any, args ...string) {
	t.Helper()
	out, code := runProcess(t, d.ns, "gotwamp", append(slices.Clone(args), "--json", "--socket", d.socket)...)
	if code != 0 {
		t.Fatalf("gotwamp %s: exit status %d\n%s", strings.Join(args, " "), code, out)
	}
	if err := json.Unmarshal([]byte(out), v); err != nil {
		t.Fatalf("gotwamp %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}
