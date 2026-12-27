package daemon

import (
	"cmp"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"slices"
	"strings"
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
// daemon.delegation, each client and all of them together, and records them
// in the log (SPEC §9.5, ADR 0026, ADR 0030).
//
//declscope:shared // Start builds it; the RPCs of ad hoc tests go through it
type delegation struct {
	//declscope:private
	limits config.Delegation
	//declscope:private
	destinations []netip.Prefix
	//declscope:private
	controlPorts, lightPorts, senderPorts config.PortRanges
	// log takes the audit records.
	//
	//declscope:private
	log *slog.Logger
	//declscope:private
	use *delegationUse
}

// newDelegation returns the delegation that a valid configuration describes,
// with the clients of daemon.api.tcp.delegated_names.
//
//declscope:shared // Start builds it
func newDelegation(c config.Delegation, clients []string, log *slog.Logger) (*delegation, error) {
	d := &delegation{limits: c, log: log, use: newDelegationUse(c, clients)}
	for _, s := range c.Destinations {
		p, err := config.ParsePrefix(s)
		if err != nil {
			return nil, fmt.Errorf("daemon.delegation.destinations: %w", err)
		}
		d.destinations = append(d.destinations, p)
	}
	for _, p := range []struct {
		key  string
		list []string
		to   *config.PortRanges
	}{
		{"control_ports", c.ControlPorts, &d.controlPorts},
		{"light_ports", c.LightPorts, &d.lightPorts},
		{"sender_ports", c.SenderPorts, &d.senderPorts},
	} {
		ports, err := config.ParsePortRanges(p.list)
		if err != nil {
			return nil, fmt.Errorf("daemon.delegation.%s: %w", p.key, err)
		}
		*p.to = ports
	}
	return d, nil
}

// Why a delegated test is refused, in the audit records and the metrics.
const (
	refusedInvalid     = "invalid"     // as the test of any client
	refusedDisabled    = "disabled"    // nothing is delegated, or there is no sender
	refusedDestination = "destination" // outside destinations
	refusedPort        = "port"        // outside control_ports, light_ports or sender_ports
	refusedPath        = "path"        // another source address or interface
	refusedRate        = "rate"
	refusedPackets     = "packets"
	refusedDuration    = "duration"
	refusedPadding     = "padding"
	// The limits of one client, and those of all together.
	refusedClientConcurrency = "client_concurrency"
	refusedConcurrency       = "concurrency"
	refusedClientBudget      = "client_budget"
	refusedBudget            = "budget"
)

//declscope:shared // delegationuse.go counts by them
var refusalReasons = []string{
	refusedInvalid, refusedDisabled, refusedDestination, refusedPort, refusedPath, refusedRate, refusedPackets,
	refusedDuration, refusedPadding, refusedClientConcurrency, refusedConcurrency, refusedClientBudget, refusedBudget,
}

// How a delegated test ended, in the audit records and the metrics.
const (
	outcomeCompleted = "completed"
	outcomeStopped   = "stopped" // by StopTest, by the client's leaving or with gotwampd
	outcomeTimeLimit = "time_limit"
	outcomeFailed    = "failed"
)

//declscope:shared // delegationuse.go counts by them
var testOutcomes = []string{outcomeCompleted, outcomeStopped, outcomeTimeLimit, outcomeFailed}

// refusal is the error of a test that exceeds a bound.
type refusal struct {
	reason  string
	code    codes.Code
	message string
	// usedBy are the clients that use the most of what is exhausted. It is
	// for the audit records only: a client is not told of the others.
	usedBy string
}

func (r *refusal) Error() string { return r.message }

// GRPCStatus makes a refusal the status of the RPC.
func (r *refusal) GRPCStatus() *status.Status { return status.New(r.code, r.message) }

// forbidden refuses a test that no waiting makes acceptable.
func forbidden(reason, format string, args ...any) error {
	return &refusal{reason: reason, code: codes.PermissionDenied, message: fmt.Sprintf(format, args...)}
}

// exhausted refuses a test that can be accepted later.
func exhausted(reason, format string, args ...any) *refusal {
	return &refusal{reason: reason, code: codes.ResourceExhausted, message: fmt.Sprintf(format, args...)}
}

// check returns an error for a test that exceeds a bound of one test. It
// needs no network: a target that is a name passes, and its address is
// checked before the test starts. defaults are sender.defaults. A comparison
// counts as the one test whose traffic it has. ADR 0030 says for each field of
// TestSpec what bounds it, or why nothing has to; a new one needs a row there.
//
//declscope:shared // RunTest and ResolveTest check a request with it
func (d *delegation) check(test *testrun.AdHoc, defaults *config.TestParams, spec *gotwampv1.TestSpec) error {
	l, p := &d.limits, &test.Params
	length := test.Length()
	lightPort := cmp.Or(p.ReceiverPort, config.LightPort)
	from := config.SinglePort(p.SenderPort)
	if p.SenderPort == 0 {
		// A valid test has a valid range; the zero one is in no list.
		from, _ = config.ParsePortRange(p.SenderPortRange)
	}
	switch {
	case len(d.destinations) == 0:
		return forbidden(refusedDisabled, "this gotwampd delegates no tests (daemon.delegation.destinations is empty)")
	case spec.GetSourceAddress() != "":
		// Another source or interface can lead to another host of the same
		// address, in another VRF.
		return forbidden(refusedPath, "a delegated test cannot choose its source address")
	case p.Interface != defaults.Interface:
		return forbidden(refusedPath, "a delegated test cannot choose its interface; it uses that of sender.defaults, %q", defaults.Interface)
	case p.Mode == "full" && !d.controlPorts.Contain(config.SinglePort(p.ControlPort)):
		return forbidden(refusedPort, "TCP port %d is not one that a delegated TWAMP Full test may connect to (daemon.delegation.control_ports: %s)", p.ControlPort, portText(d.controlPorts))
	case p.Mode != "full" && !d.lightPorts.Contain(config.SinglePort(lightPort)):
		return forbidden(refusedPort, "UDP port %d is not one that a delegated TWAMP Light or STAMP test may send to (daemon.delegation.light_ports: %s)", lightPort, portText(d.lightPorts))
	case !d.senderPorts.Contain(from):
		return forbidden(refusedPort, "the sender port %s is not one that a delegated test may send from (daemon.delegation.sender_ports: %s)", from, portText(d.senderPorts))
	case p.Count < 1 || p.Count > l.MaxPackets:
		return forbidden(refusedPackets, "%d packets are more than a delegated test may have, %d (daemon.delegation.max_packets)", p.Count, l.MaxPackets)
	case time.Duration(l.MaxRatePPS)*p.Interval < time.Second:
		return forbidden(refusedRate, "an interval of %v is more than the %d packets per second of a delegated test (daemon.delegation.max_rate_pps); use at least %v",
			p.Interval, l.MaxRatePPS, (time.Second+time.Duration(l.MaxRatePPS)-1)/time.Duration(l.MaxRatePPS))
	case length > l.MaxDuration:
		return forbidden(refusedDuration, "the test can take %v, more than the %v of a delegated test (daemon.delegation.max_duration): packets × interval + timeout + 1s count", length, l.MaxDuration)
	case p.Padding > l.MaxPadding:
		return forbidden(refusedPadding, "%d octets of padding are more than a delegated test may have, %d (daemon.delegation.max_padding)", p.Padding, l.MaxPadding)
	case p.PacketSize() > max(unfragmentedPayload, l.MaxPadding+headerRoom):
		return forbidden(refusedPadding, "a test packet has %d octets with its header, more than the %d of a delegated test (daemon.delegation.max_padding is %d); use less padding, or fewer extensions or STAMP TLVs",
			p.PacketSize(), max(unfragmentedPayload, l.MaxPadding+headerRoom), l.MaxPadding)
	}
	if a, err := netip.ParseAddr(spec.GetTarget()); err == nil {
		return d.checkAddress(spec.GetTarget(), a)
	}
	return nil
}

// The largest test packet that is one Ethernet frame over IPv4 and IPv6, and
// what a packet with max_padding may have besides, which makes the two equal
// for the default. Larger packets are sent as several fragments, which the
// bounds on packets would not see.
const (
	unfragmentedPayload = 1500 - 40 - 8
	headerRoom          = 52
)

// portText lists ports for a message.
func portText(p config.PortRanges) string {
	if len(p) == 0 {
		return "none"
	}
	return listText(p.Strings())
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
	var list []string
	for _, p := range d.destinations {
		list = append(list, p.String())
	}
	return listText(list)
}

// listText joins list, or the first of many.
func listText(list []string) string {
	const most = 10
	if n := len(list); n > most {
		list = append(slices.Clone(list[:most]), fmt.Sprintf("and %d more", n-most))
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
	//declscope:private
	share clientKey
	// log is the audit log with what is known of the test.
	//
	//declscope:private
	log *slog.Logger
	// place is the use of its client where the test counts as running, nil
	// as long as it does not, and charged the packets it was charged.
	//
	//declscope:private
	place *clientUse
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
//
//declscope:shared // delegationuse.go lists clients
func auditText(s string) string { return s[:min(len(s), 300)] }

// request notes that c asks for a test.
//
//declscope:shared // RunTest starts with it
func (d *delegation) request(c caller, spec *gotwampv1.TestSpec) *delegatedTest {
	if c.level >= accessFull {
		return nil
	}
	t := &delegatedTest{d: d, target: spec.GetTarget(), share: c.share}
	t.log = d.log.With("client", c.name, "client_id", c.id, "share", c.share.name, "remote", c.remote, "target", auditText(t.target))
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
	place, full, usedBy := d.use.take(t.share)
	switch full {
	case hasRoom:
		t.place = place
	case clientFull:
		return exhausted(refusedClientConcurrency, "%d delegated tests of this client are running, its limit (daemon.delegation.max_concurrent_per_client); try again when one of them has ended", d.limits.MaxConcurrentPerClient)
	default:
		r := exhausted(refusedConcurrency, "%d delegated tests are running, the limit for all clients together (daemon.delegation.max_concurrent); try again when one has ended", d.limits.MaxConcurrent)
		r.usedBy = usedBy
		return r
	}

	ctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	if err := test.ResolveTarget(ctx, r); err != nil {
		return invalid("%v", err)
	}
	t.log = t.log.With("address", test.Address().String())
	if err := d.checkAddress(t.target, test.Address()); err != nil {
		return err
	}

	n := test.Params.Count
	b := d.use.charge(t.place, n)
	if b.full == hasRoom {
		t.charged = n
		return nil
	}
	reason, limit, whose := refusedBudget, d.limits.BudgetPackets, "for all clients together (daemon.delegation.budget_packets)"
	if b.full == clientFull {
		reason, limit, whose = refusedClientBudget, d.limits.BudgetPacketsPerClient, "for this client (daemon.delegation.budget_packets_per_client)"
	}
	when := ""
	switch {
	case b.never:
		when = "; it is larger than the whole budget, so waiting does not help: ask for fewer packets"
	case b.wait > 0:
		when = fmt.Sprintf("; there is room for it in %v", b.wait.Truncate(time.Second)+time.Second)
	}
	refusal := exhausted(reason, "%d packets are more than is left of the budget of delegated tests, %d of %d in %v %s%s",
		n, b.left, limit, d.limits.BudgetPeriod, whose, when)
	refusal.usedBy = b.usedBy
	return refusal
}

// refused records that the test did not start because of err, gives back
// what it took and returns err.
//
//declscope:shared // RunTest ends with it when it refuses a test
func (t *delegatedTest) refused(err error) error {
	if t == nil {
		return err
	}
	reason, log := refusedInvalid, t.log
	if r, ok := errors.AsType[*refusal](err); ok {
		reason = r.reason
		if r.usedBy != "" {
			log = log.With("used_by", r.usedBy)
		}
	} else if c := status.Code(err); c == codes.ResourceExhausted {
		reason = refusedConcurrency // daemon.limits.max_concurrent_tests
	} else if c == codes.FailedPrecondition {
		reason = refusedDisabled // sender.enabled
	}
	t.d.use.refuse(t.share, t.place, t.charged, reason)
	log.Warn("delegated test refused", "reason", reason, "error", status.Convert(err).Message())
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
	own, left := t.d.use.end(t.share, t.place, t.charged, outcome, sum.Sent)
	t.log.Info("delegated test ended", "outcome", outcome, "took", time.Since(t.begun), "remote_endpoint", sum.Remote, "sid", hex.EncodeToString(sid),
		"sent", sum.Sent, "received", sum.Received, "lost", sum.Lost, "error", err, "budget_remaining", left, "client_budget_remaining", own)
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
	l := &d.limits
	allRunning, allLeft := d.use.total()
	tests, packets := d.use.clientLimits()
	running, left := d.use.of(c.share)
	a.Delegation = &gotwampv1.DelegationStatus{
		MaxRatePps: count32(l.MaxRatePPS), MaxPackets: count32(l.MaxPackets), MaxDuration: durationpb.New(l.MaxDuration), MaxPadding: count32(l.MaxPadding),
		MaxConcurrent: count32(l.MaxConcurrent), Running: count32(allRunning),
		BudgetPackets: count32(l.BudgetPackets), BudgetPeriod: durationpb.New(l.BudgetPeriod), BudgetRemaining: count32(allLeft),
		ControlPorts: d.controlPorts.Strings(), LightPorts: d.lightPorts.Strings(), SenderPorts: d.senderPorts.Strings(),
		Client: &gotwampv1.DelegationShare{
			Name: c.share.name, MaxConcurrent: count32(tests), Running: count32(running),
			BudgetPackets: count32(packets), BudgetRemaining: count32(left),
		},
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
	return d.use.stats
}
