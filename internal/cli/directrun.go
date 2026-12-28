package cli

import (
	"context"
	"io"
	"sync/atomic"
	"time"

	"github.com/spf13/pflag"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/clock"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/control/keystore"
	"github.com/Akkanbe/gotwamp/internal/testrun"
)

// directFlags are the flags of a measurement without gotwampd (ADR 0019).
//
//declscope:shared // ping takes them
type directFlags struct {
	on bool
	//declscope:private
	keysFile string
	//declscope:private
	timestamping string
	//declscope:private
	taiOffset string
}

// plainDirect returns the settings of ping --direct without any other flag.
//
//declscope:shared // selftest and the doctor measure with them
func plainDirect() *directFlags {
	return &directFlags{on: true, timestamping: "auto"}
}

// register adds the flags to f, with defaults from the environment.
//
//declscope:shared // ping registers them
func (d *directFlags) register(f *pflag.FlagSet, getenv func(string) string) {
	f.BoolVar(&d.on, "direct", false, "measure from this process, without gotwampd")
	f.StringVar(&d.keysFile, "keys-file", getenv("GOTWAMP_KEYS_FILE"),
		"with --direct: keys file (pfs format, mode 0600) for --security, --stamp-authenticated and --stamp-hmac-tlv (env GOTWAMP_KEYS_FILE)")
	f.StringVar(&d.timestamping, "timestamping", "auto",
		"with --direct: auto (kernel, else userspace), kernel or userspace")
	f.StringVar(&d.taiOffset, "tai-offset", "auto",
		"with --direct: TAI - UTC for PTPv2 timestamps, such as 37s, or auto (the kernel's)")
}

// check refuses the flags that belong to the other way of measuring.
//
//declscope:shared // ping checks them
func (d *directFlags) check(changed func(string) bool) error {
	if !d.on {
		for _, name := range []string{"keys-file", "timestamping", "tai-offset"} {
			if changed(name) {
				return exitf(ExitUsage, "--%s applies to --direct only; gotwampd takes it from its configuration", name)
			}
		}
		return nil
	}
	for _, name := range []string{"socket", "server", "tls-ca", "tls-cert", "tls-key", "tls-server-name", "rpc-timeout"} {
		if changed(name) {
			return exitf(ExitUsage, "--%s is about gotwampd, which --direct does not use", name)
		}
	}
	if _, err := clock.ParseTAI(d.taiOffset); err != nil {
		return exitf(ExitUsage, "--tai-offset: %w", err)
	}
	switch d.timestamping {
	case "auto", "kernel", "userspace":
		return nil
	case "hardware":
		return exitf(ExitUsage, "--timestamping hardware needs gotwampd (daemon.timestamping): --direct takes auto, kernel or userspace")
	default:
		return exitf(ExitUsage, "--timestamping %q is not auto, kernel or userspace", d.timestamping)
	}
}

// keys reads the keys file when the security mode or the STAMP parameters of
// spec take a key, and checks that it has the one spec names.
func (d *directFlags) keys(spec *gotwampv1.TestSpec) (keystore.Store, error) {
	var user string
	switch {
	case spec.GetSecurity() > gotwampv1.SecurityMode_SECURITY_MODE_UNAUTHENTICATED:
		user = "--security"
	case spec.GetStampAuthenticated():
		user = "--stamp-authenticated"
	case spec.GetStampHmacTlv():
		user = "--stamp-hmac-tlv"
	default:
		return nil, nil
	}
	if d.keysFile == "" {
		return nil, exitf(ExitUsage, "%s with --direct needs --keys-file (or GOTWAMP_KEYS_FILE)", user)
	}
	// It refuses a file that others may read, as in gotwampd.
	m, err := keystore.LoadPFS(d.keysFile)
	if err != nil {
		return nil, exitf(ExitUsage, "--keys-file: %w", err)
	}
	if _, ok := m.Passphrase(spec.GetKeyId()); !ok {
		return nil, exitf(ExitUsage, "--key-id %q is not in %s", spec.GetKeyId(), d.keysFile)
	}
	return m, nil
}

// settings returns the settings of this process for a test of spec: the
// built-in ones, and the keys the test needs.
func (d *directFlags) settings(spec *gotwampv1.TestSpec) (*config.Config, keystore.Store, error) {
	keys, err := d.keys(spec)
	if err != nil {
		return nil, nil, err
	}
	cfg := config.Default()
	cfg.Daemon.Timestamping = d.timestamping
	return cfg, keys, nil
}

// resolveTest returns the test that runTest would run, without running it.
//
//declscope:shared // ping --direct --dry-run resolves with it
func (d *directFlags) resolveTest(_ context.Context, spec *gotwampv1.TestSpec) (*gotwampv1.ResolveTestResponse, error) {
	cfg, keys, err := d.settings(spec)
	if err != nil {
		return nil, err
	}
	resp, err := testrun.Resolve(cfg, keys, spec)
	if err != nil {
		return nil, exitf(ExitUsage, "%w", err)
	}
	return resp, nil
}

// directRun is a run in this process.
type directRun struct {
	// events carries the events from the run to recv, which has no buffer of
	// its own: the run queues them (testrun.AdHoc). It is closed at the end,
	// after err is set.
	events chan *gotwampv1.TestEvent
	err    error
	// abort ends the run at once, without delivering the rest; stopRun ends
	// the run and lets it deliver its aborted summary.
	abort, stopRun context.CancelFunc
	aborted        <-chan struct{}
	// delivered tells that recv has returned an event.
	delivered atomic.Bool
	// warned are the warnings about the request.
	warned []string
}

// runTest starts a run in this process: with the built-in sender defaults
// (SPEC appendix A) where spec sets nothing.
//
//declscope:shared // ping measures through it with --direct
func (d *directFlags) runTest(ctx context.Context, spec *gotwampv1.TestSpec) (eventSource, error) {
	cfg, keys, err := d.settings(spec)
	if err != nil {
		return nil, err
	}
	tai, err := clock.ParseTAI(d.taiOffset)
	if err != nil {
		return nil, exitf(ExitUsage, "--tai-offset: %w", err)
	}
	test, err := testrun.NewAdHoc(cfg, keys, spec)
	if err != nil {
		return nil, exitf(ExitUsage, "%w", err)
	}

	ctx, abort := context.WithCancel(ctx)
	runCtx, stopRun := context.WithCancel(ctx)
	r := &directRun{events: make(chan *gotwampv1.TestEvent), abort: abort, stopRun: stopRun, aborted: ctx.Done(), warned: test.Warnings(spec)}
	mon := clock.NewMonitor(clock.Config{TAI: tai})
	mon.Start(ctx)
	runner := &testrun.Runner{Clock: mon.Status, TAIOffset: mon.TAIOffset}
	go func() {
		defer close(r.events)
		if err := test.ResolveTarget(runCtx, runner); err != nil {
			r.err = exitf(ExitUsage, "%w", err)
			return
		}
		go func() {
			_, err := test.Run(runCtx, runner)
			test.End(err)
		}()
		// A failed send means that ctx has ended, and the run with it.
		r.err = test.Deliver(func(ev *gotwampv1.TestEvent) error {
			select {
			case r.events <- ev:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}, stopRun)
	}()
	return r, nil
}

func (r *directRun) warnings() []string { return r.warned }

func (r *directRun) recv() (*gotwampv1.TestEvent, error) {
	select {
	case ev, ok := <-r.events:
		switch {
		case ok:
			r.delivered.Store(true)
			return ev, nil
		case r.err != nil:
			return nil, r.err
		}
		return nil, io.EOF
	case <-r.aborted:
		return nil, exitf(ExitInterrupted, "")
	}
}

func (r *directRun) stop() {
	if !r.delivered.Load() {
		r.abort()
		return
	}
	r.stopRun()
}

// directCloseWait is how long an abandoned run may take to end: enough to
// tell the server with Stop-Sessions, too short to hold up a second Ctrl-C.
const directCloseWait = 500 * time.Millisecond

func (r *directRun) close() {
	r.abort()
	t := time.NewTimer(directCloseWait)
	defer t.Stop()
	for {
		select {
		case _, ok := <-r.events:
			if !ok {
				return
			}
		case <-t.C:
			return
		}
	}
}
