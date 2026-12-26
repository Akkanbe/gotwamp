package cli

import (
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

func TestTimestampFormatText(t *testing.T) {
	const (
		ntp   = gotwampv1.TimestampFormat_TIMESTAMP_FORMAT_NTP
		ptpv2 = gotwampv1.TimestampFormat_TIMESTAMP_FORMAT_PTPV2
	)
	tai := durationpb.New(37 * time.Second)
	for _, tc := range []struct {
		in   *gotwampv1.TimestampInfo
		want string
	}{
		{nil, ""},
		{&gotwampv1.TimestampInfo{Sender: ntp, Reflector: ntp}, ""},
		{&gotwampv1.TimestampInfo{Sender: ntp}, ""},
		{&gotwampv1.TimestampInfo{Sender: ptpv2, Reflector: ptpv2, TaiOffset: tai}, "format: ptpv2 (sender), ptpv2 (reflector); TAI offset 37 s\n"},
		{&gotwampv1.TimestampInfo{Sender: ntp, Reflector: ptpv2, TaiOffset: durationpb.New(0)}, "format: ntp (sender), ptpv2 (reflector); TAI offset 0 s\n"},
		{&gotwampv1.TimestampInfo{Sender: ptpv2}, "format: ptpv2 (sender); TAI offset unknown: one-way delays not valid\n"},
	} {
		if got := timestampFormatText(tc.in); got != tc.want {
			t.Errorf("%v: %q, want %q", tc.in, got, tc.want)
		}
		if got := summaryText("x", &gotwampv1.RunSummary{Rtt: &gotwampv1.DelayStats{Samples: 1}, Timestamps: tc.in}); !strings.Contains(got, "\n"+tc.want) || tc.want == "" && strings.Contains(got, "format:") {
			t.Errorf("summary lacks %q:\n%s", tc.want, got)
		}
	}
}
