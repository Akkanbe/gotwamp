//go:build compat

package compat

import "testing"

// TestCompat compares the binaries of the base with those of the head. Its
// last subtest looks for accepted differences that no other one met, so it
// says nothing when only some of them run.
func TestCompat(t *testing.T) {
	base, head := versions(t)
	accepted := readAccepted(t, base)
	t.Run("Cases", func(t *testing.T) {
		t.Run("API", func(t *testing.T) {
			t.Parallel()
			testAPI(t, accepted, base, head)
		})
		t.Run("Wire", func(t *testing.T) {
			t.Parallel()
			testWire(t, accepted, base, head)
		})
		t.Run("Config", func(t *testing.T) {
			t.Parallel()
			testConfig(t, accepted, base, head)
		})
		t.Run("MCP", func(t *testing.T) {
			t.Parallel()
			testMCP(t, accepted, base, head)
		})
	})
	t.Run("AcceptedDifferences", accepted.checkUsed)
}
