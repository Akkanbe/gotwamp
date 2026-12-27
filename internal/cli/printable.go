package cli

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// printable returns s with its control characters (U+0000 to U+001F and
// U+007F to U+009F) and the octets that are not UTF-8 escaped as in a Go
// string, such as \x1b, and everything else as it is. Text of gotwampd, of a
// peer or of a file could otherwise make a terminal act on it, or look like
// lines of the output (SPEC §10.1). Escaping twice changes nothing more.
//
//declscope:shared // the text output of every command goes through it, JSON does not
func printable(s string) string {
	if utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl) {
		return s
	}
	var b strings.Builder
	for len(s) > 0 {
		r, n := utf8.DecodeRuneInString(s)
		if unicode.IsControl(r) || r == utf8.RuneError && n == 1 {
			quoted := strconv.Quote(s[:n])
			b.WriteString(quoted[1 : len(quoted)-1])
		} else {
			b.WriteString(s[:n])
		}
		s = s[n:]
	}
	return b.String()
}

// printableLines is printable for a message that may have several lines, as the
// problems of a configuration do: it keeps the ends of the lines.
//
//declscope:shared // errors go through it
func printableLines(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = printable(l)
	}
	return strings.Join(lines, "\n")
}
