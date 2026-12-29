package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync/atomic"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/testrun"
	"github.com/Akkanbe/gotwamp/internal/twamp/deviate"
)

// daemonRun is a run of gotwampd, over the RunTest stream.
type daemonRun struct {
	g      *globals
	conn   *grpc.ClientConn
	client gotwampv1.SenderServiceClient
	stream gotwampv1.SenderService_RunTestClient
	cancel context.CancelFunc
	// deadline cancels the RPC when gotwampd overstays the run's length;
	// expired tells that it did.
	deadline *time.Timer
	longest  time.Duration // longest run announced so far
	expired  atomic.Bool
	// runID is what StopTest takes, known from the first event.
	runID atomic.Pointer[string]
	// warned are the warnings about the request.
	warned []string
}

// runTest starts a run on gotwampd.
//
//declscope:shared // ping measures through it without --direct
func (g *globals) runTest(ctx context.Context, spec *gotwampv1.TestSpec) (eventSource, error) {
	if err := g.checkKnown(ctx, spec); err != nil {
		return nil, err
	}
	conn, err := g.conn()
	if err != nil {
		return nil, err
	}
	resolved := g.resolved(ctx, conn, spec)
	// The RPC lasts as long as the measurement (SPEC §10.1). Only gotwampd
	// knows the parameters the request left to sender.defaults, so the
	// deadline covers the setup until RunStarted brings the resolved spec,
	// and then the run itself (see runDeadline).
	ctx, cancel := context.WithCancel(ctx)
	r := &daemonRun{g: g, conn: conn, client: gotwampv1.NewSenderServiceClient(conn), cancel: cancel, warned: resolved.GetWarnings()}
	setup := 2 * g.timeout
	if spec.GetCompare() != nil {
		setup *= 2 // its rows are set up one after the other, and told of together
	}
	r.deadline = time.AfterFunc(setup+controlSetup(resolved.GetSpec()), func() {
		r.expired.Store(true)
		cancel()
	})
	if r.stream, err = r.client.RunTest(ctx, &gotwampv1.RunTestRequest{Spec: spec}); err != nil {
		r.close()
		if r.expired.Load() {
			return nil, exitf(ExitFailure, "gotwampd did not answer within --rpc-timeout %v", g.timeout)
		}
		return nil, g.rpcError(err)
	}
	return r, nil
}

// resolved returns what gotwampd makes of spec, with the control timeout and
// the warnings: only it knows sender.defaults. It is not asked about a Light
// test that can have no warning. An error, for which the result is nil, is left
// to RunTest, which refuses the test for the same reason, and in the audit log;
// an older gotwampd does not know the RPC.
func (g *globals) resolved(ctx context.Context, conn *grpc.ClientConn, spec *gotwampv1.TestSpec) *gotwampv1.ResolveTestResponse {
	if spec.GetMode() == gotwampv1.Mode_MODE_LIGHT && !testrun.MayWarn(spec) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, g.timeout)
	defer cancel()
	resp, err := gotwampv1.NewSenderServiceClient(conn).ResolveTest(ctx, &gotwampv1.ResolveTestRequest{Spec: spec})
	if err != nil {
		return nil
	}
	return resp
}

// controlSetup is how long the server of a Full test may take until
// RunStarted, with control_timeout for each answer; 0 for a Light one.
//
//declscope:shared // run_test of "gotwamp mcp" waits as long
func controlSetup(spec *gotwampv1.TestSpec) time.Duration {
	if spec.GetMode() == gotwampv1.Mode_MODE_LIGHT {
		return 0
	}
	answers := 4 // the connection, Server Greeting, Server-Start, Accept-Session
	if rows := len(spec.GetCompare().GetValues()); rows > 0 {
		// Each row has an Accept-Session, and after a refusal they are set up
		// once more, with a connection each at the same time (SPEC §5.6.2).
		answers += rows - 1 + 4
	}
	return time.Duration(answers) * spec.GetControlTimeout().AsDuration()
}

// resolveTest returns the test that gotwampd would run, without running it. A
// gotwampd that does not know the RPC refuses it, and runs nothing either.
//
//declscope:shared // ping --dry-run resolves with it
func (g *globals) resolveTest(ctx context.Context, spec *gotwampv1.TestSpec) (*gotwampv1.ResolveTestResponse, error) {
	conn, err := g.conn()
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(ctx, g.timeout)
	defer cancel()
	resp, err := gotwampv1.NewSenderServiceClient(conn).ResolveTest(ctx, &gotwampv1.ResolveTestRequest{Spec: spec})
	if status.Code(err) == codes.Unimplemented {
		if spec.GetProfile() != "" {
			return nil, errProfileUnknown()
		}
		if spec.GetCompare() != nil {
			return nil, errComparisonUnknown()
		}
		if asksForQuality(spec) {
			return nil, errQualityUnknown()
		}
		if spec.GetDontFragment() {
			return nil, errDontFragmentUnknown()
		}
		return nil, exitf(ExitProtocol, "this gotwampd is too old for --dry-run")
	}
	if err != nil {
		return nil, g.rpcError(err)
	}
	if incompleteResolution(resp.GetSpec()) {
		return nil, exitf(ExitProtocol, "gotwampd returned an incomplete ResolveTest response")
	}
	// One that knows a field always sets it.
	if spec.GetProfile() != "" && resp.GetSpec().Profile == nil {
		return nil, errProfileUnknown()
	}
	if asksForQuality(spec) && resp.GetSpec().Thresholds == nil {
		return nil, errQualityUnknown()
	}
	if spec.GetCompare() != nil && resp.GetSpec().GetCompare() == nil {
		return nil, errComparisonUnknown()
	}
	if spec.GetDontFragment() && resp.GetSpec().DontFragment == nil {
		return nil, errDontFragmentUnknown()
	}
	return resp, nil
}

// incompleteResolution reports a missing test or a comparison without rows.
//
//declscope:shared // run_test also checks the plan before starting a measurement
func incompleteResolution(s *gotwampv1.TestSpec) bool {
	return s == nil || s.GetCompare() != nil && len(s.GetCompare().GetValues()) == 0
}

// checkKnown makes sure that gotwampd applies the peer profile, the thresholds,
// the comparison and dont_fragment of spec, before a request that takes effect. A gotwampd
// that does not know the fields would leave them out: it would measure with
// other settings, and pass every result.
//
//declscope:shared // session add and update check their test with it
func (g *globals) checkKnown(ctx context.Context, spec *gotwampv1.TestSpec) error {
	if spec.GetProfile() == "" && !asksForQuality(spec) && spec.GetCompare() == nil && !spec.GetDontFragment() {
		return nil
	}
	// A session may have a count that an ad hoc test may not.
	probe := proto.CloneOf(spec)
	probe.Count = proto.Uint32(uint32(max(1, len(spec.GetCompare().GetValues())))) //nolint:gosec // G115: from the command line
	if asksForQuality(spec) {
		probe.MinSamples = proto.Uint32(1) // more would never arrive
	}
	if spec.GetCompare() != nil && spec.GetThresholds() != "" {
		// One without comparisons would refuse the conditions against the
		// baseline before it could be told that it is too old.
		probe.Thresholds = proto.String("loss>0")
	}
	_, err := g.resolveTest(ctx, probe)
	return err
}

func errDontFragmentUnknown() error {
	return exitf(ExitProtocol, "this gotwampd is too old for --dont-fragment: it would fragment the test packets")
}

func errProfileUnknown() error {
	return exitf(ExitProtocol, "this gotwampd is too old for peer profiles (--profile)")
}

//declscope:shared // a ping without the outcome it asked for ends with it
func errQualityUnknown() error {
	return exitf(ExitProtocol, "this gotwampd is too old for thresholds (--fail-on, --min-samples, --accuracy-budget)")
}

func (r *daemonRun) warnings() []string { return r.warned }

func (r *daemonRun) recv() (*gotwampv1.TestEvent, error) {
	ev, err := r.stream.Recv()
	switch {
	case errors.Is(err, io.EOF):
		return nil, io.EOF
	case err != nil && r.expired.Load():
		return nil, exitf(ExitFailure, "%w", overdueError{r.g.timeout})
	case err != nil:
		return nil, r.g.rpcError(err)
	}
	if s := ev.GetStarted(); s != nil {
		slack := r.g.timeout
		if s.GetSpec().GetMode() != gotwampv1.Mode_MODE_LIGHT {
			slack += s.GetSpec().GetControlTimeout().AsDuration() // for Start-Ack
		}
		if ev.Row != nil {
			slack += 2*r.g.timeout + controlSetup(s.GetSpec()) // the other rows can still be setting up
		}
		// Rows start in any order. The last one may have one fewer
		// packet, but the RPC must last until the longest row ends.
		r.longest = max(r.longest, runDeadline(s.GetSpec(), slack))
		r.deadline.Reset(r.longest)
	}
	if id := ev.GetRunId(); id != "" && r.runID.Load() == nil {
		r.runID.Store(&id)
	}
	return ev, nil
}

// stop asks gotwampd to stop the run, which then streams the aborted
// summary. It does not wait for the answer.
func (r *daemonRun) stop() {
	id := r.runID.Load()
	if id == nil {
		r.cancel()
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := r.client.StopTest(ctx, &gotwampv1.StopTestRequest{RunId: *id}); err != nil {
			r.cancel()
		}
	}()
}

func (r *daemonRun) close() {
	r.deadline.Stop()
	r.cancel()
	_ = r.conn.Close()
}

// overdueError tells that gotwampd did not end a run in time, which is
// reported even after an interrupt.
//
//declscope:shared // ping tells it from an interrupted run
type overdueError struct {
	//declscope:private
	timeout time.Duration
}

func (e overdueError) Error() string {
	return fmt.Sprintf("gotwampd did not finish the run in time (--rpc-timeout %v beyond the measurement)", e.timeout)
}

// runDeadline is how long a run of the resolved spec may take from its
// start: count × interval + timeout, and end_delay unless the test is a
// TWAMP Light one, which does not wait for it, plus slack for the summary
// and the Stop-Sessions exchange. An exponential schedule may take longer
// than count × interval, and more so the few packets of a row of a
// comparison.
//
//declscope:shared // run_test of "gotwamp mcp" bounds its runs with it
func runDeadline(spec *gotwampv1.TestSpec, slack time.Duration) time.Duration {
	sending := time.Duration(spec.GetCount()) * spec.GetInterval().AsDuration()
	if spec.GetIntervalDistribution() == gotwampv1.IntervalDistribution_INTERVAL_DISTRIBUTION_EXPONENTIAL {
		sending = deviate.Budget(int(spec.GetCount()), spec.GetInterval().AsDuration())
		if n := len(spec.GetCompare().GetValues()); n > 0 {
			sending = max(sending, deviate.Budget((int(spec.GetCount())+n-1)/n, time.Duration(n)*spec.GetInterval().AsDuration()))
		}
	}
	run := sending + spec.GetTimeout().AsDuration()
	if spec.GetMode() != gotwampv1.Mode_MODE_LIGHT {
		run += spec.GetCompat().GetEndDelay().AsDuration()
	}
	return max(run, 0) + slack
}
