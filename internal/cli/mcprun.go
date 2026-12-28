package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/mcp"
)

// mcpRunMax is the longest test that run_test starts, whatever gotwampd
// allows: a tool call has one answer, and clients do not wait forever.
const mcpRunMax = 5 * time.Minute

// mcpProgressEvery is the least time between two reports of progress.
const mcpProgressEvery = time.Second

// mcpRunResult is the result of run_test.
type mcpRunResult struct {
	RunID string `json:"run_id"`
	// Summary is the RunSummary; a comparison has its ComparisonSummary
	// instead.
	Summary    json.RawMessage `json:"summary,omitempty"`
	Comparison json.RawMessage `json:"comparison,omitempty"`
	// Error is the RunError of a test that failed after it had results.
	Error json.RawMessage `json:"error,omitempty"`
	// Warnings are those of ResolveTest about the arguments.
	Warnings []string `json:"warnings,omitempty"`
}

// mcpRunTool is RunTest, with the summary for its result. A test ends with
// its call: a client that cancels the call or leaves stops the test. So no
// tool has to stop one.
//
//declscope:shared // mcptools.go offers it with --allow-tests
func mcpRunTool(h *mcpHost) mcp.Tool {
	arguments := (&gotwampv1.TestSpec{}).ProtoReflect().Descriptor()
	return mcp.Tool{
		Name: "run_test", Title: "Run a test", Active: true,
		Description: "Measure the path to a reflector now: gotwampd sends test packets to the target, and the result is the summary with packets sent and lost, round-trip time, one-way delays (only valid where owd_valid is true) and jitter; quality tells whether each metric can be used, and thresholds whether the conditions hold that you gave as thresholds. " +
			"With compare, several DSCPs or packet sizes are measured at the same time, and comparison has a summary for each of them instead: rows with too few samples are not evaluated, so do not conclude from them. " +
			"The call returns when the test is over: after about count × interval + timeout. Leave out what you do not need to choose; the target must run a TWAMP reflector (or STAMP, with stamp). " +
			"gotwampd bounds what it accepts: the addresses of targets, also the one a name resolves to, and their ports; packets per second (1/interval), packets (count), duration and packet size of a test; and, for this client and for all clients together, tests at once and packets per period of time. get_status has the values in access.delegation, those of this client in its client; resolve_test checks a test without running it. " +
			"A test beyond a bound is refused with the name and the value of the bound, and nothing is sent. If its name ends in _per_client, this client has used up its own share; max_concurrent and budget_packets are used up by all clients together. Both pass: wait for the time in the error, or until a test has ended, before you try again. The other bounds do not change with time. Each test takes its count from both budgets even if it is canceled. " +
			fmt.Sprintf("A test that can take more than %v is refused here. Canceling the call stops the test.", mcpRunMax),
		InputSchema: mcpSchema(arguments, mcpTestFields, []string{"target"}),
		Call: func(ctx context.Context, args json.RawMessage) (mcp.Result, error) {
			spec := &gotwampv1.TestSpec{}
			if err := protojson.Unmarshal(args, spec); err != nil {
				return mcp.Result{}, fmt.Errorf("invalid arguments: %w", err)
			}
			if err := mcpMissing(spec, []string{"target"}); err != nil {
				return mcp.Result{}, err
			}
			var result mcp.Result
			// The error of f is already for the model where it is not a
			// status of gotwampd.
			var failed error
			err := h.mcpTestCall(func(api mcpTestAPI) error {
				length, warnings, err := h.mcpPlanRun(ctx, api.mcpAPI, spec)
				if err != nil {
					if local, ok := errors.AsType[mcpRefusal](err); ok {
						failed = local
						return nil
					}
					return err
				}
				result, failed, err = h.mcpRun(ctx, api, spec, length, warnings)
				return err
			})
			return result, errors.Join(err, failed)
		},
	}
}

// mcpRefusal is why run_test does not ask gotwampd for a test.
type mcpRefusal string

func (r mcpRefusal) Error() string { return string(r) }

// mcpPlanRun returns the longest time that the test spec takes, the answers of
// its server included, and the warnings about it, or an error if it must not be
// asked for.
func (h *mcpHost) mcpPlanRun(ctx context.Context, api mcpAPI, spec *gotwampv1.TestSpec) (length time.Duration, warnings []string, err error) {
	ctx, cancel := context.WithTimeout(ctx, h.timeout)
	defer cancel()
	// A gotwampd that does not know delegated tests ignores that this client
	// asks for no more, and would run any test.
	st, err := api.GetStatus(ctx, &gotwampv1.GetStatusRequest{})
	if err != nil {
		return 0, nil, err
	}
	switch st.GetAccess().GetLevel() {
	case gotwampv1.AccessLevel_ACCESS_LEVEL_DELEGATED:
	case gotwampv1.AccessLevel_ACCESS_LEVEL_READ_ONLY:
		return 0, nil, mcpRefusal("this client may only read: its certificate is in daemon.api.tcp.read_only_names of gotwampd, not in delegated_names")
	default:
		return 0, nil, mcpRefusal("this gotwampd is too old for run_test: it cannot bound the tests of an agent")
	}
	resolved, err := api.ResolveTest(ctx, &gotwampv1.ResolveTestRequest{Spec: spec})
	if err != nil {
		switch status.Code(err) {
		case codes.InvalidArgument, codes.PermissionDenied, codes.FailedPrecondition:
			// RunTest refuses it as well, and leaves an audit record.
			return mcpRunMax, nil, nil
		default:
			// A failed RPC tells us neither the duration nor which
			// test parameters gotwampd understands.
			return 0, nil, err
		}
	}
	if incompleteResolution(resolved.GetSpec()) {
		return 0, nil, mcpRefusal("gotwampd returned an incomplete ResolveTest response")
	}
	if spec.GetCompare() != nil && resolved.GetSpec().GetCompare() == nil {
		return 0, nil, mcpRefusal("this gotwampd is too old for compare: it would measure one value only")
	}
	if spec.GetDontFragment() && resolved.GetSpec().DontFragment == nil {
		return 0, nil, mcpRefusal("this gotwampd is too old for dont_fragment: it would fragment the test packets")
	}
	length = runDeadline(resolved.GetSpec(), 0)
	if length > mcpRunMax {
		return 0, nil, mcpRefusal(fmt.Sprintf("the test can take %v, and a call at most %v: use a smaller count, interval or timeout", length, mcpRunMax))
	}
	if setup := controlSetup(resolved.GetSpec()); setup > 0 {
		length += setup + resolved.GetSpec().GetControlTimeout().AsDuration() // the last for Start-Ack
	}
	return length, resolved.GetWarnings(), nil
}

// mcpRun runs the test spec, which takes up to length, and adds warnings to
// its results. A test without results is failed; an err is one of the RPC.
func (h *mcpHost) mcpRun(ctx context.Context, api mcpTestAPI, spec *gotwampv1.TestSpec, length time.Duration, warnings []string) (result mcp.Result, failed, err error) {
	// The time that gotwampd has for the setup, as for "gotwamp ping", and
	// for the end.
	limit := length + 3*h.timeout
	ctx, cancel := context.WithTimeoutCause(ctx, limit, fmt.Errorf("the test did not end within %v", limit))
	defer cancel()
	stream, err := api.RunTest(ctx, &gotwampv1.RunTestRequest{Spec: spec})
	if err != nil {
		return result, nil, err
	}
	var (
		run = mcpRunResult{Warnings: warnings}
		// results is the summary or the comparison.
		results interface {
			proto.Message
			GetAborted() bool
		}
		into     *json.RawMessage
		runError *gotwampv1.RunError
		progress = mcpProgress{ctx: ctx, highest: map[uint32]uint32{}}
	)
	for {
		ev, recvErr := stream.Recv()
		if errors.Is(recvErr, io.EOF) {
			break
		}
		if recvErr != nil {
			if results == nil {
				if ctx.Err() != nil {
					return result, context.Cause(ctx), nil
				}
				return result, nil, recvErr
			}
			// It was cut short, and there are results.
			result.Notes = append(result.Notes, "The test ended early: "+h.rpcError(recvErr).Error())
			break
		}
		if ev.GetRunId() != "" {
			run.RunID = ev.GetRunId()
		}
		switch e := ev.GetEvent().(type) {
		case *gotwampv1.TestEvent_Started:
			progress.total += e.Started.GetSpec().GetCount()
		case *gotwampv1.TestEvent_Packet:
			progress.packet(ev.GetRow(), e.Packet.GetSeq())
		case *gotwampv1.TestEvent_Lost:
			progress.packet(ev.GetRow(), e.Lost.GetSeq())
		case *gotwampv1.TestEvent_Summary:
			results, into = e.Summary, &run.Summary
		case *gotwampv1.TestEvent_Comparison:
			results, into = e.Comparison, &run.Comparison
		case *gotwampv1.TestEvent_Error:
			runError = e.Error
		}
	}
	if results == nil {
		if runError != nil {
			return result, fmt.Errorf("the test failed (%s, %v): %s", runError.GetStage(), runError.GetReason(), runError.GetMessage()), nil
		}
		return result, errors.New("the test was stopped before it had results"), nil
	}
	if *into, err = jsonl.Marshal(results); err != nil {
		return result, err, nil
	}
	if runError != nil {
		if run.Error, err = jsonl.Marshal(runError); err != nil {
			return result, err, nil
		}
		result.Notes = append(result.Notes, "The test failed; the results are those until then.")
	} else if results.GetAborted() && len(result.Notes) == 0 {
		result.Notes = append(result.Notes, "The test was stopped early; the results are those until then.")
	}
	result.JSON, err = json.Marshal(run)
	return result, err, nil
}

// mcpProgress tells the client how many packets of a test are decided.
type mcpProgress struct {
	ctx   context.Context //nolint:containedctx // the call's
	total uint32
	// highest is by the row of a comparison; another test has only row 0.
	highest map[uint32]uint32
	last    time.Time
}

// packet notes that the packet seq of row came back or was lost.
func (p *mcpProgress) packet(row, seq uint32) {
	p.highest[row] = max(p.highest[row], seq+1)
	if now := time.Now(); now.Sub(p.last) >= mcpProgressEvery {
		p.last = now
		var n uint32
		for _, h := range p.highest {
			n += h
		}
		mcp.ReportProgress(p.ctx, float64(n), float64(p.total), fmt.Sprintf("%d of %d packets", n, p.total))
	}
}
