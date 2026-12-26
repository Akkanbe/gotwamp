package cli

import (
	"context"
	"errors"
	"log/slog"

	"github.com/spf13/cobra"
	"google.golang.org/grpc"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/mcp"
)

// newMCPCommand returns "gotwamp mcp" (SPEC §10.8, ADR 0020).
//
//declscope:shared // a subcommand of the root
func newMCPCommand(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "mcp",
		Short: "Serve gotwampd's status and results to an AI agent (MCP over stdio)",
		Long: "Serve the state and the results of gotwampd to an AI agent, over the Model Context Protocol\n" +
			"on stdin and stdout. An MCP client starts this command; it is of no use in a terminal. The\n" +
			"tools only read: none sends a test packet or changes gotwampd. It connects to gotwampd as\n" +
			"every command does (--socket, or --server with a certificate). --output has no effect.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// Wrong TLS files show now, and not in every call. An unreachable
			// gotwampd does not: it may come later.
			conn, err := g.conn()
			if err != nil {
				return err
			}
			_ = conn.Close()
			version, _ := g.info.Known()
			srv := &mcp.Server{
				Name: "gotwamp", Title: "gotwamp (read-only)", Version: version,
				Instructions: mcpInstructions, Tools: mcpTools(g),
				Log: slog.New(slog.NewTextHandler(cmd.ErrOrStderr(), nil)),
			}
			if err := srv.Serve(cmd.Context(), cmd.InOrStdin(), cmd.OutOrStdout()); err != nil {
				if errors.Is(err, context.Canceled) {
					return err
				}
				return exitf(ExitFailure, "%w", err)
			}
			return nil
		},
	}
}

// mcpAPI is all that the tools can reach of gotwampd's API. It holds the RPCs
// that a read-only client may call (ADR 0010), so that no tool can send a
// packet or change anything; test/mcp checks it against gotwampd.
//
//declscope:shared // the tools call it
type mcpAPI struct {
	mcpDaemonAPI
	mcpSenderAPI
	mcpReflectorAPI
}

type mcpDaemonAPI interface {
	GetStatus(context.Context, *gotwampv1.GetStatusRequest, ...grpc.CallOption) (*gotwampv1.GetStatusResponse, error)
	GetCapabilities(context.Context, *gotwampv1.GetCapabilitiesRequest, ...grpc.CallOption) (*gotwampv1.GetCapabilitiesResponse, error)
}

type mcpSenderAPI interface {
	ListSessions(context.Context, *gotwampv1.ListSessionsRequest, ...grpc.CallOption) (*gotwampv1.ListSessionsResponse, error)
	GetSession(context.Context, *gotwampv1.GetSessionRequest, ...grpc.CallOption) (*gotwampv1.GetSessionResponse, error)
	GetSessionStats(context.Context, *gotwampv1.GetSessionStatsRequest, ...grpc.CallOption) (*gotwampv1.GetSessionStatsResponse, error)
	WatchResults(context.Context, *gotwampv1.WatchResultsRequest, ...grpc.CallOption) (grpc.ServerStreamingClient[gotwampv1.TestEvent], error)
	ResolveTest(context.Context, *gotwampv1.ResolveTestRequest, ...grpc.CallOption) (*gotwampv1.ResolveTestResponse, error)
}

type mcpReflectorAPI interface {
	GetReflectorStatus(context.Context, *gotwampv1.GetReflectorStatusRequest, ...grpc.CallOption) (*gotwampv1.GetReflectorStatusResponse, error)
	ListReflectorSessions(context.Context, *gotwampv1.ListReflectorSessionsRequest, ...grpc.CallOption) (*gotwampv1.ListReflectorSessionsResponse, error)
}

// mcpCall runs f with a connection of its own. gRPC would go on refusing
// calls for a while after gotwampd is back on a connection kept open, and a
// renewed client certificate would go unnoticed. The errors of f are those of
// its RPCs.
//
//declscope:shared // the tools reach gotwampd through it
func (g *globals) mcpCall(f func(mcpAPI) error) error {
	conn, err := g.conn()
	if err != nil {
		return err
	}
	defer conn.Close()
	api := mcpAPI{gotwampv1.NewDaemonServiceClient(conn), gotwampv1.NewSenderServiceClient(conn), gotwampv1.NewReflectorServiceClient(conn)}
	if err := f(api); err != nil {
		return g.rpcError(err)
	}
	return nil
}
