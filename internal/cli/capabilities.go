package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/profile"
	"github.com/Akkanbe/gotwamp/internal/testrun"
)

// capabilityReport is the JSON output of capabilities. The Capabilities
// messages of the API are in it as every other message is printed.
//
//declscope:shared // outputdoc_test.go checks the documented examples against it
type capabilityReport struct {
	Local         json.RawMessage `json:"local"`
	Commands      []commandInfo   `json:"commands"`
	Profiles      []string        `json:"profiles"` // the peer profiles of this binary
	OutputFormats []string        `json:"output_formats"`
	ExitStatuses  any             `json:"exit_statuses"`
	Daemon        daemonReport    `json:"daemon"`
	Peers         peerReport      `json:"peers"`
}

type commandInfo struct {
	Command string `json:"command"`
	Summary string `json:"summary"`
}

// The states of the parts of a capabilityReport.
const (
	capabilitiesKnown    = "known"
	capabilitiesNotKnown = "not_known"
)

// daemonReport is the part of a capabilityReport about gotwampd.
//
//declscope:shared // outputdoc_test.go checks the documented examples against it
type daemonReport struct {
	State string `json:"state"`
	// Error tells why the state is not_known.
	Error        string          `json:"error,omitempty"`
	Capabilities json.RawMessage `json:"capabilities,omitempty"`
}

type peerReport struct {
	State  string `json:"state"`
	Detail string `json:"detail"`
}

// peersNotKnown says why no report tells what a peer supports.
const peersNotKnown = "what a peer supports is known only once a run negotiates it: see negotiation in the results"

// newCapabilitiesCommand returns "gotwamp capabilities".
//
//declscope:shared // a subcommand of the root
func newCapabilitiesCommand(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "capabilities",
		Short: "Show what this gotwamp and gotwampd support",
		Long: "Show what this gotwamp supports, and what gotwampd supports and has enabled when it can\n" +
			"be reached: roles, security modes, extensions, STAMP, timestamp sources, stores, exporters,\n" +
			"commands, peer profiles, output formats, exit statuses and the reasons of run errors. It\n" +
			"sends nothing to any peer. A gotwampd that cannot be reached is not an error: its part is\n" +
			"then not known.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			local := localCapabilities(g.info)
			remote, err := g.daemonCapabilities(cmd.Context())
			if err != nil && (isUsageError(err) || cmd.Context().Err() != nil) {
				return err // wrong flags, or interrupted
			}
			if g.output == "table" {
				return printCapabilities(cmd, local, remote, err)
			}
			return printCapabilitiesJSON(g, cmd, local, remote, err)
		},
	}
}

// localCapabilities is what this binary supports with ping --direct.
func localCapabilities(info BuildInfo) *gotwampv1.Capabilities {
	c := testrun.Capabilities(info.Known())
	for _, t := range c.GetTimestamping() {
		if t.GetMode() == gotwampv1.TimestampingMode_TIMESTAMPING_MODE_HARDWARE {
			t.Availability, t.Detail = gotwampv1.Availability_AVAILABILITY_UNAVAILABLE, "needs gotwampd: ping --direct does not take it"
		}
	}
	return c
}

// daemonCapabilities asks gotwampd for what it supports.
func (g *globals) daemonCapabilities(ctx context.Context) (*gotwampv1.Capabilities, error) {
	conn, err := g.conn()
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(ctx, g.timeout)
	defer cancel()
	resp, err := gotwampv1.NewDaemonServiceClient(conn).GetCapabilities(ctx, &gotwampv1.GetCapabilitiesRequest{})
	if status.Code(err) == codes.Unimplemented {
		return nil, errors.New("this gotwampd is too old to tell")
	}
	if err != nil {
		return nil, g.rpcError(err)
	}
	return resp.GetCapabilities(), nil
}

// commandList lists the commands below cmd that do something, without those
// that cobra adds.
func commandList(cmd *cobra.Command) []commandInfo {
	var list []commandInfo
	for _, c := range cmd.Commands() {
		if c.Hidden || !cmd.HasParent() && (c.Name() == "help" || c.Name() == "completion") {
			continue
		}
		if c.Runnable() {
			list = append(list, commandInfo{Command: c.CommandPath(), Summary: c.Short})
		}
		list = append(list, commandList(c)...)
	}
	return list
}

func printCapabilitiesJSON(g *globals, cmd *cobra.Command, local, remote *gotwampv1.Capabilities, remoteErr error) error {
	r := capabilityReport{
		Commands: commandList(cmd.Root()), Profiles: profile.Names(), OutputFormats: outputFormats, ExitStatuses: exitStatuses,
		Daemon: daemonReport{State: capabilitiesKnown}, Peers: peerReport{State: capabilitiesNotKnown, Detail: peersNotKnown},
	}
	var err error
	if r.Local, err = jsonl.Marshal(local); err != nil {
		return err
	}
	if remoteErr != nil {
		r.Daemon = daemonReport{State: capabilitiesNotKnown, Error: remoteErr.Error()}
	} else if r.Daemon.Capabilities, err = jsonl.Marshal(remote); err != nil {
		return err
	}
	enc := json.NewEncoder(cmd.OutOrStdout())
	enc.SetEscapeHTML(false)
	if g.output == "json" {
		enc.SetIndent("", "  ")
	}
	return enc.Encode(r)
}

func printCapabilities(cmd *cobra.Command, local, remote *gotwampv1.Capabilities, remoteErr error) error {
	var b strings.Builder
	b.WriteString("gotwamp (this command; its roles are those of ping --direct)\n")
	capabilityRows(&b, local)
	capabilityRow(&b, "output", strings.Join(outputFormats, ", "))
	var names []string
	for _, c := range commandList(cmd.Root()) {
		names = append(names, strings.TrimPrefix(c.Command, cmd.Root().Name()+" "))
	}
	capabilityRow(&b, "commands", strings.Join(names, ", "))
	capabilityRow(&b, "profiles", strings.Join(profile.Names(), ", "))
	for i, s := range exitStatuses {
		capabilityRow(&b, map[bool]string{true: "exit status"}[i == 0], fmt.Sprintf("%-3d %s", s.Code, s.Meaning))
	}
	reasons := make([]string, 0, len(local.GetRunErrorReasons()))
	for _, r := range local.GetRunErrorReasons() {
		reasons = append(reasons, strings.ToLower(strings.TrimPrefix(r.String(), "RUN_ERROR_REASON_")))
	}
	capabilityRow(&b, "run errors", strings.Join(reasons, ", "))
	b.WriteString("\ngotwampd\n")
	if remoteErr != nil {
		capabilityRow(&b, "not known", remoteErr.Error())
	} else {
		capabilityRows(&b, remote)
	}
	b.WriteString("\npeers\n")
	capabilityRow(&b, "not known", peersNotKnown)
	_, err := io.WriteString(cmd.OutOrStdout(), b.String())
	return err
}

func capabilityRow(b *strings.Builder, key, value string) { fmt.Fprintf(b, "  %-13s %s\n", key, value) }

// capabilityRows renders what one program supports. "(off)" marks what the
// configuration of gotwampd does not enable or offer.
func capabilityRows(b *strings.Builder, c *gotwampv1.Capabilities) {
	list := func(key string, items []string) {
		if len(items) > 0 {
			capabilityRow(b, key, strings.Join(items, ", "))
		}
	}
	off := func(on bool) string { return map[bool]string{false: " (off)"}[on] }
	bit := func(name string, n, rfc uint32, offered *bool) string {
		s := fmt.Sprintf("%s (bit %d, RFC %d)", name, n, rfc)
		if offered != nil && !*offered {
			s += " (not offered)"
		}
		return s
	}
	capabilityRow(b, "version", fmt.Sprintf("%s (commit %s, %s, %s)", orDash(c.GetVersion()), orDash(c.GetCommit()), c.GetGoVersion(), c.GetPlatform()))
	capabilityRow(b, "api", c.GetApiVersion())
	var roles, modes, exts, sources, stores, exporters []string
	for _, r := range c.GetRoles() {
		var in []string
		for _, m := range r.GetModes() {
			in = append(in, modeName(m))
		}
		roles = append(roles, strings.ToLower(strings.TrimPrefix(r.GetRole().String(), "TWAMP_ROLE_"))+" ("+strings.Join(in, ", ")+")"+off(r.GetEnabled()))
	}
	list("roles", roles)
	for _, m := range c.GetSecurityModes() {
		modes = append(modes, bit(m.GetName(), m.GetModesBit(), m.GetRfc(), m.Offered))
	}
	list("security", modes)
	for _, e := range c.GetExtensions() {
		exts = append(exts, bit(e.GetName(), e.GetModesBit(), e.GetRfc(), e.Offered))
	}
	list("extensions", exts)
	s := c.GetStamp()
	capabilityRow(b, "stamp", fmt.Sprintf("base packets %s, SSID %s, authenticated mode %s, TLVs %s",
		yesNo(s.GetBase()), yesNo(s.GetSsid()), yesNo(s.GetAuthenticated()), yesNo(s.GetTlvs())))
	if tlvs := s.GetSenderTlvs(); len(tlvs) > 0 {
		capabilityRow(b, "", "sender TLVs: "+enumList(tlvs, "STAMP_TLV_"))
	}
	if tlvs := s.GetReflectorTlvs(); len(tlvs) > 0 {
		capabilityRow(b, "", "reflector TLVs: "+enumList(tlvs, "STAMP_TLV_"))
	}
	for _, t := range c.GetTimestamping() {
		text := strings.ToLower(strings.TrimPrefix(t.GetMode().String(), "TIMESTAMPING_MODE_")) + " " +
			strings.ToLower(strings.TrimPrefix(t.GetAvailability().String(), "AVAILABILITY_"))
		if d := t.GetDetail(); d != "" {
			text += " (" + d + ")"
		}
		sources = append(sources, text)
	}
	list("timestamping", sources)
	for _, x := range c.GetStores() {
		stores = append(stores, x.GetName()+off(x.GetEnabled()))
	}
	list("stores", stores)
	for _, x := range c.GetExporters() {
		exporters = append(exporters, x.GetName()+off(x.GetEnabled()))
	}
	list("exporters", exporters)
	for _, r := range accessRows(c.GetAccess()) {
		capabilityRow(b, r[0], r[1])
	}
}
