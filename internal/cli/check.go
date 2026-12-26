package cli

import (
	"encoding/json"
	"fmt"
	"io"
)

// checkResult is the outcome of a check; the values are part of the output
// (SPEC §10.6).
//
//declscope:shared(test) // the tests compare them
type checkResult string

// The outcomes of a check. Only a failed one changes the exit status.
//
//declscope:shared // selftest.go and the files of the doctor set them
const (
	checkOK      checkResult = "ok"
	checkWarning checkResult = "warning"
	checkFailed  checkResult = "failed"
	// checkSkipped means that the check was not made; its detail says why.
	checkSkipped checkResult = "not_checked"
)

// check is one thing that gotwamp selftest or gotwamp doctor looked at.
//
//declscope:shared // selftest.go and the files of the doctor make them
type check struct {
	// ID names the check. It does not change between versions.
	ID     string      `json:"id"`
	Result checkResult `json:"result"`
	// Detail is what was found, for people.
	Detail string `json:"detail"`
	// Suggestion is what may be done about it.
	Suggestion string `json:"suggestion,omitempty"`
}

// anyFailed reports whether one of checks failed.
//
//declscope:shared // selftest and the doctor exit with it
func anyFailed(checks []check) bool {
	for _, c := range checks {
		if c.Result == checkFailed {
			return true
		}
	}
	return false
}

// checkIDWidth aligns the results behind the longest ID.
//
//declscope:shared(test) // the tests check that the IDs fit
const checkIDWidth = 27

// printChecks writes checks as lines.
//
//declscope:shared // selftest and the doctor print them
func printChecks(w io.Writer, checks []check) error {
	for _, c := range checks {
		if _, err := fmt.Fprintf(w, "%-*s %-12s %s\n", checkIDWidth, c.ID, c.Result, c.Detail); err != nil {
			return err
		}
		if c.Suggestion != "" {
			if _, err := fmt.Fprintf(w, "%-*s %-12s suggestion: %s\n", checkIDWidth, "", "", c.Suggestion); err != nil {
				return err
			}
		}
	}
	return nil
}

// printReport writes v as one JSON document: indented for --output json, on
// one line for jsonl.
//
//declscope:shared // selftest and the doctor end with it
func printReport(g *globals, w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	if g.output == "json" {
		enc.SetIndent("", "  ")
	}
	return enc.Encode(v)
}
