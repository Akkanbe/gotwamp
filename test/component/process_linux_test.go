//go:build integration && linux

package component

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"testing"

	"github.com/Akkanbe/gotwamp/internal/cli"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/daemon"
)

// processEnv names the program that the test binary runs instead of the tests.
const processEnv = "GOTWAMP_COMPONENT_PROCESS"

// TestMain runs gotwamp or gotwampd instead of the tests in a child process
// that a test started. A process in a namespace is what a user has, and
// cannot be had within the test's own: Go moves goroutines between threads,
// and only a thread is in a namespace. The test binary stands in for the
// commands because sudo may find no go tool to build them with.
func TestMain(m *testing.M) {
	switch os.Getenv(processEnv) {
	case "gotwamp":
		os.Exit(cli.Run(os.Args[1:], cli.BuildInfo{}))
	case "gotwampd":
		os.Exit(daemonMain(os.Args[1]))
	}
	os.Exit(m.Run())
}

// daemonMain is gotwampd with the configuration file at path. Its exit
// statuses are those of cmd/gotwampd.
func daemonMain(path string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	cfg, err := config.Load(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	log, level, err := daemon.NewLogger(os.Stderr, "text", "info")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	err = daemon.Run(ctx, cfg, daemon.Options{ConfigPath: path, Logger: log, LogLevel: level})
	switch {
	case err == nil:
		return 0
	case errors.Is(err, daemon.ErrStartup):
		fmt.Fprintln(os.Stderr, err)
		return 2
	default:
		fmt.Fprintln(os.Stderr, err)
		return 3
	}
}

// processCommand is gotwamp or gotwampd with args in namespace ns.
//
//declscope:shared // the tests start gotwampd with it
func processCommand(ns, program string, args ...string) *exec.Cmd {
	cmd := exec.Command("ip", append([]string{"netns", "exec", ns, os.Args[0]}, args...)...)
	// The race detector sleeps for a second at the exit of a process, unless
	// it is told otherwise.
	cmd.Env = append(os.Environ(), processEnv+"="+program, "GORACE=atexit_sleep_ms=0 "+os.Getenv("GORACE"))
	return cmd
}

// runProcess runs gotwamp or gotwampd with args in namespace ns until it exits,
// and returns its output and exit status.
//
//declscope:shared // the tests run the CLI in a namespace with it
func runProcess(t *testing.T, ns, program string, args ...string) (string, int) {
	t.Helper()
	cmd := processCommand(ns, program, args...)
	out, err := cmd.CombinedOutput()
	if _, exited := errors.AsType[*exec.ExitError](err); err != nil && !exited {
		t.Fatal(err)
	}
	return string(out), cmd.ProcessState.ExitCode()
}
