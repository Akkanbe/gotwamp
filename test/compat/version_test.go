//go:build compat

package compat

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/test/interop/interoptest"
)

var (
	flagBase = flag.String("compat.base", "", "directory build-base.sh built the binaries of the base into; a relative path starts at test/compat")
	flagHead = flag.String("compat.head", "", "directory of the binaries to compare with them; empty builds those of this tree")
)

// version is one of the two gotwamps that are compared.
//
//declscope:shared // every group of cases runs both
type version struct {
	name string // base or head
	dir  string // of its binaries
}

// versions returns the base and the head. A run without a base compares
// nothing, so it fails rather than passes.
//
//declscope:shared // TestCompat starts with it
func versions(t *testing.T) (base, head version) {
	t.Helper()
	if *flagBase == "" {
		t.Fatal("no base to compare with: run test/compat/build-base.sh DIR, then add -args -compat.base=DIR (test/compat/README.md)")
	}
	dir := *flagHead
	if dir == "" {
		dir = interoptest.BuildGotwamp(t)
	}
	base, head = version{"base", *flagBase}, version{"head", dir}
	for _, v := range []version{base, head} {
		for _, name := range []string{"gotwampd", "gotwamp"} {
			if _, err := os.Stat(filepath.Join(v.dir, name)); err != nil {
				t.Fatalf("the %s: %v", v.name, err)
			}
		}
		t.Logf("%s: %s", v.name, bytes.TrimSpace(v.run(t, "version").stdout))
	}
	return base, head
}

// exitUsage is the exit status of gotwamp for arguments and configurations it
// does not take (SPEC §10.4). From the base it means that the base is too old
// for a case.
//
//declscope:shared // the cases skip what the base does not have
const exitUsage = 2

// outcome is how a command ended.
//
//declscope:shared // every group of cases judges outcomes
type outcome struct {
	exit   int
	stdout []byte
	stderr string
}

// run runs gotwamp of v with args.
//
//declscope:shared // every group of cases runs commands
func (v version) run(t *testing.T, args ...string) outcome {
	t.Helper()
	return v.runWith(t, "", args...)
}

// runWith is run with stdin.
//
//declscope:shared // gotwamp mcp reads its requests there
func (v version) runWith(t *testing.T, stdin string, args ...string) outcome {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(v.dir, "gotwamp"), args...)
	for _, e := range os.Environ() {
		// The daemon and the keys are those of the test.
		if !strings.HasPrefix(e, "GOTWAMP_") {
			cmd.Env = append(cmd.Env, e)
		}
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(stdin), &stdout, &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		t.Fatalf("gotwamp %s of the %s did not end within a minute\n%s", strings.Join(args, " "), v.name, stderr.String())
	}
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	return outcome{cmd.ProcessState.ExitCode(), stdout.Bytes(), stderr.String()}
}
