package jsonl

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/sender"
)

func TestTimestampsRecord(t *testing.T) {
	for _, tc := range []struct {
		in   sender.Timestamps
		want string
	}{
		{sender.Timestamps{}, "null"},
		{sender.Timestamps{Sender: sender.TimestampNTP}, `{"sender":"ntp","reflector":null,"tai_offset":null}`},
		{
			sender.Timestamps{Sender: sender.TimestampPTPv2, Reflector: sender.TimestampMixed, TAIOffset: 37 * time.Second, TAIKnown: true},
			`{"sender":"ptpv2","reflector":"mixed","tai_offset":37}`,
		},
		{ // a known offset of 0 is not an unknown one
			sender.Timestamps{Sender: sender.TimestampNTP, Reflector: sender.TimestampPTPv2, TAIKnown: true},
			`{"sender":"ntp","reflector":"ptpv2","tai_offset":0}`,
		},
		{sender.Timestamps{Sender: sender.TimestampPTPv2, Reflector: sender.TimestampPTPv2}, `{"sender":"ptpv2","reflector":"ptpv2","tai_offset":null}`},
	} {
		got, err := json.Marshal(timestamps(tc.in))
		if err != nil || string(got) != tc.want {
			t.Errorf("%+v: %s, %v; want %s", tc.in, got, err, tc.want)
		}
	}
}
