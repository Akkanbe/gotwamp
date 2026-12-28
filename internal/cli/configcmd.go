package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"google.golang.org/grpc"
	"gopkg.in/yaml.v3"

	gotwampv1 "github.com/Akkanbe/gotwamp/internal/api/gen/gotwamp/v1"
	"github.com/Akkanbe/gotwamp/internal/config"
)

// newConfigCommand returns "gotwamp config" and its subcommands.
//
//declscope:shared // a subcommand of the root
func newConfigCommand(g *globals) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Validate, describe or reload the gotwampd configuration",
	}
	var file string
	validate := &cobra.Command{
		Use:   "validate -f FILE",
		Short: "Check a configuration file without gotwampd",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return validateConfig(g, cmd, file)
		},
	}
	validate.Flags().StringVarP(&file, "file", "f", config.DefaultPath, "configuration file")
	var resolveFile string
	resolve := &cobra.Command{
		Use:   "resolve [-f FILE]",
		Short: "Print a configuration file as gotwampd uses it, with every default, without gotwampd",
		Long: "Print the configuration as gotwampd uses it: every default filled in, and every session\n" +
			"with the test parameters it inherits. It needs no gotwampd. The output is YAML in the\n" +
			"schema of the file, or JSON with --output json or jsonl.\n\n" +
			"The values of export.otlp.headers are redacted; files with keys are named, not shown.\n" +
			"Without -f and without a file at the default path it prints the built-in defaults, which\n" +
			"is what gotwampd runs on then.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return resolveConfig(g, cmd, resolveFile, cmd.Flags().Changed("file"))
		},
	}
	resolve.Flags().StringVarP(&resolveFile, "file", "f", config.DefaultPath, "configuration file")
	reload := &cobra.Command{
		Use:   "reload",
		Short: "Make gotwampd re-read its configuration file and apply the changes (like SIGHUP)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return g.withConn(cmd.Context(), func(ctx context.Context, conn *grpc.ClientConn) error {
				resp, err := gotwampv1.NewDaemonServiceClient(conn).ReloadConfig(ctx, &gotwampv1.ReloadConfigRequest{})
				if err != nil {
					return g.rpcError(err)
				}
				if g.output != "table" {
					return g.printProto(resp)
				}
				return printReload(cmd.OutOrStdout(), resp)
			})
		},
	}
	schema := &cobra.Command{
		Use:   "schema",
		Short: "Print the JSON Schema of the configuration file, for editors and other tools",
		Long: "Print the JSON Schema (draft-07) of the configuration file, for editors and other tools.\n" +
			"It needs no gotwampd. The output is JSON whatever --output says; jsonl puts it on one line.\n" +
			"Rules between keys are not part of it: gotwamp config validate checks them.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return printSchema(g, cmd.OutOrStdout())
		},
	}
	cmd.AddCommand(validate, resolve, schema, reload)
	return cmd
}

// printReload tells what a reload changed.
func printReload(w io.Writer, resp *gotwampv1.ReloadConfigResponse) error {
	list := func(names []string) string { return printable(orDash(strings.Join(names, ", "))) }
	var b strings.Builder
	fmt.Fprintf(&b, "sessions added:   %s\nsessions removed: %s\nsessions updated: %s\nsessions unchanged: %d\n",
		list(resp.GetSessionsAdded()), list(resp.GetSessionsRemoved()), list(resp.GetSessionsUpdated()), resp.GetSessionsUnchanged())
	for _, warn := range resp.GetWarnings() {
		fmt.Fprintln(&b, "warning:", printable(warn))
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// printSchema writes the JSON Schema of the configuration file.
func printSchema(g *globals, out io.Writer) error {
	b, err := config.Schema()
	if err != nil {
		return err
	}
	if g.output == "jsonl" {
		var line bytes.Buffer
		if err := json.Compact(&line, b); err != nil {
			return err
		}
		b = line.Bytes()
	}
	return printJSON(out, bytes.TrimSuffix(b, []byte("\n")))
}

// validation is the JSON output of config validate.
//
//declscope:shared // outputdoc_test.go checks the documented examples against it
type validation struct {
	File     string   `json:"file"`
	Valid    bool     `json:"valid"`
	Problems []string `json:"problems,omitempty"`
	Warnings []string `json:"warnings,omitempty"`
}

func validateConfig(g *globals, cmd *cobra.Command, file string) error {
	c, err := config.Load(file)
	res := validation{File: file, Valid: err == nil, Problems: configProblems(err)}
	if err == nil {
		for _, w := range c.Warnings() {
			res.Warnings = append(res.Warnings, w.String())
		}
	}

	out := cmd.OutOrStdout()
	if g.output != "table" {
		if err := printReport(g, out, res); err != nil {
			return err
		}
	} else {
		for _, p := range res.Problems {
			_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "error:", printableLines(p))
		}
		if res.Valid { // else there are no warnings either
			var b strings.Builder
			for _, w := range res.Warnings {
				fmt.Fprintln(&b, "warning:", printable(w))
			}
			fmt.Fprintf(&b, "%s: configuration is valid\n", printable(file))
			if _, err := io.WriteString(out, b.String()); err != nil {
				return err
			}
		}
	}
	if !res.Valid {
		return invalidConfig(file, res.Problems)
	}
	return nil
}

// configProblems lists what made config.Load fail with err.
func configProblems(err error) []string {
	verr, ok := errors.AsType[*config.Error](err)
	switch {
	case ok:
		problems := make([]string, len(verr.Problems))
		for i, p := range verr.Problems {
			problems[i] = p.String()
		}
		return problems
	case err != nil:
		return []string{err.Error()}
	}
	return nil
}

func invalidConfig(file string, problems []string) error {
	noun := "problems"
	if len(problems) == 1 {
		noun = "problem"
	}
	return exitf(ExitUsage, "%s: configuration is invalid (%d %s)", file, len(problems), noun)
}

// resolveConfig prints the configuration in file as gotwampd uses it. A file
// that is missing at the default path, unless named, stands for the defaults.
func resolveConfig(g *globals, cmd *cobra.Command, file string, named bool) error {
	c, err := config.Load(file)
	switch {
	case !named && errors.Is(err, fs.ErrNotExist) && missing(file):
		g.warn(file + " does not exist: these are the built-in defaults")
		c = config.Default()
	case err != nil:
		problems := configProblems(err)
		for _, p := range problems {
			_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "error:", printableLines(p))
		}
		return invalidConfig(file, problems)
	}
	for _, w := range c.Warnings() {
		g.warn(w.String())
	}
	doc, err := c.Resolved()
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	if g.output == "table" {
		return printYAML(out, doc)
	}
	b, err := nodeJSON(doc)
	if err != nil {
		return err
	}
	if g.output == "json" {
		var indented bytes.Buffer
		if err := json.Indent(&indented, b, "", "  "); err != nil {
			return err
		}
		b = indented.Bytes()
	}
	return printJSON(out, b)
}

// printYAML writes doc with the same characters escaped as in JSON. A
// double-quoted value of YAML has the same \uXXXX for them, and no other form
// of a value has any.
func printYAML(w io.Writer, doc *yaml.Node) error {
	quoteEscaped(doc)
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := errors.Join(enc.Encode(doc), enc.Close()); err != nil {
		return err
	}
	_, err := w.Write(escapeJSON(b.Bytes()))
	return err
}

// quoteEscaped puts the values below n that need an escape in double quotes.
func quoteEscaped(n *yaml.Node) {
	if n.Kind == yaml.ScalarNode && strings.ContainsFunc(n.Value, escapedInJSON) {
		n.Style = yaml.DoubleQuotedStyle
	}
	for _, c := range n.Content {
		quoteEscaped(c)
	}
}

// missing reports whether there is no file at path.
func missing(path string) bool {
	_, err := os.Stat(path)
	return errors.Is(err, fs.ErrNotExist)
}
