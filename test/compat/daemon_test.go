//go:build compat

package compat

import (
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Akkanbe/gotwamp/test/interop/interoptest"
)

// daemon is a gotwampd that runs, with the roles and listeners of its
// daemonConfig on ports of 127.0.0.1 of its own.
//
//declscope:shared // the cases of the API, the wire and the metrics talk to it
type daemon struct {
	socket                  string
	light, control, metrics string // ports
	records                 string // the JSON Lines file, if the configuration has one
}

// daemonKeyID and daemonSSID are the identities the daemons have a key for,
// in TWAMP-Control and in STAMP.
//
//declscope:shared // the cases with authentication name them
const (
	daemonKeyID = "compat"
	daemonSSID  = "4660"
)

// daemonKeys writes a keys file for gotwampd and gotwamp ping --direct, and
// one of the same key for STAMP reflectors.
//
//declscope:shared // the daemons of a group of cases and its senders share the files
func daemonKeys(t *testing.T) (keys, stampKeys string) {
	t.Helper()
	dir, key := t.TempDir(), rand.Text()
	keys, stampKeys = filepath.Join(dir, "twamp.keys"), filepath.Join(dir, "stamp.keys")
	for file, identity := range map[string]string{keys: daemonKeyID, stampKeys: daemonSSID} {
		if err := os.WriteFile(file, fmt.Appendf(nil, "%s %x\n", identity, key), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return keys, stampKeys
}

// daemonConfig is the part of a configuration that the cases choose.
//
//declscope:shared // the cases of the API and the wire fill it in
type daemonConfig struct {
	keys  string // file of the sender and of the control listener
	light string // further keys of reflector.light, in YAML
	jsonl bool   // write the results to a file too
}

// startDaemon runs gotwampd of v until the test ends. It skips the test when
// v is the base and does not take the configuration, which is too new for it.
//
//declscope:shared // the cases of the API and the wire start their daemons with it
func startDaemon(t *testing.T, v version, cfg daemonConfig) daemon {
	t.Helper()
	// Not under the test's name, which may make the path too long for a
	// socket.
	dir, err := os.MkdirTemp("", "gotwamp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	file := filepath.Join(dir, "gotwampd.yaml")
	// The ports are free when they are chosen. Another program may take one
	// before gotwampd does.
	for attempt := 1; ; attempt++ {
		d := daemon{socket: filepath.Join(dir, "api.sock"), records: filepath.Join(dir, "results.jsonl")}
		d.light, d.control, d.metrics = freePorts(t)
		if err := os.WriteFile(file, []byte(cfg.text(d)), 0o600); err != nil {
			t.Fatal(err)
		}
		if v.name == "base" {
			if o := v.run(t, "config", "validate", "-f", file); o.exit == exitUsage {
				t.Skipf("the base does not take the configuration of this case:\n%s%s", o.stdout, o.stderr)
			}
		}
		err := interoptest.RunDaemon(t, v.dir, file, d.socket)
		if err == nil {
			return d
		}
		if attempt == 5 || !strings.Contains(err.Error(), "address already in use") {
			t.Fatalf("the %s: %v", v.name, err)
		}
	}
}

func (c daemonConfig) text(d daemon) string {
	return fmt.Sprintf(`version: 1
daemon:
  api:
    socket: %q
    socket_mode: "0600"
  metrics:
    listen: "127.0.0.1:%s"
sender:
  enabled: true
  keys_file: %q
reflector:
  enabled: true
  control:
    listen: ["127.0.0.1:%s"]
    keys_file: %q
  light:
    listeners:
      - listen: "127.0.0.1:%s"
%sexport:
  jsonl:
    enabled: %t
    path: %q
    records: [run_summary, window_summary, run_error, packet]
`, d.socket, d.metrics, c.keys, d.control, c.keys, d.light, c.light, c.jsonl, d.records)
}

// freePorts returns a UDP port and two TCP ports that are free on loopback
// now.
func freePorts(t *testing.T) (udp, tcp1, tcp2 string) {
	t.Helper()
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ln1, err1 := net.Listen("tcp4", "127.0.0.1:0")
	ln2, err2 := net.Listen("tcp4", "127.0.0.1:0")
	if err := errors.Join(err1, err2); err != nil {
		t.Fatal(err)
	}
	defer ln1.Close()
	defer ln2.Close()
	port := func(a net.Addr) string {
		_, p, _ := net.SplitHostPort(a.String())
		return p
	}
	return port(conn.LocalAddr()), port(ln1.Addr()), port(ln2.Addr())
}
