package daemon

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/export/prom"
	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/testrun"
)

// delegation holds the ad hoc tests of delegated clients within
// daemon.delegation, for all of them together, and records them in the log
// (SPEC §9.5, ADR 0026).
//
//declscope:shared // Start builds it; the RPCs of ad hoc tests go through it
type delegation struct {
	//declscope:private
	limits config.Delegation
	//declscope:private
	destinations []netip.Prefix
	// log takes the audit records.
	//
	//declscope:private
	log *slog.Logger

	//declscope:private
	mu sync.Mutex
	//declscope:private
	running int
	//declscope:private
	budget packetBudget
	// tests, refusals and sent are the counters of stats.
	//
	//declscope:private
	tests, refusals map[string]uint64
	//declscope:private
	sent uint64
}

// newDelegation returns the delegation that a valid configuration describes.
//
//declscope:shared // Start builds it
func newDelegation(c config.Delegation, log *slog.Logger) (*delegation, error) {
	d := &delegation{
		limits: c, log: log, budget: packetBudget{limit: c.BudgetPackets, period: c.BudgetPeriod},
		tests: map[string]uint64{}, refusals: map[string]uint64{},
	}
	for _, s := range c.Destinations {
		p, err := config.ParsePrefix(s)
		if err != nil {
			return nil, fmt.Errorf("daemon.delegation.destinations: %w", err)
		}
		d.destinations = append(d.destinations, p)
	}
	for _, r := range refusalReasons {
		d.refusals[r] = 0
	}
	for _, o := range testOutcomes {
		d.tests[o] = 0
	}
	return d, nil
}

// Why a delegated test is refused, in the audit records and the metrics.
const (
	refusedInvalid     = "invalid"     // as the test of any client
	refusedDisabled    = "disabled"    // nothing is delegated, or there is no sender
	refusedDestination = "destination" // outside destinations
	refusedPath        = "path"        // another source address or interface
	refusedRate        = "rate"
	refusedPackets     = "packets"
	refusedDuration    = "duration"
	refusedPadding     = "padding"
	refusedConcurrency = "concurrency"
	refusedBudget      = "budget"
)

var refusalReasons = []string{
	refusedInvalid, refusedDisabled, refusedDestination, refusedPath, refusedRate, refusedPackets,
	refusedDuration, refusedPadding, refusedConcurrency, refusedBudget,
}

// How a delegated test ended, in the audit records and the metrics.
const (
	outcomeCompleted = "completed"
	outcomeStopped   = "stopped" // by StopTest, by the client's leaving or with gotwampd
	outcomeTimeLimit = "time_limit"
	outcomeFailed    = "failed"
)

var testOutcomes = []string{outcomeCompleted, outcomeStopped, outcomeTimeLimit, outcomeFailed}

// refusal is the error of a test that exceeds a bound.
type refusal struct {
	reason  string
	code    codes.Code
	message string
}

func (r *refusal) Error() string { return r.message }

// GRPCStatus makes a refusal the status of the RPC.
func (r *refusal) GRPCStatus() *status.Status { return status.New(r.code, r.message) }

// forbidden refuses a test that no waiting makes acceptable.
func forbidden(reason, format string, args ...any) error {
	return &refusal{reason: reason, code: codes.PermissionDenied, message: fmt.Sprintf(format, args...)}
}

// exhausted refuses a test that can be accepted later.
func exhausted(reason, format string, args ...any) error {
	return &refusal{reason: reason, code: codes.ResourceExhausted, message: fmt.Sprintf(format, args...)}
}

// check returns an error for a test that exceeds a bound of one test. It
// needs no network: a target that is a name passes, and its address is
// checked before the test starts. defaults are sender.defaults. A comparison
// counts as the one test whose traffic it has. dont_fragment needs no bound: a
// test with it sends no more and no larger packets than one without, and no
// fragments.
//
//declscope:shared // RunTest and ResolveTest check a request with it
func (d *delegation) check(test *testrun.AdHoc, defaults *config.TestParams, spec *gotwampv1.TestSpec) error {
	l, p := &d.limits, &test.Params
	length := test.Length()
	switch {
	case len(d.destinations) == 0:
		return forbidden(refusedDisabled, "this gotwampd delegates no tests (daemon.delegation.destinations is empty)")
	case spec.GetSourceAddress() != "":
		// Another source or interface can lead to another host of the same
		// address, in another VRF.
		return forbidden(refusedPath, "a delegated test cannot choose its source address")
	case p.Interface != defaults.Interface:
		return forbidden(refusedPath, "a delegated test cannot choose its interface; it uses that of sender.defaults, %q", defaults.Interface)
	case p.Count < 1 || p.Count > l.MaxPackets:
		return forbidden(refusedPackets, "%d packets are more than a delegated test may have, %d (daemon.delegation.max_packets)", p.Count, l.MaxPackets)
	case time.Duration(l.MaxRatePPS)*p.Interval < time.Second:
		return forbidden(refusedRate, "an interval of %v is more than the %d packets per second of a delegated test (daemon.delegation.max_rate_pps); use at least %v",
			p.Interval, l.MaxRatePPS, (time.Second+time.Duration(l.MaxRatePPS)-1)/time.Duration(l.MaxRatePPS))
	case length > l.MaxDuration:
		return forbidden(refusedDuration, "the test can take %v, more than the %v of a delegated test (daemon.delegation.max_duration): packets × interval + timeout + 1s count", length, l.MaxDuration)
	case p.Padding > l.MaxPadding:
		return forbidden(refusedPadding, "%d octets of padding are more than a delegated test may have, %d (daemon.delegation.max_padding)", p.Padding, l.MaxPadding)
	}
	if a, err := netip.ParseAddr(spec.GetTarget()); err == nil {
		return d.checkAddress(spec.GetTarget(), a)
	}
	return nil
}

// checkAddress returns an error for a target whose address a is not one of
// the destinations. An IPv4 address in IPv6 form is that IPv4 address, and
// the zone of a link-local address does not count.
func (d *delegation) checkAddress(target string, a netip.Addr) error {
	a = a.Unmap().WithZone("")
	subject := target + " resolves to " + a.String() + ", which"
	if _, err := netip.ParseAddr(target); err == nil {
		subject = a.String()
	}
	if a.IsUnspecified() || a.IsMulticast() || a == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
		// Not even where the prefixes cover it: it is not one host.
		return forbidden(refusedDestination, "%s is not the address of one host", subject)
	}
	for _, p := range d.destinations {
		if p.Contains(a) {
			return nil
		}
	}
	return forbidden(refusedDestination, "%s is not an allowed destination of delegated tests (daemon.delegation.destinations: %s)", subject, d.destinationText())
}

// destinationText lists the destinations, or the first of many.
func (d *delegation) destinationText() string {
	const most = 10
	var list []string
	for i, p := range d.destinations {
		if i == most {
			list = append(list, fmt.Sprintf("and %d more", len(d.destinations)-most))
			break
		}
		list = append(list, p.String())
	}
	return strings.Join(list, ", ")
}

// delegatedTest is an ad hoc test that a delegated client asked for. A nil
// one stands for the test of a client with full access: its methods do
// nothing.
//
//declscope:shared // RunTest accompanies the test with it
type delegatedTest struct {
	//declscope:private
	d *delegation
	//declscope:private
	target string
	// log is the audit log with what is known of the test.
	//
	//declscope:private
	log *slog.Logger
	// slot tells that the test counts as running, charged with how many
	// packets.
	//
	//declscope:private
	slot bool
	//declscope:private
	charged int
	//declscope:private
	begun time.Time
	//declscope:private
	timer *time.Timer
	// expired is set when the test takes longer than max_duration, and
	// cutShort if that ended it.
	//
	//declscope:private
	expired atomic.Bool
	//declscope:private
	cutShort bool
}

// auditText cuts what a client wrote for an audit record. Valid names and
// addresses are shorter.
func auditText(s string) string { return s[:min(len(s), 300)] }

// request notes that c asks for a test.
//
//declscope:shared // RunTest starts with it
func (d *delegation) request(c caller, spec *gotwampv1.TestSpec) *delegatedTest {
	if c.level >= accessFull {
		return nil
	}
	t := &delegatedTest{d: d, target: spec.GetTarget()}
	t.log = d.log.With("client", c.name, "client_id", c.id, "remote", c.remote, "target", auditText(t.target))
	if a := spec.GetSourceAddress(); a != "" {
		t.log = t.log.With("source_address", auditText(a))
	}
	return t
}

// describe adds the parameters of the test to its audit records.
//
//declscope:shared // RunTest calls it once they are known
func (t *delegatedTest) describe(test *testrun.AdHoc) {
	if t == nil {
		return
	}
	p := &test.Params
	t.log = t.log.With("run_id", test.ID, "mode", p.Mode, "control_port", p.ControlPort, "receiver_port", p.ReceiverPort,
		"packets", p.Count, "interval", p.Interval, "interval_distribution", p.IntervalDistribution, "timeout", p.Timeout,
		"padding", p.Padding, "dont_fragment", p.DontFragment, "interface", p.Interface, "dscp", int(p.DSCP), "security", p.Security, "key_id", p.KeyID, "profile", p.Profile)
	if c := test.Comparison(); c != "" {
		t.log = t.log.With("compare", c)
	}
}

// lookupTimeout bounds the lookup of the target of a delegated test, which
// holds one of the max_concurrent places.
const lookupTimeout = 10 * time.Second

// admit looks up the address of the target and takes a place and packets for
// the test, or refuses it. The test then goes to that address, whatever the
// name resolves to later. Every test passes here, also with a nil t.
//
//declscope:shared // RunTest calls it before it starts the run
func (t *delegatedTest) admit(ctx context.Context, test *testrun.AdHoc, r *testrun.Runner) error {
	if t == nil {
		if err := test.ResolveTarget(ctx, r); err != nil {
			return invalid("%v", err)
		}
		return nil
	}
	d := t.d
	d.mu.Lock()
	if d.running >= d.limits.MaxConcurrent {
		d.mu.Unlock()
		return exhausted(refusedConcurrency, "%d delegated tests are running, the limit for all clients together (daemon.delegation.max_concurrent); try again when one has ended", d.limits.MaxConcurrent)
	}
	d.running++
	t.slot = true
	d.mu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	if err := test.ResolveTarget(ctx, r); err != nil {
		return invalid("%v", err)
	}
	t.log = t.log.With("address", test.Address().String())
	if err := d.checkAddress(t.target, test.Address()); err != nil {
		return err
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	now, n := time.Now(), test.Params.Count
	if d.budget.charge(n, now) {
		t.charged = n
		return nil
	}
	when := ""
	if w := d.budget.wait(n, now); w > 0 {
		when = fmt.Sprintf("; there is room for it in %v", w.Truncate(time.Second)+time.Second)
	}
	return exhausted(refusedBudget, "%d packets are more than is left of the budget of delegated tests, %d of %d in %v for all clients together (daemon.delegation.budget_packets)%s",
		n, max(d.budget.remaining(now), 0), d.limits.BudgetPackets, d.limits.BudgetPeriod, when)
}

// refused records that the test did not start because of err, gives back
// what it took and returns err.
//
//declscope:shared // RunTest ends with it when it refuses a test
func (t *delegatedTest) refused(err error) error {
	if t == nil {
		return err
	}
	reason := refusedInvalid
	if r, ok := errors.AsType[*refusal](err); ok {
		reason = r.reason
	} else if c := status.Code(err); c == codes.ResourceExhausted {
		reason = refusedConcurrency // daemon.limits.max_concurrent_tests
	} else if c == codes.FailedPrecondition {
		reason = refusedDisabled // sender.enabled
	}
	d := t.d
	d.mu.Lock()
	if t.slot {
		d.running--
	}
	d.budget.giveBack(t.charged)
	d.refusals[reason]++
	d.mu.Unlock()
	t.log.Warn("delegated test refused", "reason", reason, "error", status.Convert(err).Message())
	return err
}

// started records the start of the test, which stop ends when it takes
// longer than max_duration.
//
//declscope:shared // RunTest calls it when it starts the run
func (t *delegatedTest) started(stop func()) {
	if t == nil {
		return
	}
	t.begun = time.Now()
	t.timer = time.AfterFunc(t.d.limits.MaxDuration, func() {
		t.expired.Store(true)
		stop()
	})
	t.log.Info("delegated test started")
}

// ended records the end of the test and frees its place. Its packets stay
// charged, sent or not: a client cannot start test after test and stop each
// of them at once.
//
//declscope:shared // RunTest calls it when the run is over
func (t *delegatedTest) ended(sum *sender.Summary, sid []byte, err error) {
	if t == nil {
		return
	}
	t.timer.Stop()
	outcome := outcomeCompleted
	switch {
	case t.expired.Load() && err != nil:
		outcome, t.cutShort = outcomeTimeLimit, true
	case errors.Is(err, context.Canceled):
		outcome = outcomeStopped
	case err != nil:
		outcome = outcomeFailed
	}
	d := t.d
	now := time.Now()
	d.mu.Lock()
	d.running--
	d.budget.end(t.charged, now)
	left := d.budget.remaining(now)
	d.tests[outcome]++
	d.sent += sum.Sent
	d.mu.Unlock()
	t.log.Info("delegated test ended", "outcome", outcome, "took", now.Sub(t.begun), "remote_endpoint", sum.Remote, "sid", hex.EncodeToString(sid),
		"sent", sum.Sent, "received", sum.Received, "lost", sum.Lost, "error", err, "budget_remaining", left)
}

// overtime is the status of a test that was stopped at max_duration, after
// its aborted summary; otherwise nil. The test must have ended.
//
//declscope:shared // RunTest ends the stream with it
func (t *delegatedTest) overtime() error {
	if t == nil || !t.cutShort {
		return nil
	}
	return exhausted(outcomeTimeLimit, "the test was stopped after %v, the longest a delegated test may take (daemon.delegation.max_duration)", t.d.limits.MaxDuration)
}

// access describes what c may do.
//
//declscope:shared // GetStatus and GetCapabilities return it
func (d *delegation) access(c caller) *gotwampv1.ClientAccess {
	a := &gotwampv1.ClientAccess{}
	switch c.level {
	case accessReadOnly:
		a.Level = gotwampv1.AccessLevel_ACCESS_LEVEL_READ_ONLY
		return a
	case accessDelegated:
		a.Level = gotwampv1.AccessLevel_ACCESS_LEVEL_DELEGATED
	case accessFull:
		a.Level = gotwampv1.AccessLevel_ACCESS_LEVEL_FULL
	}
	if len(d.destinations) == 0 {
		return a
	}
	s := d.stats()
	l := &d.limits
	a.Delegation = &gotwampv1.DelegationStatus{
		MaxRatePps: count32(l.MaxRatePPS), MaxPackets: count32(l.MaxPackets), MaxDuration: durationpb.New(l.MaxDuration), MaxPadding: count32(l.MaxPadding),
		MaxConcurrent: count32(l.MaxConcurrent), Running: count32(s.Running),
		BudgetPackets: count32(l.BudgetPackets), BudgetPeriod: durationpb.New(l.BudgetPeriod), BudgetRemaining: count32(s.BudgetRemaining),
	}
	for _, p := range d.destinations {
		a.Delegation.Destinations = append(a.Delegation.Destinations, p.String())
	}
	return a
}

// metrics returns what the Prometheus exporter reports, nil where nothing is
// delegated.
//
//declscope:shared // newCollector exports it
func (d *delegation) metrics() func() prom.DelegationStats {
	if len(d.destinations) == 0 {
		return nil
	}
	return d.stats
}

func (d *delegation) stats() prom.DelegationStats {
	d.mu.Lock()
	defer d.mu.Unlock()
	return prom.DelegationStats{
		Tests: maps.Clone(d.tests), Refused: maps.Clone(d.refusals), Running: d.running, PacketsSent: d.sent,
		BudgetRemaining: d.budget.remaining(time.Now()),
	}
}
