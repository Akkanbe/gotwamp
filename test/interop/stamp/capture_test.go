//go:build interop

package stamp_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Akkanbe/gotwamp/test/interop/interoptest"
)

// captureDir is where the tests write what passed their taps, one file for
// each case, in the format of test/interop/fixtures. Empty: nowhere.
var captureDir = os.Getenv("STAMP_CAPTURE")

// save writes the exchanges conn recorded with p to the directory of p in
// captureDir. It does nothing for a case that failed.
//
//declscope:shared // the tests of both directions call it when the run is over
func save(t *testing.T, conn *interoptest.Tap, p peer) {
	t.Helper()
	if captureDir == "" || t.Failed() {
		return
	}
	dir := filepath.Join(captureDir, p.name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Errorf("save the capture: %v", err)
		return
	}
	conn.Save(t, dir, p.name+", commit "+p.commit)
}
