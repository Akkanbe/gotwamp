package testrun

import (
	"runtime"
	"strings"
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// TestCapabilitiesComplete: the report has an entry for every value of the
// API's enums, so that a new security mode, extension or timestamp source
// cannot be left out.
func TestCapabilitiesComplete(t *testing.T) {
	c := Capabilities("v1", "abc")
	if c.GetVersion() != "v1" || c.GetCommit() != "abc" || c.GetApiVersion() != "gotwamp.v1" || c.GetPlatform() != runtime.GOOS+"/"+runtime.GOARCH {
		t.Errorf("identity: %v", c)
	}
	listed := map[protoreflect.EnumNumber]bool{}
	check := func(e protoreflect.Enum) {
		t.Helper()
		values := e.Descriptor().Values()
		for i := range values.Len() {
			if v := values.Get(i); v.Number() != 0 && !listed[v.Number()] {
				t.Errorf("%s is not in the capabilities", v.Name())
			}
		}
		clear(listed)
	}
	for _, m := range c.GetSecurityModes() {
		listed[m.GetMode().Number()] = true
		if want := "SECURITY_MODE_" + strings.ToUpper(m.GetName()); m.GetMode().String() != want || m.GetRfc() == 0 || m.Offered != nil {
			t.Errorf("security mode %v", m)
		}
	}
	check(gotwampv1.SecurityMode(0))
	for _, e := range c.GetExtensions() {
		listed[e.GetExtension().Number()] = true
		if name, _ := extensionName(e.GetExtension()); e.GetName() != name || e.GetRfc() == 0 || e.GetModesBit() < 4 || e.Offered != nil {
			t.Errorf("extension %v", e)
		}
	}
	check(gotwampv1.Extension(0))
	for _, tlv := range c.GetStamp().GetSenderTlvs() {
		listed[tlv.Number()] = true
	}
	check(gotwampv1.StampTlv(0))
	for _, m := range c.GetTimestamping() {
		listed[m.GetMode().Number()] = true
	}
	check(gotwampv1.TimestampingMode(0))
	for _, r := range c.GetRunErrorReasons() {
		listed[r.Number()] = true
	}
	check(gotwampv1.RunErrorReason(0))
}

// TestCapabilitiesTimestamping: user-space timestamps work wherever tstamp
// does, and hardware ones are left untried.
func TestCapabilitiesTimestamping(t *testing.T) {
	for _, c := range Capabilities("", "").GetTimestamping() {
		want := gotwampv1.Availability_AVAILABILITY_UNKNOWN
		switch c.GetMode() {
		case gotwampv1.TimestampingMode_TIMESTAMPING_MODE_KERNEL:
			// It depends on the kernel of the machine.
			if c.GetAvailability() != gotwampv1.Availability_AVAILABILITY_AVAILABLE && c.GetDetail() == "" {
				t.Errorf("%v without a reason", c)
			}
			continue
		case gotwampv1.TimestampingMode_TIMESTAMPING_MODE_USERSPACE:
			want = gotwampv1.Availability_AVAILABILITY_AVAILABLE
			if runtime.GOOS != "linux" {
				want = gotwampv1.Availability_AVAILABILITY_UNAVAILABLE
			}
		}
		if c.GetAvailability() != want || (c.GetDetail() == "") != (want == gotwampv1.Availability_AVAILABILITY_AVAILABLE) {
			t.Errorf("%v, want %v", c, want)
		}
	}
}
