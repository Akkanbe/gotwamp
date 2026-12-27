package cli

import (
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// TestStampText: the lines on STAMP in the summary of a run.
func TestStampText(t *testing.T) {
	tlv := func(t gotwampv1.StampTlv, answered uint64) *gotwampv1.StampSummary_Tlv {
		return &gotwampv1.StampSummary_Tlv{Tlv: t, Answered: answered, Missing: 3 - answered}
	}
	const (
		location  = gotwampv1.StampTlv_STAMP_TLV_LOCATION
		timing    = gotwampv1.StampTlv_STAMP_TLV_TIMESTAMP_INFORMATION
		class     = gotwampv1.StampTlv_STAMP_TLV_CLASS_OF_SERVICE
		counters  = gotwampv1.StampTlv_STAMP_TLV_DIRECT_MEASUREMENT
		followUp  = gotwampv1.StampTlv_STAMP_TLV_FOLLOW_UP_TELEMETRY
		hmac      = gotwampv1.StampTlv_STAMP_TLV_HMAC
		padding   = gotwampv1.StampTlv_STAMP_TLV_EXTRA_PADDING
		hwAssist  = gotwampv1.StampTimestampMethod_STAMP_TIMESTAMP_METHOD_HW_ASSIST
		freeClock = gotwampv1.StampSyncSource_STAMP_SYNC_SOURCE_FREE_RUNNING
	)
	for _, tt := range []struct {
		name string
		in   *gotwampv1.StampSummary
		want string
	}{
		{"no stamp", nil, ""},
		{"base only", &gotwampv1.StampSummary{}, ""},
		{
			"twamp reflector", &gotwampv1.StampSummary{SsidNotReturned: 3, Tlvs: []*gotwampv1.StampSummary_Tlv{tlv(location, 0)}},
			"stamp ssid: 3 of 3 replies did not return it\nstamp location: answered by 0 of 3 replies, 3 missing\n",
		},
		{
			"each fate", &gotwampv1.StampSummary{Tlvs: []*gotwampv1.StampSummary_Tlv{{Tlv: timing, NotUnderstood: 1, Malformed: 1, NotVerified: 1}}},
			"stamp timestamp_information: answered by 0 of 3 replies, 1 not understood, 1 malformed, 1 not verified\n",
		},
		{
			"authenticated", &gotwampv1.StampSummary{Authenticated: true, Tlvs: []*gotwampv1.StampSummary_Tlv{tlv(hmac, 3), tlv(padding, 3)}},
			"stamp: authenticated mode\nstamp hmac: answered by 3 of 3 replies\n",
		},
		{
			"padding", &gotwampv1.StampSummary{Tlvs: []*gotwampv1.StampSummary_Tlv{tlv(padding, 2)}},
			"stamp extra_padding: answered by 2 of 3 replies, 1 missing\n",
		},
		{"behind a nat", &gotwampv1.StampSummary{
			Tlvs: []*gotwampv1.StampSummary_Tlv{tlv(location, 3)}, LocationChanges: 2,
			Location: &gotwampv1.StampLocation{Source: &gotwampv1.Endpoint{Address: "2001:db8::1", Port: 4000}, Destination: &gotwampv1.Endpoint{Port: 862}, SourceMac: []byte{2, 0, 0, 0, 0, 1}},
		}, "stamp location: answered by 3 of 3 replies: sent from [2001:db8::1]:4000, arrived at (not reported):862, last hop 02:00:00:00:00:01, 2 changes\n"},
		{"no ports", &gotwampv1.StampSummary{
			Tlvs: []*gotwampv1.StampSummary_Tlv{tlv(location, 3)}, Location: &gotwampv1.StampLocation{Source: &gotwampv1.Endpoint{Address: "192.0.2.1"}},
		}, "stamp location: answered by 3 of 3 replies: sent from 192.0.2.1 (port not reported), arrived at (not reported)\n"},
		{
			"location kept back", &gotwampv1.StampSummary{Tlvs: []*gotwampv1.StampSummary_Tlv{tlv(location, 3)}, Location: &gotwampv1.StampLocation{}},
			"stamp location: answered by 3 of 3 replies: sent from (not reported), arrived at (not reported)\n",
		},
		{"timestamps", &gotwampv1.StampSummary{
			Tlvs:                 []*gotwampv1.StampSummary_Tlv{tlv(timing, 2)},
			TimestampInformation: &gotwampv1.StampTimestampInformation{TimestampIn: hwAssist, SyncSourceOut: freeClock},
		}, "stamp timestamp_information: answered by 2 of 3 replies, 1 missing: T2 hw_assist, clock (not reported); T3 (not reported), clock free_running\n"},
		{
			"reply dscp", &gotwampv1.StampSummary{Tlvs: []*gotwampv1.StampSummary_Tlv{tlv(class, 3)}, ReplyDscpRefused: 1, ReplyDscpRemarked: 2, ReplyCe: 1},
			"stamp class_of_service: answered by 3 of 3 replies: reply dscp ef, 1 refused, 2 remarked, 1 ce\n",
		},
		{"counters", &gotwampv1.StampSummary{
			Tlvs:              []*gotwampv1.StampSummary_Tlv{tlv(counters, 3)},
			DirectMeasurement: &gotwampv1.StampDirectMeasurement{SenderTx: 3, ReflectorRx: 2, ReflectorTx: 1},
		}, "stamp direct_measurement: answered by 3 of 3 replies: 3 sent; reflector 2 received, 1 sent\n"},
		{"follow-up", &gotwampv1.StampSummary{
			Tlvs:              []*gotwampv1.StampSummary_Tlv{tlv(followUp, 3)},
			FollowUpTelemetry: &gotwampv1.StampFollowUp{ReflectorSeq: 1, SentAt: timestamppb.New(time.Unix(0, 5).UTC()), Method: hwAssist},
		}, "stamp follow_up_telemetry: answered by 3 of 3 replies: reply 1 sent at 1970-01-01T00:00:00.000000005Z, hw_assist\n"},
		{"follow-up without a time", &gotwampv1.StampSummary{
			Tlvs: []*gotwampv1.StampSummary_Tlv{tlv(followUp, 3)}, FollowUpTelemetry: &gotwampv1.StampFollowUp{ReflectorSeq: 1},
		}, "stamp follow_up_telemetry: answered by 3 of 3 replies: reply 1 sent at an unknown time, (not reported)\n"},
		{
			"stateless reflector", &gotwampv1.StampSummary{Tlvs: []*gotwampv1.StampSummary_Tlv{tlv(followUp, 3)}},
			"stamp follow_up_telemetry: answered by 3 of 3 replies: nothing to report\n",
		},
	} {
		s := &gotwampv1.RunSummary{Received: 3, Spec: &gotwampv1.TestSpec{StampReplyDscp: new(uint32(46))}, Stamp: tt.in}
		if got := stampText(s); got != tt.want {
			t.Errorf("%s:\n got %q\nwant %q", tt.name, got, tt.want)
		}
	}
}
