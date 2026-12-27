//go:build interop

package stamp_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// teaparty is cerfcast/teaparty, main on 2026-07-06. It has no releases.
//
//declscope:shared // the tests run over the peers
var teaparty = peer{name: "teaparty", image: "TEAPARTY_IMAGE", commit: "7fb2bdea48d42875e3237b97718f3c2149995b40"}

// startTeaparty runs teaparty as a reflector on loopback until the test ends,
// and returns its address. It is stateful unless stateless is set.
//
//declscope:shared // the tests of gotwamp's sender and binaries reflect off it
func startTeaparty(t *testing.T, loopback netip.Addr, stateless bool) netip.AddrPort {
	t.Helper()
	addr, _ := serveTeaparty(t, loopback, stateless)
	return addr
}

// startTeapartyLogging is startTeaparty with what the reflector logs: each
// packet as it read it, and its reply.
//
//declscope:shared // the tests of the timestamp formats look for what it read
func startTeapartyLogging(t *testing.T, loopback netip.Addr) (netip.AddrPort, fmt.Stringer) {
	t.Helper()
	return serveTeaparty(t, loopback, false, "--debug")
}

func serveTeaparty(t *testing.T, loopback netip.Addr, stateless bool, options ...string) (netip.AddrPort, fmt.Stringer) {
	t.Helper()
	addr := netip.AddrPortFrom(loopback, teapartyPort)
	config := filepath.Join(t.TempDir(), "teaparty.yaml")
	// Readable for the user the container runs as.
	if err := os.WriteFile(config, fmt.Appendf(nil, `-
  - general:
      name: "gotwamp"
      stateless: %t
      listen:
        ip: "%s"
        port: %d
      meta_addr:
        ip: "%s"
        port: %d
`, stateless, loopback, teapartyPort, loopback, teapartyMetaPort), 0o644); err != nil {
		t.Fatal(err)
	}
	probe := make([]byte, wire.STAMPBaseSize)
	probe[13] = 1 // teapartyProbeEstimate: teaparty refuses a Multiplier of 0
	// SIGTERM only stops its REST server; the process goes on for more than
	// 10 seconds. There is nothing to lose: it writes no results.
	log := teaparty.startReflector(t, addr, probe, true, []string{config}, append(options, "reflector", "--config", config)...)
	return addr, log
}

// provisionTeaparty gives teaparty's reflector key for the session of the
// packets from source with ssid. It takes keys for IPv4 only, and only as
// text. A session it was not told of has the key 00.
//
//declscope:shared // the tests of the authenticated mode need a key both sides have
func provisionTeaparty(t *testing.T, source netip.AddrPort, ssid uint16, key string) {
	t.Helper()
	body := fmt.Sprintf(`{"src_ip":%q,"src_port":%d,"dst_ip":%q,"dst_port":%d,"key":%q,"ssid":%d}`,
		source.Addr(), source.Port(), source.Addr(), teapartyPort, key, ssid)
	url := fmt.Sprintf("http://%v/session", netip.AddrPortFrom(source.Addr(), teapartyMetaPort))
	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	// Its REST server can start after its reflector, which startReflector
	// waited for.
	for deadline := time.Now().Add(10 * time.Second); errors.Is(err, syscall.ECONNREFUSED) && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
		resp, err = http.Post(url, "application/json", strings.NewReader(body))
	}
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("teaparty refused the session: %s", resp.Status)
	}
}

// teapartySequence is the Sequence Number of the only packet teaparty's
// sender sends.
//
//declscope:shared // the tests of gotwamp's reflector look for it
const teapartySequence = 34

// teapartyReply is what teaparty's sender read from a reply.
//
//declscope:shared // the tests check what runTeaparty returns
type teapartyReply struct {
	sent, received int // octets
	sequence       uint32
	ssid           uint16
	senderTTL      int
	// tlvs is what it printed about the TLVs.
	tlvs string
	// accepted reports that it took the reply for the one to its packet: it
	// compares the reflected sequence number, timestamp and Error Estimate
	// with what it sent.
	accepted bool
	// log is all it printed.
	//
	//declscope:private
	log string
}

var (
	teapartySent     = regexp.MustCompile(`Sent a stamp message that is (\d+) bytes long`)
	teapartyReceived = regexp.MustCompile(`Got a response back from the server that is (\d+) bytes long`)
	teapartyResponse = regexp.MustCompile(`Deserialized response: StampMsg \{ sequence: (\d+), .* ssid: (MBZ|0x[0-9a-f]+), .* received_ttl: (0x[0-9a-f]+) .* tlvs: (Tlvs \{.*\}), raw_length`)
)

// teapartyProbeEstimate is the Error Estimate of the probe of serveTeaparty,
// as teapartySentEstimates writes it. No clock is that good: gotwamp never
// sends it.
const teapartyProbeEstimate = "0 1 false Ntp"

// teapartyResponding is what teaparty's reflector logs of the Error Estimate
// it returns to the sender: Scale, Multiplier, S and Z.
var teapartyResponding = regexp.MustCompile(`Responding with stamp msg: .* sent_error_estimate: ErrorEstimate \{ scale: (\d+), multiple: (\d+), synchronized: (\w+), protocol: (\w+)`)

// teapartySentEstimates returns the Error Estimate that teaparty's reflector
// read from each packet it answered, by its log: Scale, Multiplier, S and Z,
// with a space between them. The packets of serveTeaparty's probe are left
// out. The log comes through a pipe, behind the replies, so it waits for that
// of count packets, for 10 seconds at most.
//
//declscope:shared // the test of the timestamp formats compares them with what was sent
func teapartySentEstimates(log fmt.Stringer, count int) []string {
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var read []string
		for _, m := range teapartyResponding.FindAllStringSubmatch(log.String(), -1) {
			if e := strings.Join(m[1:], " "); e != teapartyProbeEstimate {
				read = append(read, e)
			}
		}
		if len(read) >= count || time.Now().After(deadline) {
			return read
		}
	}
}

// runTeaparty sends one packet with teaparty from its fixed port to addr.
// options go before the address, tlvs after it. teaparty waits for a reply
// for ever, so ok is false when none came within 15 seconds, the start of a
// container included.
//
//declscope:shared // the tests of gotwamp's reflector and binaries send with it
func runTeaparty(t *testing.T, addr netip.AddrPort, options, tlvs []string) (r teapartyReply, ok bool) {
	t.Helper()
	args := append([]string{"-d", "sender", "--src-port", strconv.Itoa(peerSenderPort)}, options...)
	args = append(append(args, addr.Addr().String(), strconv.Itoa(int(addr.Port()))), tlvs...)
	cmd := teaparty.command(args...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatalf("start teaparty: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = cmd.Process.Signal(syscall.SIGTERM) })
	defer stop()
	err := cmd.Wait()
	r.log = out.String()
	number := func(re *regexp.Regexp) int {
		m := re.FindStringSubmatch(r.log)
		if m == nil {
			return 0
		}
		n, _ := strconv.Atoi(m[1]) // the pattern has digits only
		return n
	}
	r.sent, r.received = number(teapartySent), number(teapartyReceived)
	if r.sent == 0 {
		t.Fatalf("%s sent nothing: %v\n%s", strings.Join(cmd.Args, " "), err, r.log)
	}
	if r.received == 0 {
		return r, false
	}
	// It exits with status 0 also after an error, which it prints with its
	// usage.
	if m := teapartyResponse.FindStringSubmatch(r.log); m != nil {
		sequence, _ := strconv.ParseUint(m[1], 10, 32)
		ssid, _ := strconv.ParseUint(m[2], 0, 16) // MBZ reads as 0
		ttl, _ := strconv.ParseInt(m[3], 0, 16)
		r.sequence, r.ssid, r.senderTTL, r.tlvs = uint32(sequence), uint16(ssid), int(ttl), m[4]
		r.accepted = err == nil && !strings.Contains(r.log, "Usage:")
	}
	return r, true
}
