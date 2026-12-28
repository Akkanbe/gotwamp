package cli

import (
	"fmt"
	"io"
	"unicode/utf8"
)

// printJSON writes b, a JSON document or a line of JSON Lines, and the end of
// its line. All JSON on the standard output goes through it, so that none of
// its text can act on a terminal (SPEC §10.1). It may use the capacity of b.
//
//declscope:shared // every command that prints JSON ends here
func printJSON(w io.Writer, b []byte) error {
	_, err := w.Write(append(escapeJSON(b), '\n'))
	return err
}

// escapeJSON returns the JSON in b with the characters that escapedInJSON
// names as \uXXXX, which a JSON reader turns back. It returns b itself when
// there are none. Valid JSON has them within strings only, where the escape can
// stand, so that b needs no parsing.
//
//declscope:shared // the results of the tools of gotwamp mcp and the YAML output have no other form for them
func escapeJSON(b []byte) []byte {
	var out []byte
	copied := 0 // octets of b that are in out
	for i := 0; i < len(b); {
		if b[i] < 0x7F {
			i++
			continue
		}
		r, n := utf8.DecodeRune(b[i:])
		if escapedInJSON(r) {
			out = fmt.Appendf(append(out, b[copied:i]...), `\u%04x`, r)
			copied = i + n
		}
		i += n
	}
	if copied == 0 {
		return b
	}
	return append(out, b[copied:]...)
}

// escapedInJSON reports whether the JSON output has r as \uXXXX though JSON
// lets it stand: DEL, the C1 characters and the bidirectional controls, as in
// the text output (printable), and U+2028 and U+2029, which end a line for some
// readers of lines. What is below U+007F is left to the encoders.
//
//declscope:shared // the YAML output quotes the values that have one
func escapedInJSON(r rune) bool {
	return r >= 0x7F && (actsOnTerminal(r) || r == '\u2028' || r == '\u2029')
}
