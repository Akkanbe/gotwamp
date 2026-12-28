package cli

import (
	"context"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// eventSource is a run in progress: gotwampd's (daemonrun.go) or gotwamp's
// own with --direct (directrun.go). Both deliver the events of RunTest.
//
//declscope:shared // ping reads it; daemonrun.go and directrun.go implement it
type eventSource interface {
	// warnings are what the resolution of the test says about settings
	// without effect (SPEC §10.3).
	warnings() []string
	// recv returns the next event, and io.EOF after the last one. Its other
	// errors carry the exit status.
	recv() (*gotwampv1.TestEvent, error)
	// stop ends the run early. Its aborted summary still arrives, unless the
	// run has not delivered any event yet: then recv fails.
	stop()
	// close frees the run, ending it if it is still going.
	close()
}

// openRun starts a run of spec.
//
//declscope:shared // ping takes gotwampd's or gotwamp's own
type openRun = func(ctx context.Context, spec *gotwampv1.TestSpec) (eventSource, error)
