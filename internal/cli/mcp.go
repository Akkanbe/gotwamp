package cli

import (
	"context"
	"errors"
	"log/slog"

	"github.com/spf13/cobra"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/mcp"
)

// newMCPCommand returns "gotwamp mcp" (SPEC §10.8, ADRs 0020 and 0026).
//
//declscope:shared // a subcommand of the root
func newMCPCommand(g *globals) *cobra.Command {
	h := &mcpHost{globals: g}
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Serve gotwampd's status and results to an AI agent (MCP over stdio)",
		Long: "Serve the state and the results of gotwampd to an AI agent, over the Model Context Protocol\n" +
			"on stdin and stdout. An MCP client starts this command; it is of no use in a terminal. The\n" +
			"tools only read: none sends a test packet or changes gotwampd. With --allow-tests the agent\n" +
			"can also run measurements, within the bounds that daemon.delegation sets in gotwampd's\n" +
			"configuration; without them gotwampd refuses. It connects to gotwampd as every command does\n" +
			"(--socket, or --server with a certificate), and asks it for no more access than that.\n" +
			"--output has no effect.",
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
			title := "gotwamp (read-only)"
			if h.allowTests {
				title = "gotwamp (read-only, and tests)"
			}
			srv := &mcp.Server{
				Name: "gotwamp", Title: title, Version: version,
				Instructions: mcpInstructions(h), Tools: mcpTools(h),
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
	cmd.Flags().BoolVar(&h.allowTests, "allow-tests", false, "offer run_test too, which has gotwampd send test packets within its daemon.delegation")
	return cmd
}

// mcpHost is what the tools run with.
//
//declscope:shared // the tools reach gotwampd through it
type mcpHost struct {
	*globals
	// allowTests is --allow-tests.
	allowTests bool
}

// mcpAPI is all that the read-only tools can reach of gotwampd's API. It holds
// the RPCs that a read-only client may call (ADR 0010), so that none of them
// can send a packet or change anything; test/mcp checks it against gotwampd.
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

// mcpTestAPI is what the active tools reach: the RPCs that a delegated client
// may call as well (ADR 0026).
//
//declscope:shared // run_test calls it
type mcpTestAPI struct {
	mcpAPI
	mcpRunAPI
}

type mcpRunAPI interface {
	RunTest(context.Context, *gotwampv1.RunTestRequest, ...grpc.CallOption) (grpc.ServerStreamingClient[gotwampv1.TestEvent], error)
}

// mcpCall runs f with a connection of its own. gRPC would go on refusing
// calls for a while after gotwampd is back on a connection kept open, and a
// renewed client certificate would go unnoticed. The errors of f are those of
// its RPCs.
//
//declscope:shared // the tools reach gotwampd through it
func (h *mcpHost) mcpCall(f func(mcpAPI) error) error {
	return h.mcpTestCall(func(api mcpTestAPI) error { return f(api.mcpAPI) })
}

// mcpTestCall is mcpCall for the active tools.
//
//declscope:shared // run_test reaches gotwampd through it
func (h *mcpHost) mcpTestCall(f func(mcpTestAPI) error) error {
	conn, err := h.conn()
	if err != nil {
		return err
	}
	defer conn.Close()
	limited := lowAccess{conn, "read-only"}
	if h.allowTests {
		limited.level = "delegated"
	}
	sender := gotwampv1.NewSenderServiceClient(limited)
	api := mcpAPI{gotwampv1.NewDaemonServiceClient(limited), sender, gotwampv1.NewReflectorServiceClient(limited)}
	if err := f(mcpTestAPI{api, sender}); err != nil {
		return h.rpcError(err)
	}
	return nil
}

// lowAccess asks gotwampd to treat every call as one of a client with a lower
// level of access (SPEC §9.5), whatever the socket or the certificate allows.
type lowAccess struct {
	grpc.ClientConnInterface
	level string
}

func (l lowAccess) ask(ctx context.Context) context.Context {
	return metadata.AppendToOutgoingContext(ctx, "gotwamp-access", l.level)
}

func (l lowAccess) Invoke(ctx context.Context, method string, args, reply any, opts ...grpc.CallOption) error {
	return l.ClientConnInterface.Invoke(l.ask(ctx), method, args, reply, opts...)
}

func (l lowAccess) NewStream(ctx context.Context, desc *grpc.StreamDesc, method string, opts ...grpc.CallOption) (grpc.ClientStream, error) {
	return l.ClientConnInterface.NewStream(l.ask(ctx), desc, method, opts...)
}
