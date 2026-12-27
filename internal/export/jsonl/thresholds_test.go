package jsonl

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/stats"
)

func TestThresholdsRecord(t *testing.T) {
	list, err := stats.ParseThresholds("loss>1%,rtt.max>5ms")
	if err != nil {
		t.Fatal(err)
	}
	s := &stats.Summary{Sent: 4, Lost: 4}
	for _, tc := range []struct {
		criteria stats.Criteria
		want     string
	}{
		{stats.Criteria{}, "null"},
		{
			stats.Criteria{Thresholds: list},
			`{"outcome":"breached","conditions":[` +
				`{"condition":"loss>1%","metric":"loss","outcome":"breached","value":1,"limit":0.01,"unit":"ratio","reasons":[]},` +
				`{"condition":"rtt.max>5ms","metric":"rtt.max","outcome":"not_evaluated","value":null,"limit":0.005,"unit":"seconds","reasons":["no_replies"]}]}`,
		},
	} {
		_, v := tc.criteria.Judge(s, false, false)
		got, err := json.Marshal(thresholds(&v))
		if err != nil || strings.ReplaceAll(string(got), `\u003e`, ">") != tc.want {
			t.Errorf("%s, %v\nwant %s", got, err, tc.want)
		}
	}
}

// TestQualityRecord: what is not known is null, and no reasons are an empty
// list.
func TestQualityRecord(t *testing.T) {
	s := &stats.Summary{Sent: 4, Received: 4, MaxClockError: time.Millisecond, SenderSynced: true, ReflectorSynced: true, OWDValid: true}
	s.RTT.Count, s.Forward.Count = 4, 4
	for _, tc := range []struct {
		criteria stats.Criteria
		unknown  bool
		oneWay   string
		forward  string
	}{
		{stats.Criteria{}, false, `{"sender_synced":true,"reflector_synced":true,"error_bound":0.001,"budget":null,"within_budget":null}`, `{"usable":true,"reasons":[],"samples":4}`},
		{
			stats.Criteria{AccuracyBudget: time.Second},
			true,
			`{"sender_synced":true,"reflector_synced":true,"error_bound":null,"budget":1,"within_budget":false}`, `{"usable":false,"reasons":["error_bound_unknown"],"samples":4}`,
		},
	} {
		s.MaxClockErrorUnknown = tc.unknown
		q, _ := tc.criteria.Judge(s, false, false)
		r := quality(&q)
		oneWay, _ := json.Marshal(r.OneWay)
		forward, _ := json.Marshal(r.FwdDelay)
		if string(oneWay) != tc.oneWay || string(forward) != tc.forward {
			t.Errorf("one_way %s\nwant    %s\nfwd_delay %s\nwant      %s", oneWay, tc.oneWay, forward, tc.forward)
		}
	}
}
