package cli

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// actsOnTerminal reports whether r is a control character (U+0000 to U+001F and
// U+007F to U+009F), a bidirectional control (U+061C, U+200E, U+200F, U+202A
// to U+202E and U+2066 to U+2069), which changes the order in which a terminal
// shows the text around it, or U+2028 or U+2029, which end a line for some
// terminals and readers of lines.
//
//declscope:shared // the JSON output escapes them too
func actsOnTerminal(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029'
}

// printable returns s with the characters that act on a terminal and the
// octets that are not UTF-8 escaped as in a Go string, such as \x1b and
// \u202e, and everything else as it is. Text of gotwampd, of a peer or of a
// file could otherwise make a terminal act on it, or look like lines of the
// output (SPEC §10.1). Escaping twice changes nothing more.
//
//declscope:shared // the text output of every command goes through it; for JSON there is printJSON
func printable(s string) string {
	if utf8.ValidString(s) && !strings.ContainsFunc(s, actsOnTerminal) {
		return s
	}
	var b strings.Builder
	for len(s) > 0 {
		r, n := utf8.DecodeRuneInString(s)
		if actsOnTerminal(r) || r == utf8.RuneError && n == 1 {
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
