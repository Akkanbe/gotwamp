package mcp

import (
	"encoding/json"
	"testing"
)

// FuzzDecodeMessage: a message that is accepted keeps its meaning when it is
// written and read again.
func FuzzDecodeMessage(f *testing.F) {
	f.Add([]byte(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	f.Add([]byte(`{"jsonrpc":"2.0","id":"\u0061","method":"tools/call","params":{"name":"x","arguments":{"a":1e9}}}`))
	f.Add([]byte(`{"jsonrpc":"2.0","result":{}}`))
	f.Add([]byte(`{"jsonrpc":"2.0","id":null,"method":"a","method":3}`))
	f.Fuzz(func(t *testing.T, line []byte) {
		m, err := decodeMessage(line)
		if m.id != nil && !isID(m.id) {
			t.Errorf("id %q", m.id)
		}
		if err != nil || m.method == "" {
			return
		}
		fields := map[string]any{"jsonrpc": "2.0", "method": m.method}
		if m.id != nil {
			fields["id"] = m.id
		}
		if m.params != nil {
			fields["params"] = m.params
		}
		b, encErr := json.Marshal(fields)
		if encErr != nil {
			t.Fatal(encErr)
		}
		again, err := decodeMessage(b)
		if err != nil || again.method != m.method || len(again.params) != len(m.params) || (again.id == nil) != (m.id == nil) {
			t.Errorf("%q\nread again as %+v, %v", line, again, err)
		}
	})
}
