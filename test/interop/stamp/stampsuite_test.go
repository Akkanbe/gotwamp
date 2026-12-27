//go:build interop

package stamp_test

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"net/netip"
	"strconv"
	"strings"
	"testing"

	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// stampSuite is asmie/stamp-suite, release v1.1.0.
//
//declscope:shared // the tests run over the peers
var stampSuite = peer{name: "stamp-suite", image: "STAMP_SUITE_IMAGE", commit: "b609e5b2853cdc4b11d4f92bb942fd19d0d15a24"}

// startStampSuite runs stamp-suite as a reflector on loopback until the test
// ends, and returns its address.
//
//declscope:shared // the tests of gotwamp's sender and binaries reflect off it
func startStampSuite(t *testing.T, loopback netip.Addr, args ...string) netip.AddrPort {
	t.Helper()
	probe := make([]byte, wire.STAMPBaseSize)
	probe[13] = 1 // the Multiplier, which must not be 0
	return serveStampSuite(t, loopback, probe, args...)
}

// startStampSuiteAuthenticated is startStampSuite in the authenticated mode
// with key.
//
//declscope:shared // the tests of the authenticated mode reflect off it
func startStampSuiteAuthenticated(t *testing.T, loopback netip.Addr, key []byte, args ...string) netip.AddrPort {
	t.Helper()
	probe := make([]byte, wire.STAMPAuthBaseSize)
	probe[25] = 1 // the Multiplier
	if err := wire.NewSTAMPAuth(key).SealBase(probe); err != nil {
		t.Fatal(err)
	}
	return serveStampSuite(t, loopback, probe, append([]string{"--auth-mode", "A", "--hmac-key", hex.EncodeToString(key)}, args...)...)
}

func serveStampSuite(t *testing.T, loopback netip.Addr, probe []byte, args ...string) netip.AddrPort {
	t.Helper()
	addr := netip.AddrPortFrom(loopback, stampSuitePort)
	stampSuite.startReflector(t, addr, probe, false, nil, append([]string{
		"--is-reflector", "--local-addr", loopback.String(), "--local-port", strconv.Itoa(stampSuitePort),
	}, args...)...)
	return addr
}

// stampSuiteSummary is the part of stamp-suite's JSON summary the tests
// check.
//
//declscope:shared // the tests check what runStampSuite returns
type stampSuiteSummary struct {
	Sent         int     `json:"packets_sent"`
	Received     int     `json:"packets_received"`
	MinRTT       float64 `json:"min_rtt_ms"`
	MedianRTT    float64 `json:"median_rtt_ms"`
	MaxRTT       float64 `json:"max_rtt_ms"`
	Measurements struct {
		Duplicate  int `json:"duplicate_replies"`
		Reordered  int `json:"reordered_replies"`
		Unknown    int `json:"unknown_replies"`
		Mismatched int `json:"mismatched_replies"`
		// LastReflectorSequence is the Sequence Number of the last reply.
		LastReflectorSequence *uint32 `json:"last_reflector_sequence"`
		TLVs                  struct {
			Rejected int `json:"rejected_replies"`
			ByType   map[string]struct {
				Observed int `json:"observed"`
				Flags    struct {
					Unrecognized int `json:"unrecognized"`
					Malformed    int `json:"malformed"`
				} `json:"flags"`
			} `json:"by_type"`
		} `json:"tlv_validation"`
	} `json:"measurements"`
	OWD struct {
		ForwardMin float64 `json:"forward_min_ms"`
		ReverseMin float64 `json:"reverse_min_ms"`
		Clock      struct {
			Invalid int `json:"invalid_estimate"`
			// LastReflector is the Error Estimate of the last reply.
			LastReflector struct {
				Synchronized bool   `json:"synchronized"`
				Format       string `json:"format"`
				Scale        int    `json:"scale"`
				Multiplier   int    `json:"multiplier"`
			} `json:"last_reflector"`
		} `json:"clock_quality"`
	} `json:"owd"`
}

// runStampSuite sends count packets with stamp-suite from its fixed port to
// addr. It returns the summary, and what the peer logged with the lines it
// prints for every reply.
//
//declscope:shared // the tests of gotwamp's reflector and binaries measure with it
func runStampSuite(t *testing.T, addr netip.AddrPort, count int, args ...string) (stampSuiteSummary, string) {
	t.Helper()
	return runStampSuiteFrom(t, peerSenderPort, addr, count, args...)
}

// runStampSuiteFrom is runStampSuite from port.
//
//declscope:shared // the test of two senders at a time gives each its port
func runStampSuiteFrom(t *testing.T, port uint16, addr netip.AddrPort, count int, args ...string) (stampSuiteSummary, string) {
	t.Helper()
	cmd := stampSuite.command(append([]string{
		"--remote-addr", addr.Addr().String(), "--remote-port", strconv.Itoa(int(addr.Port())),
		"--local-addr", addr.Addr().String(), "--local-port", strconv.Itoa(int(port)),
		"--count", strconv.Itoa(count), "--send-delay", "10", "--timeout", "1", "--output-format", "json", "-R",
	}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s: %v\n%s%s", strings.Join(cmd.Args, " "), err, out, stderr.String())
	}
	var sum stampSuiteSummary
	if err := json.Unmarshal(out, &sum); err != nil {
		t.Fatalf("stamp-suite: %v\n%s", err, out)
	}
	return sum, stderr.String()
}

// checkStampSuite checks a run of stamp-suite in which every packet was
// answered. It takes a reply only when the Sender Timestamp in it is the one it
// sent, and counts the others as mismatched.
//
//declscope:shared // the tests of gotwamp's reflector and binaries check what runStampSuite returned
func checkStampSuite(t *testing.T, sum stampSuiteSummary, count int) {
	t.Helper()
	m := sum.Measurements
	if sum.Sent != count || sum.Received != count || m.Duplicate+m.Reordered+m.Unknown+m.Mismatched+m.TLVs.Rejected != 0 {
		t.Errorf("stamp-suite: %+v", sum)
	}
	if sum.MedianRTT <= 0 || sum.MedianRTT > 20 || sum.OWD.ForwardMin < 0 || sum.OWD.ReverseMin < 0 || sum.OWD.Clock.Invalid != 0 {
		t.Errorf("stamp-suite: rtt %v ms, delays %+v", sum.MedianRTT, sum.OWD)
	}
}
