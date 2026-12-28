package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// newStatsCommand returns "gotwamp stats NAME".
//
//declscope:shared // a subcommand of the root
func newStatsCommand(g *globals) *cobra.Command {
	var (
		last  uint32
		since time.Duration
	)
	cmd := &cobra.Command{
		Use:   "stats NAME",
		Short: "Show the latest run or window summaries of a session",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if since < 0 {
				return exitf(ExitUsage, "--since %v is negative", since)
			}
			req := &gotwampv1.GetSessionStatsRequest{Name: args[0], Last: last}
			if since > 0 {
				req.Since = timestamppb.New(time.Now().Add(-since))
				// A time range shows all of it unless --last says otherwise.
				if !cmd.Flags().Changed("last") {
					req.Last = 0
				}
			}
			return g.withPages(cmd.Context(), func(ctx context.Context, conn *grpc.ClientConn) error {
				resp, err := g.sessionStats(ctx, gotwampv1.NewSenderServiceClient(conn), req)
				if err != nil {
					return g.rpcError(err)
				}
				if g.output != "table" {
					return g.printProto(resp)
				}
				tw := newTable(cmd.OutOrStdout(), "ENDED", "SENT", "LOST", "LOSS", "RTT MIN/MEDIAN/MAX (ms)", "IPDV (ms)", "NOTE")
				for _, s := range resp.GetSummaries() {
					rtt := s.GetRtt()
					tw.row(s.GetEndedAt().AsTime().Local().Format(time.DateTime), fmt.Sprint(s.GetSent()), fmt.Sprint(s.GetLost()),
						fmt.Sprintf("%.3f%%", 100*s.GetLossRatio()),
						fmt.Sprintf("%s/%s/%s", msN(rtt.GetMin()), msN(rtt.GetMedian()), msN(rtt.GetMax())),
						msN(s.GetJitter().GetIpdvRttMean()), strings.Join(summaryNotes(s), "; "))
				}
				return tw.flush()
			})
		},
	}
	cmd.Flags().Uint32Var(&last, "last", 10, "number of summaries, the latest (0: all; with --since, all in the range unless given)")
	cmd.Flags().DurationVar(&since, "since", 0,
		"summaries of the last DURATION: from the database with store.backend sqlite (as far back as its retention), else from the history in memory")
	return cmd
}

// sessionStats returns every summary that req asks for as one response. It asks
// for the largest pages there are; a gotwampd that does not know pages answers
// with everything at once. Each page has --rpc-timeout for itself: how many
// there are depends on what gotwampd has stored.
func (g *globals) sessionStats(ctx context.Context, c gotwampv1.SenderServiceClient, req *gotwampv1.GetSessionStatsRequest) (*gotwampv1.GetSessionStatsResponse, error) {
	req.PageSize = math.MaxUint32
	all := &gotwampv1.GetSessionStatsResponse{}
	seen := pageTokens{}
	for {
		pageCtx, cancel := g.page(ctx)
		resp, err := c.GetSessionStats(pageCtx, req)
		cancel()
		if err != nil {
			return nil, err
		}
		if err := seen.check(resp.GetNextPageToken()); err != nil {
			return nil, err
		}
		all.Summaries = append(all.Summaries, resp.GetSummaries()...)
		if resp.GetNextPageToken() == "" {
			return all, nil
		}
		req.PageToken = resp.GetNextPageToken()
	}
}

// newWatchCommand returns "gotwamp watch [NAME ...]".
//
//declscope:shared // a subcommand of the root
func newWatchCommand(g *globals) *cobra.Command {
	var packets bool
	cmd := &cobra.Command{
		Use:   "watch [NAME ...]",
		Short: "Stream the results of sessions as they come (all sessions by default)",
		RunE: func(cmd *cobra.Command, args []string) error {
			conn, err := g.conn()
			if err != nil {
				return err
			}
			defer conn.Close()
			stream, err := gotwampv1.NewSenderServiceClient(conn).WatchResults(cmd.Context(), &gotwampv1.WatchResultsRequest{Sessions: args, Packets: packets})
			if err != nil {
				return g.rpcError(err)
			}
			w := cmd.OutOrStdout()
			for {
				ev, err := stream.Recv()
				if errors.Is(err, io.EOF) {
					// A watch has no end of its own.
					return exitf(ExitUnavailable, "the watch ended: gotwampd has stopped")
				}
				if err != nil {
					if cmd.Context().Err() != nil {
						return cmd.Context().Err()
					}
					return g.rpcError(err)
				}
				if g.output != "table" {
					if err := printJSONLine(w, ev); err != nil {
						return err
					}
					continue
				}
				if _, err := fmt.Fprintln(w, watchLine(ev)); err != nil {
					return err
				}
			}
		},
	}
	cmd.Flags().BoolVar(&packets, "packets", false, "also stream per-packet results")
	return cmd
}

// watchLine renders one event of a watch.
func watchLine(ev *gotwampv1.TestEvent) string {
	head := fmt.Sprintf("%s %-16s", time.Now().Format("15:04:05"), printable(ev.GetSession()))
	switch e := ev.GetEvent().(type) {
	case *gotwampv1.TestEvent_Summary:
		kind := "run"
		if e.Summary.GetKind() == gotwampv1.SummaryKind_SUMMARY_KIND_WINDOW {
			kind = "window"
		}
		return head + " " + kind + " " + summaryLine(e.Summary)
	case *gotwampv1.TestEvent_Error:
		return head + " error in " + errorText(e.Error)
	case *gotwampv1.TestEvent_Packet:
		return head + " " + packetLine(e.Packet)
	case *gotwampv1.TestEvent_Lost:
		return fmt.Sprintf("%s seq=%-3d *LOST*", head, e.Lost.GetSeq())
	case *gotwampv1.TestEvent_Dropped:
		return fmt.Sprintf("%s (%d events dropped: the watch was too slow)", head, e.Dropped.GetCount())
	}
	return head
}
