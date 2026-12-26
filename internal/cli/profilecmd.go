package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Akkanbe/gotwamp/internal/profile"
)

// newProfileCommand returns "gotwamp profile" and its subcommands. They print
// what is in this binary and need no gotwampd.
//
//declscope:shared // a subcommand of the root
func newProfileCommand(g *globals) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "profile",
		Short: "Show the peer profiles: settings and limits of known TWAMP implementations",
	}
	list := &cobra.Command{
		Use:   "list",
		Short: "List the peer profiles",
		Long: "List the peer profiles in this gotwamp. VERIFIED names the releases of the peer that a\n" +
			"recorded test backs, with gotwamp as the sender or the reflector; the other profiles are\n" +
			"taken from documentation.\n\n" +
			"A profile applies on request only: ping --profile NAME, or the key profile of a session\n" +
			"or of sender.defaults.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return printProfiles(g, cmd.OutOrStdout())
		},
	}
	show := &cobra.Command{
		Use:   "show NAME",
		Short: "Show the settings, the constraints and the evidence of a peer profile",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, ok := profile.Find(args[0])
			if !ok {
				return exitf(ExitUsage, "no profile %q: there are %s", args[0], strings.Join(profile.Names(), ", "))
			}
			return printProfile(g, cmd.OutOrStdout(), p)
		},
	}
	cmd.AddCommand(list, show)
	return cmd
}

// verifiedReleases are the releases of a peer that passed a recorded test, by
// the role of gotwamp in it.
type verifiedReleases struct {
	Sender    []string `json:"sender"`
	Reflector []string `json:"reflector"`
}

func verified(p *profile.Profile) verifiedReleases {
	return verifiedReleases{Sender: p.Verified(profile.ToPeer), Reflector: p.Verified(profile.FromPeer)}
}

func (v verifiedReleases) String() string {
	var parts []string
	if len(v.Sender) > 0 {
		parts = append(parts, strings.Join(v.Sender, ", ")+" (gotwamp as sender)")
	}
	if len(v.Reflector) > 0 {
		parts = append(parts, strings.Join(v.Reflector, ", ")+" (gotwamp as reflector)")
	}
	if len(parts) == 0 {
		return "no: from documentation"
	}
	return strings.Join(parts, ", ")
}

// profileList is the JSON output of profile list.
//
//declscope:shared // outputdoc_test.go checks the documented examples against it
type profileList struct {
	Profiles []profileSummary `json:"profiles"`
}

type profileSummary struct {
	Name     string           `json:"name"`
	Version  int              `json:"version"`
	Summary  string           `json:"summary"`
	Mode     string           `json:"mode"`
	Verified verifiedReleases `json:"verified"`
}

func printProfiles(g *globals, w io.Writer) error {
	if g.output != "table" {
		var l profileList
		for _, p := range profile.All() {
			l.Profiles = append(l.Profiles, profileSummary{Name: p.Name, Version: p.Version, Summary: p.Summary, Mode: p.Mode, Verified: verified(&p)})
		}
		return printProfileJSON(g, w, l)
	}
	tw := newTable(w, "NAME", "VERSION", "PEER", "VERIFIED")
	for _, p := range profile.All() {
		tw.row(p.Name, fmt.Sprint(p.Version), p.Summary, verified(&p).String())
	}
	return tw.flush()
}

// profileDetails is the JSON output of profile show.
//
//declscope:shared // outputdoc_test.go checks the documented examples against it
type profileDetails struct {
	profile.Profile
	Verified verifiedReleases `json:"verified"`
}

func printProfile(g *globals, w io.Writer, p *profile.Profile) error {
	if g.output != "table" {
		return printProfileJSON(g, w, profileDetails{*p, verified(p)})
	}
	var b strings.Builder
	row := func(k, v string) { fmt.Fprintf(&b, "%-10s %s\n", k, v) }
	row("name", fmt.Sprintf("%s (version %d)", p.Name, p.Version))
	row("peer", p.Peer.Implementation)
	row("platform", p.Peer.Platform)
	row("releases", p.Peer.Releases)
	row("verified", verified(p).String())

	section := func(title string) { fmt.Fprintf(&b, "\n%s\n", title) }
	why := func(reason string, source []string) {
		fmt.Fprintf(&b, "      %s [%s]\n", reason, strings.Join(source, "; "))
	}
	settings := func(list []profile.Setting) {
		for _, s := range list {
			fmt.Fprintf(&b, "  %s: %v\n", s.Key, s.Value)
			why(s.Reason, s.Source)
		}
	}
	lines := func(title string, list []string) {
		if len(list) > 0 {
			section(title)
			for _, s := range list {
				fmt.Fprintf(&b, "  - %s\n", s)
			}
		}
	}
	section("Defaults, which a value of the test itself overrides")
	fmt.Fprintf(&b, "  mode: %s\n", p.Mode)
	settings(p.Defaults)
	section("Constraints: a test that does not meet them is refused")
	fmt.Fprintf(&b, "  mode: %s\n", p.Mode)
	for _, c := range p.Constraints {
		fmt.Fprintf(&b, "  %s: %v\n", c.Key, &c)
		why(c.Reason, c.Source)
	}
	if len(p.Reflector) > 0 {
		section("Settings of gotwampd for tests from this peer, which the profile does not apply")
		settings(p.Reflector)
	}
	lines("Notes", p.Notes)
	if len(p.Evidence) > 0 {
		section("Evidence, for that release and direction only")
		tw := newTable(&b, "  RECORD", "PEER", "DIRECTION", "DATE", "OUTCOME")
		for _, e := range p.Evidence {
			tw.row("  "+e.ID, e.Peer+" "+e.Version, e.Direction, e.Date, e.Outcome)
		}
		if err := tw.flush(); err != nil {
			return err
		}
	}
	lines("Not verified", p.NotVerified)
	_, err := io.WriteString(w, b.String())
	return err
}

func printProfileJSON(g *globals, w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	if g.output == "json" {
		enc.SetIndent("", "  ")
	}
	return enc.Encode(v)
}
