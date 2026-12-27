package jsonl

import "github.com/Akkanbe/gotwamp/internal/stats"

// qualityRecord says for each metric of a summary whether it can be used
// (SPEC §7.7).
//
//declscope:shared // the summary record holds it
type qualityRecord struct {
	Loss           metricQualityRecord  `json:"loss"`
	LossSplit      metricQualityRecord  `json:"loss_split"`
	Dup            metricQualityRecord  `json:"dup"`
	Reordered      metricQualityRecord  `json:"reordered"`
	RTT            metricQualityRecord  `json:"rtt"`
	FwdDelay       metricQualityRecord  `json:"fwd_delay"`
	RevDelay       metricQualityRecord  `json:"rev_delay"`
	ReflectorDelay metricQualityRecord  `json:"reflector_delay"`
	IPDVRTT        metricQualityRecord  `json:"ipdv_rtt"`
	IPDVFwd        metricQualityRecord  `json:"ipdv_fwd"`
	IPDVRev        metricQualityRecord  `json:"ipdv_rev"`
	RTTVariation   metricQualityRecord  `json:"rtt_variation"`
	OneWay         oneWayAccuracyRecord `json:"one_way"`
}

type metricQualityRecord struct {
	Usable bool `json:"usable"`
	// Reasons is empty when the metric is usable.
	Reasons []stats.Reason `json:"reasons"`
	Samples uint64         `json:"samples"`
}

type oneWayAccuracyRecord struct {
	SenderSynced    bool `json:"sender_synced"`
	ReflectorSynced bool `json:"reflector_synced"`
	// ErrorBound is null when it is not known.
	ErrorBound *float64 `json:"error_bound"`
	// Budget and WithinBudget are null without a budget.
	Budget       *float64 `json:"budget"`
	WithinBudget *bool    `json:"within_budget"`
}

//declscope:shared // summary calls it
func quality(q *stats.Quality) qualityRecord {
	metric := func(m stats.MetricQuality) metricQualityRecord {
		return metricQualityRecord{Usable: m.Usable(), Reasons: reasonList(m.Reasons), Samples: m.Samples}
	}
	r := qualityRecord{
		Loss: metric(q.Loss), LossSplit: metric(q.LossSplit), Dup: metric(q.Duplicates), Reordered: metric(q.Reordered),
		RTT: metric(q.RTT), FwdDelay: metric(q.Forward), RevDelay: metric(q.Reverse), ReflectorDelay: metric(q.ReflectorDelay),
		IPDVRTT: metric(q.IPDVRTT), IPDVFwd: metric(q.IPDVForward), IPDVRev: metric(q.IPDVReverse), RTTVariation: metric(q.RTTVariation),
		OneWay: oneWayAccuracyRecord{
			SenderSynced: q.OneWay.SenderSynced, ReflectorSynced: q.OneWay.ReflectorSynced,
			ErrorBound: optional(q.OneWay.ErrorBound, q.OneWay.ErrorKnown), Budget: optional(q.OneWay.Budget, q.OneWay.Budget > 0),
		},
	}
	if q.OneWay.Budget > 0 {
		r.OneWay.WithinBudget = &q.OneWay.WithinBudget
	}
	return r
}

// reasonList makes no reasons an empty list instead of null.
//
//declscope:shared // the thresholds have reasons too
func reasonList(r []stats.Reason) []stats.Reason {
	if r == nil {
		return []stats.Reason{}
	}
	return r
}
