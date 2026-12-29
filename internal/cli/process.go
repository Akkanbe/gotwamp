package cli

import (
	"context"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"

	"github.com/Akkanbe/gotwamp/internal/buildinfo"
)

// giveUpWait is how long a command may go on after the second signal. It
// leaves an abandoned run the time to end (directCloseWait) and ping that to
// print what arrived.
const giveUpWait = time.Second

// Run is the gotwamp process: Main with the standard streams, SIGINT and
// SIGTERM, and info completed from the module build information. It
// returns the exit status.
//
// Main cannot leave a read or a write that blocks, such as one to a pipe that
// nobody reads, so the second signal ends the process without it.
func Run(args []string, info BuildInfo) int {
	// A write to a closed pipe then fails like any other. By default, Go ends
	// the process for one to stdout or stderr.
	signal.Ignore(syscall.SIGPIPE)
	sigs := make(chan os.Signal, 2)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigs)
	interrupts := make(chan struct{}, 2)
	code := make(chan int, 1)
	go func() {
		code <- Main(context.Background(), args, buildinfo.Complete(info, debug.ReadBuildInfo),
			Env{Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr, Interrupt: interrupts})
	}()
	var giveUp <-chan time.Time
	for n := 0; ; {
		select {
		case c := <-code:
			return c
		case <-giveUp:
			return ExitInterrupted
		case <-sigs:
			if n++; n > 2 {
				continue // two are enough: the second cancels everything
			}
			interrupts <- struct{}{} // has room for both
			if n == 2 {
				giveUp = time.After(giveUpWait)
			}
		}
	}
}
