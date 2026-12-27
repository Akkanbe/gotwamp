//declscope:namespace keystore

package keystore

import (
	"bytes"
	"encoding/hex"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/Akkanbe/gotwamp/internal/twamp/wire"
)

// FuzzParsePFS: whatever a keys file holds, the parser returns keys that the
// protocol can use and that read back the same from a file with nothing else
// in it, or an error that shows neither column.
func FuzzParsePFS(f *testing.F) {
	for _, s := range []string{
		"# shared with perfSONAR\n\nalice 73656372657470617373\n  bob\t0102ff  # comment\ndave 9c0a0de1\n",
		"alice\n", "alice 00 11\n", "alice zz\n", "alice 123\n", "alice 01\nalice 02\n", strings.Repeat("x", 81) + " 01\n",
		"alice 736563726574706173730a\n", "bob 01\nalice 7365630a726574\r\n", "alice 0a", "73656372657470617373 alice\n",
		"a\x00b 01\n", "\ufeffalice\u00a001\n", "alice " + strings.Repeat("00", 40_000) + "\n",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, in []byte) {
		m, err := parsePFS(bytes.NewReader(in))
		if err != nil {
			if m != nil {
				t.Errorf("%d keys with the error %v", len(m), err)
			}
			// No word of the messages is as long as 24 octets.
			for _, column := range strings.Fields(string(in)) {
				if len(column) >= 24 && strings.Contains(err.Error(), column) {
					t.Errorf("the column %q shows in %q", column, err)
				}
			}
			return
		}
		var file strings.Builder
		size := 0
		for id, pass := range m {
			if _, err := wire.KeyID(id); err != nil {
				t.Errorf("identity %q: %v", id, err)
			}
			if len(pass) == 0 || textWithNewline(pass) {
				t.Errorf("identity %q has the passphrase %q", id, pass)
			}
			size += len(id) + 1 + hex.EncodedLen(len(pass))
			file.WriteString(id + " " + hex.EncodeToString(pass) + "\n")
		}
		if size > len(in) {
			t.Errorf("%d octets of keys from a file of %d", size, len(in))
		}
		again, err := parsePFS(strings.NewReader(file.String()))
		if err != nil || !maps.EqualFunc(again, m, slices.Equal[[]byte]) {
			t.Errorf("%q does not read back: %v", file.String(), err)
		}
	})
}
