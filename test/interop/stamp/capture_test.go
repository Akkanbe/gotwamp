//go:build interop

package stamp_test

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// captureDir is where the tests write what passed their taps, one file for
// each case, in the format of test/interop/fixtures. Empty: nowhere.
var captureDir = os.Getenv("STAMP_CAPTURE")

// Limits that keep the files short enough to be read: the first exchanges
// tell what a reply is made of, the last one how the numbers went on.
const (
	captureFirst   = 4   // datagrams from the start of a run
	captureLast    = 2   // and from its end
	captureLongest = 128 // octets; a case with a longer one among them is left out
)

// save writes the exchanges c recorded with p to the directory of p in
// captureDir. It does nothing for a case that failed.
//
//declscope:shared // the tests of both directions call it when the run is over
func (c *tap) save(t *testing.T, p peer) {
	t.Helper()
	if captureDir == "" || t.Failed() {
		return
	}
	sent, received := c.capture()
	all := slices.Concat(sent, received)
	slices.SortFunc(all, func(a, b datagram) int { return cmp.Compare(a.n, b.n) })
	if len(all) > captureFirst+captureLast {
		all = slices.Delete(all, captureFirst, len(all)-captureLast)
	}
	if len(all) == 0 || slices.ContainsFunc(all, func(d datagram) bool { return len(d.data) > captureLongest }) {
		return
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# Peer: %s, commit %s\n", p.name, p.commit)
	fmt.Fprintf(&b, "# Case: %s\n", t.Name())
	fmt.Fprintf(&b, "# Date: %s\n", time.Now().UTC().Format(time.DateOnly))
	for _, d := range all {
		fmt.Fprintf(&b, "\n# datagram %d, %d octets\n", d.n+1, len(d.data))
		if d.ttl < 0 {
			b.WriteString("O\n")
		} else {
			fmt.Fprintf(&b, "I ttl=%d tos=%d\n", d.ttl, d.tos)
		}
		at := 0
		for line := range slices.Chunk(d.data, 16) {
			fmt.Fprintf(&b, "%04x  % x\n", at, line)
			at += len(line)
		}
	}
	// The length of the first datagram tells apart the runs of one test.
	name := fmt.Sprintf("%s-%d.txt", strings.NewReplacer("/", "-", ",", "").Replace(t.Name()), len(all[0].data))
	dir := filepath.Join(captureDir, p.name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Errorf("save the capture: %v", err)
		return
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(b.String()), 0o644); err != nil {
		t.Errorf("save the capture: %v", err)
	}
}
