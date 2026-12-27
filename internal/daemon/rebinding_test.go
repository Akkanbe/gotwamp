//declscope:namespace sendersvc // RunTest with a resolver of the test's own

package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
	"github.com/Akkanbe/gotwamp/internal/tstamp"
)

// TestDelegationRebinding: the test goes to the address that was checked,
// even if the name has another one a moment later, and an IPv4 address in
// IPv6 form in the answer is checked as IPv4.
func TestDelegationRebinding(t *testing.T) {
	s, _ := testService(t)
	d, err := newDelegation(config.Delegation{
		Destinations: []string{"192.0.2.0/24"}, ControlPorts: []string{"862"}, LightPorts: []string{"862"}, SenderPorts: []string{"1024-65535"}, MaxRatePPS: 1000, MaxPackets: 10, MaxDuration: time.Minute, MaxPadding: 100, MaxConcurrent: 1, BudgetPackets: 100, BudgetPeriod: time.Hour,
	}, nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	s.delegation = d
	var answers []string
	lookups := 0
	s.runner.tests.Resolve = func(context.Context, string, string) ([]netip.Addr, error) {
		a := answers[min(lookups, len(answers)-1)]
		lookups++
		return []netip.Addr{netip.MustParseAddr(a)}, nil
	}
	var sentTo []netip.Addr
	stop := errors.New("no socket in this test")
	s.runner.tests.Listen = func(_ string, _ netip.AddrPort, _ tstamp.Options, target netip.Addr) (tstamp.Conn, error) {
		sentTo = append(sentTo, target)
		return nil, stop
	}
	spec := lightSpec(netip.MustParseAddrPort("192.0.2.1:862"), 1)
	spec.Target = "rebind.example"
	run := func() error {
		return s.RunTest(&gotwampv1.RunTestRequest{Spec: spec}, &eventStream{ctx: metadata.NewIncomingContext(fullAccess(t), metadata.Pairs(accessHeader, "delegated"))})
	}

	answers = []string{"192.0.2.7", "127.0.0.1"}
	if err := run(); err != nil {
		t.Fatal(err)
	}
	if lookups != 1 || fmt.Sprint(sentTo) != "[192.0.2.7]" {
		t.Errorf("%d lookups; sent to %v, want the address that was checked", lookups, sentTo)
	}
	sentTo = nil
	for _, a := range []string{"127.0.0.1", "::ffff:127.0.0.1", "::ffff:198.51.100.1", "224.0.0.1", "0.0.0.0"} {
		answers, lookups = []string{a}, 0
		if err := run(); status.Code(err) != codes.PermissionDenied {
			t.Errorf("%s: %v", a, err)
		}
	}
	answers, lookups = []string{"::ffff:192.0.2.9"}, 0
	if err := run(); err != nil {
		t.Errorf("IPv4-mapped address of an allowed destination: %v", err)
	}
	if fmt.Sprint(sentTo) != "[192.0.2.9]" {
		t.Errorf("sent to %v", sentTo)
	}
	if got := d.metrics()(); got.Running != 0 || got.BudgetRemaining != 98 || got.Refused["destination"] != 5 || got.Tests["failed"] != 2 {
		t.Errorf("stats = %+v", got)
	}
}

// eventStream is a RunTest stream that takes every event.
type eventStream struct {
	grpc.ServerStream
	ctx context.Context //nolint:containedctx // the RPC's
}

func (s *eventStream) Context() context.Context        { return s.ctx }
func (s *eventStream) Send(*gotwampv1.TestEvent) error { return nil }
