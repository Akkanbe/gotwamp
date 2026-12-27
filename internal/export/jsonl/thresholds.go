package jsonl

import "github.com/Akkanbe/gotwamp/internal/stats"

// thresholdsRecord is the outcome of the thresholds of a session (SPEC §7.7).
//
//declscope:shared // the summary record holds it
type thresholdsRecord struct {
	Outcome    stats.Outcome     `json:"outcome"`
	Conditions []thresholdRecord `json:"conditions"`
}

type thresholdRecord struct {
	Condition string        `json:"condition"`
	Metric    string        `json:"metric"`
	Outcome   stats.Outcome `json:"outcome"`
	// Value is null when the condition was not evaluated.
	Value *float64   `json:"value"`
	Limit float64    `json:"limit"`
	Unit  stats.Unit `json:"unit"`
	// Reasons say why the condition was not evaluated.
	Reasons []stats.Reason `json:"reasons"`
}

// thresholds returns the record of v, or nil when there are no thresholds.
//
//declscope:shared // summary calls it
func thresholds(v *stats.Verdict) *thresholdsRecord {
	if v.Outcome == "" {
		return nil
	}
	r := &thresholdsRecord{Outcome: v.Outcome}
	for _, t := range v.Results {
		c := thresholdRecord{Condition: t.Condition, Metric: t.Metric, Outcome: t.Outcome, Limit: t.Limit, Unit: t.Unit, Reasons: reasonList(t.Reasons)}
		if t.Outcome != stats.OutcomeNotEvaluated {
			value := t.Value
			c.Value = &value
		}
		r.Conditions = append(r.Conditions, c)
	}
	return r
}
