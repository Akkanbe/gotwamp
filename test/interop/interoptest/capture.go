//go:build interop

package interoptest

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

// Limits that keep the files short enough to be read: the first exchanges
// tell what a reply is made of, the last one how the numbers went on.
const (
	captureFirst   = 4   // datagrams from the start of a run
	captureLast    = 2   // and from its end
	captureLongest = 128 // octets; a case with a longer one among them is left out
)

// Save writes the exchanges c recorded with peer, a name and a version, to a
// file for the running test in dir, in the format of test/interop/fixtures.
func (c *Tap) Save(t *testing.T, dir, peer string) {
	t.Helper()
	sent, received := c.Capture()
	all := slices.Concat(sent, received)
	slices.SortFunc(all, func(a, b Datagram) int { return cmp.Compare(a.n, b.n) })
	if len(all) > captureFirst+captureLast {
		all = slices.Delete(all, captureFirst, len(all)-captureLast)
	}
	if len(all) == 0 || slices.ContainsFunc(all, func(d Datagram) bool { return len(d.Data) > captureLongest }) {
		return
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# Peer: %s\n", peer)
	fmt.Fprintf(&b, "# Case: %s\n", t.Name())
	fmt.Fprintf(&b, "# Date: %s\n", time.Now().UTC().Format(time.DateOnly))
	for _, d := range all {
		fmt.Fprintf(&b, "\n# datagram %d, %d octets\n", d.n+1, len(d.Data))
		if d.TTL < 0 {
			b.WriteString("O\n")
		} else {
			fmt.Fprintf(&b, "I ttl=%d tos=%d\n", d.TTL, d.TOS)
		}
		at := 0
		for line := range slices.Chunk(d.Data, 16) {
			fmt.Fprintf(&b, "%04x  % x\n", at, line)
			at += len(line)
		}
	}
	// The length of the first datagram tells apart the runs of one test.
	name := fmt.Sprintf("%s-%d.txt", strings.NewReplacer("/", "-", ",", "").Replace(t.Name()), len(all[0].Data))
	if err := os.WriteFile(filepath.Join(dir, name), []byte(b.String()), 0o644); err != nil {
		t.Errorf("save the capture: %v", err)
	}
}
