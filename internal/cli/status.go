package cli

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"google.golang.org/grpc"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// newStatusCommand returns "gotwamp status".
//
//declscope:shared // a subcommand of the root
func newStatusCommand(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show the state of gotwampd",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return g.withConn(cmd.Context(), func(ctx context.Context, conn *grpc.ClientConn) error {
				st, err := gotwampv1.NewDaemonServiceClient(conn).GetStatus(ctx, &gotwampv1.GetStatusRequest{})
				if err != nil {
					return g.rpcError(err)
				}
				if g.output != "table" {
					return g.printProto(st)
				}
				return printStatus(cmd.OutOrStdout(), st)
			})
		},
	}
}

func printStatus(w io.Writer, st *gotwampv1.GetStatusResponse) error {
	clk := st.GetClock()
	sync := "not synchronized"
	if clk.GetSynchronized() {
		sync = "synchronized"
	}
	source := "kernel"
	if clk.GetSource() == gotwampv1.ClockSyncSource_CLOCK_SYNC_SOURCE_CONFIG {
		source = "configured"
	}
	ts := enumName(st.GetTimestampingMode(), "TIMESTAMPING_MODE_")
	if ts == "unspecified" {
		ts = "auto (no socket open)"
	}
	if n := st.GetHardwareTimestampsRejected(); n > 0 {
		ts += fmt.Sprintf(" (%d receive timestamps rejected: check that the card's clock follows CLOCK_REALTIME)", n)
	}
	cfg := st.GetConfigPath()
	if cfg == "" {
		cfg = "(built-in defaults)"
	}
	rows := [][2]string{
		{"gotwampd", fmt.Sprintf("%s (commit %s, %s)", orDash(st.GetVersion()), orDash(st.GetCommit()), st.GetGoVersion())},
		{"uptime", st.GetUptime().AsDuration().Round(time.Second).String()},
		{"roles", rolesText(st)},
		{"timestamping", ts},
		{"clock", fmt.Sprintf("%s, max error %v (%s)", sync, clk.GetMaxError().AsDuration(), source)},
		{"sessions", fmt.Sprint(st.GetSessionCount())},
		{"store", storeText(st.GetStore())},
	}
	if o := st.GetOtlp(); o != nil {
		rows = append(rows, [2]string{"otlp", otlpText(o)})
	}
	if j := st.GetJsonl(); j != nil {
		rows = append(rows, [2]string{"jsonl", jsonlText(j)})
	}
	rows = append(rows, accessRows(st.GetAccess())...)
	rows = append(rows, [2]string{"config", cfg})
	for _, r := range rows {
		if _, err := fmt.Fprintf(w, "%-13s %s\n", r[0], printable(r[1])); err != nil {
			return err
		}
	}
	return nil
}

// rolesText lists the roles that gotwampd has.
//
//declscope:shared // the doctor tells them too
func rolesText(st *gotwampv1.GetStatusResponse) string {
	var roles []string
	if st.GetSenderEnabled() {
		roles = append(roles, "sender")
	}
	if st.GetReflectorEnabled() {
		roles = append(roles, "reflector")
	}
	return orDash(strings.Join(roles, ", "))
}

// storeText describes the result store: its backend and, for a database,
// its file and counters.
func storeText(s *gotwampv1.StoreStatus) string {
	switch {
	case s.GetBackend() == "":
		return "-"
	case s.GetPath() == "":
		return s.GetBackend()
	}
	return fmt.Sprintf("%s %s (%d results written, %d dropped, %d failed)",
		s.GetBackend(), s.GetPath(), s.GetResultsWritten(), s.GetResultsDropped(), s.GetResultsFailed())
}

// otlpText describes the OTLP exporter: its receiver, its counters and, while
// sending fails, the error. The error may come from the receiver, so it is
// quoted.
func otlpText(o *gotwampv1.OTLPStatus) string {
	s := fmt.Sprintf("%s %s (%d results sent, %d dropped, %d failed, %d queued", o.GetProtocol(), o.GetEndpoint(),
		o.GetResultsSent(), o.GetResultsDropped(), o.GetResultsFailed(), o.GetQueueLength())
	if n := o.GetPointsRejected(); n > 0 {
		s += fmt.Sprintf(", %d points rejected", n)
	}
	s += ")"
	if e := o.GetLastError(); e != "" {
		s += fmt.Sprintf(", last error at %s: %q", o.GetLastErrorAt().AsTime().Local().Format(time.DateTime), e)
	}
	return s
}

// jsonlText describes the JSON Lines exporter: its file, its counters and the
// last error.
func jsonlText(j *gotwampv1.JSONLStatus) string {
	s := fmt.Sprintf("%s (%d records written, %d dropped)", j.GetPath(), j.GetRecordsWritten(), j.GetRecordsDropped())
	if e := j.GetLastError(); e != "" {
		s += fmt.Sprintf(", last error: %q", e)
	}
	return s
}

// orDash returns s, or a dash when it is empty.
//
//declscope:shared // the doctor, capabilities and dry runs print it for what is empty
func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
