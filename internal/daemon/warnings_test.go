package daemon

import (
	"slices"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// TestSettingsWithoutEffect: ResolveTest, CreateSession and UpdateSession say
// which settings of the request do nothing, and do what they are asked. What
// sender.defaults set gives no warning.
func TestSettingsWithoutEffect(t *testing.T) {
	const (
		control = "control_timeout has no effect: it belongs to TWAMP-Control, which a TWAMP Light test does without"
		samples = "min_samples decides no outcome, as the test has no thresholds: it only sets which metrics the results call usable"
		window  = "schedule.window has no effect: a periodic session has a summary for each run"
		label   = "labels.__site is missing from the Prometheus metrics: Prometheus reserves the label names that begin with __"
	)
	c := testConfig(t)
	c.Sender.Defaults.EndDelay = time.Second
	r := start(t, c, Options{})
	defer r.stop(t)
	client, ctx := gotwampv1.NewSenderServiceClient(r.conn), t.Context()
	check := func(rpc string, got []string, err error, want ...string) {
		t.Helper()
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: %v, warnings %q, want %q", rpc, err, got, want)
		}
	}
	used := func() *gotwampv1.TestSpec {
		s := lightSpec(r.d.LightAddrs()[0], 2)
		s.MinSamples, s.Thresholds = proto.Uint32(2), proto.String("loss>0")
		return s
	}
	unused := func() *gotwampv1.TestSpec {
		s := lightSpec(r.d.LightAddrs()[0], 2)
		s.MinSamples, s.ControlTimeout = proto.Uint32(2), durationpb.New(5*time.Second)
		return s
	}
	resolved, err := client.ResolveTest(ctx, &gotwampv1.ResolveTestRequest{Spec: unused()})
	check("ResolveTest", resolved.GetWarnings(), err, control, samples)
	if resolved.GetSpec().GetMinSamples() != 2 {
		t.Errorf("resolved %v", resolved.GetSpec())
	}
	resolved, err = client.ResolveTest(ctx, &gotwampv1.ResolveTestRequest{Spec: used()})
	check("ResolveTest without", resolved.GetWarnings(), err)

	session := func(test *gotwampv1.TestSpec, window time.Duration, label string) *gotwampv1.SessionSpec {
		return &gotwampv1.SessionSpec{
			Name: "s", Spec: test, Labels: map[string]string{label: "x"},
			Schedule: &gotwampv1.Schedule{Frequency: durationpb.New(time.Hour), Window: durationpb.New(window)},
		}
	}
	created, err := client.CreateSession(ctx, &gotwampv1.CreateSessionRequest{Spec: session(unused(), time.Minute, "__site")})
	check("CreateSession", created.GetWarnings(), err, control, samples, window, label)
	updated, err := client.UpdateSession(ctx, &gotwampv1.UpdateSessionRequest{Spec: session(used(), 0, "site")})
	check("UpdateSession without", updated.GetWarnings(), err)
	updated, err = client.UpdateSession(ctx, &gotwampv1.UpdateSessionRequest{Spec: session(unused(), time.Minute, "__site")})
	check("UpdateSession", updated.GetWarnings(), err, control, samples, window, label)
	got, err := client.GetSession(ctx, &gotwampv1.GetSessionRequest{Name: "s"})
	if err != nil || got.GetSession().GetSpec().GetLabels()["__site"] != "x" || got.GetSession().GetSpec().GetSpec().GetMinSamples() != 2 {
		t.Errorf("the session is not as requested: %v, %v", got, err)
	}
	created, err = client.CreateSession(ctx, &gotwampv1.CreateSessionRequest{Spec: func() *gotwampv1.SessionSpec {
		s := session(used(), 0, "site")
		s.Name = "s2"
		return s
	}()})
	check("CreateSession without", created.GetWarnings(), err)
}
