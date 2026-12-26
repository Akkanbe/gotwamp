package main

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// startupSessions is the number of configured sessions of SPEC §12.1.
const startupSessions = 1000

// startupLimit is the startup time of SPEC §12.1 with startupSessions.
const startupLimit = 5 * time.Second

// silentFarEnd returns the ports of a far end that answers nothing: a UDP
// socket nobody reads and a TCP listener that never accepts, so that the
// kernel completes the handshake and no Server Greeting follows. Every run
// against it stays in progress until its timeout.
func silentFarEnd(t *testing.T) (udp, tcp int) {
	t.Helper()
	u, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = u.Close() })
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return u.LocalAddr().(*net.UDPAddr).Port, l.Addr().(*net.TCPAddr).Port
}

// startupSession is the name of session i.
func startupSession(i int) string { return fmt.Sprintf("session-%04d", i) }

// startupConfig is a configuration of startupSessions sessions that cycle
// through Light and Full, periodic and continuous. Without jitter they all
// start at once. The session called marked, if any, gets a DSCP of 46.
func startupConfig(socket string, udp, tcp int, marked string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "daemon: {api: {socket: %s}, metrics: {listen: \"\"}}\nreflector: {enabled: false}\n", socket)
	fmt.Fprintf(&b, "sender:\n  enabled: true\n  defaults: {receiver_port: %d, control_port: %d, control_timeout: 60s, interval: 1s}\n  sessions:\n", udp, tcp)
	for i := range startupSessions {
		mode, extra := "light", ""
		if i%2 == 1 {
			// receiver_port asks a Full server for a port: leave it to it.
			mode, extra = "full", ", receiver_port: 0"
		}
		schedule := "{type: periodic, frequency: 120s, jitter: 0s}, count: 60"
		if i/2%2 == 1 {
			schedule = "{type: continuous, window: 60s, jitter: 0s}"
		}
		name := startupSession(i)
		if name == marked {
			extra += ", dscp: 46"
		}
		fmt.Fprintf(&b, "    - {name: %s, target: 127.0.0.1, mode: %s, schedule: %s%s, labels: {group: g%d}}\n", name, mode, schedule, extra, i%10)
	}
	return b.String()
}

// listedSessions counts the sessions of every page of ListSessions.
func listedSessions(t *testing.T, c gotwampv1.SenderServiceClient) int {
	t.Helper()
	n, req := 0, &gotwampv1.ListSessionsRequest{}
	for {
		resp, err := c.ListSessions(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		n += len(resp.GetSessions())
		if req.PageToken = resp.GetNextPageToken(); req.PageToken == "" {
			return n
		}
	}
}

// TestStartupThousandSessions measures the startup time of SPEC §12.1: from
// the start of the gotwampd process with 1,000 configured sessions to the
// answers of GetStatus and ListSessions, which gotwampd serves only once its
// scheduler has every session. No target answers, so that nothing here waits
// for one. It then takes the same configuration through gotwamp config
// validate, a reload that changes one session, and SIGTERM with a run of
// every session in progress (NFR-05).
//
// The binaries are built without the race detector, so that the limits hold
// under go test -race too.
func TestStartupThousandSessions(t *testing.T) {
	daemon, cli := buildBinary(t, "gotwampd"), buildBinary(t, "gotwamp")
	udp, tcp := silentFarEnd(t)
	socket := filepath.Join(t.TempDir(), "d.sock")
	path := writeConfig(t, startupConfig(socket, udp, tcp, ""))

	begin := time.Now()
	if out, err := exec.CommandContext(t.Context(), cli, "config", "validate", "-f", path).CombinedOutput(); err != nil {
		t.Fatalf("gotwamp config validate: %v\n%s", err, out)
	}
	validate := time.Since(begin)
	if validate > startupLimit {
		t.Errorf("gotwamp config validate took %v, want at most %v", validate, startupLimit)
	}

	p := startDaemonProcess(t, daemon, path, socket)
	conn := p.connect(t)
	status, err := gotwampv1.NewDaemonServiceClient(conn).GetStatus(t.Context(), &gotwampv1.GetStatusRequest{})
	if err != nil {
		t.Fatal(err)
	}
	answered := time.Since(p.began)
	sender := gotwampv1.NewSenderServiceClient(conn)
	listed := listedSessions(t, sender)
	startup := time.Since(p.began)
	if status.GetSessionCount() != startupSessions || listed != startupSessions {
		t.Errorf("GetStatus counts %d sessions and ListSessions returns %d, want %d", status.GetSessionCount(), listed, startupSessions)
	}
	if startup > startupLimit {
		t.Errorf("startup with %d sessions took %v, want at most %v (SPEC §12.1)", startupSessions, startup, startupLimit)
	}
	rss, _ := p.memory(t)
	t.Logf("%d sessions: config validate %v; startup to GetStatus %v, to ListSessions %v; RSS then %.1f MiB",
		startupSessions, validate, answered, startup, rss)

	begin = time.Now()
	if out, err := exec.CommandContext(t.Context(), cli, "--socket", socket, "status").CombinedOutput(); err != nil {
		t.Errorf("gotwamp status: %v\n%s", err, out)
	}
	t.Logf("gotwamp status %v", time.Since(begin))

	// Every session has a run in progress, with a socket each.
	p.waitFor(t, "a socket of every session", func() bool { return p.openFiles(t) >= startupSessions })
	rss, peak := p.memory(t)
	t.Logf("a run of every session in progress %v after the start: %d open files, RSS %.1f MiB, peak %.1f MiB",
		time.Since(p.began), p.openFiles(t), rss, peak)

	const changed = startupSessions / 2
	if err := os.WriteFile(path, []byte(startupConfig(socket, udp, tcp, startupSession(changed))), 0o600); err != nil {
		t.Fatal(err)
	}
	begin = time.Now()
	p.signal(t, syscall.SIGHUP)
	p.waitFor(t, "the reload", func() bool { return strings.Contains(p.log(t), `"msg":"configuration reloaded"`) })
	reload := time.Since(begin)
	if want := fmt.Sprintf(`"updated":[%q],"unchanged":%d`, startupSession(changed), startupSessions-1); !strings.Contains(p.log(t), want) {
		t.Errorf("the log has no %s", want)
	}
	if reload > startupLimit {
		t.Errorf("the reload took %v, want at most %v", reload, startupLimit)
	}
	got, err := sender.GetSession(t.Context(), &gotwampv1.GetSessionRequest{Name: startupSession(changed)})
	if err != nil {
		t.Fatal(err)
	}
	if dscp := got.GetSession().GetSpec().GetSpec().GetDscp(); dscp != 46 {
		t.Errorf("DSCP of the changed session %d, want 46", dscp)
	}
	t.Logf("reload of one changed session %v", reload)

	t.Logf("exit after SIGTERM %v", p.terminate(t))
}
