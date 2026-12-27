//go:build interop

package twamplight_test

import (
	"os"
	"strings"
	"testing"

	"github.com/Akkanbe/gotwamp/test/interop/interoptest"
)

// captureDir is where the tests write what passed their taps, one file for
// each case, in the format of test/interop/fixtures. Empty: nowhere.
var captureDir = os.Getenv("TWAMPLIGHT_CAPTURE")

// save writes the exchanges conn recorded with program, the peer's end, to
// captureDir. It does nothing for a case that failed.
//
//declscope:shared // the tests of both directions call it when the run is over
func save(t *testing.T, conn *interoptest.Tap, program string) {
	t.Helper()
	if captureDir == "" || t.Failed() {
		return
	}
	conn.Save(t, captureDir, program+", "+strings.Join(strings.Fields(peerVersion(t)), " "))
}
