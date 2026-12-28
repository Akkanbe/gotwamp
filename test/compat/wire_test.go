//go:build compat

package compat

import (
	"strconv"
	"testing"
)

// wirePackets is the number of packets of each measurement.
const wirePackets = 20

// wireReflector is a configuration of the reflector with the tests that it
// answers.
type wireReflector struct {
	name  string
	light string // further keys of reflector.light
	tests []wireTest
}

type wireTest struct {
	name string
	full bool // through the control listener, else to the Light listener
	args []string
}

// wireReflectors has one entry for each way that all packets of a daemon are
// answered: a Light listener is of STAMP, authenticated or not, as a whole.
func wireReflectors(keys, stampKeys string) []wireReflector {
	secure := func(mode string) []string {
		return []string{"--security", mode, "--key-id", daemonKeyID, "--keys-file", keys}
	}
	return []wireReflector{
		{name: "twamp", tests: []wireTest{
			{name: "light"},
			{name: "light ptpv2", args: []string{"--timestamp-format", "ptpv2"}},
			{name: "full unauthenticated", full: true},
			{name: "full authenticated", full: true, args: secure("auth")},
			{name: "full encrypted", full: true, args: secure("encrypted")},
			{name: "full mixed", full: true, args: secure("mixed")},
			{name: "full extensions", full: true, args: []string{
				"--reflect-octets", "7", "--padding-to-reflect", "8", "--padding", "64", "--timestamp-format", "ptpv2", "--require-extension",
				"individual_session_control,reflect_octets,symmetrical_size,dscp_ecn_monitoring,ptpv2_timestamp",
			}},
		}},
		{name: "stamp", light: "    stamp: true\n", tests: []wireTest{
			{name: "stamp", args: []string{"--stamp", "--ssid", daemonSSID}},
			{name: "stamp tlvs", args: []string{
				"--stamp", "--ssid", daemonSSID, "--stamp-tlv", "location,timestamp_information,class_of_service,direct_measurement,follow_up_telemetry",
			}},
		}},
		{name: "stamp-auth", light: "    stamp: true\n    stamp_authenticated: true\n    stamp_keys_file: " + strconv.Quote(stampKeys) + "\n", tests: []wireTest{
			{name: "stamp authenticated", args: []string{
				"--stamp", "--ssid", daemonSSID, "--stamp-authenticated", "--key-id", daemonKeyID, "--keys-file", keys, "--stamp-tlv", "class_of_service",
			}},
		}},
	}
}

// testWire measures with the sender of one version against the reflector of
// the other. The sender is gotwamp ping --direct: the packets are those that
// gotwampd would send, and no API is between the test and them.
//
//declscope:shared // TestCompat runs it
func testWire(t *testing.T, accepted *acceptedDifferences, base, head version) {
	keys, stampKeys := daemonKeys(t)
	for _, reflector := range wireReflectors(keys, stampKeys) {
		t.Run(reflector.name, func(t *testing.T) {
			t.Parallel()
			cfg := daemonConfig{keys: keys, light: reflector.light}
			old, current := startDaemon(t, base, cfg), startDaemon(t, head, cfg)
			ref := map[string]outcome{}
			for _, test := range reflector.tests {
				t.Run(test.name, func(t *testing.T) {
					measure := func(sender, reflector version, d daemon) {
						to := []string{"--light", "--port", d.light}
						if test.full {
							to = []string{"--control-port", d.control}
						}
						r := caseRun{accepted: accepted, cli: sender, ref: ref, isRef: sender == base && reflector == base}
						r.check(t, "sender="+sender.name+"/reflector="+reflector.name, compatCase{
							name: test.name, command: "ping", json: true, measures: wirePackets,
							args: append(append([]string{
								"ping", "127.0.0.1", "--direct", "--output", "json", "--count", strconv.Itoa(wirePackets), "--interval", "10ms",
							}, to...), test.args...),
						})
					}
					measure(base, base, old)
					measure(base, head, current)
					measure(head, base, old)
				})
			}
		})
	}
}
