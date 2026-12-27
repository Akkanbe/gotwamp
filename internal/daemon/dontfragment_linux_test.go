package daemon

import (
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// TestDontFragmentReachesSockets: sender.defaults.dont_fragment and that of a
// request are in effect on the sender's socket, and reflector.dont_fragment on
// the Light listener and on the socket of a Full session, each without the
// other.
func TestDontFragmentReachesSockets(t *testing.T) {
	discover := map[bool]int{false: unix.IP_PMTUDISC_DONT, true: unix.IP_PMTUDISC_PROBE}
	for _, defaults := range []bool{false, true} {
		c := testConfig(t)
		c.Sender.Defaults.DontFragment, c.Reflector.DontFragment = defaults, !defaults
		r := start(t, c, Options{})
		defer r.stop(t)
		for _, asked := range []*bool{nil, proto.Bool(false), proto.Bool(true)} {
			light := lightSpec(r.d.LightAddrs()[0], 1000)
			full := &gotwampv1.TestSpec{
				Target: "127.0.0.1", Mode: gotwampv1.Mode_MODE_FULL, ControlPort: uint32(r.d.ControlAddrs()[0].Port()),
				Count: proto.Uint32(1000), Interval: durationpb.New(10 * time.Millisecond),
			}
			for _, spec := range []*gotwampv1.TestSpec{light, full} {
				spec.DontFragment = asked
				want := defaults
				if asked != nil {
					want = *asked
				}
				stream, err := gotwampv1.NewSenderServiceClient(r.conn).RunTest(t.Context(), &gotwampv1.RunTestRequest{Spec: spec})
				if err != nil {
					t.Fatal(err)
				}
				ev, err := stream.Recv()
				if err != nil || ev.GetStarted() == nil {
					t.Fatalf("first event %v, %v; want started", ev, err)
				}
				s := ev.GetStarted()
				if s.GetSpec().GetDontFragment() != want {
					t.Errorf("defaults %v, asked %v: resolved to %v", defaults, asked, s.GetSpec().GetDontFragment())
				}
				for _, end := range []struct {
					name string
					port uint32
					want int
				}{{"sender", s.GetLocal().GetPort(), discover[want]}, {"reflector", s.GetRemote().GetPort(), discover[!defaults]}} {
					if got, ok := socketOption(t, end.port, unix.IPPROTO_IP, unix.IP_MTU_DISCOVER); !ok || got != end.want {
						t.Errorf("%v, defaults %v, asked %v: IP_MTU_DISCOVER of the %s = %d, %v; want %d", spec.GetMode(), defaults, asked, end.name, got, ok, end.want)
					}
				}
			}
		}
	}
}
