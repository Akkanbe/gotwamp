package cli

import (
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
)

// newReflectorCommand returns "gotwamp reflector status|sessions".
//
//declscope:shared // a subcommand of the root
func newReflectorCommand(g *globals) *cobra.Command {
	cmd := &cobra.Command{Use: "reflector", Short: "Show the reflector role of gotwampd"}
	run := func(f func(context.Context, gotwampv1.ReflectorServiceClient, io.Writer) error) func(*cobra.Command, []string) error {
		return func(cmd *cobra.Command, _ []string) error {
			conn, err := g.conn()
			if err != nil {
				return err
			}
			defer conn.Close()
			ctx, cancel := context.WithTimeout(cmd.Context(), g.timeout)
			defer cancel()
			return f(ctx, gotwampv1.NewReflectorServiceClient(conn), cmd.OutOrStdout())
		}
	}
	var limit uint32
	sessions := &cobra.Command{
		Use:   "sessions",
		Short: "Full test sessions and Light flows, oldest first",
		Args:  cobra.NoArgs,
		RunE: run(func(ctx context.Context, c gotwampv1.ReflectorServiceClient, w io.Writer) error {
			resp, err := listReflectorSessions(ctx, c, limit)
			if err != nil {
				return g.rpcError(err)
			}
			if g.output != "table" {
				if err := g.printProto(resp); err != nil {
					return err
				}
				if resp.GetNextPageToken() != "" {
					g.warn(reflectorSessionsCut(resp))
				}
				return nil
			}
			return printReflectorSessions(w, resp)
		}),
	}
	sessions.Flags().Uint32Var(&limit, "limit", 1000, "number of sessions and flows to show, Full sessions first (0: all)")
	cmd.AddCommand(
		&cobra.Command{
			Use:   "status",
			Short: "Listeners, connections, flows and packet counters",
			Args:  cobra.NoArgs,
			RunE: run(func(ctx context.Context, c gotwampv1.ReflectorServiceClient, w io.Writer) error {
				resp, err := c.GetReflectorStatus(ctx, &gotwampv1.GetReflectorStatusRequest{})
				if err != nil {
					return g.rpcError(err)
				}
				if g.output != "table" {
					return g.printProto(resp)
				}
				return printReflectorStatus(w, resp)
			}),
		},
		sessions,
	)
	return cmd
}

// listReflectorSessions returns the first limit sessions and flows, all of them
// when limit is 0, as one response. gotwampd answers in pages; the totals and
// the next_page_token are those of the last one.
func listReflectorSessions(ctx context.Context, c gotwampv1.ReflectorServiceClient, limit uint32) (*gotwampv1.ListReflectorSessionsResponse, error) {
	req := &gotwampv1.ListReflectorSessionsRequest{Limit: limit}
	var full []*gotwampv1.FullReflectorSession
	var light []*gotwampv1.LightFlow
	for {
		resp, err := c.ListReflectorSessions(ctx, req)
		if err != nil {
			return nil, err
		}
		full, light = append(full, resp.GetFullSessions()...), append(light, resp.GetLightFlows()...)
		shown := uint64(len(full) + len(light))
		if resp.GetNextPageToken() == "" || limit > 0 && shown >= uint64(limit) {
			resp.FullSessions, resp.LightFlows = full, light
			return resp, nil
		}
		req.PageToken = resp.GetNextPageToken()
		if limit > 0 {
			req.Limit = uint32(uint64(limit) - shown) //nolint:gosec // G115: shown is below limit
		}
	}
}

// reflectorSessionsCut says how much of the listing s holds.
func reflectorSessionsCut(s *gotwampv1.ListReflectorSessionsResponse) string {
	return fmt.Sprintf("%d of %d Full sessions and %d of %d Light flows shown; --limit N shows more, --limit 0 all",
		len(s.GetFullSessions()), s.GetFullSessionsTotal(), len(s.GetLightFlows()), s.GetLightFlowsTotal())
}

func printReflectorStatus(w io.Writer, s *gotwampv1.GetReflectorStatusResponse) error {
	if !s.GetEnabled() {
		_, err := fmt.Fprintln(w, "the reflector role is disabled")
		return err
	}
	tw := newTable(w, "KIND", "LISTENER", "INTERFACE", "RECEIVED", "REFLECTED")
	for _, l := range s.GetListeners() {
		recv, refl := fmt.Sprint(l.GetPacketsReceived()), fmt.Sprint(l.GetPacketsReflected())
		if l.GetKind() == gotwampv1.ReflectorKind_REFLECTOR_KIND_FULL {
			recv, refl = "-", "-" // counted per session below
		}
		tw.row(kindName(l.GetKind()), l.GetAddress(), interfaceName(l.GetInterface()), recv, refl)
	}
	if err := tw.flush(); err != nil {
		return err
	}
	_, err := fmt.Fprintf(w, "\ncontrol connections: %d open, %d accepted, %d rejected\nfull sessions: %d\nlight flows: %d (%d packets of new flows handled statelessly)\n\n",
		s.GetControlConnectionsActive(), s.GetControlConnectionsAccepted(), s.GetControlConnectionsRejected(),
		s.GetFullSessionsActive(), s.GetLightFlowsActive(), s.GetLightFlowsOverflow())
	if err != nil {
		return err
	}
	tw = newTable(w, "KIND", "RECEIVED", "REFLECTED", "DROPPED")
	for _, c := range s.GetCounters() {
		var drops []string
		for _, d := range c.GetDropped() {
			if d.GetCount() > 0 {
				drops = append(drops, fmt.Sprintf("%s %d", strings.ToLower(strings.TrimPrefix(d.GetReason().String(), "DROP_REASON_")), d.GetCount()))
			}
		}
		if len(drops) == 0 {
			drops = []string{"0"}
		}
		tw.row(kindName(c.GetKind()), fmt.Sprint(c.GetPacketsReceived()), fmt.Sprint(c.GetPacketsReflected()), strings.Join(drops, ", "))
	}
	return tw.flush()
}

func printReflectorSessions(w io.Writer, s *gotwampv1.ListReflectorSessionsResponse) error {
	tw := newTable(w, "SID", "CONTROL PEER", "SENDER", "REFLECTOR", "SECURITY", "STATE", "RECEIVED", "REFLECTED")
	for _, f := range s.GetFullSessions() {
		tw.row(hex.EncodeToString(f.GetSid()), endpoint(f.GetControlPeer()), endpoint(f.GetSender()), endpoint(f.GetReflector()),
			securityName(f.GetSecurity()), strings.ToLower(strings.TrimPrefix(f.GetState().String(), "FULL_SESSION_STATE_")),
			fmt.Sprint(f.GetPacketsReceived()), fmt.Sprint(f.GetPacketsReflected()))
	}
	if err := tw.flush(); err != nil {
		return err
	}
	if _, err := fmt.Fprintln(w); err != nil {
		return err
	}
	tw = newTable(w, "LIGHT FLOW SOURCE", "DESTINATION", "INTERFACE", "SSID", "NEXT SEQ", "RECEIVED", "REFLECTED", "LAST RECEIVED")
	for _, f := range s.GetLightFlows() {
		tw.row(endpoint(f.GetSource()), endpoint(f.GetDestination()), interfaceName(f.GetInterface()), ssidName(f.GetSsid()), fmt.Sprint(f.GetNextSeq()),
			fmt.Sprint(f.GetPacketsReceived()), fmt.Sprint(f.GetPacketsReflected()), f.GetLastReceivedAt().AsTime().Local().Format("15:04:05"))
	}
	if err := tw.flush(); err != nil {
		return err
	}
	if s.GetNextPageToken() == "" {
		return nil
	}
	_, err := fmt.Fprintf(w, "\n%s\n", reflectorSessionsCut(s))
	return err
}

// interfaceName is the interface a listener is bound to; "-" for none.
func interfaceName(name string) string {
	if name == "" {
		return "-"
	}
	return name
}

// ssidName is the STAMP Session-Sender Identifier of a flow; "-" for none.
func ssidName(ssid uint32) string {
	if ssid == 0 {
		return "-"
	}
	return fmt.Sprint(ssid)
}

// securityName names a security mode as the configuration does; "-" when
// unknown.
func securityName(m gotwampv1.SecurityMode) string {
	if m == gotwampv1.SecurityMode_SECURITY_MODE_UNSPECIFIED {
		return "-"
	}
	return strings.ToLower(strings.TrimPrefix(m.String(), "SECURITY_MODE_"))
}

func kindName(k gotwampv1.ReflectorKind) string {
	return strings.ToLower(strings.TrimPrefix(k.String(), "REFLECTOR_KIND_"))
}
