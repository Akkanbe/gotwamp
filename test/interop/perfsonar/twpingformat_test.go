//go:build interop

package perfsonar_test

import (
	"bytes"
	"errors"
	"net"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// buildGotwamp builds the gotwamp binary and returns its path.
func buildGotwamp(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "gotwamp")
	if out, err := exec.Command("go", "build", "-o", bin, "../../../cmd/gotwamp").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

// gotwampPing runs gotwamp ping --direct against twampd and returns its
// standard output.
func gotwampPing(t *testing.T, bin string, args ...string) string {
	t.Helper()
	out, err := exec.Command(bin, append([]string{"ping", "--direct", "-p", twampdPort}, args...)...).Output()
	if err != nil {
		var stderr []byte
		if ee, ok := errors.AsType[*exec.ExitError](err); ok {
			stderr = ee.Stderr
		}
		t.Fatalf("gotwamp ping %s: %v\n%s%s", strings.Join(args, " "), err, out, stderr)
	}
	return string(out)
}

// twpingOutput runs twping in the container and returns its standard output.
func twpingOutput(t *testing.T, args ...string) string {
	t.Helper()
	var stderr bytes.Buffer
	cmd := exec.Command("docker", append([]string{"exec", container, "twping"}, args...)...)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("twping %s: %v\n%s%s", strings.Join(args, " "), err, out, stderr.String())
	}
	return string(out)
}

// machineKeys returns the keys of -M output in their order, with the tags
// around the histograms. Lines before SUMMARY are not part of the format:
// twping says there how long the run takes.
func machineKeys(t *testing.T, out string) []string {
	t.Helper()
	_, body, ok := strings.Cut("\n"+out, "\nSUMMARY\t")
	if !ok {
		t.Fatalf("no SUMMARY in\n%s", out)
	}
	keys := []string{"SUMMARY"}
	_, body, _ = strings.Cut(body, "\n")
	for line := range strings.Lines(body) {
		if key, _, _ := strings.Cut(strings.TrimRight(line, "\r\n"), "\t"); key != "" {
			keys = append(keys, key)
		}
	}
	return keys
}

// gotwamp ping -M prints the keys of twping -M, in the same order, for a run
// with the same parameters against the same twampd (SPEC §10.3).
func TestMachineKeys(t *testing.T) {
	requirePerfSONAR(t)
	bin := buildGotwamp(t)
	for _, f := range families {
		t.Run(f.name, func(t *testing.T) {
			ours := gotwampPing(t, bin, "-M", "-c", "100", "-i", "0.02e", f.addr.String())
			theirs := twpingOutput(t, "-M", "-c", "100", "-i", "0.02e", net.JoinHostPort(f.addr.String(), twampdPort))
			got, want := machineKeys(t, ours), machineKeys(t, theirs)
			if !slices.Equal(got, want) {
				t.Errorf("keys of gotwamp\n%q\nof twping\n%q\noutput of gotwamp\n%s\nof twping\n%s", got, want, ours, theirs)
			}
		})
	}
}

// gotwamp ping -R prints lines with as many fields as twping -R.
func TestRawFields(t *testing.T) {
	requirePerfSONAR(t)
	bin := buildGotwamp(t)
	addr := families[0].addr
	fields := func(name, out string) int {
		n, packets := 0, 0
		for line := range strings.Lines(out) {
			f := strings.Fields(line)
			if len(f) == 0 || strings.Trim(f[0], "0123456789") != "" {
				continue // not a packet
			}
			if packets++; packets > 1 && len(f) != n {
				t.Errorf("%s: %d fields after lines of %d: %s", name, len(f), n, line)
			}
			n = len(f)
		}
		if packets < 10 {
			t.Errorf("%s: %d packets, want at least 10:\n%s", name, packets, out)
		}
		return n
	}
	ours := fields("gotwamp", gotwampPing(t, bin, "-R", "-c", "10", "-i", "0.02f", addr.String()))
	theirs := fields("twping", twpingOutput(t, "-R", "-c", "10", "-i", "0.02f", net.JoinHostPort(addr.String(), twampdPort)))
	if ours != theirs {
		t.Errorf("gotwamp prints %d fields per packet, twping %d", ours, theirs)
	}
}
