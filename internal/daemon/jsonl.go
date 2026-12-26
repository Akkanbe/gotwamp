package daemon

import (
	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/export/jsonl"
)

// jsonlStatus reports the JSON Lines exporter that writes to path in
// GetStatus; nil without one.
//
//declscope:shared // GetStatus reports it
func jsonlStatus(w *jsonl.Writer, path string) *gotwampv1.JSONLStatus {
	if w == nil {
		return nil
	}
	st := &gotwampv1.JSONLStatus{Path: path, RecordsWritten: w.Written(), RecordsDropped: w.Dropped()}
	if err := w.Err(); err != nil {
		st.LastError = err.Error()
	}
	return st
}
