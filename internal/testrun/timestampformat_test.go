package testrun

import (
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/sender"
)

// TestTimestampInfo: the formats on the wire reach the API, without a TAI
// offset where it was not known.
func TestTimestampInfo(t *testing.T) {
	const (
		ntp   = gotwampv1.TimestampFormat_TIMESTAMP_FORMAT_NTP
		ptpv2 = gotwampv1.TimestampFormat_TIMESTAMP_FORMAT_PTPV2
		mixed = gotwampv1.TimestampFormat_TIMESTAMP_FORMAT_MIXED
	)
	for _, tc := range []struct {
		in   sender.Timestamps
		want *gotwampv1.TimestampInfo
	}{
		{sender.Timestamps{}, nil},
		{sender.Timestamps{Sender: sender.TimestampNTP}, &gotwampv1.TimestampInfo{Sender: ntp}},
		{sender.Timestamps{Sender: sender.TimestampPTPv2, Reflector: sender.TimestampNTP}, &gotwampv1.TimestampInfo{Sender: ptpv2, Reflector: ntp}},
		{
			sender.Timestamps{Sender: sender.TimestampPTPv2, Reflector: sender.TimestampMixed, TAIOffset: 37 * time.Second, TAIKnown: true},
			&gotwampv1.TimestampInfo{Sender: ptpv2, Reflector: mixed, TaiOffset: durationpb.New(37 * time.Second)},
		},
		{
			sender.Timestamps{Sender: sender.TimestampNTP, Reflector: sender.TimestampPTPv2, TAIKnown: true},
			&gotwampv1.TimestampInfo{Sender: ntp, Reflector: ptpv2, TaiOffset: durationpb.New(0)},
		},
	} {
		got := SummaryProto(sender.Summary{Timestamps: tc.in}, "", "r", nil, nil, gotwampv1.SummaryKind_SUMMARY_KIND_RUN).GetTimestamps()
		if (got == nil) != (tc.want == nil) || !proto.Equal(got, tc.want) {
			t.Errorf("%+v: %v, want %v", tc.in, got, tc.want)
		}
	}
}
