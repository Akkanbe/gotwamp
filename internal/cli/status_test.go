package cli

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

func TestStoreText(t *testing.T) {
	for s, want := range map[*gotwampv1.StoreStatus]string{
		nil:                 "-",
		{Backend: "memory"}: "memory",
		{Backend: "sqlite", Path: "/x.db", ResultsFailed: 2}: "sqlite /x.db (0 results written, 0 dropped, 2 failed)",
	} {
		if got := storeText(s); got != want {
			t.Errorf("storeText(%v) = %q, want %q", s, got, want)
		}
	}
}

// TestStatusHardwareRejected: rejected hardware timestamps show up next to the
// timestamping mode.
func TestStatusHardwareRejected(t *testing.T) {
	st := &gotwampv1.GetStatusResponse{
		TimestampingMode:           gotwampv1.TimestampingMode_TIMESTAMPING_MODE_HARDWARE,
		HardwareTimestampsRejected: 5,
	}
	var out bytes.Buffer
	if err := printStatus(&out, st); err != nil || !strings.Contains(out.String(), "timestamping  hardware (5 receive timestamps rejected: ") {
		t.Errorf("printStatus: %v\n%s", err, out.String())
	}
}

// TestStatusExporters: each configured exporter has its line, and an exporter
// that is off has none.
func TestStatusExporters(t *testing.T) {
	at := time.Date(2026, 12, 26, 9, 30, 0, 0, time.Local)
	st := &gotwampv1.GetStatusResponse{
		Otlp:  &gotwampv1.OTLPStatus{Endpoint: "collector:4317", Protocol: "grpc", ResultsSent: 12, ResultsDropped: 1, ResultsFailed: 2, QueueLength: 3},
		Jsonl: &gotwampv1.JSONLStatus{Path: "/x.jsonl", RecordsWritten: 7},
	}
	check := func(want string) {
		t.Helper()
		var out bytes.Buffer
		if err := printStatus(&out, st); err != nil || !strings.Contains(out.String(), "\nstore         -\n"+want+"config        ") {
			t.Errorf("printStatus: %v\n%s\nwant the lines\n%s", err, out.String(), want)
		}
	}
	check("otlp          grpc collector:4317 (12 results sent, 1 dropped, 2 failed, 3 queued)\n" +
		"jsonl         /x.jsonl (7 records written, 0 dropped)\n")
	st.Otlp.PointsRejected, st.Otlp.LastError, st.Otlp.LastErrorAt = 4, "down\x1b[2J", timestamppb.New(at)
	st.Jsonl.RecordsDropped, st.Jsonl.LastError = 5, "disk full"
	check(`otlp          grpc collector:4317 (12 results sent, 1 dropped, 2 failed, 3 queued, 4 points rejected), last error at 2026-12-26 09:30:00: "down\x1b[2J"` + "\n" +
		`jsonl         /x.jsonl (7 records written, 5 dropped), last error: "disk full"` + "\n")

	st.Otlp, st.Jsonl = nil, nil
	check("")
}
