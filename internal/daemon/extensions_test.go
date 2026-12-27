package daemon

import (
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
)

// TestRunTestExtensions: an ad-hoc Full test with every TWAMP extension
// against the daemon's own control server, which offers them all by
// default (RFC 5938, RFC 6038).
func TestRunTestExtensions(t *testing.T) {
	r := start(t, testConfig(t), Options{})
	defer r.stop(t)
	exts := []gotwampv1.Extension{
		gotwampv1.Extension_EXTENSION_INDIVIDUAL_SESSION_CONTROL, gotwampv1.Extension_EXTENSION_REFLECT_OCTETS,
		gotwampv1.Extension_EXTENSION_SYMMETRICAL_SIZE,
	}
	spec := &gotwampv1.TestSpec{
		Target: "127.0.0.1", Mode: gotwampv1.Mode_MODE_FULL, ControlPort: uint32(r.d.ControlAddrs()[0].Port()),
		Count: proto.Uint32(3), Interval: durationpb.New(10 * time.Millisecond), Timeout: durationpb.New(time.Second),
		Padding: proto.Uint32(100), Extensions: exts, OctetsToReflect: proto.Uint32(0xbeef), PaddingToReflect: proto.Uint32(16),
	}
	stream, err := gotwampv1.NewSenderServiceClient(r.conn).RunTest(t.Context(), &gotwampv1.RunTestRequest{Spec: spec})
	if err != nil {
		t.Fatal(err)
	}
	evs := collect(t, stream)
	sum := evs[len(evs)-1].GetSummary()
	if sum.GetReceived() != 3 || sum.GetReflectedMismatch() != 0 || !slices.Equal(sum.GetSpec().GetExtensions(), exts) ||
		sum.GetSpec().GetOctetsToReflect() != 0xbeef || sum.GetSpec().GetPaddingToReflect() != 16 {
		t.Fatalf("summary = %v (events %v)", sum, evs)
	}
}

// TestRunTestFullDSCPECN: a Full test with DSCP and ECN monitoring against
// the daemon's own control server (RFC 7750) reports the DSCP the reflector
// received; a server that does not offer the mode leaves the field out.
func TestRunTestFullDSCPECN(t *testing.T) {
	for _, offered := range []bool{true, false} {
		c := testConfig(t)
		if !offered {
			c.Reflector.Control.Extensions = nil
		}
		r := start(t, c, Options{})
		spec := &gotwampv1.TestSpec{
			Target: "127.0.0.1", Mode: gotwampv1.Mode_MODE_FULL, ControlPort: uint32(r.d.ControlAddrs()[0].Port()),
			Count: proto.Uint32(3), Interval: durationpb.New(10 * time.Millisecond), Timeout: durationpb.New(time.Second),
			Dscp: proto.Uint32(46), DscpEcnMonitoring: proto.Bool(true),
		}
		stream, err := gotwampv1.NewSenderServiceClient(r.conn).RunTest(t.Context(), &gotwampv1.RunTestRequest{Spec: spec})
		if err != nil {
			t.Fatal(err)
		}
		evs := collect(t, stream)
		r.stop(t)
		for _, ev := range evs {
			if p := ev.GetPacket(); p != nil && ((p.DscpReflected != nil) != offered || offered && (p.GetDscpReflected() != 46 || p.EcnReflected == nil)) {
				t.Errorf("offered %v: packet %v", offered, p)
			}
		}
		sum := evs[len(evs)-1].GetSummary()
		if d := sum.GetDscpReflected(); sum.GetReceived() != 3 || (d != nil) != offered || offered && (d.GetCount() != 3 || d.GetMode() != 46 || d.GetRemarked() != 0) {
			t.Errorf("offered %v: summary %v", offered, sum)
		}
	}
}

// TestRunTestSTAMP: a STAMP Light test against the daemon's Light
// reflector in STAMP mode (RFC 8762, RFC 8972).
func TestRunTestSTAMP(t *testing.T) {
	c := testConfig(t)
	c.Reflector.Light.STAMP = true
	r := start(t, c, Options{})
	defer r.stop(t)
	spec := lightSpec(r.d.LightAddrs()[0], 3)
	spec.Stamp, spec.Ssid = proto.Bool(true), proto.Uint32(7)
	spec.StampTlvs, spec.StampReplyDscp = []gotwampv1.StampTlv{gotwampv1.StampTlv_STAMP_TLV_CLASS_OF_SERVICE, gotwampv1.StampTlv_STAMP_TLV_LOCATION}, proto.Uint32(10)
	stream, err := gotwampv1.NewSenderServiceClient(r.conn).RunTest(t.Context(), &gotwampv1.RunTestRequest{Spec: spec})
	if err != nil {
		t.Fatal(err)
	}
	evs := collect(t, stream)
	if sum := evs[len(evs)-1].GetSummary(); sum.GetReceived() != 3 || !sum.GetSpec().GetStamp() || sum.GetSpec().GetSsid() != 7 {
		t.Fatalf("summary = %v", sum)
	}
	// The packets follow the "started" event.
	local, reply := evs[0].GetStarted().GetLocal(), evs[1].GetPacket()
	if s := reply.GetStamp(); len(s.GetTlvs()) != 3 || s.GetTlvs()[0].GetStatus() != gotwampv1.StampTlvStatus_STAMP_TLV_STATUS_ANSWERED ||
		s.GetLocation().GetSource().GetPort() != local.GetPort() || s.ReplyDscpRefused == nil || s.GetReplyDscpRefused() ||
		reply.GetDscpReceived() != 10 || reply.EcnReceived == nil || reply.DscpReflected == nil {
		t.Errorf("reply = %v", reply)
	}
	if s := evs[len(evs)-1].GetSummary().GetStamp(); len(s.GetTlvs()) != 3 || s.GetTlvs()[1].GetAnswered() != 3 || s.GetTlvs()[2].GetAnswered() != 3 || s.GetAuthenticated() || s.GetReplyDscpRemarked() != 0 {
		t.Errorf("stamp in the summary = %v", s)
	}
	flows, err := gotwampv1.NewReflectorServiceClient(r.conn).ListReflectorSessions(t.Context(), &gotwampv1.ListReflectorSessionsRequest{})
	if err != nil || len(flows.GetLightFlows()) != 1 || flows.GetLightFlows()[0].GetSsid() != 7 {
		t.Errorf("flows = %v, %v", flows, err)
	}
}

// TestExtensionsOffered: the control server offers the extensions by default.
func TestExtensionsOffered(t *testing.T) {
	if ext := config.Default().Reflector.Control.Extensions; !strings.Contains(ext[0], "individual") || !slices.Contains(ext, "dscp_ecn_monitoring") {
		t.Error("the control server does not offer the extensions by default")
	}
}
