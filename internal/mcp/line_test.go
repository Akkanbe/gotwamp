package mcp

import (
	"errors"
	"io"
	"strings"
	"testing"
)

// TestLineReader: the limit holds to the octet, and the lines after one that
// is too long are intact.
func TestLineReader(t *testing.T) {
	longest := strings.Repeat("a", maxLine)
	r := newLineReader(strings.NewReader("one\n\n" + longest + "\n" + longest + "b\ntwo\r\n" + longest + "bc"))
	for _, want := range []string{"one\n", longest + "\n", "", "two\r\n", "", "EOF"} {
		line, err := r.next()
		switch {
		case want == "" && !errors.Is(err, errLineTooLong), want == "EOF" && !errors.Is(err, io.EOF), want != "" && want != "EOF" && (err != nil || string(line) != want):
			t.Errorf("got %.20q (%d octets), %v, want %.20q", line, len(line), err, want)
		}
	}
}
