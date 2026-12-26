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
		Short: "Validate the gotwampd configuration",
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
			conn, err := g.conn()
			if err != nil {
				return err
			}
			defer conn.Close()
			ctx, cancel := context.WithTimeout(cmd.Context(), g.timeout)
			defer cancel()
			resp, err := gotwampv1.NewDaemonServiceClient(conn).ReloadConfig(ctx, &gotwampv1.ReloadConfigRequest{})
			if err != nil {
				return g.rpcError(err)
			}
			if g.output != "table" {
				return g.printProto(resp)
			}
			w := cmd.OutOrStdout()
			list := func(l []string) string {
				if len(l) == 0 {
					return "-"
				}
				return strings.Join(l, ", ")
			}
			_, err = fmt.Fprintf(w, "sessions added:   %s\nsessions removed: %s\nsessions updated: %s\nsessions unchanged: %d\n",
				list(resp.GetSessionsAdded()), list(resp.GetSessionsRemoved()), list(resp.GetSessionsUpdated()), resp.GetSessionsUnchanged())
			for _, warn := range resp.GetWarnings() {
				_, _ = fmt.Fprintln(w, "warning:", warn)
			}
			return err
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
	cmd.Short = "Validate, describe or reload the gotwampd configuration"
	cmd.AddCommand(validate, resolve, schema, reload)
	return cmd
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
		line.WriteByte('\n')
		b = line.Bytes()
	}
	_, err = out.Write(b)
	return err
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
		enc := json.NewEncoder(out)
		if g.output == "json" {
			enc.SetIndent("", "  ")
		}
		if err := enc.Encode(res); err != nil {
			return err
		}
	} else {
		for _, w := range res.Warnings {
			_, _ = fmt.Fprintln(out, "warning:", w)
		}
		for _, p := range res.Problems {
			_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "error:", p)
		}
		if res.Valid {
			_, _ = fmt.Fprintf(out, "%s: configuration is valid\n", file)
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
			_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "error:", p)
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
		enc := yaml.NewEncoder(out)
		enc.SetIndent(2)
		if err := enc.Encode(doc); err != nil {
			return err
		}
		return enc.Close()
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
	_, err = fmt.Fprintf(out, "%s\n", b)
	return err
}

// missing reports whether there is no file at path.
func missing(path string) bool {
	_, err := os.Stat(path)
	return errors.Is(err, fs.ErrNotExist)
}
