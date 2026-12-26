package daemon

import (
	"path/filepath"
	"testing"
)

// TestJSONLStatus: GetStatus shows the file and the counters of the JSON Lines
// exporter, and neither exporter when both are off.
func TestJSONLStatus(t *testing.T) {
	c := testConfig(t)
	otlpSessions(t, c)
	c.Export.JSONL.Enabled, c.Export.JSONL.Path = true, filepath.Join(t.TempDir(), "results.jsonl")
	r := start(t, c, Options{})
	waitFor(t, "a run and two windows", func() bool { return daemonStatus(t, r).GetJsonl().GetRecordsWritten() >= 3 })
	st := daemonStatus(t, r)
	if j := st.GetJsonl(); j.GetPath() != c.Export.JSONL.Path || j.GetRecordsDropped() != 0 || j.GetLastError() != "" {
		t.Errorf("GetStatus jsonl = %v", j)
	}
	if st.GetOtlp() != nil {
		t.Errorf("GetStatus otlp = %v without the exporter", st.GetOtlp())
	}
	r.stop(t)

	r = start(t, testConfig(t), Options{})
	defer r.stop(t)
	if st := daemonStatus(t, r); st.GetJsonl() != nil || st.GetOtlp() != nil {
		t.Errorf("GetStatus = %v without exporters", st)
	}
}
